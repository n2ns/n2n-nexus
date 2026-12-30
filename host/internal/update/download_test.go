package update

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// releaseServer serves the archive of 1.2.10 through serve and its checksum in place of GitHub.
func releaseServer(t *testing.T, content []byte, serve http.HandlerFunc) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX executables")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/SHA256SUMS") {
			fmt.Fprintf(w, "%x  %s\n", sha256.Sum256(content), archiveName("1.2.10"))
			return
		}
		serve(w, r)
	}))
	t.Cleanup(srv.Close)
	target, _ := url.Parse(srv.URL)
	direct := &http.Transport{}
	t.Cleanup(direct.CloseIdleConnections)
	real := http.DefaultTransport
	http.DefaultTransport = transportFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
		return direct.RoundTrip(r)
	})
	t.Cleanup(func() { http.DefaultTransport = real })
}

func checkDownload(t *testing.T, dir string, content []byte) {
	t.Helper()
	path, err := downloadArchive(t.Context(), "1.2.10", dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, content) {
		t.Fatalf("got %d bytes, want %d", len(got), len(content))
	}
}

// A connection that breaks in the middle is continued where it stopped.
func TestDownloadContinuesAfterABrokenConnection(t *testing.T) {
	content := bytes.Repeat([]byte("nexus archive "), 40_000)
	var ranges []string
	releaseServer(t, content, func(w http.ResponseWriter, r *http.Request) {
		ranges = append(ranges, r.Header.Get("Range"))
		if len(ranges) == 1 {
			w.Header().Set("Content-Length", fmt.Sprint(len(content)))
			_, _ = w.Write(content[:300_000])
			panic(http.ErrAbortHandler)
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
	})
	checkDownload(t, t.TempDir(), content)
	if len(ranges) != 2 || !strings.HasPrefix(ranges[1], "bytes=") {
		t.Fatalf("requests: %q", ranges)
	}
}

// A download has no limit in all but ends when no data arrives; the next
// update asks only for the rest, and for nothing once the file is complete.
func TestStalledDownloadIsContinuedByTheNextUpdate(t *testing.T) {
	savedLimit, savedPause := idleLimit, retryPause
	idleLimit, retryPause = 400*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { idleLimit, retryPause = savedLimit, savedPause })
	content := bytes.Repeat([]byte("nexus archive "), 1_000)
	const first = 6_000
	var ranges []string
	releaseServer(t, content, func(w http.ResponseWriter, r *http.Request) {
		ranges = append(ranges, r.Header.Get("Range"))
		if len(ranges) == 1 {
			w.Header().Set("Content-Length", fmt.Sprint(len(content)))
			// Slow, for longer than the limit in all, then silent.
			for i := 0; i < first; i += 1_000 {
				_, _ = w.Write(content[i : i+1_000])
				w.(http.Flusher).Flush()
				time.Sleep(100 * time.Millisecond)
			}
			<-r.Context().Done()
			return
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
	})
	dir := t.TempDir()
	other := filepath.Join(dir, "n2n-nexus-host_1.2.9_x.zip")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := downloadArchive(t.Context(), "1.2.10", dir); err == nil || !strings.Contains(err.Error(), "stopped receiving data") {
		t.Fatalf("stalled download: %v", err)
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Fatalf("the download of another version stayed: %v", err)
	}
	checkDownload(t, dir, content)
	checkDownload(t, dir, content)
	want := []string{"", fmt.Sprintf("bytes=%d-", first), fmt.Sprintf("bytes=%d-", len(content))}
	if fmt.Sprint(ranges) != fmt.Sprint(want) {
		t.Fatalf("requests %q, want %q", ranges, want)
	}
	// A file that does not match is not continued again.
	if err := os.WriteFile(filepath.Join(dir, archiveName("1.2.10")), bytes.Repeat([]byte("x"), len(content)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := downloadArchive(t.Context(), "1.2.10", dir); err == nil || !strings.Contains(err.Error(), "SHA256SUMS") {
		t.Fatalf("damaged file: %v", err)
	}
	checkDownload(t, dir, content)
}

// A missing file fails at once.
func TestDownloadOfAMissingFileIsNotRepeated(t *testing.T) {
	requests := 0
	releaseServer(t, nil, func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.NotFound(w, r)
	})
	if _, err := downloadArchive(t.Context(), "1.2.10", t.TempDir()); err == nil || !strings.Contains(err.Error(), "404") || requests != 1 {
		t.Fatalf("%v after %d requests", err, requests)
	}
}
