// Package youtube extracts new videos from Elisha Long's YouTube RSS feed.
//
// YouTube publishes a channel's latest fifteen videos as an Atom feed at
// feeds/videos.xml?channel_id=...; the entries arrive newest first with a
// stable video id, title, watch link and publication time, which is all an
// ExtractedItem needs. A malformed entry is skipped so one odd entry cannot
// freeze the feed; a feed with no usable entries, or for a different
// channel, fails the poll.
//
// YouTube's feed server fails in streaks, mostly with 503, so rfs then reads
// the channel's videos page instead (page.go). It lists about thirty videos,
// without descriptions or dates.
//
// The first observation announces only the newest three videos, so starting
// rfs does not download the feed's whole fifteen-video window; every other
// video in the window is checkpointed as seen. Later observations announce
// each video the checkpoint has not seen, unless it is older than all the
// seen ones. Downloading the announced videos is the Downloader's job, not
// this Flow's: Flows perform no IO (ADR 0002).
package youtube

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kitevi/rfs/internal/rfs"
)

const (
	// ChannelID is Elisha Long's YouTube channel id, from the channel page
	// canonical /channel/UC... URL.
	ChannelID = "UCvF7Ll_WOgQWOw0KZJsVNXQ"

	// PageURL is the Atom RSS feed of the channel's latest videos.
	PageURL = "https://www.youtube.com/feeds/videos.xml?channel_id=" + ChannelID

	// HumanURL is the channel's videos page a reader opens.
	HumanURL = "https://www.youtube.com/@ElishaLong/videos"

	// ExtractVersion is the derivation version for this Flow. Bump it
	// whenever Extract's output can change for a fixed page.
	ExtractVersion = 1

	// CheckpointVersion is the announcement checkpoint schema version.
	CheckpointVersion = 1

	// guidPrefix makes a video id recoverable from its GUID and keeps
	// identities unique across Sources.
	guidPrefix = "youtube:video:"

	// initialAnnouncements is how many of the newest videos the first poll
	// announces (and therefore downloads).
	initialAnnouncements = 3
)

// videoIDPattern matches a YouTube video id.
var videoIDPattern = regexp.MustCompile("^[A-Za-z0-9_-]{11}$")

// Flow extracts new videos from a channel RSS feed and decides which are new.
type Flow struct{}

var _ rfs.FallbackFlow = Flow{}

// Version reports the derivation version for this Flow.
func (Flow) Version() int { return ExtractVersion }

// atomFeed is the part of YouTube's Atom channel feed the Flow reads. The
// feed and entry elements are in the default Atom namespace, the video and
// channel ids in the yt namespace, and the thumbnail/description in media;
// encoding/xml matches local names, so plain element names suffice.
type atomFeed struct {
	XMLName   xml.Name    `xml:"feed"`
	ChannelID string      `xml:"channelId"`
	Entries   []atomEntry `xml:"entry"`
}

type atomEntry struct {
	ID        string `xml:"id"`
	VideoID   string `xml:"videoId"`
	Title     string `xml:"title"`
	Published string `xml:"published"`
	Author    struct {
		Name string `xml:"name"`
	} `xml:"author"`
	Group struct {
		Thumbnail struct {
			URL string `xml:"url,attr"`
		} `xml:"thumbnail"`
		Description string `xml:"description"`
	} `xml:"group"`
}

// checkpoint is the announcement state the Flow owns: every video GUID the
// feed has ever shown.
type checkpoint struct {
	Version int      `json:"version"`
	Seen    []string `json:"seen"`
}

// Extract returns one item per usable entry in the channel feed, in feed
// order (newest first). An entry with a malformed id, title or publication
// time is skipped; a feed for a different channel, or with no usable
// entries at all, fails the poll so the stored feed is left untouched.
func (Flow) Extract(page rfs.Page) ([]rfs.ExtractedItem, error) {
	var feed atomFeed
	if err := xml.Unmarshal(page, &feed); err != nil {
		return nil, fmt.Errorf("youtube: parse feed: %w", err)
	}
	// The feed-level channelId drops the UC prefix the entry-level one
	// keeps; accept either form of this channel's id.
	if feed.ChannelID != "" && feed.ChannelID != ChannelID && feed.ChannelID != strings.TrimPrefix(ChannelID, "UC") {
		return nil, fmt.Errorf("youtube: feed is for channel %s, want %s", feed.ChannelID, ChannelID)
	}
	var items []rfs.ExtractedItem
	seen := make(map[string]bool)
	for _, entry := range feed.Entries {
		item, ok := entryItem(entry)
		if !ok || seen[item.GUID] {
			continue
		}
		seen[item.GUID] = true
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("youtube: no videos in feed")
	}
	return items, nil
}

// entryItem converts one Atom entry to an item, reporting whether it was
// usable.
func entryItem(entry atomEntry) (rfs.ExtractedItem, bool) {
	id := entry.VideoID
	if id == "" {
		id = strings.TrimPrefix(entry.ID, "yt:video:")
	}
	item, ok := videoItem(id, entry.Title)
	if !ok {
		return rfs.ExtractedItem{}, false
	}
	published, err := time.Parse(time.RFC3339, strings.TrimSpace(entry.Published))
	if err != nil {
		return rfs.ExtractedItem{}, false
	}
	item.Description = strings.TrimSpace(entry.Group.Description)
	item.PubDate = &published
	return item, true
}

// videoItem names one video the same way whether the feed or the channel page
// listed it, reporting whether its id and title are usable. The canonical
// watch URL is rebuilt from the validated id rather than trusting a link.
func videoItem(id, title string) (rfs.ExtractedItem, bool) {
	title = strings.Join(strings.Fields(title), " ")
	if !videoIDPattern.MatchString(id) || title == "" {
		return rfs.ExtractedItem{}, false
	}
	return rfs.ExtractedItem{
		GUID:  guidPrefix + id,
		Title: title,
		Link:  "https://www.youtube.com/watch?v=" + id,
	}, true
}

// Evaluate decides which observed videos are new. The first observation
// (no checkpoint) announces only the newest initialAnnouncements videos and
// remembers the whole window, so a fresh install downloads a small backlog
// instead of fifteen videos. Later observations announce what newVideos
// finds. The returned checkpoint always remembers every GUID in the
// observation.
func (Flow) Evaluate(raw json.RawMessage, current []rfs.ExtractedItem) (rfs.AnnouncementDecision, error) {
	first := len(raw) == 0
	seen := make(map[string]bool)
	if !first {
		state, err := decodeCheckpoint(raw)
		if err != nil {
			return rfs.AnnouncementDecision{}, err
		}
		for _, guid := range state.Seen {
			seen[guid] = true
		}
	}
	remembered := make(map[string]bool, len(seen)+len(current))
	for guid := range seen {
		remembered[guid] = true
	}
	for _, item := range current {
		remembered[item.GUID] = true
	}

	var announcements []rfs.ExtractedItem
	if first {
		newest := slices.Clone(current)
		slices.SortStableFunc(newest, func(a, b rfs.ExtractedItem) int {
			var at, bt time.Time
			if a.PubDate != nil {
				at = *a.PubDate
			}
			if b.PubDate != nil {
				bt = *b.PubDate
			}
			return bt.Compare(at)
		})
		count := min(initialAnnouncements, len(newest))
		announcements = newest[:count]
	} else {
		var err error
		if announcements, err = newVideos(current, seen); err != nil {
			return rfs.AnnouncementDecision{}, err
		}
	}

	guids := make([]string, 0, len(remembered))
	for guid := range remembered {
		guids = append(guids, guid)
	}
	sort.Strings(guids)
	encoded, err := json.Marshal(checkpoint{Version: CheckpointVersion, Seen: guids})
	if err != nil {
		return rfs.AnnouncementDecision{}, fmt.Errorf("youtube: encode checkpoint: %w", err)
	}
	return rfs.AnnouncementDecision{Checkpoint: encoded, Announcements: announcements}, nil
}

// newVideos returns the videos the checkpoint has not seen, newest first like
// current. One listed below every seen video is older than all of them and
// not new: the channel page goes back further than the feed, and a deletion
// makes room for an older video in the feed. One listed between seen videos is
// new, because a failed download leaves it unseen while later ones publish.
//
// A feed without any seen video means they are all new. The channel page
// cannot say that, since its undated videos could be any age, so it fails.
func newVideos(current []rfs.ExtractedItem, seen map[string]bool) ([]rfs.ExtractedItem, error) {
	oldestSeen := -1
	for i, item := range current {
		if seen[item.GUID] {
			oldestSeen = i
		}
	}
	if oldestSeen < 0 {
		if slices.ContainsFunc(current, func(item rfs.ExtractedItem) bool { return item.PubDate == nil }) {
			return nil, errors.New("youtube: the channel page lists no video seen before")
		}
		oldestSeen = len(current)
	}
	var fresh []rfs.ExtractedItem
	for _, item := range current[:oldestSeen] {
		if !seen[item.GUID] {
			fresh = append(fresh, item)
		}
	}
	return fresh, nil
}

// decodeCheckpoint reads a stored checkpoint, rejecting a schema version
// this Flow does not understand rather than misreading the seen set.
func decodeCheckpoint(raw json.RawMessage) (checkpoint, error) {
	var state checkpoint
	if err := json.Unmarshal(raw, &state); err != nil {
		return checkpoint{}, fmt.Errorf("youtube: decode checkpoint: %w", err)
	}
	if state.Version != CheckpointVersion {
		return checkpoint{}, fmt.Errorf("youtube: unsupported checkpoint version %d", state.Version)
	}
	return state, nil
}
