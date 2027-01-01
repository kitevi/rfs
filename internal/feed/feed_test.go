package feed

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/PuerkitoBio/goquery"
)

func open(t *testing.T) *Store {
	t.Helper()
	store, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

// source is a Source with this Flow.
func source(flow Flow) Source {
	return Source{ID: "s", Title: "A & B", Description: "Letters", Link: "https://example.com/", Flow: flow}
}

// finds is a Source whose next poll finds these Items.
func finds(items ...Item) Source { return source(func(*Poll) ([]Item, error) { return items, nil }) }

// published is the feed as "title day", newest first.
func published(store *Store) string {
	var items []string
	for _, item := range store.Ledger("s").Items {
		items = append(items, item.Title+" "+item.Date.Format("06-01-02"))
	}
	return strings.Join(items, ", ")
}

func TestPollPublishesEachItemOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) { // its clock starts on 2000-01-01
		store := open(t)
		old := func(day int) time.Time { return time.Date(1999, 12, day, 0, 0, 0, 0, time.UTC) }
		for _, step := range []struct {
			name  string
			found []Item
			want  string
		}{
			{"the first poll keeps the dates and sorts by them",
				[]Item{{GUID: "a", Title: "A", Date: old(1)}, {GUID: "b", Title: "B", Date: old(2)}, {GUID: "x", Title: "X", Old: true}},
				"B 99-12-02, A 99-12-01"},
			{"later ones date what is new themselves",
				[]Item{{GUID: "c", Title: "C", Date: old(3), Aliases: []string{"sea"}}, {GUID: "b", Title: "B2"}, {GUID: "x", Title: "X"}},
				"C 00-01-02, B 99-12-02, A 99-12-01"},
			{"another name of a known item, and one that comes back",
				[]Item{{GUID: "d", Title: "D", Aliases: []string{"sea"}}, {GUID: "a", Title: "A"}},
				"C 00-01-02, B 99-12-02, A 99-12-01"},
			{"the name learned with it",
				[]Item{{GUID: "d", Title: "D"}},
				"C 00-01-02, B 99-12-02, A 99-12-01"},
			{"two names of one item in one poll, and no more items than the feed keeps",
				[]Item{{GUID: "e", Title: "E", Aliases: []string{"ee"}}, {GUID: "ee", Title: "EE"}, {GUID: "f", Title: "F"}},
				"E 00-01-05, F 00-01-05, C 00-01-02, B 99-12-02"},
		} {
			source := finds(step.found...)
			source.Keep = 4
			if err := store.Poll(t.Context(), source, nil); err != nil {
				t.Fatal(err)
			}
			if got := published(store); got != step.want {
				t.Errorf("%s:\n got %s\nwant %s", step.name, got, step.want)
			}
			time.Sleep(24 * time.Hour)
		}
	})
}

func TestAnItemWaitsUntilItCanBePublished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := open(t)
		stuck := Item{GUID: "a", Title: "A", Err: errors.New("no date")}
		for range 3 {
			known := Item{GUID: "bb", Title: "BB", Aliases: []string{"b"}, Err: errors.New("no date")}
			// A page that changes can hide the titles. Then a name made from the title means nothing.
			old, nameless := Item{GUID: "bb", Aliases: []string{"title:"}}, Item{GUID: "n", Aliases: []string{"title:"}}
			if err := store.Poll(t.Context(), finds(stuck, Item{GUID: "b", Title: "B"}, known, old, nameless), nil); err != nil {
				t.Fatal(err)
			}
			time.Sleep(24 * time.Hour)
		}
		if got := published(store); got != "B 00-01-01" {
			t.Errorf("published %s", got)
		}
		store.Poll(t.Context(), source(func(*Poll) ([]Item, error) { return nil, errors.New("HTTP 500") }), nil)
		if got := fmt.Sprint(store.Ledger("s").Problems); got != "map[:{Not read 2000-01-04 00:00:00 +0000 UTC HTTP 500} "+
			"a:{A waits 2000-01-01 00:00:00 +0000 UTC no date} n:{n waits 2000-01-01 00:00:00 +0000 UTC it has no title}]" {
			t.Errorf("problems: %s", got)
		}
		stuck.Err = nil
		store.Poll(t.Context(), finds(stuck), nil)
		if got := published(store); got != "A 00-01-04, B 00-01-01" || len(store.Ledger("s").Problems) != 0 {
			t.Errorf("published %s, problems: %v", got, store.Ledger("s").Problems)
		}
	})
}

func TestAFailedPollKeepsTheFeed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := open(t)
		store.Poll(t.Context(), finds(Item{GUID: "a", Title: "A"}), nil)

		ctx, cancel := context.WithCancel(t.Context())
		if err := store.Poll(ctx, source(func(*Poll) ([]Item, error) { cancel(); return []Item{{GUID: "b"}}, nil }), nil); err == nil {
			t.Error("a cancelled poll succeeded")
		}
		if ledger := store.Ledger("s"); ledger.Known["b"] || len(ledger.Problems) != 0 {
			t.Errorf("a cancelled poll left a trace: %+v", ledger)
		}

		began := time.Now()
		for name, flow := range map[string]Flow{
			"page is gone": func(*Poll) ([]Item, error) { return []Item{{GUID: "b"}}, errors.New("page is gone") },
			"out of range": func(*Poll) ([]Item, error) {
				var none []Item
				return none[1:], nil
			},
			"deadline exceeded": func(p *Poll) ([]Item, error) { <-p.Done(); return []Item{{GUID: "b"}}, nil },
		} {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			if err := store.Poll(ctx, source(flow), nil); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s: %v", name, err)
			}
			if got := published(store); got != "A 00-01-01" {
				t.Errorf("%s: published %s", name, got)
			}
		}
		if got := store.Ledger("s").Problems[""].Since; !got.Equal(began) {
			t.Errorf("failing since %v, want %v", got, began)
		}
		store.Poll(t.Context(), finds(), nil)
		if got := store.Ledger("s").Problems; len(got) != 0 {
			t.Errorf("still failing: %v", got)
		}
	})
}

func TestSourcesArePolledTogether(t *testing.T) {
	store := open(t)
	var started, polls sync.WaitGroup
	started.Add(20)
	for i := range 20 {
		source := source(func(*Poll) ([]Item, error) {
			started.Done()
			started.Wait()
			return []Item{{GUID: "a"}}, nil
		})
		source.ID = fmt.Sprint(i)
		polls.Go(func() {
			if err := store.Poll(t.Context(), source, nil); err != nil {
				t.Error(err)
			}
		})
	}
	polls.Wait()
}

func TestTheLedgerOutlivesTheProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rfs.sqlite")
	for run, want := range []string{"", "0", "1"} {
		store, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		source := source(func(p *Poll) ([]Item, error) {
			var last string
			if p.Recall("run", &last) != (want != "") || last != want || p.First != (run == 0) {
				t.Errorf("run %d recalls %q on first poll %v, want %q", run, last, p.First, want)
			}
			if p.Known("again") != (run > 0) {
				t.Errorf("run %d forgot its item", run)
			}
			p.Remember("run", fmt.Sprint(run))
			return []Item{{GUID: "again", Title: "Again", Body: Text("1 < 2")}}, nil
		})
		if err := store.Poll(t.Context(), source, nil); err != nil {
			t.Fatal(err)
		}
		if items := store.Ledger("s").Items; len(items) != 1 || items[0].Body != "1 &lt; 2" {
			t.Errorf("run %d has %v", run, items)
		}
		store.Close()
	}
}

func TestADamagedLedgerIsReadAsFarAsPossible(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rfs.sqlite")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	store.db.Exec(`INSERT INTO ledgers VALUES ('s', '{"Polled":"2026-12-31T00:00:00Z","Known":["a list"],"Items":[{"GUID":"a","Title":"A"}]}')`)
	store.Close()
	if store, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Poll(t.Context(), finds(Item{GUID: "b", Title: "B"}), nil); err != nil || len(store.Ledger("s").Items) != 2 {
		t.Errorf("%v, %+v", err, store.Ledger("s"))
	}
}

func TestPages(t *testing.T) {
	store := open(t)
	source := finds(
		Item{GUID: "a:1", Title: "<b>Bold</b>", Link: "https://example.com/?a=1&b=2", Body: Text("one & two", "three"), Date: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)},
		Item{GUID: "w", Title: "Late", Err: errors.New("no <date>")})
	store.Poll(t.Context(), source, nil)
	broken := Source{ID: "broken", Title: "Broken", Flow: func(*Poll) ([]Item, error) { return nil, errors.New("HTTP 500") }}
	store.Poll(t.Context(), broken, nil)
	handler := store.Handler([]Source{source, broken}, "1.2.3")
	get := func(path, etag string) *httptest.ResponseRecorder {
		w, r := httptest.NewRecorder(), httptest.NewRequest("GET", path, nil)
		r.Header.Set("If-None-Match", etag)
		handler.ServeHTTP(w, r)
		return w
	}
	for path, parts := range map[string][]string{
		"/": {`<a href="/feeds/s.html">A &amp; B</a>`, "Late waits since", "no &lt;date&gt;", "Not read since", "HTTP 500", "1.2.3"},
		"/feeds/s.html": {`<a href="https://example.com/?a=1&amp;b=2">&lt;b&gt;Bold&lt;/b&gt;</a>`,
			"31 December 2026", "<div>one &amp; two<br>\nthree</div>", "Late waits since"},
		"/feeds/broken.html": {"HTTP 500", "No items yet."},
		"/feeds/s.xml": {"<?xml", `<rss version="2.0"`, "<title>A &amp; B</title>", "<title>&lt;b&gt;Bold&lt;/b&gt;</title>",
			"<link>https://example.com/?a=1&amp;b=2</link>", "<description>one &amp;amp; two&lt;br&gt;&#xA;three</description>",
			`<guid isPermaLink="false">a:1</guid>`, "<pubDate>Thu, 31 Dec 2026 00:00:00 +0000</pubDate>", "<language>en</language>"},
	} {
		w := get(path, "")
		for _, part := range parts {
			if !strings.Contains(w.Body.String(), part) {
				t.Errorf("%s has no %s:\n%s", path, part, w.Body)
			}
		}
		want := "text/html; charset=utf-8"
		if strings.HasSuffix(path, ".xml") {
			want = "application/rss+xml; charset=utf-8"
		}
		if got := w.Header().Get("Content-Type"); got != want {
			t.Errorf("%s is %s", path, got)
		}
		if again := get(path, w.Header().Get("ETag")); again.Code != http.StatusNotModified {
			t.Errorf("%s again: %d", path, again.Code)
		}
	}
	for _, path := range []string{"/feeds/", "/feeds/s", "/feeds/s.json", "/feeds/none.xml", "/other"} {
		if w := get(path, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

func TestPagesAreAccessible(t *testing.T) {
	store := open(t)
	source := finds(Item{GUID: "a", Title: "A & B", Link: "https://example.com/a", Body: template.HTML("<h3>Best</h3>"), Date: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)})
	source.Lang = "it"
	if err := store.Poll(t.Context(), source, nil); err != nil {
		t.Fatal(err)
	}
	handler := store.Handler([]Source{source}, "1.2.3")
	get := func(path string) *goquery.Document {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		doc, err := goquery.NewDocumentFromReader(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	for _, path := range []string{"/", "/feeds/s.html"} {
		doc := get(path)
		if doc.Find("main").Length() != 1 {
			t.Errorf("%s has %d main landmarks, want 1", path, doc.Find("main").Length())
		}
		if doc.Find("main h1").Length() != 1 {
			t.Errorf("%s has no h1 in main", path)
		}
		if doc.Find("ul").Length() == 0 {
			t.Errorf("%s has no list", path)
		}
		doc.Find("ul").Each(func(_ int, ul *goquery.Selection) {
			if role, _ := ul.Attr("role"); role != "list" {
				t.Errorf("%s has a list without role=list", path)
			}
		})
		doc.Find("a").Each(func(_ int, a *goquery.Selection) {
			href, _ := a.Attr("href")
			label, _ := a.Attr("aria-label")
			if strings.HasSuffix(href, ".xml") && (!strings.Contains(label, "RSS") || !strings.Contains(label, "A & B")) {
				t.Errorf("%s RSS link label is %q", path, label)
			}
			if a.Text() == "Source" && (!strings.Contains(label, "Source") || !strings.Contains(label, "A & B")) {
				t.Errorf("%s source link label is %q", path, label)
			}
		})
	}
	var headings []string
	get("/").Find("h1, h2").Each(func(_ int, h *goquery.Selection) { headings = append(headings, goquery.NodeName(h)) })
	if got := strings.Join(headings, " "); got != "h1 h2" {
		t.Errorf("index headings are %q, want h1 h2", got)
	}
	headings = nil
	get("/feeds/s.html").Find("h1, h2, h3").Each(func(_ int, h *goquery.Selection) { headings = append(headings, goquery.NodeName(h)) })
	if got := strings.Join(headings, " "); got != "h1 h2 h3" {
		t.Errorf("feed headings are %q, want h1 h2 h3", got)
	}
	feed := get("/feeds/s.html")
	if feed.Find(`a[href="/"]`).Length() != 1 {
		t.Error("the feed has no link to the index")
	}
	if feed.Find(`li[lang="it"] h2`).Length() != 1 || feed.Find(`li [lang="en"]`).Text() != "31 December 2026" {
		t.Error("the feed does not say that its Item is Italian, and its date English")
	}
	if got := get("/feeds/s.xml").Find("language").Text(); got != "it" {
		t.Errorf("the RSS feed says that its language is %q, want it", got)
	}
}

func TestProblemsThatLastADay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := open(t)
		late := finds(Item{GUID: "w", Title: "Late", Err: errors.New("no date")})
		broken := Source{ID: "broken", Title: "Broken", Link: "https://broken.example/", Flow: func(*Poll) ([]Item, error) { return nil, errors.New("HTTP 500") }}
		problems := store.Problems([]Source{late, broken})
		for hour := range 50 {
			store.Poll(t.Context(), late, nil)
			store.Poll(t.Context(), broken, nil)
			if err := store.Poll(t.Context(), problems, nil); err != nil {
				t.Fatal(err)
			}
			want := ""
			if hour > 24 {
				want = "A & B: Late waits|https://example.com/|Since 1 January 2000 00:00 UTC<br>\nno date\n" +
					"Broken: Not read|https://broken.example/|Since 1 January 2000 00:00 UTC<br>\nHTTP 500\n"
			}
			got := ""
			for _, item := range store.Ledger("rfs").Items {
				got += fmt.Sprintf("%s|%s|%s\n", item.Title, item.Link, item.Body)
			}
			if got != want {
				t.Fatalf("after %d hours: %s\nwant %s", hour, got, want)
			}
			time.Sleep(time.Hour)
		}
	})
}
