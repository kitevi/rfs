package youtube

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/kitevi/rfs/internal/rfs"
)

// Download roots. The per-flow folder is generated from the channel name
// (see folderNameForChannel) and created automatically under the primary
// root when that root already exists; when it does not, the same generated
// folder is created under the fallback root in the temp dir.
const (
	PrimaryRoot  = "/home/pun/podcast_backlog"
	FallbackRoot = "/tmp/podcast_backlog"

	// downloadArchiveName records completed video ids next to the media so
	// a retried poll does not re-download a finished video.
	downloadArchiveName = ".download-archive"

	// outputTemplate names each file "<title> [<video id>].<ext>". The id
	// keeps titles that sanitise to the same name from colliding.
	outputTemplate = "%(title)s [%(id)s].%(ext)s"

	// channelName is the uploader every video in this feed carries; the
	// download folder is generated from it.
	channelName = "Elisha Long"
)

// folderNameForChannel generates a flow's download folder name from its
// channel name: lowercased, runs of non-letters/digits collapsed to single
// hyphens. Each channel Flow gets its own folder this way.
func folderNameForChannel(name string) string {
	var b strings.Builder
	lastHyphen := true // also trims a leading hyphen
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
			lastHyphen = false
		case !lastHyphen:
			b.WriteByte('-')
			lastHyphen = true
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

// Runner runs yt-dlp. *rfs.YTDlpRunner satisfies it.
type Runner interface {
	Run(context.Context, ...string) ([]byte, error)
}

// Downloader downloads announced videos as MP3 audio for Plex: the best
// native audio stream, re-encoded to MP3 at best quality, with the video's
// metadata and thumbnail embedded as ID3 tags and cover art. Embedding and
// conversion need ffmpeg on PATH; without it yt-dlp fails and the poll
// quarantines the item for retry (and the log says why).
type Downloader struct {
	Runner Runner

	// Folder is the per-flow subfolder name. Empty means the name
	// generated from this flow's channel.
	Folder string

	// Root is the primary podcast root. Empty means PrimaryRoot.
	Root string

	// FallbackRoot is used when Root does not exist. Empty means
	// FallbackRoot.
	FallbackRoot string
}

var _ rfs.AnnouncementDownloader = (*Downloader)(nil)

// NewDownloader returns a Downloader with the production folder resolution.
func NewDownloader(runner Runner) *Downloader {
	return &Downloader{Runner: runner, Folder: folderNameForChannel(channelName)}
}

// Download fetches one announced video into the flow's folder under the
// resolved root. It runs yt-dlp with an argument slice (never a shell) and
// the canonical watch URL rebuilt from the validated video id.
func (d *Downloader) Download(ctx context.Context, item rfs.ExtractedItem) error {
	if d.Runner == nil {
		return errors.New("youtube: no yt-dlp runner configured")
	}
	id, err := videoIDOf(item)
	if err != nil {
		return err
	}
	dir, err := d.resolveDir()
	if err != nil {
		return err
	}
	args := []string{
		"--ignore-config",
		"--no-playlist",
		"--no-progress",
		"-f", "bestaudio/best",
		"--extract-audio",
		"--audio-format", "mp3",
		"--audio-quality", "0",
		"--embed-metadata",
		"--embed-thumbnail",
		// Plex groups episodes by album and sorts by date: the channel
		// is the album and the upload day is the release date (the
		// embedded defaults are no album and a year-only date).
		"--parse-metadata", "%(uploader)s:%(meta_album)s",
		"--parse-metadata", "%(upload_date>%Y-%m-%d)s:%(meta_date)s",
		"--download-archive", filepath.Join(dir, downloadArchiveName),
		"-o", filepath.Join(dir, outputTemplate),
		"--", "https://www.youtube.com/watch?v=" + id,
	}
	if _, err := d.Runner.Run(ctx, args...); err != nil {
		return fmt.Errorf("youtube: download %s: %w", id, err)
	}
	return nil
}

// videoIDOf recovers and validates the video id from an item's GUID and
// checks its link is that video's watch URL.
func videoIDOf(item rfs.ExtractedItem) (string, error) {
	id, ok := strings.CutPrefix(item.GUID, guidPrefix)
	if !ok || !videoIDPattern.MatchString(id) {
		return "", fmt.Errorf("youtube: item %q has no video GUID", item.GUID)
	}
	parsed, err := url.Parse(item.Link)
	if err != nil {
		return "", fmt.Errorf("youtube: item %s has unreadable link: %w", id, err)
	}
	if (parsed.Hostname() != "youtube.com" && parsed.Hostname() != "www.youtube.com") ||
		parsed.Path != "/watch" || parsed.Query().Get("v") != id {
		return "", fmt.Errorf("youtube: item %s link is not its watch URL", id)
	}
	return id, nil
}

// resolveDir returns this flow's generated folder under the primary root
// when that root exists as a directory (creating the folder if needed), and
// the same generated folder under the fallback root otherwise.
func (d *Downloader) resolveDir() (string, error) {
	folder := d.Folder
	if folder == "" {
		folder = folderNameForChannel(channelName)
	}
	root := d.Root
	if root == "" {
		root = PrimaryRoot
	}
	if info, err := os.Stat(root); err == nil && info.IsDir() {
		target := filepath.Join(root, folder)
		if err := os.MkdirAll(target, 0o755); err == nil {
			return target, nil
		} else {
			return d.fallbackDir(folder, err)
		}
	}
	return d.fallbackDir(folder, nil)
}

func (d *Downloader) fallbackDir(folder string, primaryErr error) (string, error) {
	root := d.FallbackRoot
	if root == "" {
		root = FallbackRoot
	}
	target := filepath.Join(root, folder)
	if err := os.MkdirAll(target, 0o755); err != nil {
		if primaryErr != nil {
			return "", fmt.Errorf("youtube: create download dir %q: %v (fallback %q: %w)", filepath.Join(d.primaryRoot(), folder), primaryErr, target, err)
		}
		return "", fmt.Errorf("youtube: create fallback download dir %q: %w", target, err)
	}
	return target, nil
}

func (d *Downloader) primaryRoot() string {
	if d.Root != "" {
		return d.Root
	}
	return PrimaryRoot
}
