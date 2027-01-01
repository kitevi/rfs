package sources

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/kitevi/rfs/internal/feed"
)

const seaDexSite = "https://seadex.moe/"

// seaDexEntry is an anime with the releases that SeaDex recommends, as its API names them.
type seaDexEntry struct {
	AlID            int // AniList's number for the anime
	TheoreticalBest string
	Notes           string
	Incomplete      bool
	Comparison      string
	Trs             []string
	Expand          struct {
		Trs []struct {
			ID, ReleaseGroup, Tracker, URL string
			IsBest                         *bool
			Tags                           []string
			DualAudio                      bool
		}
	}
}

// seaDex watches SeaDex's recommendations for changes.
func seaDex() feed.Source {
	const query = "records?perPage=500&sort=id&expand=trs&fields=alID,notes,theoreticalBest,incomplete,comparison,trs," +
		"expand.trs.id,expand.trs.releaseGroup,expand.trs.isBest,expand.trs.tags,expand.trs.dualAudio,expand.trs.url,expand.trs.tracker"
	return feed.Source{
		ID:          "seadex",
		Title:       "SeaDex recommendation changes",
		Description: "Observed changes to Best, Alt, Unmuxed Best and notes; silent initial baseline.",
		Link:        seaDexSite,
		Keep:        200,
		Flow: func(p *feed.Poll) ([]feed.Item, error) {
			var parts []part
			total := 0
			for page, pages := 1, 1; page <= pages; page++ {
				var list struct {
					TotalPages, TotalItems int
					Items                  []seaDexEntry
				}
				if err := p.JSON(fmt.Sprintf("%sapi/collections/entries/%s&page=%d", seaDexSite, query, page), &list); err != nil {
					return nil, err
				}
				pages, total = list.TotalPages, max(total, list.TotalItems) // it can shrink meanwhile
				for _, entry := range list.Items {
					part, err := entry.part()
					if err != nil {
						return nil, err
					}
					parts = append(parts, part)
				}
			}
			// Without this check, a missing page would look like hundreds of removals.
			if len(parts) == 0 || len(parts) != total {
				return nil, fmt.Errorf("read %d of %d entries", len(parts), total)
			}
			return changes(p, "seadex", parts, func(c *change) error { return nameAnime(p, c) })
		},
	}
}

func (e seaDexEntry) part() (part, error) {
	state := map[string][]string{
		"Unmuxed Best": split(e.TheoreticalBest),
		"Notes":        split(e.Notes),
		"Comparisons":  strings.Split(e.Comparison, ","),
	}
	if e.Incomplete {
		state["Incomplete"] = []string{"Yes"}
	}
	add := func(section, line string) {
		if !slices.Contains(state[section], line) { // a group has a torrent on each tracker
			state[section] = append(state[section], line)
		}
	}
	for _, t := range e.Expand.Trs {
		if t.ReleaseGroup == "" || t.IsBest == nil {
			return part{}, errors.New("a torrent has no group or no rank")
		}
		rank := "Alt"
		if *t.IsBest {
			rank = "Best"
		}
		add(rank, t.ReleaseGroup)
		for _, tag := range t.Tags {
			add("Tags", t.ReleaseGroup+": "+tag)
		}
		if t.DualAudio {
			add("Dual Audio", t.ReleaseGroup)
		}
		add("Releases", fmt.Sprintf("%s: %s [%s] %s %s", rank, t.ReleaseGroup, t.ID, t.Tracker, t.URL))
	}
	if e.Trs == nil || len(e.Expand.Trs) != len(e.Trs) {
		return part{}, fmt.Errorf("the entry of anime %d lacks some of its torrents", e.AlID)
	}
	id := strconv.Itoa(e.AlID)
	return part{ID: id, Title: "AniList " + id, Link: seaDexSite + id + "/", State: state}, nil
}

// nameAnime adds the title and the cover, which SeaDex copies from AniList.
func nameAnime(p *feed.Poll, c *change) error {
	var list struct {
		Items []struct {
			English string `json:"title_english"`
			Title   string `json:"title_userPreferred"`
			Cover   string `json:"coverImage_medium"`
		}
	}
	err := p.JSON(seaDexSite+"api/collections/anilist/records?fields=title_english,title_userPreferred,coverImage_medium&filter=alID%3D"+c.ID, &list)
	for _, anime := range list.Items {
		c.Title, c.Image = cmp.Or(anime.English, anime.Title, c.Title), anime.Cover
	}
	return err
}
