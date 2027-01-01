package sources

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/kitevi/rfs/internal/feed"
)

var (
	bandcampPlayer = regexp.MustCompile(`^(?:https:)?//(?:www\.)?bandcamp\.com/EmbeddedPlayer/.*?\b(album|track)=0*([1-9]\d*)\b`)
	youTubePlayer  = regexp.MustCompile(`^(?:https:)?//(?:www\.)?youtube(?:-nocookie)?\.com/embed/([\w-]{11})(?:[/?]|$)`)
	dash           = regexp.MustCompile(` [–—-] `) // between the artist and the title of a video
	// What a player adds to the name of an album: EP, or a note in brackets.
	albumSuffix = regexp.MustCompile(`(?i)[\s–—-]*(?:\([^()]*\)|\[[^\[\]]*\]|\s(?:ep|lp|single|e\.p\.))[\s–—-]*$`)
)

// aCloserListen announces the releases that A Closer Listen recommends. The page embeds
// players and names some albums in its text. One release can appear as its album, as one
// of its tracks and by name, so it is known by all of these.
func aCloserListen() feed.Source {
	return feed.Source{
		ID:          "acloserlisten",
		Title:       "A Closer Listen recommendations",
		Description: "New recommended releases, announced once per prose album name, Bandcamp album, standalone track, or YouTube video.",
		Link:        "https://acloserlisten.com/recommendations/",
		Flow: func(p *feed.Poll) ([]feed.Item, error) {
			// The site itself turns programs away; WordPress serves the same page.
			var page struct{ Content string }
			if err := p.JSON("https://public-api.wordpress.com/rest/v1.1/sites/acloserlisten.com/posts/395?fields=ID,content", &page); err != nil {
				return nil, err
			}
			var embedded, named []feed.Item
			var genre, artist string
			for _, s := range parse(page.Content).Find("strong, em, iframe").Not("strong *, em *").EachIter() {
				item := feed.Item{Link: "https://acloserlisten.com/recommendations/"}
				if genre != "" {
					item.Body = feed.Text("Genre: " + genre)
				}
				name := strings.Trim(text(s), " ,;:.")
				switch {
				case s.Is("iframe"):
					item.GUID = player(s.AttrOr("src", ""))
					if item.GUID == "" {
						continue
					}
					if !p.Known(item.GUID) {
						item.Err = readPlayer(p, &item)
					}
					embedded = append(embedded, item)
				case s.Is("em"):
					if letters(artist) != "" && letters(name) != "" {
						item.GUID, item.Title = releaseName(artist, name), artist+" — "+name
						named = append(named, item)
						artist = ""
					}
				case s.ChildrenFiltered("br").Length() > 0: // a heading
					genre, artist = name, ""
				default:
					artist = cmp.Or(name, artist)
				}
			}
			return some(append(embedded, named...)) // so that a player wins over its name
		},
	}
}

// player is the GUID for a player, or "" for one that is no Bandcamp or YouTube player.
func player(src string) string {
	if id := bandcampPlayer.FindStringSubmatch(src); id != nil {
		return "acloserlisten:bandcamp:" + id[1] + ":" + id[2]
	}
	if id := youTubePlayer.FindStringSubmatch(src); id != nil {
		return "acloserlisten:youtube:" + id[1]
	}
	return ""
}

// releaseName is the GUID of a release that is only named, and an alias of the others.
func releaseName(artist, title string) string {
	return "acloserlisten:named:" + letters(artist) + ":" + letters(title)
}

// readPlayer asks a player what it plays. A track of an album stands for the album.
func readPlayer(p *feed.Poll, item *feed.Item) error {
	read := readBandcamp
	if strings.HasPrefix(item.GUID, "acloserlisten:youtube:") {
		read = readVideo
	}
	artist, title, err := read(p, item)
	if err != nil {
		return err
	}
	if artist == "" || title == "" {
		return errors.New("the player names no artist and title")
	}
	item.Title = artist + " — " + title
	for longer := ""; title != longer && letters(title) != ""; {
		item.Aliases = append(item.Aliases, releaseName(artist, title))
		longer, title = title, albumSuffix.ReplaceAllString(title, "")
	}
	return nil
}

func readVideo(p *feed.Poll, item *feed.Item) (artist, title string, err error) {
	var video struct {
		Title   string `json:"title"`
		Channel string `json:"author_name"`
	}
	id := strings.TrimPrefix(item.GUID, "acloserlisten:youtube:")
	err = p.JSON("https://www.youtube.com/oembed?format=json&url=https%3A%2F%2Fwww.youtube.com%2Fwatch%3Fv%3D"+id, &video)
	if names := dash.Split(video.Title, 2); len(names) == 2 {
		return names[0], names[1], err
	}
	return video.Channel, video.Title, err
}

func readBandcamp(p *feed.Poll, item *feed.Item) (artist, title string, err error) {
	id := strings.ReplaceAll(strings.TrimPrefix(item.GUID, "acloserlisten:bandcamp:"), ":", "=")
	page, err := p.HTML("https://bandcamp.com/EmbeddedPlayer/v=2/" + id + "/size=large/artwork=small/")
	if err != nil {
		return "", "", err
	}
	var release struct {
		AlbumID    int    `json:"album_id"`
		AlbumTitle string `json:"album_title"`
		Artist     string `json:"artist"`
		Tracks     []struct {
			Artist string `json:"artist"`
			Title  string `json:"title"`
		} `json:"tracks"`
	}
	if err := json.Unmarshal([]byte(page.Find("[data-player-data]").AttrOr("data-player-data", "")), &release); err != nil {
		return "", "", fmt.Errorf("read the player: %w", err)
	}
	if release.AlbumID == 0 && len(release.Tracks) > 0 {
		return cmp.Or(release.Artist, release.Tracks[0].Artist), release.Tracks[0].Title, nil
	}
	item.Aliases = append(item.Aliases, item.GUID)
	item.GUID = "acloserlisten:bandcamp:album:" + strconv.Itoa(release.AlbumID)
	return release.Artist, release.AlbumTitle, nil
}
