package sources

import (
	"fmt"
	"regexp"
	"strconv"

	"github.com/kitevi/rfs/internal/feed"
)

var (
	animeLink  = regexp.MustCompile(`^(?:https?://myanimelist\.net)?/anime/(\d+)/`)
	entryCount = regexp.MustCompile(`(?s).*\b(\d+)\s+Entr(?:y|ies)`) // the last one, after the curator's own words
)

// malStack watches a MyAnimeList Interest Stack for anime that come and go, and for the
// curator's notes. Titles, scores and the order do not matter.
func malStack(id, title string) feed.Source {
	page := "https://myanimelist.net/stacks/" + id
	source := "mal-stack-" + id
	return feed.Source{
		ID:          source,
		Title:       "MyAnimeList: " + title,
		Description: "Observed additions, removals, and curator note edits to the Interest Stack.",
		Link:        page,
		Keep:        200,
		Flow: func(p *feed.Poll) ([]feed.Item, error) {
			doc, err := p.HTML(page)
			if err != nil {
				return nil, err
			}
			var parts []part
			for _, card := range doc.Find(".stacks-detail .list-anime-list > .seasonal-anime").EachIter() {
				link, notes := card.Find("a.link-title").First(), card.Find(".intro").First()
				anime := animeLink.FindStringSubmatch(link.AttrOr("href", ""))
				if anime == nil || notes.Length() == 0 { // no notes at all would look like a removal
					return nil, fmt.Errorf("cannot read the card of %q", text(link))
				}
				for _, link := range notes.Find("a").EachIter() {
					link.SetText(link.Text() + " (" + link.AttrOr("href", "") + ")") // a new address is news too
				}
				parts = append(parts, part{
					ID:    anime[1],
					Title: text(link),
					Link:  "https://myanimelist.net/anime/" + anime[1],
					State: map[string][]string{"Notes": lines(notes)},
				})
			}
			// Without this check, half a page would look like a stack that lost the rest.
			said := entryCount.FindStringSubmatch(doc.Find(`meta[property="og:description"]`).AttrOr("content", ""))
			if said == nil || said[1] != strconv.Itoa(len(parts)) {
				return nil, fmt.Errorf("found %d anime, but the page says %q", len(parts), said)
			}
			return changes(p, source, parts, func(*change) error { return nil })
		},
	}
}
