package rfs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// defaultYTDlpListURL is yt-dlp's latest-release endpoint. One call per
// update check is far under GitHub's unauthenticated API limit.
const defaultYTDlpListURL = "https://api.github.com/repos/yt-dlp/yt-dlp/releases/latest"

const (
	// maxYTDlpOutputBytes bounds one yt-dlp run's captured stdout, mirroring
	// maxFetchBodyBytes for fetched pages.
	maxYTDlpOutputBytes = 16 << 20
	// maxYTDlpStderrBytes bounds the stderr kept for an error message.
	maxYTDlpStderrBytes = 64 << 10
)

// YTDlpUpdateResult describes one managed yt-dlp update check.
type YTDlpUpdateResult struct {
	Current string
	Latest  string
	Applied bool
}

// YTDlpRunner provisions and runs a managed yt-dlp binary. It follows the
// same trust model as rfs's own self-update (ADR 0004/0015): HTTPS to GitHub,
// SHA-256 verification against the release checksums file, a --version probe
// before the atomic swap, and a .bak of the previous binary. It is safe for
// concurrent use; provisioning and updates are serialized behind a mutex,
// while Run itself executes outside the lock.
type YTDlpRunner struct {
	// Path, when set, is an explicit yt-dlp binary. No managed download or
	// update check runs for it.
	Path string

	// Dir overrides the managed binary directory (tests). Empty uses
	// <user cache dir>/rfs/tools/yt-dlp.
	Dir string

	// ListURL overrides the latest-release endpoint (tests).
	ListURL string

	// Client overrides the HTTP client. Nil uses a client that refuses
	// non-HTTPS redirects, like the self-update client.
	Client *http.Client

	// MuslProbe reports whether the host libc is musl. Nil runs the ldd
	// probe. Tests override it so asset selection is deterministic.
	MuslProbe func() bool

	mu       sync.Mutex
	muslOnce sync.Once
	musl     bool
	resolved string
	version  string
}

type ytDlpRelease struct {
	Tag       string
	AssetName string
	AssetURL  string
	SumsURL   string
}

// Ensure returns the yt-dlp binary to run, provisioning the managed copy on
// first use when it is missing or will not run.
func (r *YTDlpRunner) Ensure(ctx context.Context) (string, error) {
	if r.Path != "" {
		if _, err := os.Stat(r.Path); err != nil {
			return "", fmt.Errorf("yt-dlp: explicit path %q: %w", r.Path, err)
		}
		return r.Path, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.resolved != "" {
		return r.resolved, nil
	}
	dir, err := r.managedDir()
	if err != nil {
		return "", err
	}
	bin := filepath.Join(dir, "yt-dlp")
	if version, err := probeYTDlpVersion(ctx, bin); err == nil {
		r.resolved, r.version = bin, version
		return bin, nil
	}
	release, err := r.latestRelease(ctx)
	if err != nil {
		return "", err
	}
	if err := r.installRelease(ctx, dir, release); err != nil {
		return "", err
	}
	return r.resolved, nil
}

// CheckForUpdate fetches the latest yt-dlp release and installs it when the
// managed copy is missing or older. A failed check leaves the running copy
// untouched.
func (r *YTDlpRunner) CheckForUpdate(ctx context.Context) (YTDlpUpdateResult, error) {
	result := YTDlpUpdateResult{}
	if r.Path != "" {
		version, err := probeYTDlpVersion(ctx, r.Path)
		if err != nil {
			return result, err
		}
		result.Current, result.Latest = version, version
		return result, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	dir, err := r.managedDir()
	if err != nil {
		return result, err
	}
	bin := filepath.Join(dir, "yt-dlp")
	if version, err := probeYTDlpVersion(ctx, bin); err == nil {
		result.Current = version
		r.resolved, r.version = bin, version
	}
	release, err := r.latestRelease(ctx)
	if err != nil {
		return result, err
	}
	result.Latest = release.Tag
	if result.Current == release.Tag {
		return result, nil
	}
	if err := r.installRelease(ctx, dir, release); err != nil {
		return result, err
	}
	result.Current = release.Tag
	result.Applied = true
	return result, nil
}

// Run executes yt-dlp with args (never through a shell) and returns its
// bounded stdout. A failed run reports a bounded slice of stderr.
func (r *YTDlpRunner) Run(ctx context.Context, args ...string) ([]byte, error) {
	path, err := r.Ensure(ctx)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, args...)
	stdout := &cappedBuffer{limit: maxYTDlpOutputBytes}
	stderr := &cappedBuffer{limit: maxYTDlpStderrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return nil, fmt.Errorf("yt-dlp: %w: %s", err, detail)
		}
		return nil, fmt.Errorf("yt-dlp: %w", err)
	}
	if stdout.exceeded {
		return nil, fmt.Errorf("yt-dlp: stdout exceeds %d byte limit", maxYTDlpOutputBytes)
	}
	return stdout.Bytes(), nil
}

// cappedBuffer keeps at most limit bytes and reports the rest as consumed,
// so a chatty child is drained (not deadlocked) while memory stays bounded.
type cappedBuffer struct {
	bytes.Buffer
	limit    int
	exceeded bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	original := len(p)
	if b.Len() >= b.limit {
		b.exceeded = true
		return original, nil
	}
	if len(p) > b.limit-b.Len() {
		b.exceeded = true
		p = p[:b.limit-b.Len()]
	}
	_, _ = b.Buffer.Write(p)
	return original, nil
}

func (r *YTDlpRunner) httpClient() *http.Client {
	if r.Client != nil {
		return r.Client
	}
	return &http.Client{CheckRedirect: httpsRedirectsOnly}
}

func (r *YTDlpRunner) listURL() string {
	if r.ListURL != "" {
		return r.ListURL
	}
	return defaultYTDlpListURL
}

func (r *YTDlpRunner) managedDir() (string, error) {
	if r.Dir != "" {
		return r.Dir, nil
	}
	cacheDir, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("yt-dlp: resolve user cache dir: %w", err)
	}
	return filepath.Join(cacheDir, "rfs", "tools", "yt-dlp"), nil
}

// latestRelease reads yt-dlp's latest release and selects this platform's
// standalone asset plus its SHA2-256SUMS file. The JSON is decoded into a
// map so no struct tags are needed for the two fields used.
func (r *YTDlpRunner) latestRelease(ctx context.Context) (ytDlpRelease, error) {
	assetName, err := r.assetName()
	if err != nil {
		return ytDlpRelease{}, err
	}
	client := githubReleases{client: r.httpClient(), token: os.Getenv("GITHUB_TOKEN")}
	body, err := client.get(ctx, r.listURL(), maxReleaseListBytes, client.token)
	if err != nil {
		return ytDlpRelease{}, fmt.Errorf("yt-dlp: fetch latest release: %w", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ytDlpRelease{}, fmt.Errorf("yt-dlp: decode latest release: %w", err)
	}
	tagName, _ := parsed["tag_name"].(string)
	release := ytDlpRelease{Tag: strings.TrimPrefix(tagName, "v"), AssetName: assetName}
	assets, _ := parsed["assets"].([]any)
	for _, raw := range assets {
		asset, _ := raw.(map[string]any)
		name, _ := asset["name"].(string)
		url, _ := asset["browser_download_url"].(string)
		switch name {
		case assetName:
			release.AssetURL = url
		case "SHA2-256SUMS":
			release.SumsURL = url
		}
	}
	if release.Tag == "" || release.AssetURL == "" || release.SumsURL == "" {
		return ytDlpRelease{}, fmt.Errorf("yt-dlp: latest release %q has incomplete asset metadata", tagName)
	}
	return release, nil
}

func (r *YTDlpRunner) assetName() (string, error) {
	musl := r.isMusl()
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		if musl {
			return "yt-dlp_musllinux", nil
		}
		return "yt-dlp_linux", nil
	case "linux/arm64":
		if musl {
			return "yt-dlp_musllinux_aarch64", nil
		}
		return "yt-dlp_linux_aarch64", nil
	default:
		return "", fmt.Errorf("yt-dlp: unsupported platform %s/%s", runtime.GOOS, runtime.GOARCH)
	}
}

func (r *YTDlpRunner) isMusl() bool {
	if r.MuslProbe != nil {
		return r.MuslProbe()
	}
	r.muslOnce.Do(func() { r.musl = probeMuslLinux() })
	return r.musl
}

// probeMuslLinux reports whether /bin/ls is linked against musl. There is no
// stdlib way to ask; ldd output is the pragmatic probe others use.
func probeMuslLinux() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ldd", "/bin/ls")
	out, err := cmd.Output()
	return err == nil && strings.Contains(string(out), "musl")
}

// installRelease downloads, verifies, probes, and atomically installs one
// release asset into dir. Caller must hold r.mu.
func (r *YTDlpRunner) installRelease(ctx context.Context, dir string, release ytDlpRelease) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("yt-dlp: create managed dir: %w", err)
	}
	client := githubReleases{client: r.httpClient()}
	sums, err := client.get(ctx, release.SumsURL, maxReleaseListBytes, "")
	if err != nil {
		return fmt.Errorf("yt-dlp: download checksums: %w", err)
	}
	expected, ok := checksumFor(release.AssetName, sums)
	if !ok {
		return fmt.Errorf("yt-dlp: SHA2-256SUMS has no entry for %s", release.AssetName)
	}
	tmp, err := os.CreateTemp(dir, ".yt-dlp-new-*")
	if err != nil {
		return fmt.Errorf("yt-dlp: create temp binary: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath) // no-op once renamed into place
	sum, err := r.downloadAsset(ctx, release.AssetURL, tmp)
	if err != nil {
		tmp.Close()
		return err
	}
	if !strings.EqualFold(expected, hex.EncodeToString(sum[:])) {
		tmp.Close()
		return fmt.Errorf("yt-dlp: sha256 mismatch for %s", release.AssetName)
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return fmt.Errorf("yt-dlp: chmod temp binary: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("yt-dlp: sync temp binary: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("yt-dlp: close temp binary: %w", err)
	}
	version, err := probeYTDlpVersion(ctx, tmpPath)
	if err != nil {
		return fmt.Errorf("yt-dlp: downloaded binary will not run: %w", err)
	}
	if version != release.Tag {
		return fmt.Errorf("yt-dlp: downloaded version %q, want %q", version, release.Tag)
	}
	bin := filepath.Join(dir, "yt-dlp")
	bak := bin + ".bak"
	_ = os.Remove(bak)
	if _, err := os.Stat(bin); err == nil {
		if err := os.Rename(bin, bak); err != nil {
			return fmt.Errorf("yt-dlp: set aside old binary: %w", err)
		}
	}
	if err := os.Rename(tmpPath, bin); err != nil {
		_ = os.Rename(bak, bin)
		return fmt.Errorf("yt-dlp: install new binary: %w", err)
	}
	if err := syncDirectory(dir); err != nil {
		return fmt.Errorf("yt-dlp: sync managed dir: %w", err)
	}
	r.resolved, r.version = bin, release.Tag
	return nil
}

// downloadAsset streams one HTTPS asset to w under the size cap and returns
// its SHA-256.
func (r *YTDlpRunner) downloadAsset(ctx context.Context, assetURL string, w io.Writer) ([32]byte, error) {
	var sum [32]byte
	if !isHTTPSAssetURL(assetURL) {
		return sum, fmt.Errorf("yt-dlp: refuse non-HTTPS URL %q", assetURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return sum, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := r.httpClient().Do(req)
	if err != nil {
		return sum, fmt.Errorf("yt-dlp: download asset: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return sum, fmt.Errorf("yt-dlp: GET %s: %s", assetURL, resp.Status)
	}
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(w, hash), io.LimitReader(resp.Body, maxAssetBytes+1))
	if err != nil {
		return sum, fmt.Errorf("yt-dlp: read asset: %w", err)
	}
	if written > maxAssetBytes {
		return sum, fmt.Errorf("yt-dlp: asset exceeds %d byte download limit", maxAssetBytes)
	}
	copy(sum[:], hash.Sum(nil))
	return sum, nil
}

func checksumFor(filename string, checksums []byte) (string, bool) {
	for line := range strings.Lines(string(checksums)) {
		if fields := strings.Fields(line); len(fields) == 2 && fields[1] == filename {
			return fields[0], true
		}
	}
	return "", false
}

func probeYTDlpVersion(ctx context.Context, path string) (string, error) {
	cmd := exec.CommandContext(ctx, path, "--version")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("yt-dlp: run %q --version: %w", path, err)
	}
	version := strings.TrimSpace(string(out))
	if version == "" {
		return "", fmt.Errorf("yt-dlp: %q --version printed nothing", path)
	}
	return version, nil
}
