package rfs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

const fakeYTDlpScript = "#!/bin/sh\n" +
	"if [ \"$1\" = \"--version\" ]; then echo 2026.01.02; exit 0; fi\n" +
	"if [ \"$1\" = \"boom\" ]; then echo bad-thing >&2; exit 3; fi\n" +
	"printf 'args:%s\n' \"$*\"\n"

// ytDlpAssetForTest returns the asset name the runner will select for a
// given musl answer on this platform.
func ytDlpAssetForTest(musl bool) string {
	switch runtime.GOARCH {
	case "amd64":
		if musl {
			return "yt-dlp_musllinux"
		}
		return "yt-dlp_linux"
	case "arm64":
		if musl {
			return "yt-dlp_musllinux_aarch64"
		}
		return "yt-dlp_linux_aarch64"
	default:
		return ""
	}
}

// ytDlpTestServer serves a one-release yt-dlp feed over TLS (the runner
// refuses plain HTTP, like the self-update client).
func ytDlpTestServer(t *testing.T, musl, badSums bool) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	assetName := ytDlpAssetForTest(musl)
	script := []byte(fakeYTDlpScript)
	sum := sha256.Sum256(script)
	hexSum := hex.EncodeToString(sum[:])
	if badSums {
		hexSum = strings.Repeat("0", 64)
	}
	var assetHits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		base := "https://" + r.Host
		fmt.Fprintf(w, "{\"tag_name\":\"2026.01.02\",\"assets\":["+
			"{\"name\":%q,\"browser_download_url\":%q},"+
			"{\"name\":\"SHA2-256SUMS\",\"browser_download_url\":%q}]}",
			assetName, base+"/asset", base+"/sums")
	})
	mux.HandleFunc("/asset", func(w http.ResponseWriter, _ *http.Request) {
		assetHits.Add(1)
		_, _ = w.Write(script)
	})
	mux.HandleFunc("/sums", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "%s  %s\n", hexSum, assetName)
	})
	server := httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	return server, &assetHits
}

func ytDlpTestRunner(server *httptest.Server, dir string, musl bool) *YTDlpRunner {
	return &YTDlpRunner{
		Dir:       dir,
		ListURL:   server.URL + "/latest",
		Client:    server.Client(),
		MuslProbe: func() bool { return musl },
	}
}

func TestYTDlpRunnerProvisionsManagedBinary(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fake yt-dlp script is a unix shell script")
	}
	server, hits := ytDlpTestServer(t, false, false)
	runner := ytDlpTestRunner(server, t.TempDir(), false)

	path, err := runner.Ensure(t.Context())
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if filepath.Base(path) != "yt-dlp" {
		t.Fatalf("Ensure = %q, want managed yt-dlp path", path)
	}
	out, err := runner.Run(t.Context(), "--version")
	if err != nil {
		t.Fatalf("Run --version: %v", err)
	}
	if strings.TrimSpace(string(out)) != "2026.01.02" {
		t.Fatalf("Run --version = %q", out)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("asset downloads = %d, want 1", got)
	}

	out, err = runner.Run(t.Context(), "boom")
	if err == nil || !strings.Contains(err.Error(), "bad-thing") {
		t.Fatalf("Run boom err = %v (%q), want stderr detail", err, out)
	}
}

func TestYTDlpRunnerNoUpdateWhenCurrent(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fake yt-dlp script is a unix shell script")
	}
	server, hits := ytDlpTestServer(t, false, false)
	runner := ytDlpTestRunner(server, t.TempDir(), false)
	if _, err := runner.Ensure(t.Context()); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	hits.Store(0)

	result, err := runner.CheckForUpdate(t.Context())
	if err != nil {
		t.Fatalf("CheckForUpdate: %v", err)
	}
	if result.Applied || result.Current != "2026.01.02" || result.Latest != "2026.01.02" {
		t.Fatalf("result = %+v, want current latest no-op", result)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("asset downloads on no-op check = %d, want 0", got)
	}
}

func TestYTDlpRunnerChecksumMismatchInstallsNothing(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fake yt-dlp script is a unix shell script")
	}
	server, _ := ytDlpTestServer(t, false, true)
	dir := t.TempDir()
	runner := ytDlpTestRunner(server, dir, false)

	if _, err := runner.Ensure(t.Context()); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("Ensure err = %v, want checksum mismatch", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "yt-dlp")); !os.IsNotExist(err) {
		t.Fatalf("managed binary exists after mismatch (stat err=%v)", err)
	}
}

func TestYTDlpRunnerExplicitPathSkipsDownload(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("fake yt-dlp script is a unix shell script")
	}
	server, hits := ytDlpTestServer(t, false, false)
	path := filepath.Join(t.TempDir(), "yt-dlp")
	if err := os.WriteFile(path, []byte(fakeYTDlpScript), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &YTDlpRunner{Path: path, ListURL: server.URL + "/latest", Client: server.Client()}

	got, err := runner.Ensure(context.Background())
	if err != nil || got != path {
		t.Fatalf("Ensure = %q, %v; want explicit path", got, err)
	}
	if hits.Load() != 0 {
		t.Fatal("explicit path downloaded from the network")
	}
}

func TestYTDlpAssetSelection(t *testing.T) {
	for _, musl := range []bool{false, true} {
		runner := &YTDlpRunner{MuslProbe: func() bool { return musl }}
		got, err := runner.assetName()
		want := ytDlpAssetForTest(musl)
		if want == "" {
			if err == nil {
				t.Fatalf("musl=%v: assetName = %q, want unsupported-platform error", musl, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("musl=%v: assetName = %q, %v; want %q", musl, got, err, want)
		}
	}
}
