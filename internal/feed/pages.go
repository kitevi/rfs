package feed

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/feeds"
)

// view is a Source with its Ledger, for the page templates.
type view struct {
	Source
	*Ledger
}

var pages = template.Must(template.New("").Funcs(template.FuncMap{
	"day": func(t time.Time) string { return t.UTC().Format("2 January 2006") },
}).Parse(`
{{define "head"}}<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.}}</title>
<style>
body { font: 1rem/1.5 system-ui, sans-serif; max-width: 45rem; margin: 2rem auto; padding: 0 1rem; color: #1a1a1a; background: #fff; overflow-wrap: anywhere; }
h1 { font-size: 1.5rem; margin: 0; }
h2, h3 { font-size: 1rem; font-weight: 600; margin: 0; }
pre { font: inherit; }
del { color: #b42318; }
ins { color: #067647; }
a { color: #1a56db; display: inline-block; min-width: 24px; min-height: 24px; }
a:focus-visible { outline: 3px solid #1a56db; outline-offset: 2px; }
ul { list-style: none; padding: 0; }
li { padding: 0.75rem 0; border-bottom: 1px solid #eee; }
.meta, footer { color: #666; font-size: 0.9rem; margin: 0.25rem 0; }
.problem { color: #b42318; font-size: 0.9rem; margin: 0.25rem 0; white-space: pre-line; }
</style>
</head>
<body>
<main>
<h1>{{.}}</h1>{{end}}

{{define "problems"}}
{{range .Problems}}<p class="problem">{{.What}} since {{day .Since}}: {{.Error}}</p>
{{end}}{{end}}

{{define "index"}}{{template "head" "Feeds served by rfs"}}
<ul role="list">
{{range .Feeds}}<li>
<h2><a href="/feeds/{{.ID}}.html">{{.Title}}</a></h2>
<p class="meta">{{.Description}} <a href="/feeds/{{.ID}}.xml" aria-label="RSS feed for {{.Title}}">RSS</a></p>
{{template "problems" .}}
</li>
{{end}}</ul>
</main>
<footer>Version {{.Version}}</footer>
</body>
</html>
{{end}}

{{define "feed"}}{{template "head" .Title}}
<p class="meta">{{.Description}} <a href="{{.Link}}" aria-label="Source page for {{.Title}}">Source</a> · <a href="/feeds/{{.ID}}.xml" aria-label="RSS feed for {{.Title}}">RSS</a> · <a href="/">All feeds</a></p>
{{template "problems" .}}
<ul role="list">
{{range .Items}}<li lang="{{or $.Lang "en"}}">
<h2><a href="{{.Link}}">{{.Title}}</a></h2>
<p class="meta" lang="en">{{day .Date}}</p>
<div>{{.Body}}</div>
</li>
{{else}}<li class="meta">No items yet.</li>
{{end}}</ul>
</main>
</body>
</html>
{{end}}`))

// Handler serves an index of the Sources, and each feed as /feeds/ID.xml and /feeds/ID.html.
func (s *Store) Handler(sources []Source, version string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		var feeds []view
		for _, source := range sources {
			feeds = append(feeds, view{source, s.Ledger(source.ID)})
		}
		replyHTML(w, r, "index", map[string]any{"Feeds": feeds, "Version": version})
	})
	for _, source := range sources {
		mux.HandleFunc("GET /feeds/"+source.ID+".html", func(w http.ResponseWriter, r *http.Request) {
			replyHTML(w, r, "feed", view{source, s.Ledger(source.ID)})
		})
		mux.HandleFunc("GET /feeds/"+source.ID+".xml", func(w http.ResponseWriter, r *http.Request) {
			body, err := rss(view{source, s.Ledger(source.ID)})
			reply(w, r, "application/rss+xml; charset=utf-8", body, err)
		})
	}
	return mux
}

func rss(v view) (string, error) {
	feed := feeds.Feed{Title: v.Title, Link: &feeds.Link{Href: v.Link}, Description: v.Description}
	for _, item := range v.Items {
		feed.Add(&feeds.Item{
			Id: item.GUID, IsPermaLink: "false", Created: item.Date,
			Title: item.Title, Link: &feeds.Link{Href: item.Link}, Description: string(item.Body),
		})
	}
	channel := (&feeds.Rss{Feed: &feed}).RssFeed()
	channel.Language = cmp.Or(v.Lang, "en")
	return feeds.ToXML(channel)
}

func replyHTML(w http.ResponseWriter, r *http.Request, template string, data any) {
	var page strings.Builder
	err := pages.ExecuteTemplate(&page, template, data)
	reply(w, r, "text/html; charset=utf-8", page.String(), err)
}

// reply sends a page with an ETag, so a reader that has it already gets a 304.
func reply(w http.ResponseWriter, r *http.Request, contentType, body string, err error) {
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("ETag", fmt.Sprintf("\"%x\"", sha256.Sum256([]byte(body))))
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(body))
}
