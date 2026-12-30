// Package update checks signed release.json manifests, verifies downloads,
// and launches platform installers for Nexus Next.
package update

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"nexus/contract"
)

// releaseURL is injected at build time:
//
//	-ldflags "-X nexus/host/internal/update.releaseURL=https://..."
//
// Builds without a releaseURL never check for updates and hide update UI.
var releaseURL = ""

// platformKey is the entry key in release.json for this machine; tests may override it.
var platformKey = defaultPlatformKey()

// publicKeyOverride allows tests to supply a test Ed25519 public key (base64);
// when empty, the key is read from contract/release.json.
var publicKeyOverride = ""

// httpClient is used to fetch release.json and release.json.sig; tests may override it.
var httpClient = &http.Client{Timeout: 30 * time.Second}

// stallTimeout ends a download that receives no data for this long; tests may override it. There is no limit on
// the whole download: the installer is large and the network can be slow.
var stallTimeout = time.Minute

const (
	maxManifestBytes  = 1 << 20 // 1 MiB
	maxSignatureBytes = 4 << 10 // 4 KiB
)

var (
	ErrDisabled         = errors.New("update checks are not configured in this build")
	ErrInvalidSignature = errors.New("release.json signature verification failed")
	ErrInvalidManifest  = errors.New("release.json is invalid")
	ErrUpToDate         = errors.New("already on the latest version")
	ErrSizeMismatch     = errors.New("downloaded installer size does not match release.json")
	ErrHashMismatch     = errors.New("downloaded installer SHA-256 does not match release.json")
	ErrUnsupportedOS    = errors.New("automatic installer launch is not supported on this platform")
	ErrInstallBusy      = errors.New("an update is already in progress")
	ErrStalled          = errors.New("the download stopped receiving data")
)

var (
	versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	sha256Pattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Enabled reports whether this build has an update URL configured.
func Enabled() bool { return strings.TrimSpace(releaseURL) != "" }

// BaseURL returns the normalized base URL without trailing slash.
func BaseURL() string { return strings.TrimRight(strings.TrimSpace(releaseURL), "/") }

func defaultPlatformKey() string {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "windows/amd64":
		return "windows-x64"
	case "darwin/arm64":
		return "macos-arm64"
	default:
		return ""
	}
}

// Notes holds localized release notes from release.json.
type Notes struct {
	ZH string `json:"zh"`
	EN string `json:"en"`
}

// Entry is one platform's release entry in release.json.
type Entry struct {
	Version         string `json:"version"`
	File            string `json:"file"`
	Size            int64  `json:"size"`
	SHA256          string `json:"sha256"`
	ContractVersion int    `json:"contractVersion,omitempty"`
	Notes           Notes  `json:"notes"`
}

// NotesFor returns the release notes matching zh, falling back to the other language.
func NotesFor(n Notes, zh bool) string {
	if zh {
		if s := strings.TrimSpace(n.ZH); s != "" {
			return s
		}
		return strings.TrimSpace(n.EN)
	}
	if s := strings.TrimSpace(n.EN); s != "" {
		return s
	}
	return strings.TrimSpace(n.ZH)
}

// ParseVersion parses a strict three-number version "x.y.z".
func ParseVersion(v string) ([3]int, bool) {
	if !versionPattern.MatchString(v) {
		return [3]int{}, false
	}
	parts := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// CompareVersion compares two strict three-number versions.
// Returns 1 if a > b, -1 if a < b, 0 if equal.
func CompareVersion(a, b string) (int, bool) {
	pa, okA := ParseVersion(a)
	pb, okB := ParseVersion(b)
	if !okA || !okB {
		return 0, false
	}
	for i := 0; i < 3; i++ {
		if pa[i] > pb[i] {
			return 1, true
		}
		if pa[i] < pb[i] {
			return -1, true
		}
	}
	return 0, true
}

func loadPublicKey() (ed25519.PublicKey, error) {
	encoded := strings.TrimSpace(publicKeyOverride)
	if encoded == "" {
		var schema struct {
			PublicKey string `json:"publicKey"`
		}
		if err := json.Unmarshal(contract.ReleaseJSON, &schema); err != nil {
			return nil, fmt.Errorf("read contract/release.json: %w", err)
		}
		encoded = strings.TrimSpace(schema.PublicKey)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid Ed25519 public key in contract/release.json")
	}
	return ed25519.PublicKey(raw), nil
}

func validateEntry(e Entry) error {
	if _, ok := ParseVersion(e.Version); !ok {
		return fmt.Errorf("%w: invalid version %q", ErrInvalidManifest, e.Version)
	}
	if e.File == "" || strings.ContainsAny(e.File, `/\`) || e.File == "." || e.File == ".." || strings.Contains(e.File, "..") {
		return fmt.Errorf("%w: invalid file name %q", ErrInvalidManifest, e.File)
	}
	if e.Size <= 0 {
		return fmt.Errorf("%w: invalid size %d", ErrInvalidManifest, e.Size)
	}
	if !sha256Pattern.MatchString(e.SHA256) {
		return fmt.Errorf("%w: invalid sha256 %q", ErrInvalidManifest, e.SHA256)
	}
	if _, err := hex.DecodeString(e.SHA256); err != nil {
		return fmt.Errorf("%w: invalid sha256", ErrInvalidManifest)
	}
	return nil
}

func fetchBytes(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response too large: %s", url)
	}
	return data, nil
}

// Check fetches release.json and release.json.sig, verifies the Ed25519 signature,
// and returns the platform entry if its version is strictly higher than currentVersion.
// Returns (nil, nil) when there is no newer version for this platform.
func Check(ctx context.Context, currentVersion string) (*Entry, error) {
	return checkEntry(ctx, currentVersion, platformKey)
}

func checkEntry(ctx context.Context, currentVersion, key string) (*Entry, error) {
	if !Enabled() {
		return nil, ErrDisabled
	}
	pub, err := loadPublicKey()
	if err != nil {
		return nil, err
	}
	base := BaseURL()
	manifestBytes, err := fetchBytes(ctx, httpClient, base+"/release.json", maxManifestBytes)
	if err != nil {
		return nil, err
	}
	sigRaw, err := fetchBytes(ctx, httpClient, base+"/release.json.sig", maxSignatureBytes)
	if err != nil {
		return nil, err
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigRaw)))
	if err != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(pub, manifestBytes, sig) {
		return nil, ErrInvalidSignature
	}

	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(manifestBytes, &rawMap); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	if key == "" {
		return nil, nil
	}
	rawEntry, ok := rawMap[key]
	if !ok {
		return nil, nil
	}
	var entry Entry
	if err := json.Unmarshal(rawEntry, &entry); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	if err := validateEntry(entry); err != nil {
		return nil, err
	}
	cmp, ok := CompareVersion(entry.Version, currentVersion)
	if !ok || cmp <= 0 {
		return nil, nil
	}
	return &entry, nil
}
