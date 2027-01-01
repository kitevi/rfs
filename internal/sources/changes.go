package sources

import (
	"fmt"
	"html/template"
	"maps"
	"slices"
	"strings"

	"github.com/kitevi/rfs/internal/feed"
)

// part is an anime on a list that has no news of its own. What changes about it is the
// news, so every poll compares the parts with those of the last one.
type part struct {
	ID    string
	Title string
	Link  string
	State map[string][]string // the lines of each section
}

// sections is the order in which a feed shows them.
var sections = []string{"Best", "Alt", "Unmuxed Best", "Notes", "Tags", "Dual Audio", "Incomplete", "Comparisons", "Releases"}

// change is what happened to a part.
type change struct {
	part
	Kind, Image string
	Sections    []sectionChange
}

type sectionChange struct {
	Name           string
	Removed, Added []string
}

// changeBody sets no colors, because the background of a feed reader may be dark.
var changeBody = template.Must(template.New("").Parse(
	`{{with .Image}}<img src="{{.}}" alt="" width="100">{{end}}` +
		`{{range .Sections}}<h3>{{.Name}}</h3><pre style="white-space:pre-wrap">` +
		`{{range .Removed}}<del style="text-decoration:none">- {{.}}</del>{{"\n"}}{{end}}` +
		`{{range .Added}}<ins style="text-decoration:none">+ {{.}}</ins>{{"\n"}}{{end}}</pre>{{end}}`))

// changes returns an Item for every part that is new, gone or different. The first poll
// only remembers the parts. describe may improve the title and add an image.
func changes(p *feed.Poll, source string, parts []part, describe func(*change) error) ([]feed.Item, error) {
	before := map[string]part{}
	first := !p.Recall("parts", &before)
	after := map[string]part{}
	var changed []change
	for _, part := range parts {
		after[part.ID] = part
		old, listed := before[part.ID]
		delete(before, part.ID)
		c := change{part: part, Sections: compare(old.State, part.State)}
		if !listed {
			c.Kind = "Added: "
		}
		if !listed || len(c.Sections) > 0 {
			changed = append(changed, c)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(before)) {
		changed = append(changed, change{part: before[id], Kind: "Removed: ", Sections: compare(before[id].State, nil)})
	}
	if len(after) != len(parts) {
		return nil, fmt.Errorf("%d parts share an ID", len(parts)-len(after))
	}
	p.Remember("parts", after)
	if first {
		return nil, nil
	}
	var items []feed.Item
	for i, c := range changed {
		if i < 50 { // a mass edit would take all day
			if err := describe(&c); err != nil {
				return nil, err
			}
		}
		var body strings.Builder
		if err := changeBody.Execute(&body, c); err != nil {
			return nil, err
		}
		items = append(items, feed.Item{
			GUID:  fmt.Sprintf("%s:%d:%s", source, p.Now.Unix(), c.ID), // a part can change again
			Title: c.Kind + c.Title,
			Link:  c.Link,
			Body:  template.HTML(body.String()),
		})
	}
	return items, nil
}

// compare finds the sections that have lost or gained a line that is not blank.
func compare(before, after map[string][]string) (changed []sectionChange) {
	without := func(lines, others []string) []string {
		return slices.DeleteFunc(slices.Clone(lines), func(line string) bool { return line == "" || slices.Contains(others, line) })
	}
	for _, name := range sections {
		c := sectionChange{name, without(before[name], after[name]), without(after[name], before[name])}
		if len(c.Removed)+len(c.Added) > 0 {
			changed = append(changed, c)
		}
	}
	return changed
}
