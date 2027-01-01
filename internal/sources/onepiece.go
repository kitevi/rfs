package sources

import (
	"regexp"

	"github.com/kitevi/rfs/internal/feed"
)

var chapterLink = regexp.MustCompile(`^/chapters/\d+/one-piece-chapter-(\d+)(?:-review-\d+)?$`)

// onePiece announces each chapter. Its page lists them all.
func onePiece() feed.Source {
	const site = "https://tcbonepiecechapters.com"
	const page = site + "/mangas/5/one-piece"
	return feed.Source{
		ID:          "one-piece",
		Title:       "One Piece chapters",
		Description: "New One Piece chapter releases from TCB Scans.",
		Link:        page,
		Flow: func(p *feed.Poll) ([]feed.Item, error) {
			doc, err := p.HTML(page)
			if err != nil {
				return nil, err
			}
			var items []feed.Item
			for _, link := range doc.Find("a").EachIter() {
				href := link.AttrOr("href", "")
				chapter := chapterLink.FindStringSubmatch(href)
				if chapter == nil {
					continue
				}
				title := text(link.ChildrenFiltered("div").First())
				if name := text(link.ChildrenFiltered("div").Eq(1)); name != "" {
					title += " — " + name
				}
				items = append(items, feed.Item{
					GUID:  "one-piece:chapter:" + chapter[1],
					Title: title,
					Link:  site + href,
				})
			}
			onlyLatest(p, items, 1)
			return some(items)
		},
	}
}
