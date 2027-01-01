// Package feed publishes what is new at a set of Sources, each as its own feed.
//
// A Source's Flow returns the Items it finds. A poll publishes those that no earlier
// poll knew, and the Source's Ledger records them.
package feed

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// Source is one upstream web resource and the feed made from it.
type Source struct {
	ID          string
	Title       string
	Description string
	Link        string // where people read it
	Lang        string // of its Items, if that is not English
	Keep        int    // how many Items the feed holds; 0 is all of them
	Flow        Flow
}

// Flow reads a Source and returns its Items, newest first. It may return Items that
// earlier polls returned: each is published once.
type Flow func(*Poll) ([]Item, error)

// Item is one entry of a feed.
type Item struct {
	GUID  string
	Title string
	Link  string
	Body  template.HTML `json:",omitempty"`
	Date  time.Time     // the publisher's date; a Source's first poll keeps it, later polls set their own

	Aliases []string `json:"-"` // other names; an Item is known once any of its names is
	Old     bool     `json:"-"` // no news: known from now on, but never published
	Err     error    `json:"-"` // why it cannot be published yet; the next poll tries again
}

// Text is a Body of plain text.
func Text(lines ...string) template.HTML {
	escaped := template.HTMLEscapeString(strings.Join(lines, "\n"))
	return template.HTML(strings.ReplaceAll(escaped, "\n", "<br>\n"))
}

// Getter fetches a page.
type Getter func(ctx context.Context, url string) ([]byte, error)

// Poll is one reading of a Source, as its Flow sees it. It is a context too, cancelled
// when rfs stops.
type Poll struct {
	context.Context
	Now   time.Time
	First bool // no earlier poll succeeded, so nothing is known

	get    Getter
	known  map[string]bool
	memory map[string]json.RawMessage
}

// Get fetches a page.
func (p *Poll) Get(url string) ([]byte, error) { return p.get(p, url) }

// JSON fetches a page and decodes it into v.
func (p *Poll) JSON(url string, v any) error {
	body, err := p.Get(url)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("decode %s: %w", url, err)
	}
	return nil
}

// HTML fetches a page and parses it.
func (p *Poll) HTML(url string) (*goquery.Document, error) {
	body, err := p.Get(url)
	if err != nil {
		return nil, err
	}
	return goquery.NewDocumentFromReader(bytes.NewReader(body))
}

// Known reports whether an earlier poll settled the Item with this name. A Flow asks
// before it reads an Item's own page.
func (p *Poll) Known(name string) bool { return p.known[name] }

// Recall fills v with what the last successful poll remembered under this key. A Flow
// that changes what it remembers changes the key, and starts afresh.
func (p *Poll) Recall(key string, v any) bool {
	raw, ok := p.memory[key]
	return ok && json.Unmarshal(raw, v) == nil
}

// Remember keeps v for the next poll, in place of everything remembered before.
func (p *Poll) Remember(key string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err) // a Flow remembers plain data
	}
	p.memory = map[string]json.RawMessage{key: raw}
}
