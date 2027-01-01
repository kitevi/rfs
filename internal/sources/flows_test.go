package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kitevi/rfs/internal/feed"
)

// site is the web as a test sees it: pages by address.
type site map[string]string

// reading polls one Source again and again.
type reading struct {
	*testing.T
	store  *feed.Store
	source feed.Source
	asked  []string // the pages that the last poll asked for
}

func read(t *testing.T, source feed.Source) *reading {
	t.Helper()
	store, err := feed.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return &reading{T: t, store: store, source: source}
}

func (r *reading) poll(pages site) error {
	r.asked = nil
	return r.store.Poll(r.Context(), r.source, func(_ context.Context, url string) ([]byte, error) {
		r.asked = append(r.asked, url)
		if page, ok := pages[url]; ok {
			return []byte(page), nil
		}
		return nil, fmt.Errorf("no page at %s", url)
	})
}

// finds polls and checks the titles of what that publishes.
func (r *reading) finds(pages site, want ...string) []feed.Item {
	r.Helper()
	had := len(r.store.Ledger(r.source.ID).Items)
	if err := r.poll(pages); err != nil {
		r.Error(err)
	}
	items := r.store.Ledger(r.source.ID).Items
	items = items[:len(items)-had]
	var got []string
	for _, item := range items {
		got = append(got, item.Title)
	}
	if !slices.Equal(got, want) {
		r.Fatalf("found %q, want %q", got, want)
	}
	return items
}

// waits checks which Items the last poll could not publish.
func (r *reading) waits(want ...string) {
	r.Helper()
	if got := slices.Sorted(maps.Keys(r.store.Ledger(r.source.ID).Problems)); !slices.Equal(got, want) {
		r.Errorf("%q wait, want %q", got, want)
	}
}

// fails polls and checks why that fails.
func (r *reading) fails(pages site, want string) {
	r.Helper()
	if err := r.poll(pages); err == nil || !strings.Contains(err.Error(), want) {
		r.Errorf("%v, want %q", err, want)
	}
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	page, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(page)
}

func asJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func TestSourcesAreComplete(t *testing.T) {
	var ids []string
	for _, s := range List(nil) {
		ids = append(ids, s.ID)
		if s.Title == "" || s.Description == "" || !strings.HasPrefix(s.Link, "https://") {
			t.Errorf("%+v", s)
		}
	}
	// These are part of the addresses that people subscribe to.
	want := "youtube-elisha-long citta-fiera visionario acloserlisten coached-essays seadex meltzer-5-star-matches ptg film one-piece mal-stack-82158 mal-stack-38814"
	if got := strings.Join(ids, " "); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestNoFlowTakesAnEmptyPageForNews(t *testing.T) {
	for _, source := range List(nil) {
		r := read(t, source)
		if err := r.store.Poll(t.Context(), source, func(context.Context, string) ([]byte, error) { return []byte("{}"), nil }); err == nil {
			t.Errorf("%s reads an empty page as %v", source.ID, r.store.Ledger(source.ID))
		}
	}
}

func TestYouTube(t *testing.T) {
	const (
		feedURL = "https://www.youtube.com/feeds/videos.xml?channel_id=UCvF7Ll_WOgQWOw0KZJsVNXQ"
		pageURL = "https://www.youtube.com/channel/UCvF7Ll_WOgQWOw0KZJsVNXQ/videos?hl=en&ucbcb=1"
	)
	atom := func(ids ...string) site {
		page := `<feed xmlns:yt="http://www.youtube.com/xml/schemas/2015" xmlns:media="http://search.yahoo.com/mrss/" xmlns="http://www.w3.org/2005/Atom">`
		for _, id := range ids {
			page += `<entry><yt:videoId>` + id + `</yt:videoId><title>Video ` + id + `</title><published>2026-12-30T23:04:53+00:00</published>
				<media:group><media:title>x</media:title><media:description>About
` + id + `</media:description></media:group></entry>`
		}
		return site{feedURL: page + "</feed>"}
	}
	lockup := func(id, kind, badge string) string {
		return `{"lockupViewModel":{"metadata":{"lockupMetadataViewModel":{"title":{"content":"Video ` + id + `"}}},"contentId":"` + id + `","contentType":"LOCKUP_CONTENT_TYPE_` + kind + `","badge":"` + badge + `"}},`
	}
	r := read(t, youTube(nil))
	g := r.finds(atom("g", "f", "e", "d", "c"), "Video g", "Video f", "Video e")[0]
	if g.GUID != "youtube:video:g" || g.Link != "https://www.youtube.com/watch?v=g" || g.Body != "About<br>\ng" || g.Date.Format(time.DateOnly) != "2026-12-30" {
		t.Errorf("%+v", g)
	}
	r.finds(atom("g", "e", "d", "c", "b")) // f is deleted, so b joins the list
	r.finds(atom("h", "g", "late", "e", "d"), "Video h", "Video late")
	r.finds(site{pageURL: "<script>var ytInitialData = {" + lockup("i", "VIDEO", "") + lockup("p", "PLAYLIST", "") +
		lockup("m", "VIDEO", "BADGE_STYLE_TYPE_MEMBERS_ONLY") + lockup("h", "VIDEO", "") + lockup("a", "VIDEO", "")}, "Video i")
	r.fails(site{pageURL: "<p>Before you continue</p>"}, "no page at "+feedURL+"\nthe page lists nothing")
}

func TestVisionario(t *testing.T) {
	const films = "https://visionario.movie/films/"
	list := func(ids ...string) string {
		page := ""
		for _, id := range ids {
			page += `<article class="films type-films"><a href="` + films + id + `/"><img></a><h2 class="entry-title"><a href="` + films + id + `/">Film ` + strings.TrimRight(id, "-2") + `</a></h2></article>`
		}
		return page
	}
	page := func(badge, start string) string {
		return `<div class="primaVisione">` + badge + `</div><div class="inizio ">` + start + `</div>
			<div class="innerInfo"><strong>MAR</strong></div><div class="innerInfo">05/01/2027</div><div class="innerInfo">Visionario</div>
			<div class="innerInfo">Cinema Centrale</div><div class="innerInfo">Visionario</div>`
	}
	r := read(t, visionario())
	r.finds(site{films: list("a", "b")})
	if len(r.asked) != 1 {
		t.Errorf("read old films: %q", r.asked)
	}
	pages := site{films: list("new", "odd", "gala", "undated", "a-2", "a"),
		films + "new/": page("prima visione", "dal 05 Gen 2027"), films + "odd/": page("visionario", "dal 7 feb 2027"),
		films + "gala/": page("Evento speciale", "dal 05 Gen 2027"), films + "undated/": page("", "prossimamente")}
	film := r.finds(pages, "Film new", "Film odd")[0]
	if film.GUID != "visionario:film:new" || film.Link != films+"new/" || film.Body != "dal 05 Gen 2027, Visionario, Centrale" {
		t.Errorf("%+v", film)
	}
	r.waits("visionario:film:undated") // and a-2 has the title of a film from before
	pages[films+"undated/"] = page("", "dal 05 Gen 2027")
	r.finds(pages, "Film undated")
	r.waits()
	r.finds(pages)
	if len(r.asked) != 1 {
		t.Errorf("read known films again: %q", r.asked)
	}
}

func TestCittaFiera(t *testing.T) {
	const home = "https://www.cine-cittafiera.com/"
	link := func(id int, title string) string {
		return fmt.Sprintf(`<a href='/scheda-film/?id_pro=%[1]d'><img></a><a href='/scheda-film/?id_pro=%[1]d'>%s <span class='properties'>35MM</span></a>
			<a href='/scheda-film/?id_pro=%[1]d'>Scopri di pi&ugrave;</a>`, id, title)
	}
	in := func(days int) time.Time { return time.Now().UTC().AddDate(0, 0, days) }
	film := func(days ...int) string {
		page := "<a href='/'>Home</a><p><strong>Durata: </strong> 01:50 </p><p><strong>Regista: </strong>Timo Tjahjanto </p>"
		for _, n := range days {
			page += "<a href='/scheda-film?d=" + in(n).Format(time.DateOnly) + " 00:00:00&id_pro=1#prog'>x</a>"
		}
		return page
	}
	pages := site{home: "<a href='/'>Home</a>" + link(1, "Uno") + link(2, "Due") + link(3, "Tre") + link(4, "Anteprima - Uno") + link(5, "") + link(2, "Due")}
	for id, page := range []string{1: film(20, 3, 9), 2: film(15), 3: film(), 4: film(1)} {
		pages[fmt.Sprintf("%sscheda-film/?id_pro=%d", home, id)] = page
	}
	r := read(t, cittaFiera())
	uno := r.finds(pages, "Uno")[0]
	if want := fmt.Sprintf("%d %s %d, Timo Tjahjanto, 01:50", in(3).Day(), months[in(3).Month()], in(3).Year()); string(uno.Body) != want {
		t.Errorf("%q, want %q", uno.Body, want)
	}
	r.waits("citta-fiera:film:3")
	if len(r.asked) != 5 {
		t.Errorf("asked for %q", r.asked)
	}
	pages[home+"scheda-film/?id_pro=2"] = film(14) // it comes closer
	r.finds(pages, "Due")
	if len(r.asked) != 3 {
		t.Errorf("read known films again: %q", r.asked)
	}
}

func TestACloserListen(t *testing.T) {
	const (
		post   = "https://public-api.wordpress.com/rest/v1.1/sites/acloserlisten.com/posts/395?fields=ID,content"
		player = "https://bandcamp.com/EmbeddedPlayer/v=2/%s/size=large/artwork=small/"
		about  = "https://www.youtube.com/oembed?format=json&url=https%3A%2F%2Fwww.youtube.com%2Fwatch%3Fv%3D"
	)
	frame := func(src string) string { return `<iframe src="` + src + `"></iframe>` }
	bandcamp := func(what string) string { return frame("//bandcamp.com/EmbeddedPlayer/v=2/" + what + "/size=large/") }
	pages := site{}
	plays := func(what, data string) {
		pages[fmt.Sprintf(player, what)] = `<div data-player-data="` + html.EscapeString(data) + `"></div>`
	}
	plays("album=1", `{"album_id":1,"artist":"Nero's Day At Disneyland","album_title":"Grand Reopening EP"}`)
	plays("track=2", `{"album_id":1,"artist":"Nero's Day At Disneyland","album_title":"Grand Reopening EP","tracks":[{"title":"Song"}]}`)
	plays("track=3", `{"album_id":null,"artist":null,"tracks":[{"title":"Ghost Debt","artist":"Nero & Co"}]}`)
	plays("track=6", `{"artist":"Nobody"}`)
	plays("album=8", `{"album_id":8,"album_title":"Nameless"}`)
	pages[about+"uZf2jkCI6Fo"] = `{"title":"Max Richter - Now We Can Sing - Live","author_name":"MaxRichterVEVO"}`
	pages[about+"aaaaaaaaaaa"] = `{"title":"Hiraeth","author_name":"Caspian"}`
	show := func(content string) site { pages[post] = asJSON(map[string]string{"content": content}); return pages }

	r := read(t, aCloserListen())
	items := r.finds(show(`<p><em>A</em> <em>Closer Listen</em> tends to be positive.</p>
		<p><strong>Rock, Folk &amp; Jazz<br /></strong>
		<strong>Max Richter</strong> returns with <em> </em><em>While the Flood Rages,</em> inspired by the <em>MaddAddam</em> trilogy.
		<strong>Nero&#8217;s Day at Disneyland</strong> offers <em>Grand Reopening</em>.</p><p><strong><em>More next week</em></strong></p>`+
		bandcamp("track=2")+bandcamp("album=1/track=9")+bandcamp("track=3")+bandcamp("track=x")+bandcamp("album=5")+bandcamp("track=6")+bandcamp("album=8")+
		frame("https://www.youtube.com/embed/uZf2jkCI6Fo?version=3&#038;rel=1")+frame("https://evil.example/EmbeddedPlayer/album=6/")),
		"Nero's Day At Disneyland — Grand Reopening EP", "Nero & Co — Ghost Debt", "Max Richter — Now We Can Sing - Live", "Max Richter — While the Flood Rages")
	for i, guid := range []string{"bandcamp:album:1", "bandcamp:track:3", "youtube:uZf2jkCI6Fo", "named:maxrichter:whilethefloodrages"} {
		if items[i].GUID != "acloserlisten:"+guid || items[i].Body != "Genre: Rock, Folk &amp; Jazz" || items[i].Link != r.source.Link {
			t.Errorf("%+v, want %s", items[i], guid)
		}
	}
	r.waits("acloserlisten:bandcamp:album:0", "acloserlisten:bandcamp:album:5", "acloserlisten:bandcamp:album:8")

	// A release is known by its name and by its players, whichever comes first.
	plays("album=4", `{"album_id":4,"artist":"Low","album_title":"(I)"}`)
	plays("album=5", `{"album_id":5,"artist":"Low","album_title":"(II)"}`)
	plays("album=7", `{"album_id":7,"artist":"Max Richter","album_title":"While the Flood Rages [Deluxe]"}`)
	r.finds(show("<strong>Nero & Co</strong> <em>Ghost Debt</em>"+bandcamp("album=7")+bandcamp("track=2")+bandcamp("album=4")+bandcamp("album=5")+
		frame("https://www.youtube-nocookie.com/embed/aaaaaaaaaaa")), "Low — (I)", "Low — (II)", "Caspian — Hiraeth")
	if len(r.asked) != 5 {
		t.Errorf("read a known player again: %q", r.asked)
	}
}

func TestCoached(t *testing.T) {
	const essays = "https://coached.com/essays/"
	const comedians = "the-communication-secrets-comedians-use-that-work-in-any-room"
	page := fixture(t, "essays.html")
	r := read(t, coached())
	if err := r.poll(site{essays: page, essays + comedians + "/": `<meta property="article:published_time" content="2026-09-02T10:00:00Z">`}); err != nil {
		t.Fatal(err)
	}
	items := r.store.Ledger("coached-essays").Items
	if len(items) < 40 || len(r.asked) != 1+len(items) {
		t.Fatalf("%d essays, asked for %d pages", len(items), len(r.asked))
	}
	if last := items[len(items)-1]; last.GUID != "coached:essay:"+comedians || last.Link != essays+comedians+"/" || last.Date.Format(time.DateOnly) != "2026-09-02" {
		t.Errorf("%+v", last)
	}
	page = strings.ReplaceAll(page, comedians, "the-same-at-another-address")
	page = strings.Replace(page, "All essays</h2>", `All essays</h2><a href="/essays/brand-new/">Brand new</a>`, 1)
	r.finds(site{essays: page}, "Brand new")
}

func TestSeaDex(t *testing.T) {
	type object = map[string]any
	torrent := func(id, group string, best any) object {
		return object{"id": id, "releaseGroup": group, "isBest": best, "tags": []string{"HDR"}, "dualAudio": group == "KH", "tracker": "Nyaa", "url": "https://nyaa.si/" + id}
	}
	entry := func(id int, notes, best, comparison string, torrents ...object) object {
		return object{"alID": id, "notes": notes, "theoreticalBest": best, "incomplete": best != "", "comparison": comparison,
			"trs": make([]string, len(torrents)), "expand": object{"trs": torrents}}
	}
	records := func(total int, pages ...[]object) site {
		web := site{}
		for i, items := range pages {
			web[fmt.Sprintf("https://seadex.moe/api/collections/entries/records?perPage=500&sort=id&expand=trs&fields=alID,notes,theoreticalBest,incomplete,comparison,trs,"+
				"expand.trs.id,expand.trs.releaseGroup,expand.trs.isBest,expand.trs.tags,expand.trs.dualAudio,expand.trs.url,expand.trs.tracker&page=%d", i+1)] =
				asJSON(object{"totalPages": len(pages), "totalItems": total, "items": items})
		}
		return web
	}
	r := read(t, seaDex())
	moxie, old := torrent("x", "Moxie", true), torrent("w", "Old", false)
	r.finds(records(2, []object{entry(1, "first\r\nsame", "", "https://b/,https://a/", moxie, old)}, []object{entry(2, "", "", "")}))
	r.finds(records(2, []object{entry(2, "", "", "")}, []object{entry(1, "first\nsame", "", "https://a/,https://b/", old, moxie)})) // no news

	pages := records(2, []object{entry(1, "first\n\nnew", "Moxie + <KH>", "https://a/", torrent("x", "Moxie", false), old, torrent("y", "KH", true), torrent("z", "KH", true)), entry(3, "", "", "")})
	names := "https://seadex.moe/api/collections/anilist/records?fields=title_english,title_userPreferred,coverImage_medium&filter=alID%3D"
	pages[names+"1"] = `{"items":[{"title_english":"Slime","title_userPreferred":"Tensei","coverImage_medium":"https://img/1.jpg"}]}`
	pages[names+"3"] = `{"items":[{"title_userPreferred":"Hyouka"}]}`
	r.fails(pages, "no page at "+names+"2")
	pages[names+"2"] = `{"items":[]}`
	slime := r.finds(pages, "Slime", "Added: Hyouka", "Removed: AniList 2")[0]
	const want = `Best
- Moxie
+ KH
Alt
+ Moxie
Unmuxed Best
+ Moxie + <KH>
Notes
- same
+ new
Tags
+ KH: HDR
Dual Audio
+ KH
Incomplete
+ Yes
Comparisons
- https://b/
Releases
- Best: Moxie [x] Nyaa https://nyaa.si/x
+ Alt: Moxie [x] Nyaa https://nyaa.si/x
+ Best: KH [y] Nyaa https://nyaa.si/y
+ Best: KH [z] Nyaa https://nyaa.si/z
`
	if got := plain(slime.Body); got != want || !strings.HasPrefix(string(slime.Body), `<img src="https://img/1.jpg" alt="" width="100"><h3>`) || slime.Link != "https://seadex.moe/1/" {
		t.Errorf("%+v\n got %s\nwant %s", slime, got, want)
	}
	r.finds(pages)
	shrinking := records(2, []object{entry(1, "", "", "")}, []object{entry(2, "", "", "")})
	for url, page := range shrinking {
		if strings.HasSuffix(url, "page=1") {
			shrinking[url] = strings.Replace(page, `"totalItems":2`, `"totalItems":3`, 1)
		}
	}
	r.fails(shrinking, "read 2 of 3 entries")
	r.fails(records(2, []object{entry(1, "", "", ""), entry(1, "", "", "")}), "share an ID")
	r.fails(records(1, []object{entry(1, "", "", "", torrent("x", "Moxie", nil))}), "no rank")
	r.fails(records(1, []object{entry(1, "", "", "", torrent("x", "", true))}), "no group")
	r.fails(records(1, []object{{"alID": 1, "trs": []string{"x"}}}), "lacks some")
	r.fails(records(1, []object{{"alID": 1}}), "lacks some")
}

// plain is what changed without the markup.
func plain(body template.HTML) string {
	return html.UnescapeString(regexp.MustCompile("<[^>]*>").ReplaceAllString(strings.ReplaceAll(string(body), "</h3>", "\n"), ""))
}

func TestMALStack(t *testing.T) {
	const stack = "https://myanimelist.net/stacks/82158"
	card := func(id int, title, notes string) string {
		return fmt.Sprintf(`<div class="seasonal-anime js-seasonal-anime"><h2><a href="https://myanimelist.net/anime/%d/X" class="link-title">%s</a></h2><div class="intro"> %s </div></div>`, id, title, notes)
	}
	page := func(says int, cards ...string) site {
		return site{stack: fmt.Sprintf(`<meta property="og:description" content="My top 10 Entries - MyAnimeList - Interest Stacks - %d Entries, 471 Restacks">
			<div class="content-left stacks-detail"><div class="list-anime-list">%s</div></div>`, says, strings.Join(cards, ""))}
	}
	r := read(t, malStack("82158", "Shows"))
	r.finds(page(2, card(1, "Agami", "Old notes."), card(2, "Sekiro", "")))
	r.finds(page(2, card(2, "Sekiro: No Defeat", ""), card(1, "Agami", "Old\n notes."))) // no news
	agami := r.finds(page(2, card(1, "Agami", "Old notes.<br />\n<br />\n See <a href=\"https://x.example/\">this</a>."), card(3, "Hyouka", "")),
		"Agami", "Added: Hyouka", "Removed: Sekiro: No Defeat")[0]
	if want := `<h3>Notes</h3><pre style="white-space:pre-wrap"><ins style="text-decoration:none">+ See this (https://x.example/).</ins>
</pre>`; string(agami.Body) != want || agami.Link != "https://myanimelist.net/anime/1" || !regexp.MustCompile(`^mal-stack-82158:\d{10}:1$`).MatchString(agami.GUID) {
		t.Errorf("%+v", agami)
	}
	if hyouka := r.store.Ledger(r.source.ID).Items[1]; hyouka.Body != "" {
		t.Errorf("%+v", hyouka)
	}
	r.fails(page(3, card(1, "Agami", ""), card(3, "Hyouka", "")), "found 2 anime")
	for _, part := range []string{"/anime/", "intro"} {
		r.fails(site{stack: strings.ReplaceAll(page(1, card(1, "Agami", ""))[stack], part, "x")}, `cannot read the card of "Agami"`)
	}
}

func TestMeltzer(t *testing.T) {
	const address = "https://en.wikipedia.org/wiki/List_of_professional_wrestling_matches_rated_5_or_more_stars_by_Dave_Meltzer"
	r := read(t, meltzer())
	if err := r.poll(site{address: fixture(t, "2020s.html")}); err != nil {
		t.Fatal(err)
	}
	items := r.store.Ledger(r.source.ID).Items
	if got := asJSON(items[len(items)-1]); got != `{"GUID":"meltzer:2020-01-04:kazuchika-okada-vs-kota-ibushi:wrestle-kingdom-14-night-1",`+
		`"Title":"Kazuchika Okada vs. Kota Ibushi — Wrestle Kingdom 14 Night 1","Link":"`+address+`",`+
		`"Body":"January 4, 2020 · NJPW · 5.5 stars · for the IWGP Heavyweight Championship","Date":"2020-01-04T00:00:00Z"}` {
		t.Error(got)
	}

	row := func(cells ...string) string { return "<tr><td>" + strings.Join(cells, "</td><td>") + "</td></tr>" }
	table := func(rows ...string) site {
		return site{address: `<div><h3 id="2010s">2010s</h3></div><table><tr><th>Date</th><th>Match</th></tr>` + row("May 1, 2015", "Old") + "</table>" +
			`<div><h3 id="2020s">2020s</h3><span>[edit]</span></div><table><tr><th>Date</th><th>Match</th><th>Event</th><th>Promotion</th><th>Rating<sup>[1]</sup></th></tr>` +
			strings.Join(rows, "") + "</table><table><tr><th>Wrestler</th></tr>" + row("Kenny Omega") + "</table>"}
	}
	match := func(day int, names, event string) string {
		return row(fmt.Sprintf("June %d, 2026", day), names, event, "AEW", "5")
	}
	r = read(t, meltzer())
	if first := r.finds(table(match(1, "A vs. B!", "Show")), "A vs. B! — Show")[0]; first.GUID != "meltzer:2026-06-01:a-vs-b:show" {
		t.Errorf("%+v", first)
	}
	items = r.finds(table(match(1, "A vs. B!", "Show"),
		`<tr><td rowspan="2">June 5, 2026</td><td>C<br>and D vs. E</td><td rowspan="2"><a>Big</a> Show<sup>[2]</sup></td><td>CMLL</td><td>5.25</td></tr>`, row("F vs. G")),
		"C and D vs. E — Big Show", "F vs. G — Big Show")
	if items[0].GUID != "meltzer:2026-06-05:c-and-d-vs-e:big-show" || items[0].Body != "June 5, 2026 · CMLL · 5.25 stars" || items[1].Body != "June 5, 2026 ·  ·  stars" {
		t.Errorf("%+v", items)
	}
	for _, step := range []struct{ name, rows, want string }{
		{"a name is corrected, and there is a new match",
			match(9, "H vs. I", "Show") + match(1, "A vs. Bee", "Show") + match(5, "C and D vs. E", "Big Show") + match(5, "F vs. G", "Big Show"), "H vs. I — Show"},
		{"an event is corrected, and there is a new match on the same date as a known one",
			match(9, "H vs. I", "Show") + match(1, "J vs. K", "Show") + match(1, "A vs. Bee", "Show") + match(5, "C and D vs. E", "Big Show") + match(5, "F vs. G", "Bigger Show"), "J vs. K — Show"},
		{"a date is corrected, and another name besides a new match",
			match(9, "H vs. I", "Show") + match(1, "J vs. K", "Show") + match(1, "A vs. Bee", "Show") + match(6, "C and D vs. E", "Big Show") + match(5, "Eff vs. G", "Bigger Show") + match(5, "L vs. M", "Bigger Show"), "L vs. M — Bigger Show"},
	} {
		if items := r.finds(table(step.rows), step.want); items == nil {
			t.Error(step.name)
		}
	}
}

func TestBoards(t *testing.T) {
	const standing = `<span class="quote">&gt;Not sure what private trackers are all about?</span><br>A private tracker is an invite-only torrent website.<br>` +
		`<span class="quote">&gt;If starting out you should interview for RED, rank to Torrent Master, wait on account age, and get invites from there. THAT&#039;S IT THAT IS ALL YOU HAVE TO DO.</span>`
	post := func(no string) string {
		return `<a href="/g/thread/1#p` + no + `" class="quotelink">&gt;&gt;` + no + `</a>`
	}
	for _, test := range []struct {
		source                        feed.Source
		subject, comment, title, body string
	}{
		{ptg(), "/ptg/ - Private Trackers General", "Talia edition<br><br>" + standing + "<br><br>NEWS<br>" + post("12") + " oldtoons is a honeypot<br>" + post("13") + " " + post("14") + "<br><br>Previous thread: " + post("1"),
			"Private Trackers General — Talia edition", "NEWS<br>\n&gt;&gt;12 oldtoons is a honeypot"},
		{ptg(), "/ptg/ - Private Trackers General", standing, "Private Trackers General", ""},
		{ptg(), "/PTG/", "/ptg/ - Private Trackers General<br><br>" + standing + "<br>&gt;inb4 lock<br><br>&gt;yes", "Private Trackers General", "&gt;inb4 lock<br>\n<br>\n&gt;yes"},
		{ptg(), "/ptg/", "RED edition<br>" + standing[strings.Index(standing, "<br>")+4:], "Private Trackers General — RED edition",
			"A private tracker is an invite-only torrent website.<br>\n&gt;If starting out you should interview for RED, rank to Torrent Master, wait on account age, and get invites from there. THAT&#39;S IT THAT IS ALL YOU HAVE TO DO."},
		{filmBoard(), "/film/", "Thread for the discussion of classic cinema.<br><br>Don Carlo edition<br>&gt;QotD", "Arthouse & Classics — Don Carlo edition", "Thread for the discussion of classic cinema.<br>\n<br>\n&gt;QotD"},
		{ptg(), "/ptg/ - Private Trackers General - TORRENT IS KILL EDITION", "Cut<wbr>_me<br>&gt;Not sure what private trackers are all about?<br>A shorter block",
			"Private Trackers General - TORRENT IS KILL EDITION", "Cut_me<br>\n&gt;Not sure what private trackers are all about?<br>\nA shorter block"},
		{filmBoard(), "/film/", "Arthouse &amp; Classics<br><br>Guiltydition<br><br>&gt;QotD<br>Favourite?<br><br>Prev: " + post("2"), "Arthouse & Classics — Guiltydition", "&gt;QotD<br>\nFavourite?"},
		{filmBoard(), "/film/ - Arthouse &amp; Classics", "No edition today", "Arthouse & Classics — No edition today", ""},
		{filmBoard(), "/film/ - Cats &amp; Dogs", "Stagedition", "Cats & Dogs", "Stagedition"},
	} {
		board := map[string]string{"ptg": "g", "film": "tv"}[test.source.ID]
		catalog := func(replies int) site {
			return site{"https://a.4cdn.org/" + board + "/catalog.json": asJSON([]any{map[string]any{"threads": []any{
				map[string]any{"no": 1, "com": "a sticky"}, map[string]any{"no": 2, "sub": "/lmg/", "replies": 300}, map[string]any{"no": 7, "sub": test.subject, "com": test.comment, "time": 1788463410, "replies": replies}}}})}
		}
		r := read(t, test.source)
		r.finds(catalog(99))
		item := r.finds(catalog(100), test.title)[0]
		if string(item.Body) != test.body || item.GUID != test.source.ID+":7" || item.Link != "https://boards.4chan.org/"+board+"/thread/7/" {
			t.Errorf("%+v, want %s", item, test.body)
		}
		r.fails(site{"https://a.4cdn.org/" + board + "/catalog.json": "[]"}, "no /"+test.source.ID+"/ thread")
	}
}

func TestOnePiece(t *testing.T) {
	const address = "https://tcbonepiecechapters.com/mangas/5/one-piece"
	chapter := func(id int, name, title string) string {
		return fmt.Sprintf(`<a href="/chapters/%d/one-piece-chapter-%s"><div>One Piece Chapter %[2]s</div><div>%[3]s</div></a>`, id, name, title)
	}
	old := chapter(8005, "1193", "Heroic Steps") + chapter(8002, "1192", "") + `<a href="/chapters/1514/one-piece-nami-vs-kalifa-by-boichi-chapter-1-review-1686758179">x</a>`
	r := read(t, onePiece())
	item := r.finds(site{address: old}, "One Piece Chapter 1193 — Heroic Steps")[0]
	if item.GUID != "one-piece:chapter:1193" || item.Link != "https://tcbonepiecechapters.com/chapters/8005/one-piece-chapter-1193" {
		t.Errorf("%+v", item)
	}
	r.finds(site{address: chapter(9, "1194", "") + chapter(8, "1193-review-2", "") + old}, "One Piece Chapter 1194")
}
