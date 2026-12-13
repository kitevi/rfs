package rfs

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// recordingDownloader fails downloads for GUIDs in fail and records every
// attempt, so a test can observe the poller's download quarantine.
type recordingDownloader struct {
	fail  map[string]bool
	calls []string
}

func (d *recordingDownloader) Download(_ context.Context, item ExtractedItem) error {
	d.calls = append(d.calls, item.GUID)
	if d.fail[item.GUID] {
		return errors.New("download boom")
	}
	return nil
}

// TestPollDownloadsAnnouncementsBeforeCommit pins the download contract: a
// successful download publishes and checkpoints; a failed download
// quarantines only its item (the rest publishes), the checkpoint does not
// book it, and the next poll retries just that item.
func TestPollDownloadsAnnouncementsBeforeCommit(t *testing.T) {
	ctx := t.Context()
	store := newTestStore(t)

	flow := &announcementTestFlow{
		items:   []ExtractedItem{announcementItem("video:a"), announcementItem("video:b")},
		version: 1,
	}
	downloader := &recordingDownloader{fail: map[string]bool{"video:b": true}}
	source := Source{ID: "download-test", URL: "https://example.com/feed", Flow: flow, Downloader: downloader}
	poller := Poller{Fetcher: emissionFetcher{}, Store: store}

	if _, err := poller.Poll(ctx, source); err != nil {
		t.Fatalf("first poll: %v", err)
	}
	stored := loadAnnouncementFeed(t, store, source.ID)
	if _, ok := stored["video:a"]; !ok {
		t.Fatalf("first poll feed = %v, want video:a published", keysOf(stored))
	}
	if _, ok := stored["video:b"]; ok {
		t.Fatalf("first poll feed contains failed download video:b: %v", keysOf(stored))
	}
	checkpoint, err := store.LoadAnnouncementCheckpoint(ctx, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeAnnouncedGUIDs(t, checkpoint); !slices.Equal(got, []string{"video:a"}) {
		t.Fatalf("checkpoint after first poll = %v, want [video:a]", got)
	}

	downloader.fail = map[string]bool{}
	if _, err := poller.Poll(ctx, source); err != nil {
		t.Fatalf("second poll: %v", err)
	}
	stored = loadAnnouncementFeed(t, store, source.ID)
	if len(stored) != 2 {
		t.Fatalf("second poll feed = %v, want both videos", keysOf(stored))
	}
	// video:a downloaded once; video:b attempted once per poll.
	counts := map[string]int{}
	for _, guid := range downloader.calls {
		counts[guid]++
	}
	if counts["video:a"] != 1 || counts["video:b"] != 2 {
		t.Fatalf("download calls = %v (all %v), want a=1 b=2", counts, downloader.calls)
	}
}

func keysOf(m map[string]Item) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
