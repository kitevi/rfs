package rfs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	fallbackTestURL  = "https://example.com/feed"
	fallbackTestPage = "https://example.com/page"
)

// fallbackTestFlow reads GUIDs separated by spaces from its Source's page and
// by commas from its fallback page, so a test sees which extractor ran.
type fallbackTestFlow struct{ announcementTestFlow }

func (*fallbackTestFlow) Extract(page Page) ([]ExtractedItem, error) {
	return splitItems(page, " ")
}

func (*fallbackTestFlow) FallbackURL() string { return fallbackTestPage }

func (*fallbackTestFlow) ExtractFallback(page Page) ([]ExtractedItem, error) {
	return splitItems(page, ",")
}

func splitItems(page Page, separator string) ([]ExtractedItem, error) {
	if len(page) == 0 {
		return nil, errors.New("unreadable page")
	}
	var items []ExtractedItem
	for guid := range strings.SplitSeq(string(page), separator) {
		items = append(items, announcementItem(guid))
	}
	return items, nil
}

// answer is what one URL returns.
type answer struct {
	result FetchResult
	err    error
}

type answerFetcher map[string]answer

func (f answerFetcher) Fetch(_ context.Context, url string, _ FetchCache) (FetchResult, error) {
	return f[url].result, f[url].err
}

func pageAnswer(body string) answer {
	return answer{result: FetchResult{Status: FetchModified, Page: Page(body)}}
}

func throttledAnswer(retryAfter time.Duration) answer {
	return answer{result: FetchResult{Status: FetchThrottled, RetryAfter: retryAfter}}
}

// pollFallbackSource polls once with the given answers and returns the result
// with the follow-up requests the poll spaced.
func pollFallbackSource(ctx context.Context, store *SQLiteStore, feed, page answer) (PollResult, []string, error) {
	recorder := &secondaryRecorder{}
	poller := Poller{
		Fetcher:        answerFetcher{fallbackTestURL: feed, fallbackTestPage: page},
		Store:          store,
		SecondaryFetch: recorder.guard,
	}
	result, err := poller.Poll(ctx, Source{ID: "fallback", URL: fallbackTestURL, Flow: &fallbackTestFlow{}})
	return result, recorder.urls, err
}

func TestPollReadsTheFallbackPageWhenItsSourceFails(t *testing.T) {
	failures := map[string]answer{
		"failed":     {err: errors.New("unexpected status 404 Not Found")},
		"throttled":  throttledAnswer(0),
		"unreadable": pageAnswer(""),
	}
	for name, feed := range failures {
		t.Run(name, func(t *testing.T) {
			store := newTestStore(t)
			_, asked, err := pollFallbackSource(t.Context(), store, pageAnswer("a"), pageAnswer("unwanted"))
			if err != nil {
				t.Fatalf("first poll: %v", err)
			}
			if len(asked) != 0 {
				t.Fatalf("a working Source still asked for %v", asked)
			}

			result, asked, err := pollFallbackSource(t.Context(), store, feed, pageAnswer("b,a"))
			if err != nil || result.Status != PollUpdated {
				t.Fatalf("poll = %+v, %v; want it updated from the fallback page", result, err)
			}
			if !slices.Equal(asked, []string{fallbackTestPage}) {
				t.Fatalf("spaced follow-up requests = %v, want the fallback page once", asked)
			}
			stored := loadAnnouncementFeed(t, store, "fallback")
			if _, ok := stored["b"]; !ok || len(stored) != 2 {
				t.Fatalf("feed = %v, want a and b", keysOf(stored))
			}
		})
	}
}

func TestPollEndsWithTheFirstFailureWhenTheFallbackPageFails(t *testing.T) {
	notFound := errors.New("unexpected status 404 Not Found")
	cases := []struct {
		name       string
		feed, page answer
		want       PollResult
		wantErr    error
	}{
		{"throttled then unreadable", throttledAnswer(5 * time.Minute), pageAnswer(""), PollResult{Status: PollThrottled, RetryAfter: 5 * time.Minute}, nil},
		{"throttled twice", throttledAnswer(5 * time.Minute), throttledAnswer(7 * time.Minute), PollResult{Status: PollThrottled, RetryAfter: 5 * time.Minute}, nil},
		{"failed then throttled", answer{err: notFound}, throttledAnswer(7 * time.Minute), PollResult{Status: PollThrottled, RetryAfter: 7 * time.Minute}, nil},
		{"failed twice", answer{err: notFound}, answer{err: errors.New("connection reset")}, PollResult{}, notFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newTestStore(t)
			if _, _, err := pollFallbackSource(t.Context(), store, pageAnswer("a"), answer{}); err != nil {
				t.Fatalf("first poll: %v", err)
			}
			result, _, err := pollFallbackSource(t.Context(), store, tc.feed, tc.page)
			if err != tc.wantErr || result != tc.want {
				t.Fatalf("poll = %+v, %v; want %+v, %v", result, err, tc.want, tc.wantErr)
			}
			checkpoint, err := store.LoadAnnouncementCheckpoint(t.Context(), "fallback")
			if err != nil {
				t.Fatal(err)
			}
			if got := decodeAnnouncedGUIDs(t, checkpoint); !slices.Equal(got, []string{"a"}) {
				t.Fatalf("checkpoint = %v, want it untouched", got)
			}
		})
	}
}

// shutdownFetcher cancels the poll while it fetches its Source's page.
type shutdownFetcher struct{ cancel context.CancelFunc }

func (f shutdownFetcher) Fetch(ctx context.Context, _ string, _ FetchCache) (FetchResult, error) {
	f.cancel()
	return FetchResult{}, ctx.Err()
}

func TestPollAsksForNoFallbackPageAfterShutdown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	recorder := &secondaryRecorder{}
	poller := Poller{Fetcher: shutdownFetcher{cancel}, Store: newTestStore(t), SecondaryFetch: recorder.guard}
	_, err := poller.Poll(ctx, Source{ID: "fallback", URL: fallbackTestURL, Flow: &fallbackTestFlow{}})
	if !errors.Is(err, context.Canceled) || len(recorder.urls) != 0 {
		t.Fatalf("poll asked for %v and returned %v; want no request and the cancellation", recorder.urls, err)
	}
}
