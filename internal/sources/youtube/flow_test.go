package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/kitevi/rfs/internal/rfs"
)

func entryXML(id, title, published string) string {
	return "<entry>" +
		"<id>yt:video:" + id + "</id>" +
		"<yt:videoId>" + id + "</yt:videoId>" +
		"<yt:channelId>" + ChannelID + "</yt:channelId>" +
		"<title>" + title + "</title>" +
		"<link rel=\"alternate\" href=\"https://www.youtube.com/watch?v=" + id + "\"/>" +
		"<author><name>Elisha Long</name></author>" +
		"<published>" + published + "</published>" +
		"<updated>" + published + "</updated>" +
		"<media:group><media:thumbnail url=\"https://i.ytimg.com/vi/" + id + "/hqdefault.jpg\" width=\"480\" height=\"360\"/>" +
		"<media:description>desc " + id + "</media:description></media:group>" +
		"</entry>"
}

func samplePage() rfs.Page {
	parts := []string{
		"<?xml version=\"1.0\" encoding=\"UTF-8\"?>",
		"<feed xmlns:yt=\"http://www.youtube.com/xml/schemas/2015\" xmlns:media=\"http://search.yahoo.com/mrss/\" xmlns=\"http://www.w3.org/2005/Atom\">",
		"<yt:channelId>" + ChannelID + "</yt:channelId><title>Elisha Long</title>",
		entryXML("AAAAAAAAAAA", "Newest video ", "2026-01-05T10:00:00+00:00"),
		entryXML("BBBBBBBBBBB", "Second &amp; video", "2026-01-04T10:00:00+00:00"),
		entryXML("CCCCCCCCCCC", "Third video", "2026-01-03T10:00:00+00:00"),
		entryXML("DDDDDDDDDDD", "Fourth video", "2026-01-02T10:00:00+00:00"),
		entryXML("EEEEEEEEEEE", "Oldest video", "2026-01-01T10:00:00+00:00"),
		"</feed>",
	}
	return rfs.Page(strings.Join(parts, ""))
}

func TestExtractParsesChannelFeed(t *testing.T) {
	items, err := (Flow{}).Extract(samplePage())
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if len(items) != 5 {
		t.Fatalf("Extract returned %d items, want 5", len(items))
	}
	first := items[0]
	if first.GUID != guidPrefix+"AAAAAAAAAAA" {
		t.Fatalf("first GUID = %q", first.GUID)
	}
	if first.Link != "https://www.youtube.com/watch?v=AAAAAAAAAAA" {
		t.Fatalf("first Link = %q", first.Link)
	}
	if first.Title != "Newest video" {
		t.Fatalf("first Title = %q, want trimmed", first.Title)
	}
	if first.PubDate == nil || first.PubDate.Format("2006-01-02") != "2026-01-05" {
		t.Fatalf("first PubDate = %v", first.PubDate)
	}
	if items[1].Title != "Second & video" {
		t.Fatalf("entity Title = %q", items[1].Title)
	}
}

func TestExtractSkipsMalformedEntriesAndRejectsWrongChannel(t *testing.T) {
	page := rfs.Page("<feed xmlns=\"http://www.w3.org/2005/Atom\">" +
		entryXML("short", "Bad id", "2026-01-05T10:00:00+00:00") +
		entryXML("AAAAAAAAAAA", "Good", "2026-01-04T10:00:00+00:00") +
		"</feed>")
	items, err := (Flow{}).Extract(page)
	if err != nil || len(items) != 1 {
		t.Fatalf("Extract = %d items, %v; want the one good entry", len(items), err)
	}

	wrong := strings.Replace(string(samplePage()), ChannelID, "UCwrongwrongwrongwrong1", 1)
	if _, err := (Flow{}).Extract(rfs.Page(wrong)); err == nil {
		t.Fatal("Extract accepted a different channel's feed")
	}
	if _, err := (Flow{}).Extract(rfs.Page("<feed/>")); err == nil {
		t.Fatal("Extract accepted an empty feed")
	}
}

func announcedGUIDs(items []rfs.ExtractedItem) []string {
	guids := make([]string, 0, len(items))
	for _, item := range items {
		guids = append(guids, item.GUID)
	}
	return guids
}

func TestEvaluateFirstPollAnnouncesNewestThree(t *testing.T) {
	items, err := (Flow{}).Extract(samplePage())
	if err != nil {
		t.Fatal(err)
	}
	decision, err := (Flow{}).Evaluate(nil, items)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	want := []string{guidPrefix + "AAAAAAAAAAA", guidPrefix + "BBBBBBBBBBB", guidPrefix + "CCCCCCCCCCC"}
	if got := announcedGUIDs(decision.Announcements); !slices.Equal(got, want) {
		t.Fatalf("first-poll announcements = %v, want newest three %v", got, want)
	}
	var state checkpoint
	if err := json.Unmarshal(decision.Checkpoint, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Seen) != 5 {
		t.Fatalf("checkpoint seen = %v, want all five remembered", state.Seen)
	}

	newItem := items[0]
	newItem.GUID = guidPrefix + "FFFFFFFFFFF" // eleven-char video id
	second, err := (Flow{}).Evaluate(decision.Checkpoint, append([]rfs.ExtractedItem{newItem}, items...))
	if err != nil {
		t.Fatalf("second Evaluate: %v", err)
	}
	if got := announcedGUIDs(second.Announcements); !slices.Equal(got, []string{guidPrefix + "FFFFFFFFFFF"}) {
		t.Fatalf("second-poll announcements = %v, want only the new video", got)
	}
}

func TestFolderNameForChannel(t *testing.T) {
	cases := map[string]string{
		"Elisha Long":       "elisha-long",
		"Some  Channel!!":   "some-channel",
		" podcast__x ":      "podcast-x",
		"Already-Slugged-1": "already-slugged-1",
	}
	for in, want := range cases {
		if got := folderNameForChannel(in); got != want {
			t.Errorf("folderNameForChannel(%q) = %q, want %q", in, got, want)
		}
	}
	if got := NewDownloader(&fakeRunner{}).Folder; got != "elisha-long" {
		t.Errorf("NewDownloader folder = %q, want generated elisha-long", got)
	}
}

// fakeRunner records yt-dlp args instead of executing anything.
type fakeRunner struct {
	args     []string
	err      error
	makeFile func(args []string)
}

func (f *fakeRunner) Run(_ context.Context, args ...string) ([]byte, error) {
	f.args = append([]string{}, args...)
	if f.makeFile != nil {
		f.makeFile(args)
	}
	return nil, f.err
}

func testItem() rfs.ExtractedItem {
	return rfs.ExtractedItem{
		GUID:  guidPrefix + "AAAAAAAAAAA",
		Title: "Newest video",
		Link:  "https://www.youtube.com/watch?v=AAAAAAAAAAA",
	}
}

func argAfter(t *testing.T, args []string, flag string) string {
	t.Helper()
	for i, arg := range args {
		if arg == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	t.Fatalf("args %v have no %s value", args, flag)
	return ""
}

func TestDownloaderUsesGeneratedFolderUnderExistingRoot(t *testing.T) {
	root := t.TempDir()
	primary := filepath.Join(root, "elisha-long")
	runner := &fakeRunner{}
	d := &Downloader{Runner: runner, Root: root, FallbackRoot: filepath.Join(t.TempDir(), "podcast_backlog")}
	if err := d.Download(context.Background(), testItem()); err != nil {
		t.Fatalf("Download: %v", err)
	}
	if got := argAfter(t, runner.args, "--audio-format"); got != "mp3" {
		t.Fatalf("audio format = %q, want mp3 for Plex", got)
	}
	if got := argAfter(t, runner.args, "-o"); got != filepath.Join(primary, outputTemplate) {
		t.Fatalf("output = %q, want under generated folder %q", got, primary)
	}
	if info, err := os.Stat(primary); err != nil || !info.IsDir() {
		t.Fatalf("generated folder not created: info=%v err=%v", info, err)
	}
	if got := argAfter(t, runner.args, "--download-archive"); got != filepath.Join(primary, downloadArchiveName) {
		t.Fatalf("archive = %q", got)
	}
	joined := strings.Join(runner.args, " ")
	for _, want := range []string{"--embed-metadata", "--embed-thumbnail", "%(uploader)s:%(meta_album)s", "%(uploader)s:%(meta_album_artist)s", "%(upload_date>%Y-%m-%d)s:%(meta_date)s", "--"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args %q missing %s", joined, want)
		}
	}
	if last := runner.args[len(runner.args)-1]; last != "https://www.youtube.com/watch?v=AAAAAAAAAAA" {
		t.Fatalf("last arg = %q, want canonical watch URL", last)
	}
}

func TestDownloaderFallsBackToTmpWhenRootMissing(t *testing.T) {
	runner := &fakeRunner{}
	fallback := filepath.Join(t.TempDir(), "podcast_backlog", "elisha-long")
	d := &Downloader{
		Runner:       runner,
		Root:         filepath.Join(t.TempDir(), "podcast_backlog"),
		FallbackRoot: filepath.Dir(fallback),
	}
	if err := d.Download(context.Background(), testItem()); err != nil {
		t.Fatalf("Download: %v", err)
	}
	if got := argAfter(t, runner.args, "-o"); got != filepath.Join(fallback, outputTemplate) {
		t.Fatalf("output = %q, want fallback %q", got, fallback)
	}
	if info, err := os.Stat(fallback); err != nil || !info.IsDir() {
		t.Fatalf("fallback dir not created: info=%v err=%v", info, err)
	}
}

func TestDownloaderRejectsBadItemAndPropagatesFailure(t *testing.T) {
	runner := &fakeRunner{}
	d := &Downloader{Runner: runner, Root: t.TempDir()}
	bad := testItem()
	bad.GUID = "youtube:video:short"
	if err := d.Download(context.Background(), bad); err == nil {
		t.Fatal("Download accepted a malformed GUID")
	}
	if runner.args != nil {
		t.Fatalf("runner called for bad item: %v", runner.args)
	}

	runner.err = errors.New("exit status 1: no formats")
	if err := d.Download(context.Background(), testItem()); err == nil {
		t.Fatal("Download swallowed a runner failure")
	}
}

// fakeTagStore backs the numbering fakes: tags by base name, with remux
// updating the stored track tag like ffmpeg would.
type fakeTagStore struct {
	tags    map[string]map[string]string
	remuxed []string // "name=track" in call order
}

// fakeTagKey maps a possibly renumbered filename ("01 - oldest.mp3") back
// to the name the test registered its tags under.
func fakeTagKey(path string) string {
	base := filepath.Base(path)
	if head, tail, ok := strings.Cut(base, " - "); ok {
		if n, err := strconv.Atoi(head); err == nil && n > 0 {
			return tail
		}
	}
	return base
}

func (s *fakeTagStore) probe(_ context.Context, path string) (map[string]string, error) {
	tags, ok := s.tags[fakeTagKey(path)]
	if !ok {
		return nil, errors.New("unknown file " + path)
	}
	out := make(map[string]string, len(tags))
	for k, v := range tags {
		out[k] = v
	}
	return out, nil
}

func (s *fakeTagStore) remux(_ context.Context, path string, track int) error {
	name := fakeTagKey(path)
	s.remuxed = append(s.remuxed, name+"="+strconv.Itoa(track))
	if s.tags[name] == nil {
		s.tags[name] = map[string]string{}
	}
	s.tags[name]["track"] = strconv.Itoa(track)
	s.tags[name]["album"] = podcastTitle
	s.tags[name]["album_artist"] = channelName
	s.tags[name]["artist"] = channelName
	s.tags[name]["genre"] = podcastGenre
	return nil
}

func numberingDownloader(store *fakeTagStore) *Downloader {
	return &Downloader{
		probeTags: store.probe,
		retagFile: store.remux,
		lookPath:  func(string) (string, error) { return "/usr/bin/ffprobe", nil },
	}
}

func TestNumberTracksOldestIsOneNewestIsHighest(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"oldest.mp3", "middle.mp3", "newest.mp3"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	store := &fakeTagStore{tags: map[string]map[string]string{
		"oldest.mp3": {"date": "2026-01-01", "title": "Oldest"},
		"middle.mp3": {"date": "2026-01-03", "title": "Middle"},
		"newest.mp3": {"date": "2026-01-05", "title": "Newest", "track": "0"},
	}}
	d := numberingDownloader(store)

	if err := d.numberTracks(context.Background(), dir); err != nil {
		t.Fatalf("numberTracks: %v", err)
	}
	want := []string{"oldest.mp3=1", "middle.mp3=2", "newest.mp3=3"}
	if !slices.Equal(store.remuxed, want) {
		t.Fatalf("remuxed = %v, want %v", store.remuxed, want)
	}
	for _, name := range []string{"01 - oldest.mp3", "02 - middle.mp3", "03 - newest.mp3"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("renumbered file %q missing: %v", name, err)
		}
	}

	// Steady state: a second pass rewrites and renames nothing.
	if err := d.numberTracks(context.Background(), dir); err != nil {
		t.Fatalf("second numberTracks: %v", err)
	}
	if !slices.Equal(store.remuxed, want) {
		t.Fatalf("second pass remuxed more: %v", store.remuxed)
	}
}

func TestNumberTracksSkipsWithoutFFprobe(t *testing.T) {
	d := &Downloader{
		lookPath: func(string) (string, error) { return "", errors.New("not found") },
		probeTags: func(context.Context, string) (map[string]string, error) {
			return nil, errors.New("probe must not be called")
		},
	}
	if err := d.numberTracks(context.Background(), t.TempDir()); err != nil {
		t.Fatalf("numberTracks without ffprobe = %v, want nil (skip)", err)
	}
}

func TestDownloadNumbersNewTrackAboveExistingOnes(t *testing.T) {
	root := t.TempDir()
	existing := filepath.Join(root, "elisha-long", "existing.mp3")
	if err := os.MkdirAll(filepath.Dir(existing), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := &fakeTagStore{tags: map[string]map[string]string{
		"existing.mp3":             {"date": "2026-01-01", "title": "Existing", "track": "0"},
		"newest [AAAAAAAAAAA].mp3": {"date": "2026-01-05", "title": "Newest video"},
	}}
	runner := &fakeRunner{makeFile: func(args []string) {
		for i, arg := range args {
			if arg == "-o" && i+1 < len(args) {
				path := filepath.Join(filepath.Dir(args[i+1]), "newest [AAAAAAAAAAA].mp3")
				_ = os.WriteFile(path, []byte("x"), 0o644)
			}
		}
	}}
	d := &Downloader{Runner: runner, Root: root, probeTags: store.probe, retagFile: store.remux,
		lookPath: func(string) (string, error) { return "/usr/bin/ffprobe", nil }}

	if err := d.Download(context.Background(), testItem()); err != nil {
		t.Fatalf("Download: %v", err)
	}
	want := []string{"existing.mp3=1", "newest [AAAAAAAAAAA].mp3=2"}
	if !slices.Equal(store.remuxed, want) {
		t.Fatalf("remuxed = %v, want %v (existing 0 renumbered, new track highest)", store.remuxed, want)
	}
	for _, name := range []string{"01 - existing.mp3", "02 - newest [AAAAAAAAAAA].mp3"} {
		if _, err := os.Stat(filepath.Join(root, "elisha-long", name)); err != nil {
			t.Fatalf("renumbered file %q missing: %v", name, err)
		}
	}
}

// TestRenumberTracksClosesGapsAfterDeletion simulates listening-and-deleting
// the middle track: the startup/periodic sweep renumbers the survivors so
// the newest keeps the highest number with no gap.
func TestRenumberTracksClosesGapsAfterDeletion(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "elisha-long")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Track 2 was deleted from the filesystem after listening; the
	// survivors still carry their old numbers and filename prefixes.
	for _, name := range []string{"01 - oldest.mp3", "03 - newest.mp3"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	store := &fakeTagStore{tags: map[string]map[string]string{
		"oldest.mp3": {"date": "2026-01-01", "title": "Older", "track": "1"},
		"newest.mp3": {"date": "2026-01-05", "title": "Newest", "track": "3"},
	}}
	d := &Downloader{Root: root, probeTags: store.probe, retagFile: store.remux,
		lookPath: func(string) (string, error) { return "/usr/bin/ffprobe", nil }}

	if err := d.RenumberTracks(context.Background()); err != nil {
		t.Fatalf("RenumberTracks: %v", err)
	}
	if got := store.tags["newest.mp3"]["track"]; got != "2" {
		t.Fatalf("newest track = %q, want 2 after gap closed (tags %v)", got, store.tags["newest.mp3"])
	}
	for _, name := range []string{"01 - oldest.mp3", "02 - newest.mp3"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("renumbered file %q missing: %v", name, err)
		}
	}
}
