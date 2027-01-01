package youtube

import (
	"os"
	"strings"
	"testing"

	"github.com/kitevi/rfs/internal/rfstest"
)

// TestLiveYouTubeFeed is an opt-in probe of the real channel RSS feed. It
// verifies that ordinary HTTP access works from this host and that the
// parser still matches YouTube's Atom shape:
//
//	RFS_TEST_YOUTUBE_LIVE=1 go test ./internal/sources/youtube -run TestLive -v -count=1
func TestLiveYouTubeFeed(t *testing.T) {
	if os.Getenv("RFS_TEST_YOUTUBE_LIVE") == "" {
		t.Skip("set RFS_TEST_YOUTUBE_LIVE=1 to probe the live feed")
	}
	items, err := (Flow{}).Extract(rfstest.FetchLive(t, PageURL))
	if err != nil {
		t.Fatalf("extract live feed: %v", err)
	}
	if len(items) == 0 {
		t.Fatal("live feed returned no videos")
	}
	for _, item := range items {
		if !strings.HasPrefix(item.GUID, guidPrefix) {
			t.Fatalf("live item GUID = %q", item.GUID)
		}
		id, ok := strings.CutPrefix(item.GUID, guidPrefix)
		if !ok || !videoIDPattern.MatchString(id) {
			t.Fatalf("live item GUID = %q is not a video id", item.GUID)
		}
		if item.Link != "https://www.youtube.com/watch?v="+id {
			t.Fatalf("live item link = %q", item.Link)
		}
		if strings.TrimSpace(item.Title) == "" {
			t.Fatalf("live item %s has an empty title", item.GUID)
		}
		if item.PubDate == nil {
			t.Fatalf("live item %s has no publication date", item.GUID)
		}
	}
	t.Logf("live feed: %d videos, newest %s (%s)", len(items), items[0].GUID, items[0].Title)
}

// TestLiveYouTubeChannelPage probes the page rfs reads when the feed fails,
// under the same opt-in.
func TestLiveYouTubeChannelPage(t *testing.T) {
	if os.Getenv("RFS_TEST_YOUTUBE_LIVE") == "" {
		t.Skip("set RFS_TEST_YOUTUBE_LIVE=1 to probe the live channel page")
	}
	items, err := (Flow{}).ExtractFallback(rfstest.FetchLive(t, Flow{}.FallbackURL()))
	if err != nil {
		t.Fatalf("extract live channel page: %v", err)
	}
	t.Logf("live channel page: %d videos, newest %s (%s)", len(items), items[0].GUID, items[0].Title)
}
