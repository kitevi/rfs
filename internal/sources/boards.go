package sources

import (
	"cmp"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/kitevi/rfs/internal/feed"
)

// general is a thread that a 4chan board keeps reopening under the same name. Each has
// an edition: what the opening post says besides the parts that all of them repeat.
type general struct {
	id, board, name string
	from, to        string // the first and last line of the repeated part, if it is long
}

type thread struct {
	No      int64  `json:"no"`
	Subject string `json:"sub"`
	Comment string `json:"com"`
	Time    int64  `json:"time"`
	Replies int    `json:"replies"`
}

func ptg() feed.Source {
	return general{
		id: "ptg", board: "g", name: "Private Trackers General",
		from: ">Not sure what private trackers are all about?",
		to:   ">If starting out you should interview for RED, rank to Torrent Master, wait on account age, and get invites from there. THAT'S IT THAT IS ALL YOU HAVE TO DO",
	}.source("Private Trackers General")
}

func filmBoard() feed.Source {
	return general{id: "film", board: "tv", name: "Arthouse & Classics"}.source("Arthouse & Classic Cinema")
}

func (g general) source(title string) feed.Source {
	return feed.Source{
		ID:          g.id,
		Title:       title,
		Description: fmt.Sprintf("Latest /%s/ opening posts via the board catalog.", g.id),
		Link:        "https://boards.4chan.org/" + g.board + "/catalog#s=" + g.id,
		Keep:        10,
		Flow: func(p *feed.Poll) ([]feed.Item, error) {
			var pages []struct{ Threads []thread }
			if err := p.JSON("https://a.4cdn.org/"+g.board+"/catalog.json", &pages); err != nil {
				return nil, err
			}
			found := false
			var items []feed.Item
			for _, page := range pages {
				for _, t := range page.Threads {
					if !strings.Contains(strings.ToLower(t.Subject), "/"+g.id+"/") {
						continue
					}
					found = true
					if t.Replies < 100 {
						continue // nothing worth reading yet, or a duplicate that never took off
					}
					items = append(items, g.item(t))
				}
			}
			if !found {
				return nil, fmt.Errorf("the catalog has no /%s/ thread", g.id)
			}
			return items, nil
		},
	}
}

func (g general) item(t thread) feed.Item {
	post := g.own(lines(parse(t.Comment).Selection))
	title := g.strip(html.UnescapeString(t.Subject))
	edition := title
	if letters(title) == "" || letters(title) == letters(g.name) {
		edition = g.edition(post)
		title = strings.TrimSuffix(g.name+" — "+edition, " — ")
	}
	post = slices.DeleteFunc(post, func(line string) bool { // the title says it
		return line != "" && letters(g.strip(line)) == letters(edition)
	})
	return feed.Item{
		GUID:  fmt.Sprintf("%s:%d", g.id, t.No),
		Title: title,
		Link:  fmt.Sprintf("https://boards.4chan.org/%s/thread/%d/", g.board, t.No),
		Body:  feed.Text(tidy(post)...),
		Date:  time.Unix(t.Time, 0).UTC(),
	}
}

var threadLink = regexp.MustCompile(`(?i)^(?:prev|previous|previous thread):.*>>|^(?:>>\d+ *)+$`)

// own leaves out the lines that every thread repeats, and links to other threads.
func (g general) own(post []string) []string {
	from := slices.IndexFunc(post, func(line string) bool { return letters(line) == letters(g.from) })
	to := slices.IndexFunc(post, func(line string) bool { return letters(line) == letters(g.to) })
	if from >= 0 && from < to {
		post = slices.Delete(post, from, to+1)
	}
	return slices.DeleteFunc(post, func(line string) bool {
		return letters(g.strip(line)) == letters(g.name) || threadLink.MatchString(line)
	})
}

// edition is the line that says it is the edition, or else the first one of the poster's own.
func (g general) edition(post []string) string {
	first := ""
	for _, line := range post {
		if strings.HasPrefix(line, ">") {
			break
		}
		if strings.Contains(strings.ToLower(line), "dition") {
			return g.strip(line)
		}
		first = cmp.Or(first, g.strip(line))
	}
	return first
}

// strip removes the general's tag, such as /ptg/.
func (g general) strip(line string) string {
	tag := regexp.MustCompile("(?i)/" + g.id + "/")
	return strings.Trim(tag.ReplaceAllString(line, ""), " -–—\t")
}
