package youtube

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitevi/rfs/internal/rfs"
	"github.com/kitevi/rfs/internal/rfstest"
)

// channelPage carries video objects the way YouTube's channel page does. The
// text after the data must not be taken for a video.
func channelPage(channel string, videos ...string) rfs.Page {
	return rfs.Page(`<html><script>var ytInitialData = {"contents":[` + strings.Join(videos, ",") +
		`],"metadata":{"channelMetadataRenderer":{"externalId":"` + channel +
		`"}}};</script><p>"videoRenderer": {"videoId": "ZZZZZZZZZZZ"}</p></html>`)
}

func lockup(id, title string) string {
	return fmt.Sprintf(`{"richItemRenderer":{"content":{"lockupViewModel":{"contentId":%q,"contentType":"LOCKUP_CONTENT_TYPE_VIDEO",
		"metadata":{"lockupMetadataViewModel":{"title":{"content":%q}}}}}}}`, id, title)
}

func TestExtractFallbackReadsTheChannelPage(t *testing.T) {
	const playlist = `{"lockupViewModel":{"contentId":"PPPPPPPPPPP","contentType":"LOCKUP_CONTENT_TYPE_PLAYLIST",
		"metadata":{"lockupMetadataViewModel":{"title":{"content":"A playlist"}}}}}`
	items, err := (Flow{}).ExtractFallback(channelPage(ChannelID,
		lockup("AAAAAAAAAAA", "Newest  \"lockupViewModel\": & <video> "),
		playlist,
		lockup("AAAAAAAAAAA", "Listed twice"),
		lockup("short", "Bad id"),
		lockup("NNNNNNNNNNN", " "),
		`{"videoRenderer":{"videoId":"BBBBBBBBBBB","title":{"runs":[{"text":"Older "},{"text":"layout"}]}}}`,
		`{"gridVideoRenderer":{"videoId":"CCCCCCCCCCC","title":{"simpleText":"Oldest layout"}}}`,
	))
	if err != nil {
		t.Fatalf("ExtractFallback: %v", err)
	}
	want := []rfs.ExtractedItem{
		{GUID: guidPrefix + "AAAAAAAAAAA", Title: `Newest "lockupViewModel": & <video>`, Link: "https://www.youtube.com/watch?v=AAAAAAAAAAA"},
		{GUID: guidPrefix + "BBBBBBBBBBB", Title: "Older layout", Link: "https://www.youtube.com/watch?v=BBBBBBBBBBB"},
		{GUID: guidPrefix + "CCCCCCCCCCC", Title: "Oldest layout", Link: "https://www.youtube.com/watch?v=CCCCCCCCCCC"},
	}
	if !slices.Equal(items, want) {
		t.Fatalf("ExtractFallback =\n%+v\nwant\n%+v", items, want)
	}
}

func TestExtractFallbackSkipsOnlyVideosForMembers(t *testing.T) {
	const badged = `{"lockupViewModel":{"contentId":"AAAAAAAAAAA","contentType":"LOCKUP_CONTENT_TYPE_VIDEO",
		"metadata":{"lockupMetadataViewModel":{"title":{"content":"Badged"},"badges":[{"badgeStyle":"BADGE_%[1]s"}]}}}},
		{"videoRenderer":{"videoId":"BBBBBBBBBBB","title":{"simpleText":"Badged too"},
		"badges":[{"metadataBadgeRenderer":{"style":"BADGE_STYLE_TYPE_%[1]s"}}]}}`
	for badge, want := range map[string][]string{
		"MEMBERS_ONLY": {guidPrefix + "CCCCCCCCCCC"},
		"COMMERCE":     {guidPrefix + "AAAAAAAAAAA", guidPrefix + "BBBBBBBBBBB", guidPrefix + "CCCCCCCCCCC"},
	} {
		items, err := (Flow{}).ExtractFallback(channelPage(ChannelID, fmt.Sprintf(badged, badge), lockup("CCCCCCCCCCC", "Open")))
		if got := announcedGUIDs(items); err != nil || !slices.Equal(got, want) {
			t.Errorf("badge %s: items = %v, %v; want %v", badge, got, err, want)
		}
	}
}

func TestExtractFallbackReadsTheOtherDataMarker(t *testing.T) {
	page := strings.Replace(string(channelPage(ChannelID, lockup("AAAAAAAAAAA", "Video"))), "var ytInitialData = ", `window["ytInitialData"] = `, 1)
	if items, err := (Flow{}).ExtractFallback(rfs.Page(page)); err != nil || len(items) != 1 {
		t.Fatalf("ExtractFallback = %v, %v; want one video", items, err)
	}
}

func TestExtractFallbackRefusesUnusablePages(t *testing.T) {
	for name, page := range map[string]rfs.Page{
		"consent wall":      rfs.Page("<html><title>Before you continue</title></html>"),
		"broken data":       rfs.Page("<script>var ytInitialData = {broken;</script>"),
		"no videos":         channelPage(ChannelID),
		"different channel": channelPage("UCwrongwrongwrongwrong1", lockup("AAAAAAAAAAA", "Video")),
	} {
		if items, err := (Flow{}).ExtractFallback(page); err == nil {
			t.Errorf("%s: ExtractFallback accepted %v", name, items)
		}
	}
}

func TestEvaluateTellsNewVideosFromOldOnes(t *testing.T) {
	day := time.Date(2026, 1, 5, 10, 0, 0, 0, time.UTC)
	// Each letter is one video; the checkpoint has seen the capital ones.
	videos := func(letters string, date *time.Time) []rfs.ExtractedItem {
		var items []rfs.ExtractedItem
		for _, letter := range letters {
			items = append(items, rfs.ExtractedItem{GUID: guidPrefix + strings.Repeat(string(letter), 11), PubDate: date})
		}
		return items
	}
	first, err := (Flow{}).Evaluate(nil, videos("ABCDE", &day))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, listed string
		date         *time.Time
		want         string
	}{
		{"the page goes back further than the feed", "nABCDExyz", nil, "n"},
		{"a deletion lets an older video into the feed", "ABDEx", &day, ""},
		{"an earlier download failed", "AfBCDE", &day, "f"},
		{"every video in the feed is new", "vwxyz", &day, "vwxyz"},
	} {
		decision, err := (Flow{}).Evaluate(first.Checkpoint, videos(tc.listed, tc.date))
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if got, want := announcedGUIDs(decision.Announcements), announcedGUIDs(videos(tc.want, nil)); !slices.Equal(got, want) {
			t.Errorf("%s: announced %v, want %v", tc.name, got, want)
		}
	}
	if _, err := (Flow{}).Evaluate(first.Checkpoint, videos("vwxyz", nil)); err == nil {
		t.Error("a page without any seen video was taken for news")
	}
}

// stubFetcher answers the URLs it holds and 404s the rest.
type stubFetcher map[string]rfs.FetchResult

func (f stubFetcher) Fetch(_ context.Context, url string, _ rfs.FetchCache) (rfs.FetchResult, error) {
	result, ok := f[url]
	if !ok {
		return rfs.FetchResult{}, fmt.Errorf("fetch %s: unexpected status 404 Not Found", url)
	}
	return result, nil
}

type recordedDownloads []string

func (d *recordedDownloads) Download(_ context.Context, item rfs.ExtractedItem) error {
	*d = append(*d, strings.TrimPrefix(item.GUID, guidPrefix))
	return nil
}

// TestPollSurvivesAFeedOutage follows one video that appears while the feed is
// down: it is downloaded once from the channel page, nothing older comes with
// it, and the returning feed does not repeat it.
func TestPollSurvivesAFeedOutage(t *testing.T) {
	store := rfstest.Store(t)
	downloads := &recordedDownloads{}
	source := rfs.Source{ID: "youtube", URL: PageURL, Flow: Flow{}, Downloader: downloads}
	poll := func(fetcher stubFetcher, want ...string) {
		t.Helper()
		*downloads = nil
		if _, err := (rfs.Poller{Fetcher: fetcher, Store: store}).Poll(t.Context(), source); err != nil {
			t.Fatalf("poll: %v", err)
		}
		if !slices.Equal(*downloads, want) {
			t.Fatalf("downloaded %v, want %v", *downloads, want)
		}
	}
	feed := rfs.FetchResult{Status: rfs.FetchModified, Page: samplePage()}
	poll(stubFetcher{PageURL: feed}, "AAAAAAAAAAA", "BBBBBBBBBBB", "CCCCCCCCCCC")

	page := channelPage(ChannelID, lockup("NNNNNNNNNNN", "New"), lockup("AAAAAAAAAAA", "Newest video"),
		lockup("BBBBBBBBBBB", "Second"), lockup("CCCCCCCCCCC", "Third"), lockup("DDDDDDDDDDD", "Fourth"),
		lockup("EEEEEEEEEEE", "Oldest video"), lockup("OOOOOOOOOOO", "Years old"))
	outage := stubFetcher{
		PageURL:              {Status: rfs.FetchThrottled},
		Flow{}.FallbackURL(): {Status: rfs.FetchModified, Page: page},
	}
	poll(outage, "NNNNNNNNNNN")
	poll(outage)

	returned := strings.Replace(string(samplePage()), "<entry>", entryXML("NNNNNNNNNNN", "New", "2026-01-06T10:00:00+00:00")+"<entry>", 1)
	poll(stubFetcher{PageURL: {Status: rfs.FetchModified, Page: rfs.Page(returned)}})
	if items := rfstest.Feed(t, store, source); len(items) != 4 {
		t.Fatalf("feed holds %d videos, want 4: %+v", len(items), items)
	}
}
