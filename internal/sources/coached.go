package sources

import (
	"regexp"
	"strings"
	"time"

	"github.com/kitevi/rfs/internal/feed"
)

var essayLink = regexp.MustCompile(`^/essays/([a-z0-9-]+)/$`) // not /essays/issues/DATE/

// coached announces essays. The page lists them in what it shows without JavaScript.
// Some move to a new address, so an essay is known by its title too.
func coached() feed.Source {
	const site = "https://coached.com"
	return feed.Source{
		ID:          "coached-essays",
		Title:       "Coached essays",
		Description: "Essays by Rohan Mahtani on life and career strategy, announced once per essay.",
		Link:        site + "/essays/",
		Flow: func(p *feed.Poll) ([]feed.Item, error) {
			page, err := p.HTML(site + "/essays/")
			if err != nil {
				return nil, err
			}
			var items []feed.Item
			for _, s := range parse(page.Find("noscript").Text()).Find("a").EachIter() {
				link := essayLink.FindStringSubmatch(s.AttrOr("href", ""))
				if link == nil {
					continue
				}
				item := feed.Item{
					GUID:    "coached:essay:" + link[1],
					Title:   text(s),
					Link:    site + link[0],
					Aliases: []string{titleAlias("coached-essays", text(s))},
				}
				if p.First { // later polls date what they publish themselves
					item.Date = essayDate(p, item.Link)
				}
				items = append(items, item)
			}
			return some(items)
		},
	}
}

// essayDate reads the date of an essay from its page, if it has one.
func essayDate(p *feed.Poll, link string) time.Time {
	page, err := p.HTML(link)
	if err != nil {
		return time.Time{}
	}
	day, _, _ := strings.Cut(page.Find(`meta[property="article:published_time"]`).AttrOr("content", ""), "T")
	date, _ := time.Parse(time.DateOnly, day)
	return date
}
