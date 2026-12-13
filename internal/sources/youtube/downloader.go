package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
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

	// podcastTitle is the show name Elisha Long publishes these audio
	// uploads under (Apple Podcasts/Spotify), used as the Plex album.
	// podcastGenre replaces YouTube's category tag ("Gaming") with the
	// podcast's listed category.
	podcastTitle = "Retardmaxx Podcast"
	podcastGenre = "Self-Improvement"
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

	// probeTags and remuxTrack are the track-numbering tools; nil means
	// ffprobe and ffmpeg. Tests inject fakes.
	probeTags func(ctx context.Context, path string) (map[string]string, error)
	retagFile func(ctx context.Context, path string, track int) error
	lookPath  func(string) (string, error)

	mu sync.Mutex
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
		"--parse-metadata", "%(uploader)s:%(meta_album_artist)s",
		"--parse-metadata", "%(upload_date>%Y-%m-%d)s:%(meta_date)s",
		"--download-archive", filepath.Join(dir, downloadArchiveName),
		"-o", filepath.Join(dir, outputTemplate),
		"--", "https://www.youtube.com/watch?v=" + id,
	}
	if _, err := d.Runner.Run(ctx, args...); err != nil {
		return fmt.Errorf("youtube: download %s: %w", id, err)
	}
	if err := d.numberTracks(ctx, dir); err != nil {
		return fmt.Errorf("youtube: number tracks in %s: %w", dir, err)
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

// RenumberTracks runs the numbering sweep over the flow's folder without
// downloading anything, so a restart renumbers tracks downloaded before
// numbering existed (or tagged by other tools) instead of waiting for the
// next new video. It resolves the folder exactly like a download.
func (d *Downloader) RenumberTracks(ctx context.Context) error {
	dir, err := d.resolveDir()
	if err != nil {
		return err
	}
	return d.numberTracks(ctx, dir)
}

// numberTracks (re)numbers the folder's MP3s chronologically: the oldest
// track is 1 and the newest is the highest. It runs after every download,
// so the initial newest-first batch settles into date order and later
// downloads append at the top. Files whose embedded date is missing sort
// by title, then name. Renumbering rewrites only files whose track tag is
// wrong (a stream-copy remux), so a steady-state folder is read-only here.
func (d *Downloader) numberTracks(ctx context.Context, dir string) error {
	lookPath := d.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if _, err := lookPath("ffprobe"); err != nil {
		// Numbering is a tagging nicety; a host with ffmpeg but no
		// ffprobe keeps the downloaded files rather than failing them.
		log.Printf("youtube: ffprobe unavailable, skipping track numbering: %v", err)
		return nil
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	probe := d.probeTags
	if probe == nil {
		probe = probeMP3Tags
	}
	var tracks []trackedFile
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(filepath.Ext(entry.Name()), ".mp3") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		tags, err := probe(ctx, path)
		if err != nil {
			return err
		}
		tracks = append(tracks, trackedFile{
			path:        path,
			date:        tags["date"],
			title:       tags["title"],
			track:       parseTrackNumber(tags["track"]),
			album:       tags["album"],
			albumArtist: albumArtistOf(tags),
			artist:      tags["artist"],
			genre:       tags["genre"],
		})
	}
	sort.Slice(tracks, func(i, j int) bool {
		if tracks[i].date != tracks[j].date {
			return tracks[i].date < tracks[j].date
		}
		if tracks[i].title != tracks[j].title {
			return tracks[i].title < tracks[j].title
		}
		return tracks[i].path < tracks[j].path
	})

	retag := d.retagFile
	if retag == nil {
		retag = retagMP3File
	}
	for i, f := range tracks {
		if number := i + 1; f.needsRetag(number) {
			if err := retag(ctx, f.path, number); err != nil {
				return err
			}
		}
	}
	return renameTracksWithNumbers(tracks)
}

type trackedFile struct {
	path        string
	date        string
	title       string
	track       int
	album       string
	albumArtist string
	artist      string
	genre       string
}

// needsRetag reports whether the file's Plex presentation tags differ from
// the show's: chronological track number, Retardmaxx Podcast album,
// channel as artist and album artist, podcast genre.
func (f trackedFile) needsRetag(number int) bool {
	return f.track != number || f.album != podcastTitle ||
		f.albumArtist != channelName || f.artist != channelName ||
		f.genre != podcastGenre
}

func albumArtistOf(tags map[string]string) string {
	if value := tags["album_artist"]; value != "" {
		return value
	}
	return tags["albumartist"]
}

// parseTrackNumber reads an ID3 TRCK value ("3" or "3/12") as its leading
// integer; anything unreadable (including Plex's unset 0) is 0.
func parseTrackNumber(value string) int {
	value = strings.TrimSpace(value)
	if head, _, ok := strings.Cut(value, "/"); ok {
		value = head
	}
	number, err := strconv.Atoi(value)
	if err != nil || number < 0 {
		return 0
	}
	return number
}

// probeMP3Tags reads a file's format tags with ffprobe. Keys are lowered
// so callers can use one spelling regardless of the muxer's case.
func probeMP3Tags(ctx context.Context, path string) (map[string]string, error) {
	cmd := exec.CommandContext(ctx, "ffprobe", "-v", "quiet", "-show_entries", "format_tags", "-of", "json", path)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("youtube: ffprobe %s: %w", path, err)
	}
	var parsed struct {
		Format struct {
			Tags map[string]string
		}
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, fmt.Errorf("youtube: decode ffprobe %s: %w", path, err)
	}
	tags := make(map[string]string, len(parsed.Format.Tags))
	for key, value := range parsed.Format.Tags {
		tags[strings.ToLower(key)] = value
	}
	return tags, nil
}

// retagMP3File rewrites one MP3's presentation tags (track, album,
// album artist, artist, genre) via a stream-copy remux to a temp file in
// the same directory, then renames it over the original. All streams
// (audio + attached cover) and other tags are copied, so nothing but the
// listed metadata changes.
func retagMP3File(ctx context.Context, path string, track int) error {
	tmp := path + ".tracktmp.mp3"
	defer os.Remove(tmp) // no-op once renamed into place
	cmd := exec.CommandContext(ctx, "ffmpeg", "-y", "-v", "error",
		"-i", path,
		"-map", "0", "-c", "copy",
		"-id3v2_version", "3",
		"-metadata", "track="+strconv.Itoa(track),
		"-metadata", "album="+podcastTitle,
		"-metadata", "album_artist="+channelName,
		"-metadata", "artist="+channelName,
		"-metadata", "genre="+podcastGenre,
		tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("youtube: ffmpeg renumber %s: %w: %s", path, err, strings.TrimSpace(string(out)))
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("youtube: renumber %s into place: %w", path, err)
	}
	return nil
}

// renameTracksWithNumbers renames the folder's MP3s to
// "<NN> - <old name>" in chronological order. Plex's local-media scanner
// parses the leading track number from filenames
// (Music/Artist/Album/TrackNumber - TrackName), and several players fall
// back to filename order, so the prefix makes the order right everywhere,
// not only where ID3 TRCK is honoured. An existing prefix is stripped only
// when it matches the file's current track tag, which is exactly the
// prefix a previous sweep wrote; a title that merely starts with a number
// is left alone. Renames go through per-file temp names so shifting
// numbers cannot overwrite a neighbour mid-sweep.
func renameTracksWithNumbers(tracks []trackedFile) error {
	width := len(strconv.Itoa(len(tracks)))
	if width < 2 {
		width = 2
	}
	type rename struct{ from, to string }
	var renames []rename
	for i, f := range tracks {
		base := stripOwnTrackPrefix(filepath.Base(f.path), f.track)
		desired := filepath.Join(filepath.Dir(f.path), fmt.Sprintf("%0*d - %s", width, i+1, base))
		if desired != f.path {
			renames = append(renames, rename{from: f.path, to: desired})
		}
	}
	if len(renames) == 0 {
		return nil
	}
	tempName := func(from string) string {
		ext := filepath.Ext(from)
		return strings.TrimSuffix(from, ext) + ".renumber-tmp" + ext
	}
	for _, r := range renames {
		if err := os.Rename(r.from, tempName(r.from)); err != nil {
			return fmt.Errorf("youtube: rename %s aside: %w", r.from, err)
		}
	}
	for _, r := range renames {
		if err := os.Rename(tempName(r.from), r.to); err != nil {
			return fmt.Errorf("youtube: rename %s to %s: %w", tempName(r.from), r.to, err)
		}
	}
	return nil
}

// stripOwnTrackPrefix removes a leading "<n> - " from base when n is the
// file's current track tag (> 0): the prefix a previous sweep wrote. Any
// other leading number is part of the title and is kept.
func stripOwnTrackPrefix(base string, track int) string {
	if track <= 0 {
		return base
	}
	head, tail, ok := strings.Cut(base, " - ")
	if !ok {
		return base
	}
	if number, err := strconv.Atoi(head); err == nil && number == track {
		return tail
	}
	return base
}
