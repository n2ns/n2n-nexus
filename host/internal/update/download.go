package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// There is no limit on a whole download: the network can be slow. It fails
// when no data arrives for idleLimit; until then a broken connection is tried
// again every retryPause. Tests override both.
var (
	idleLimit  = time.Minute
	retryPause = 2 * time.Second
)

// errIdle ends a request that receives nothing for idleLimit.
var errIdle = errors.New("the download stopped receiving data; the next update continues it")

// finalError is an answer that another try would not change.
type finalError string

func (e finalError) Error() string { return string(e) }

type writeFunc func([]byte) (int, error)

func (f writeFunc) Write(p []byte) (int, error) { return f(p) }

// fetch writes the content of url, at most limit bytes, to out.
func fetch(ctx context.Context, url string, out io.Writer, limit int64) error {
	return fetchFrom(ctx, url, 0, func(resp *http.Response) (io.Writer, error) {
		if resp.StatusCode != http.StatusOK {
			return nil, finalError("GET " + url + ": " + resp.Status)
		}
		return out, nil
	}, limit)
}

// fetchFrom requests url from offset on, asks open where the answer goes (nil
// when there is nothing to copy) and copies at most limit bytes there.
func fetchFrom(ctx context.Context, url string, offset int64, open func(*http.Response) (io.Writer, error), limit int64) (err error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	idle := time.AfterFunc(idleLimit, func() { cancel(errIdle) })
	defer idle.Stop()
	defer func() {
		if err != nil && errors.Is(context.Cause(ctx), errIdle) {
			err = errIdle
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	// The ranges must be those of the file itself.
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	out, err := open(resp)
	if err != nil || out == nil {
		return err
	}
	alive := writeFunc(func(p []byte) (int, error) {
		idle.Reset(idleLimit)
		return len(p), nil
	})
	n, err := io.Copy(io.MultiWriter(out, alive), io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return finalError("response too large: " + url)
	}
	return nil
}

// resume downloads url to path, continuing what an earlier try left there. It
// goes on after a broken connection and gives up after idleLimit without data.
func resume(ctx context.Context, url, path string, limit int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	for last := time.Now(); ; {
		err := fetchFrom(ctx, url, size, func(resp *http.Response) (io.Writer, error) {
			start := int64(0) // a server without ranges sends the whole file
			switch {
			case resp.StatusCode == http.StatusOK:
			case resp.StatusCode == http.StatusPartialContent && strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", size)):
				start = size
			case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && resp.Header.Get("Content-Range") == fmt.Sprintf("bytes */%d", size):
				return nil, nil // an earlier try had it all
			case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
				// More than the server has: another file. Start again.
				size = 0
				return nil, errors.Join(f.Truncate(0), io.ErrUnexpectedEOF)
			case resp.StatusCode >= 500:
				return nil, errors.New("GET " + url + ": " + resp.Status)
			default:
				return nil, finalError("GET " + url + ": " + resp.Status)
			}
			if err := f.Truncate(start); err != nil {
				return nil, err
			}
			_, err := f.Seek(start, io.SeekStart)
			size = start
			return writeFunc(func(p []byte) (int, error) {
				n, err := f.Write(p)
				if n > 0 {
					size, last = size+int64(n), time.Now()
				}
				return n, err
			}), err
		}, limit-size)
		var final finalError
		if err == nil || ctx.Err() != nil || errors.Is(err, errIdle) || errors.As(err, &final) {
			return err
		}
		if time.Since(last) >= idleLimit {
			return fmt.Errorf("%w (%w)", errIdle, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retryPause):
		}
	}
}
