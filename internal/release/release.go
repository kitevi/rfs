// Package release keeps programs up to date with the latest GitHub release of their
// repository. HTTPS proves the release's list of checksums, and that proves its files.
package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/version"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/renameio/v2"
)

// repo is where a program is released, with a file that lists the SHA-256 of the others.
type repo struct{ url, sums string }

var (
	rfs   = repo{"https://github.com/kitevi/rfs", "checksums.txt"}
	ytdlp = repo{"https://github.com/yt-dlp/yt-dlp", "SHA2-256SUMS"}

	client = http.Client{Timeout: 5 * time.Minute, CheckRedirect: func(next *http.Request, before []*http.Request) error {
		if next.URL.Scheme != "https" || len(before) == 10 {
			return fmt.Errorf("refuse to follow %s", next.URL)
		}
		return nil
	}}
)

// Update replaces the rfs at path with the latest release, if that is newer than the
// version that is running, and reports whether it did.
func Update(ctx context.Context, path, running string) (bool, error) {
	files, err := rfs.files(ctx)
	if err != nil {
		return false, err
	}
	for name := range files {
		platform := "_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
		released, ok := strings.CutSuffix(strings.TrimPrefix(name, "rfs_"), platform)
		if !ok {
			continue
		}
		// Versions are three numbers, YEAR.MONTHDAY.TIME, so they compare as Go's do.
		if version.Compare("go"+released, "go"+running) <= 0 {
			return false, nil
		}
		archive, err := rfs.download(ctx, name, files[name])
		if err != nil {
			return false, err
		}
		program, err := unpack(archive, "rfs")
		if err != nil {
			return false, err
		}
		log.Printf("replacing version %s with %s", running, released)
		err = install(path, program)
		return err == nil, err
	}
	return false, errors.New("the latest release has no archive for this platform")
}

// YTDLP puts the latest yt-dlp at path, unless it is there.
func YTDLP(ctx context.Context, path string) error {
	name := "yt-dlp_linux"
	if musl, _ := filepath.Glob("/lib/ld-musl-*"); musl != nil {
		name = "yt-dlp_musllinux"
	}
	if runtime.GOARCH == "arm64" {
		name += "_aarch64"
	}
	files, err := ytdlp.files(ctx)
	if err != nil {
		return err
	}
	if installed, err := os.ReadFile(path); err == nil && sum(installed) == files[name] {
		return nil
	}
	program, err := ytdlp.download(ctx, name, files[name])
	if err != nil {
		return err
	}
	return errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), install(path, program))
}

func sum(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// files returns the checksums of the files in the latest release.
func (r repo) files(ctx context.Context) (map[string]string, error) {
	list, err := r.get(ctx, r.sums)
	if err != nil {
		return nil, err
	}
	files := map[string]string{}
	for line := range strings.Lines(string(list)) {
		if fields := strings.Fields(line); len(fields) == 2 {
			files[fields[1]] = fields[0]
		}
	}
	return files, nil
}

// download returns a file of the latest release.
func (r repo) download(ctx context.Context, name, checksum string) ([]byte, error) {
	file, err := r.get(ctx, name)
	if err == nil && sum(file) != checksum {
		return nil, fmt.Errorf("%s does not have the checksum %s", name, checksum)
	}
	return file, err
}

func (r repo) get(ctx context.Context, name string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url+"/releases/latest/download/"+name, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch %s: %s", req.URL, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

// unpack returns a file out of a .tar.gz archive.
func unpack(archive []byte, name string) ([]byte, error) {
	unzipped, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	for files := tar.NewReader(unzipped); ; {
		file, err := files.Next()
		if err != nil {
			return nil, fmt.Errorf("find %s in the archive: %w", name, err)
		}
		if file.Name == name {
			return io.ReadAll(files)
		}
	}
}

// install replaces the program at path, which stays as path.bak.
func install(path string, program []byte) error {
	os.Remove(path + ".bak")
	os.Link(path, path+".bak") // there is always a program at path, even if this fails
	return renameio.WriteFile(path, program, 0o755)
}
