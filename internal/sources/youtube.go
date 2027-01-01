package sources

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"log"
	"regexp"
	"time"

	"github.com/kitevi/rfs/internal/feed"
)

// youTube announces Elisha Long's videos once podcast has downloaded them. Without a
// podcast it only announces them.
func youTube(podcast *Podcast) feed.Source {
	const channel = "UCvF7Ll_WOgQWOw0KZJsVNXQ"
	return feed.Source{
		ID:          "youtube-elisha-long",
		Title:       "Elisha Long (YouTube)",
		Description: "New Elisha Long YouTube videos, downloaded as MP3 audio for Plex.",
		Link:        "https://www.youtube.com/@ElishaLong/videos",
		Flow: func(p *feed.Poll) ([]feed.Item, error) {
			items, err := videoFeed(p, channel)
			if err != nil { // YouTube's feed server fails in streaks
				log.Printf("youtube-elisha-long: reading the channel's page instead: %v", err)
				var pageErr error
				if items, pageErr = videoPage(p, channel); pageErr != nil {
					return nil, errors.Join(err, pageErr)
				}
			}
			onlyLatest(p, items, 3) // when a video is deleted, an older one joins the list
			for i, item := range items {
				if podcast != nil && !item.Old && !p.Known(item.GUID) {
					items[i].Err = podcast.Download(p, item.Link)
				}
			}
			if podcast != nil {
				if err := podcast.Number(); err != nil {
					items = append(items, feed.Item{GUID: "youtube:numbers", Title: "The numbering of the episodes", Err: err})
				}
			}
			return items, nil
		},
	}
}

func video(id, title string) feed.Item {
	return feed.Item{GUID: "youtube:video:" + id, Title: oneLine(title), Link: "https://www.youtube.com/watch?v=" + id}
}

func videoFeed(p *feed.Poll, channel string) ([]feed.Item, error) {
	body, err := p.Get("https://www.youtube.com/feeds/videos.xml?channel_id=" + channel)
	if err != nil {
		return nil, err
	}
	var atom struct {
		Entries []struct {
			ID          string    `xml:"videoId"`
			Title       string    `xml:"title"`
			Published   time.Time `xml:"published"`
			Description string    `xml:"group>description"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal(body, &atom); err != nil {
		return nil, fmt.Errorf("read the channel's feed: %w", err)
	}
	var items []feed.Item
	for _, entry := range atom.Entries {
		item := video(entry.ID, entry.Title)
		item.Body, item.Date = feed.Text(entry.Description), entry.Published
		items = append(items, item)
	}
	return some(items)
}

var (
	videoData   = regexp.MustCompile(`"lockupViewModel"\s*:`)
	membersOnly = []byte(`_MEMBERS_ONLY"`)
)

// videoPage reads the videos from the data that the channel's page is drawn from.
func videoPage(p *feed.Poll, channel string) ([]feed.Item, error) {
	// ucbcb=1 skips the page that asks Europeans about cookies.
	page, err := p.Get("https://www.youtube.com/channel/" + channel + "/videos?hl=en&ucbcb=1")
	if err != nil {
		return nil, err
	}
	var items []feed.Item
	for _, at := range videoData.FindAllIndex(page, -1) {
		var data struct {
			ID       string `json:"contentId"`
			Type     string `json:"contentType"`
			Metadata struct {
				Lockup struct {
					Title struct{ Content string } `json:"title"`
				} `json:"lockupMetadataViewModel"`
			} `json:"metadata"`
		}
		decoder := json.NewDecoder(bytes.NewReader(page[at[1]:]))
		if err := decoder.Decode(&data); err != nil {
			return nil, fmt.Errorf("read the channel's page: %w", err)
		}
		if data.Type == "LOCKUP_CONTENT_TYPE_VIDEO" && !bytes.Contains(page[at[1]:][:decoder.InputOffset()], membersOnly) {
			items = append(items, video(data.ID, data.Metadata.Lockup.Title.Content))
		}
	}
	return some(items)
}
