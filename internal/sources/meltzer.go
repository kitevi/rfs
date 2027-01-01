package sources

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"

	"github.com/kitevi/rfs/internal/feed"
)

// meltzer publishes the matches that Dave Meltzer rated five stars or more this decade.
func meltzer() feed.Source {
	const page = "https://en.wikipedia.org/wiki/List_of_professional_wrestling_matches_rated_5_or_more_stars_by_Dave_Meltzer"
	return feed.Source{
		ID:          "meltzer-5-star-matches",
		Title:       "Dave Meltzer 5-star wrestling matches",
		Description: "Professional wrestling matches rated 5 or more stars by Dave Meltzer.",
		Link:        page,
		Flow: func(p *feed.Poll) ([]feed.Item, error) {
			doc, err := p.HTML(page)
			if err != nil {
				return nil, err
			}
			doc.Find("sup").Remove() // references
			var items []feed.Item
			for _, table := range doc.Find(`:has([id="2020s"]) ~ table`).EachIter() {
				for _, row := range tableRows(table) {
					if row["match"] != "" { // there are other tables below
						items = append(items, matchItem(row, page))
					}
				}
			}
			markCorrections(p, items)
			return some(items)
		},
	}
}

// markCorrections finds the matches that are not new. Editors correct names, events and
// dates, which changes a GUID: about one in five that appear. So a match that appears
// while another one on its date vanishes, or under another date, is the one that vanished.
func markCorrections(p *feed.Poll, items []feed.Item) {
	var gone, listed []string
	p.Recall("listed", &gone)
	for _, item := range items {
		listed = append(listed, item.GUID)
	}
	p.Remember("listed", listed)
	gone = slices.DeleteFunc(gone, func(guid string) bool { return slices.Contains(listed, guid) })
	for i, item := range items {
		if p.Known(item.GUID) {
			continue
		}
		is := strings.SplitN(item.GUID, ":", 3) // meltzer:DATE:MATCH:EVENT
		at := slices.IndexFunc(gone, func(guid string) bool {
			was := strings.SplitN(guid, ":", 3)
			return was[1] == is[1] || was[2] == is[2]
		})
		if at >= 0 {
			gone = slices.Delete(gone, at, at+1)
			items[i].Old = true
		}
	}
}

func matchItem(row map[string]string, page string) feed.Item {
	date, _ := time.Parse("January 2, 2006", row["date"])
	details := []string{row["date"], row["promotion"], row["rating"] + " stars"}
	if row["notes"] != "" {
		details = append(details, row["notes"])
	}
	return feed.Item{
		GUID:  "meltzer:" + date.Format(time.DateOnly) + ":" + slug(row["match"]) + ":" + slug(row["event"]),
		Title: row["match"] + " — " + row["event"],
		Link:  page,
		Body:  feed.Text(strings.Join(details, " · ")),
		Date:  date,
	}
}

// tableRows returns the rows below the header as text by lower-case column name. A cell
// that spans rows counts for each of them.
func tableRows(table *goquery.Selection) (rows []map[string]string) {
	type cell struct {
		text string
		rows int // that it still spans
	}
	var columns []string
	var above []cell
	for _, tr := range table.Find("tr").EachIter() {
		if columns == nil {
			columns = tr.ChildrenFiltered("th").Map(func(_ int, th *goquery.Selection) string { return strings.ToLower(text(th)) })
			above = make([]cell, len(columns))
			continue
		}
		cells := tr.ChildrenFiltered("td")
		row := map[string]string{}
		for i, name := range columns {
			if above[i].rows == 0 && cells.Length() > 0 {
				span, _ := strconv.Atoi(cells.AttrOr("rowspan", "1"))
				above[i] = cell{text(cells.First()), max(span, 1)}
				cells = cells.Slice(1, cells.Length())
			}
			if above[i].rows > 0 {
				above[i].rows--
				row[name] = above[i].text
			}
		}
		rows = append(rows, row)
	}
	return rows
}
