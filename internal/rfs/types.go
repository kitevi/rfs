package rfs

import "time"

// SourceMeta describes the RSS channel served for a Source.
type SourceMeta struct {
	// ItemDescriptionsHTML is only for Flows that construct safe HTML and escape
	// all upstream text. Never enable it for raw upstream descriptions.
	ItemDescriptionsHTML bool
	Title                string
	Description          string
	Link                 string
}

// Page is the response body fetched for a Source. A Flow decides how to decode
// it; HTML and JSON are both source-specific representations.
type Page []byte

// Flow extracts source-specific items from a fetched Page.
type Flow interface {
	Extract(Page) ([]ExtractedItem, error)

	// Version is bumped whenever Extract's output can change for a fixed Page.
	// rfs persists the version that produced each stored snapshot and, on a
	// mismatch, forces a full re-fetch+re-extraction rather than trusting an
	// HTTP 304 (which only proves the page bytes are unchanged, not that the
	// parser is). See docs/adr/0003-extract-version-invalidates-snapshot.md.
	Version() int
}

// HistoryRebuilder re-derives a stored item from its flow-owned Metadata on an
// extraction-version change. Implementations must be pure, deterministic, and
// preserve GUID and PubDate. An undecodable input returns an error: the store
// preserves that row and rebuilds the rest. Returning an item with a changed
// GUID or PubDate aborts the poll and preserves the prior state.
type HistoryRebuilder interface {
	RebuildStored(Item) (Item, error)
}

// HistoryRebuilderFunc re-derives one stored item from its flow-owned Metadata.
// A nil func skips rebuilding; see CommitHistory.
type HistoryRebuilderFunc = func(Item) (Item, error)

// HistoryPolicy opts a Source into catalog-history accumulation instead of
// snapshot replace. Stored rows are pruned to StoredLimit (never deleting
// live GUIDs); feeds serve at most VisibleLimit rows, hiding live threads
// until they reach MinLiveReplies mature posts.
type HistoryPolicy struct {
	VisibleLimit   int
	StoredLimit    int
	MinLiveReplies int
}

// DefaultCatalogHistory is the agreed window for the board catalog history
// sources: keep the last 10 superseded threads visible, store 11 to buffer
// 1 live thread, and surface a live thread once it has 100 posts.
func DefaultCatalogHistory() *HistoryPolicy {
	return &HistoryPolicy{VisibleLimit: 10, StoredLimit: 11, MinLiveReplies: 100}
}

// Source wires a hardcoded upstream resource to the Flow and feed metadata.
type Source struct {
	ID   string
	URL  string
	Meta SourceMeta
	Flow Flow

	// Downloader, when non-nil, runs for each AnnouncementFlow announcement
	// before the poll commits. A failed download quarantines the item for
	// retry on the next poll, like a failed metadata fetch. Nil preserves
	// the usual publish-only announcement behaviour.
	Downloader AnnouncementDownloader

	// Interval overrides the process's default poll interval when positive.
	Interval time.Duration

	// History, when non-nil, enables accumulation instead of replace.
	// Nil preserves the original current-state projection (e.g. meltzer).
	History *HistoryPolicy
}

// Item is a single entry in a Source's RSS feed.
type Item struct {
	GUID        string
	Title       string
	Link        string
	Description string
	// Metadata is opaque, versioned flow data, separate from rendered text.
	Metadata string
	PubDate  time.Time
	// Replies is the catalog reply count observed when the thread was last
	// seen. Zero when the Flow does not report one.
	Replies int
}

// ExtractedItem is an Item emitted by a Flow before rfs has applied fallback
// values such as first-seen pubDate.
type ExtractedItem struct {
	GUID        string
	Title       string
	Link        string
	Description string
	// Metadata is opaque, versioned flow data, separate from rendered text.
	Metadata string
	PubDate  *time.Time
	// Replies is the catalog reply count for maturity filtering. Flows that
	// do not observe one leave it zero (treated as immature while live).
	Replies int
}

// item is the Item rfs stores for an extracted item, dated pubDate.
func (e ExtractedItem) item(pubDate time.Time) Item {
	return Item{GUID: e.GUID, Title: e.Title, Link: e.Link, Description: e.Description, Metadata: e.Metadata, PubDate: pubDate, Replies: e.Replies}
}

// pubDateOr is the Flow's own publication time when it reported one, otherwise
// the observation time the poller would use anyway.
func (e ExtractedItem) pubDateOr(observed time.Time) time.Time {
	if e.PubDate != nil {
		return *e.PubDate
	}
	return observed
}
