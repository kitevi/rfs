package feed

import (
	"fmt"
	"maps"
	"slices"
	"time"
)

// Problems is rfs's own feed: whatever has failed for a day at one of the Sources.
// Without it a feed that broke would look like one with no news.
func (s *Store) Problems(sources []Source) Source {
	return Source{
		ID:          "rfs",
		Title:       "rfs problems",
		Description: "Feeds that rfs has not been able to read for a day, and items it cannot publish.",
		Link:        "https://github.com/kitevi/rfs",
		Keep:        50,
		Flow: func(p *Poll) (items []Item, _ error) {
			for _, source := range sources {
				ledger := s.Ledger(source.ID)
				report := func(guid, title string, problem Problem) {
					if problem.Error != "" && p.Now.Sub(problem.Since) > 24*time.Hour {
						items = append(items, Item{
							GUID:  fmt.Sprintf("rfs:%s:%s:%d", source.ID, guid, problem.Since.Unix()),
							Title: source.Title + ": " + title,
							Link:  source.Link,
							Body:  Text("Since "+problem.Since.Format("2 January 2006 15:04 MST"), problem.Error),
						})
					}
				}
				report("", "not read", ledger.Failing)
				for _, guid := range slices.Sorted(maps.Keys(ledger.Waiting)) {
					report(guid, ledger.Waiting[guid].Title+" waits", ledger.Waiting[guid])
				}
			}
			return items, nil
		},
	}
}
