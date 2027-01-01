package feed

import (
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
body { font: 16px/1.5 system-ui, sans-serif; max-width: 720px; margin: 2rem auto; padding: 0 1rem; color: #1a1a1a; }
h1 { font-size: 1.5rem; margin: 0; }
a { color: #2a6df4; }
ul { list-style: none; padding: 0; }
li { padding: 0.75rem 0; border-bottom: 1px solid #eee; overflow-wrap: anywhere; }
li > a:first-child { font-weight: 600; }
.meta, footer { color: #666; font-size: 0.9rem; margin: 0.25rem 0; }
.problem { color: #b42318; font-size: 0.9rem; margin: 0.25rem 0; }
</style>
</head>
<body>
<h1>{{.}}</h1>{{end}}

{{define "problems"}}
{{with .Failing}}{{if .Error}}<p class="problem">Not read since {{day .Since}}: {{.Error}}</p>{{end}}{{end}}
{{range .Waiting}}<p class="problem">{{.Title}} waits since {{day .Since}}: {{.Error}}</p>
{{end}}{{end}}

{{define "index"}}{{template "head" "rfs"}}
<p class="meta">Feeds served by rfs.</p>
<ul>
{{range .Feeds}}<li>
<a href="/feeds/{{.ID}}.html">{{.Title}}</a>
<p class="meta">{{.Description}} <a href="/feeds/{{.ID}}.xml">RSS</a></p>
{{template "problems" .}}
</li>
{{end}}</ul>
<footer>{{.Version}}</footer>
</body>
</html>
{{end}}

{{define "feed"}}{{template "head" .Title}}
<p class="meta">{{.Description}} <a href="{{.Link}}">Source</a> · <a href="/feeds/{{.ID}}.xml">RSS</a></p>
{{template "problems" .}}
<ul>
{{range .Items}}<li>
<a href="{{.Link}}">{{.Title}}</a>
<p class="meta">{{day .Date}}</p>
<div>{{.Body}}</div>
</li>
{{else}}<li class="meta">No items yet.</li>
{{end}}</ul>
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
	return feed.ToRss()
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
