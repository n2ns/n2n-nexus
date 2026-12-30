package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

// runInstaller starts the verified platform installer; tests may replace it.
var runInstaller = startPlatformInstaller

// installerRunning reports whether pid still runs the installer at path; tests may replace it.
var installerRunning = platformInstallerRunning

// LocalizeError converts known update errors into user-facing Chinese or English text.
func LocalizeError(err error, zh bool) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, ErrDisabled):
		if zh {
			return "当前版本未配置更新地址"
		}
		return "update checks are not configured in this build"
	case errors.Is(err, ErrInvalidSignature):
		if zh {
			return "更新清单签名校验失败，已取消更新"
		}
		return "release.json signature verification failed"
	case errors.Is(err, ErrInvalidManifest):
		if zh {
			return "更新清单格式无效"
		}
		return "release.json is invalid"
	case errors.Is(err, ErrUpToDate):
		if zh {
			return "当前已是最新版本"
		}
		return "already on the latest version"
	case errors.Is(err, ErrSizeMismatch):
		if zh {
			return "下载的安装包大小与校验信息不符，已删除"
		}
		return "downloaded installer size does not match release.json; removed"
	case errors.Is(err, ErrHashMismatch):
		if zh {
			return "下载的安装包 SHA-256 校验失败，已删除"
		}
		return "downloaded installer SHA-256 verification failed; removed"
	case errors.Is(err, ErrStalled):
		if zh {
			return "下载中断：长时间没有收到数据。再次更新会从中断处继续"
		}
		return "the download stopped receiving data; updating again continues it"
	case errors.Is(err, ErrInstallBusy):
		if zh {
			return "已有更新正在进行中"
		}
		return "an update is already in progress"
	case errors.Is(err, ErrUnsupportedOS):
		if zh {
			return "当前平台暂不支持自动运行安装包"
		}
		return "automatic installer launch is not supported on this platform"
	default:
		if zh {
			return fmt.Sprintf("检查或下载更新失败：%v", err)
		}
		return err.Error()
	}
}

// CheckAndSave fetches and verifies release.json, updates <root>/updates/state.json,
// and returns the resulting status. While an update is downloading or installing it only returns that status.
func CheckAndSave(ctx context.Context, root, currentVersion string, zh bool) (Status, error) {
	if !Enabled() {
		return Status{State: StateDisabled}, nil
	}
	prev := LoadStatus(root, currentVersion, zh)
	if prev.State == StateDownloading || prev.State == StateInstalling {
		return prev, nil
	}
	checking := prev
	checking.State = StateChecking
	checking.Error = ""
	_ = SaveStatus(root, checking)

	now := time.Now().Unix()
	entry, err := Check(ctx, currentVersion)
	if err != nil {
		st := Status{
			State:           StateError,
			Error:           LocalizeError(err, zh),
			CheckedAt:       now,
			NotifiedVersion: prev.NotifiedVersion,
			LastInstall:     prev.LastInstall,
		}
		_ = SaveStatus(root, st)
		return st, err
	}
	if entry == nil {
		removeParts(root, "")
		st := Status{
			State:           StateIdle,
			CheckedAt:       now,
			NotifiedVersion: prev.NotifiedVersion,
			LastInstall:     prev.LastInstall,
		}
		_ = SaveStatus(root, st)
		return st, nil
	}
	st := Status{
		State:           StateAvailable,
		Version:         entry.Version,
		NotesZH:         entry.Notes.ZH,
		NotesEN:         entry.Notes.EN,
		File:            entry.File,
		Size:            entry.Size,
		SHA256:          entry.SHA256,
		CheckedAt:       now,
		NotifiedVersion: prev.NotifiedVersion,
		LastInstall:     prev.LastInstall,
	}
	_ = SaveStatus(root, st)
	return st, nil
}

// Download fetches entry.File into <root>/updates/ and verifies its exact size and SHA-256. An interrupted
// download keeps what it received, and the next one continues it. A file that does not match is deleted.
// progress, when set, gets the bytes received so far.
func Download(ctx context.Context, root string, entry Entry, progress func(int64)) (string, error) {
	if !Enabled() {
		return "", ErrDisabled
	}
	if err := validateEntry(entry); err != nil {
		return "", err
	}
	dir := UpdatesDir(root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	finalPath := filepath.Join(dir, entry.File)
	// The hash in the name keeps parts of different versions apart: the installer has the same name in each.
	partPath := finalPath + "." + entry.SHA256[:16] + partSuffix
	removeParts(root, filepath.Base(partPath))

	if err := fetchPart(ctx, partPath, entry, progress); err != nil {
		if errors.Is(err, ErrSizeMismatch) {
			_ = os.Remove(partPath)
		}
		return "", err
	}
	gotHash, err := fileSHA256(partPath)
	if err != nil {
		return "", err
	}
	if gotHash != entry.SHA256 {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("%w: got %s, expected %s", ErrHashMismatch, gotHash, entry.SHA256)
	}
	_ = os.Remove(finalPath)
	if err := os.Rename(partPath, finalPath); err != nil {
		return "", err
	}
	return finalPath, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// fetchPart downloads what is missing in partPath until it has entry.Size bytes.
func fetchPart(ctx context.Context, partPath string, entry Entry, progress func(int64)) (err error) {
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}()
	offset, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	if offset == entry.Size {
		return nil
	}
	if offset > entry.Size {
		offset = 0
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stall := time.AfterFunc(stallTimeout, func() { cancel(ErrStalled) })
	defer stall.Stop()
	defer func() {
		if err != nil && errors.Is(context.Cause(ctx), ErrStalled) {
			err = ErrStalled
		}
	}()

	resp, err := requestInstaller(ctx, entry, offset)
	if err != nil {
		return err
	}
	if offset > 0 && (resp.StatusCode == http.StatusRequestedRangeNotSatisfiable ||
		resp.StatusCode == http.StatusPartialContent &&
			resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", offset, entry.Size-1, entry.Size)) {
		// The file on the server is another one now.
		_ = resp.Body.Close()
		offset = 0
		if resp, err = requestInstaller(ctx, entry, 0); err != nil {
			return err
		}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
		offset = 0 // also from a server without ranges
	case resp.StatusCode == http.StatusPartialContent && offset > 0:
	default:
		return fmt.Errorf("GET %s: %s", entry.File, resp.Status)
	}
	if resp.ContentLength >= 0 && offset+resp.ContentLength != entry.Size {
		return fmt.Errorf("%w: got %d bytes, expected %d", ErrSizeMismatch, offset+resp.ContentLength, entry.Size)
	}
	if err := f.Truncate(offset); err != nil {
		return err
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	received := offset
	if progress != nil {
		progress(received)
	}
	count := writerFunc(func(p []byte) (int, error) {
		stall.Reset(stallTimeout)
		received += int64(len(p))
		if progress != nil {
			progress(received)
		}
		return len(p), nil
	})
	if _, err := io.Copy(io.MultiWriter(f, count), io.LimitReader(resp.Body, entry.Size-offset+1)); err != nil {
		return err
	}
	if received > entry.Size {
		return fmt.Errorf("%w: got more than %d bytes", ErrSizeMismatch, entry.Size)
	}
	if received < entry.Size {
		return fmt.Errorf("GET %s: %w after %d of %d bytes", entry.File, io.ErrUnexpectedEOF, received, entry.Size)
	}
	return nil
}

func requestInstaller(ctx context.Context, entry Entry, offset int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, BaseURL()+"/"+entry.File, nil)
	if err != nil {
		return nil, err
	}
	// The length and the ranges must be those of the file itself.
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	return http.DefaultClient.Do(req)
}

// Install verifies the latest release.json, downloads the installer into <root>/updates/,
// verifies its size and SHA-256, and starts the installer silently without waiting for exit.
func Install(ctx context.Context, root, currentVersion string, zh bool) (Status, error) {
	if !Enabled() {
		return Status{State: StateDisabled}, ErrDisabled
	}
	prev := LoadStatus(root, currentVersion, zh)
	if prev.State == StateInstalling {
		return prev, ErrInstallBusy
	}
	dir := UpdatesDir(root)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Status{}, err
	}
	lock := flock.New(filepath.Join(dir, lockFileName))
	ok, err := lock.TryLock()
	if err != nil {
		return Status{}, err
	}
	if !ok {
		return LoadStatus(root, currentVersion, zh), ErrInstallBusy
	}
	defer func() { _ = lock.Unlock() }()

	entry, err := Check(ctx, currentVersion)
	if err != nil {
		st := Status{
			State:           StateError,
			Error:           LocalizeError(err, zh),
			CheckedAt:       time.Now().Unix(),
			NotifiedVersion: prev.NotifiedVersion,
			LastInstall:     prev.LastInstall,
		}
		_ = SaveStatus(root, st)
		return st, err
	}
	if entry == nil {
		st := Status{
			State:           StateIdle,
			CheckedAt:       time.Now().Unix(),
			NotifiedVersion: prev.NotifiedVersion,
			LastInstall:     prev.LastInstall,
		}
		_ = SaveStatus(root, st)
		return st, ErrUpToDate
	}

	downloading := Status{
		State:           StateDownloading,
		Version:         entry.Version,
		NotesZH:         entry.Notes.ZH,
		NotesEN:         entry.Notes.EN,
		File:            entry.File,
		Size:            entry.Size,
		SHA256:          entry.SHA256,
		CheckedAt:       time.Now().Unix(),
		NotifiedVersion: prev.NotifiedVersion,
		LastInstall:     prev.LastInstall,
	}
	_ = SaveStatus(root, downloading)

	var saved time.Time
	installerPath, err := Download(ctx, root, *entry, func(received int64) {
		if time.Since(saved) >= time.Second {
			saved = time.Now()
			downloading.Downloaded = received
			_ = SaveStatus(root, downloading)
		}
	})
	if err != nil {
		st := Status{
			State:           StateError,
			Version:         entry.Version,
			NotesZH:         entry.Notes.ZH,
			NotesEN:         entry.Notes.EN,
			Error:           LocalizeError(err, zh),
			CheckedAt:       time.Now().Unix(),
			NotifiedVersion: prev.NotifiedVersion,
			LastInstall:     prev.LastInstall,
		}
		_ = SaveStatus(root, st)
		return st, err
	}

	installing := downloading
	installing.State = StateInstalling
	installing.Downloaded = 0
	installing.LastInstall = nil
	_ = SaveStatus(root, installing)

	_ = os.Remove(filepath.Join(dir, installLogName))
	pid, err := runInstaller(installerPath)
	if err != nil {
		st := Status{
			State:           StateError,
			Version:         entry.Version,
			NotesZH:         entry.Notes.ZH,
			NotesEN:         entry.Notes.EN,
			Error:           LocalizeError(err, zh),
			CheckedAt:       time.Now().Unix(),
			NotifiedVersion: prev.NotifiedVersion,
			LastInstall:     &LastInstall{Version: entry.Version, Error: LocalizeError(err, zh)},
		}
		_ = SaveStatus(root, st)
		return st, err
	}
	installing.InstallerPID = pid
	_ = SaveStatus(root, installing)
	return installing, nil
}
