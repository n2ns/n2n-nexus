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
// and returns the resulting status.
func CheckAndSave(ctx context.Context, root, currentVersion string, zh bool) (Status, error) {
	if !Enabled() {
		return Status{State: StateDisabled}, nil
	}
	prev := LoadStatus(root, currentVersion)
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
		}
		_ = SaveStatus(root, st)
		return st, err
	}
	if entry == nil {
		st := Status{
			State:           StateIdle,
			CheckedAt:       now,
			NotifiedVersion: prev.NotifiedVersion,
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
	}
	_ = SaveStatus(root, st)
	return st, nil
}

// Download fetches entry.File into <root>/updates/, verifies exact size and SHA-256,
// and deletes the file on any mismatch or error.
func Download(ctx context.Context, root string, entry Entry) (string, error) {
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
	partPath := finalPath + ".part"
	_ = os.Remove(partPath)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, BaseURL()+"/"+entry.File, nil)
	if err != nil {
		return "", err
	}
	resp, err := downloadClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: %s", entry.File, resp.Status)
	}

	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	hasher := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, hasher), io.LimitReader(resp.Body, entry.Size+1))
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(partPath)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(partPath)
		return "", closeErr
	}
	if n != entry.Size {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("%w: got %d bytes, expected %d", ErrSizeMismatch, n, entry.Size)
	}
	gotHash := hex.EncodeToString(hasher.Sum(nil))
	if gotHash != entry.SHA256 {
		_ = os.Remove(partPath)
		return "", fmt.Errorf("%w: got %s, expected %s", ErrHashMismatch, gotHash, entry.SHA256)
	}
	_ = os.Remove(finalPath)
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return "", err
	}
	return finalPath, nil
}

// Install verifies the latest release.json, downloads the installer into <root>/updates/,
// verifies its size and SHA-256, and starts the installer silently without waiting for exit.
func Install(ctx context.Context, root, currentVersion string, zh bool) (Status, error) {
	if !Enabled() {
		return Status{State: StateDisabled}, ErrDisabled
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
		return LoadStatus(root, currentVersion), ErrInstallBusy
	}
	defer func() { _ = lock.Unlock() }()

	prev := LoadStatus(root, currentVersion)
	entry, err := Check(ctx, currentVersion)
	if err != nil {
		st := Status{
			State:           StateError,
			Error:           LocalizeError(err, zh),
			CheckedAt:       time.Now().Unix(),
			NotifiedVersion: prev.NotifiedVersion,
		}
		_ = SaveStatus(root, st)
		return st, err
	}
	if entry == nil {
		st := Status{
			State:           StateIdle,
			CheckedAt:       time.Now().Unix(),
			NotifiedVersion: prev.NotifiedVersion,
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
	}
	_ = SaveStatus(root, downloading)

	installerPath, err := Download(ctx, root, *entry)
	if err != nil {
		st := Status{
			State:           StateError,
			Version:         entry.Version,
			NotesZH:         entry.Notes.ZH,
			NotesEN:         entry.Notes.EN,
			Error:           LocalizeError(err, zh),
			CheckedAt:       time.Now().Unix(),
			NotifiedVersion: prev.NotifiedVersion,
		}
		_ = SaveStatus(root, st)
		return st, err
	}

	installing := downloading
	installing.State = StateInstalling
	_ = SaveStatus(root, installing)

	if err := runInstaller(installerPath); err != nil {
		st := Status{
			State:           StateError,
			Version:         entry.Version,
			NotesZH:         entry.Notes.ZH,
			NotesEN:         entry.Notes.EN,
			Error:           LocalizeError(err, zh),
			CheckedAt:       time.Now().Unix(),
			NotifiedVersion: prev.NotifiedVersion,
		}
		_ = SaveStatus(root, st)
		return st, err
	}
	return installing, nil
}
