package sources

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/kitevi/rfs/internal/feed"
)

// some is the result of a Flow whose page always lists something: nothing at all means
// that the page has changed.
func some(items []feed.Item) ([]feed.Item, error) {
	if len(items) == 0 {
		return nil, errors.New("the page lists nothing that rfs recognizes")
	}
	return items, nil
}

// onlyLatest marks as old what a Source has long had: everything listed below all that is
// known, and on the first poll everything below the first few.
func onlyLatest(p *feed.Poll, items []feed.Item, few int) {
	end := len(items)
	if p.First {
		end = min(few, end)
	}
	for i, item := range items {
		if p.Known(item.GUID) {
			end = i + 1
		}
	}
	for i := end; i < len(items); i++ {
		items[i].Old = true
	}
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// text is what a page shows for a selection, on one line.
func text(s *goquery.Selection) string { return oneLine(strings.Join(lines(s), " ")) }

// parse reads HTML that is part of something else. Nothing is wrong enough to fail.
func parse(html string) *goquery.Document {
	doc, _ := goquery.NewDocumentFromReader(strings.NewReader(html))
	return doc
}

// lines is what a page shows for a selection, line by line.
func lines(s *goquery.Selection) (found []string) {
	const newline = "\v" // because "\n" is only a space in HTML
	s = s.Clone()
	s.Find("br").ReplaceWithHtml(newline)
	for line := range strings.SplitSeq(s.Text(), newline) {
		found = append(found, oneLine(line))
	}
	return tidy(found)
}

// tidy removes the blank lines at both ends and all but one between two others.
func tidy(lines []string) []string {
	lines = slices.CompactFunc(lines, func(a, b string) bool { return a+b == "" })
	return split(strings.Trim(strings.Join(lines, "\n"), "\n"))
}

func split(text string) []string { return strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") }

var symbols = regexp.MustCompile(`[^\p{L}\p{Nd}]+`)

// letters reduces a name to its letters and digits, to compare it however it is spelled.
func letters(name string) string { return symbols.ReplaceAllString(strings.ToLower(name), "") }

var previewTag = regexp.MustCompile(`(?i)^anteprima\b`)

// titleAlias makes Items of a Source with the same title count as one. A film's preview
// has the title of the film.
func titleAlias(source, title string) string {
	return source + ":title:" + letters(previewTag.ReplaceAllString(title, ""))
}

// slug is a name as part of a GUID.
func slug(name string) string {
	return strings.Trim(symbols.ReplaceAllString(strings.ToLower(name), "-"), "-")
}
