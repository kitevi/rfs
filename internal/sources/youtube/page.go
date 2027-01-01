package youtube

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/kitevi/rfs/internal/rfs"
)

// channelPageURL is the channel's videos page, newest first. hl=en fixes its
// language, since YouTube may translate titles, and ucbcb=1 skips the
// cookie-consent redirect that visitors from Europe get.
const channelPageURL = "https://www.youtube.com/channel/" + ChannelID + "/videos?hl=en&ucbcb=1"

// pageDataMarkers precede the JSON a YouTube page builds its content from.
var pageDataMarkers = []string{`var ytInitialData = `, `window["ytInitialData"] = `}

// videoKey finds the objects that each describe one video: lockupViewModel in
// YouTube's current layout, the other two in its older one. Quotes inside a
// JSON string are escaped, so no title can match.
var videoKey = regexp.MustCompile(`"(?:lockupViewModel|videoRenderer|gridVideoRenderer)"\s*:`)

// membersOnly ends the name of the badge on a video for paying members, in
// either layout.
var membersOnly = []byte(`_MEMBERS_ONLY"`)

// pageVideo is one video on the channel page, in either layout.
type pageVideo struct {
	ContentType string `json:"contentType"`
	ContentID   string `json:"contentId"`
	Metadata    struct {
		Lockup struct {
			Title struct {
				Content string `json:"content"`
			} `json:"title"`
		} `json:"lockupMetadataViewModel"`
	} `json:"metadata"`

	VideoID string `json:"videoId"`
	Title   struct {
		Simple string `json:"simpleText"`
		Runs   []struct {
			Text string `json:"text"`
		} `json:"runs"`
	} `json:"title"`
}

// FallbackURL names the page rfs reads when the feed fails.
func (Flow) FallbackURL() string { return channelPageURL }

// ExtractFallback returns the videos on the channel page in page order. They
// carry no description or date, because the page has neither. Videos for
// members only are skipped: the feed never lists them, and they cannot be
// downloaded. A page for a different channel, or with no usable video, fails.
func (Flow) ExtractFallback(page rfs.Page) ([]rfs.ExtractedItem, error) {
	data, err := pageData(page)
	if err != nil {
		return nil, fmt.Errorf("youtube: channel page: %w", err)
	}
	var head struct {
		Metadata struct {
			Channel struct {
				ID string `json:"externalId"`
			} `json:"channelMetadataRenderer"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, fmt.Errorf("youtube: channel page: %w", err)
	}
	if id := head.Metadata.Channel.ID; id != ChannelID {
		return nil, fmt.Errorf("youtube: page is for channel %q, want %s", id, ChannelID)
	}

	var items []rfs.ExtractedItem
	seen := make(map[string]bool)
	for at := videoKey.FindIndex(data); at != nil; at = videoKey.FindIndex(data) {
		decoder := json.NewDecoder(bytes.NewReader(data[at[1]:]))
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return nil, fmt.Errorf("youtube: channel page: %w", err)
		}
		data = data[at[1]+int(decoder.InputOffset()):]
		item, ok := pageItem(raw)
		if !ok || seen[item.GUID] {
			continue
		}
		seen[item.GUID] = true
		items = append(items, item)
	}
	if len(items) == 0 {
		return nil, errors.New("youtube: no videos on the channel page")
	}
	return items, nil
}

// pageData returns the JSON a YouTube page carries for its own scripts.
func pageData(page rfs.Page) (json.RawMessage, error) {
	for _, marker := range pageDataMarkers {
		if _, rest, ok := bytes.Cut(page, []byte(marker)); ok {
			var data json.RawMessage
			err := json.NewDecoder(bytes.NewReader(rest)).Decode(&data)
			return data, err
		}
	}
	return nil, errors.New("no video data")
}

// pageItem converts one video object to an item, reporting whether it was a
// video anyone can watch.
func pageItem(raw json.RawMessage) (rfs.ExtractedItem, bool) {
	var video pageVideo
	if bytes.Contains(raw, membersOnly) || json.Unmarshal(raw, &video) != nil {
		return rfs.ExtractedItem{}, false
	}
	if video.ContentType == "LOCKUP_CONTENT_TYPE_VIDEO" {
		return videoItem(video.ContentID, video.Metadata.Lockup.Title.Content)
	}
	title := video.Title.Simple
	for _, run := range video.Title.Runs {
		title += run.Text
	}
	return videoItem(video.VideoID, title)
}
