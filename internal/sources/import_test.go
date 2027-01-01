package sources

import (
	"database/sql"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestImport(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if ledgers := Import(db); ledgers != nil {
		t.Errorf("a new database holds %v", ledgers)
	}
	if _, err := db.Exec(`
		CREATE TABLE snapshots (source_id, guid, title, link, description, pub_date, replies);
		CREATE TABLE announcement_state (source_id, checkpoint BLOB);
		CREATE TABLE change_state (source_id, baseline BLOB);
		INSERT INTO snapshots VALUES
			('visionario', 'visionario:film:coward', 'Coward', 'https://v/coward/', 'dal 05 Gen 2027', '2026-12-01T00:00:00Z', 0),
			('visionario', 'visionario:film:hope', 'Hope', 'https://v/hope/', 'a < b' || char(10) || 'c', '2026-12-02T00:00:00.5Z', 0),
			('citta-fiera', 'citta-fiera:film:1', 'Uno', '', '', '2026-12-01T00:00:00Z', 0),
			('acloserlisten', 'acloserlisten:bandcamp:album:1', 'A — B', '', '', '2026-12-01T00:00:00Z', 0),
			('ptg', 'ptg:1', 'Busy', '', '', '2026-12-01T00:00:00Z', 100), ('ptg', 'ptg:2', 'Dead', '', '', '2026-12-01T00:00:00Z', 99),
			('seadex', 'seadex:5:1', 'Slime', '', '<h3>Best</h3>', '2026-12-01T00:00:00Z', 0),
			('mal-stack-82158', 'mal-stack-82158:5:1', 'Agami', '', '<p>Notes</p>', '2026-12-01T00:00:00Z', 0),
			('one-piece', 'one-piece:chapter:1', 'Undated', '', '', '', 0);
		INSERT INTO announcement_state VALUES
			('visionario', '{"version":1,"seen":["coward","before"]}'), ('citta-fiera', '{"version":1,"announced":["1","2"],"held":{"3":"2027-06-01"}}'),
			('acloserlisten', '{"version":1,"announced":["1","track:2","youtube:x","named:a:b"],"tracks":{"2":"track:2","3":"1"},"names":{"1":["a:b","a:bep"]}}');
		INSERT INTO change_state VALUES
			('seadex', '[{"GUID":"1","Title":"AniList 1","Link":"l","Description":"{\"Best\":[\"Moxie\"],\"UnmuxedBest\":null,\"DualAudio\":[\"KH\"]}"}]'),
			('mal-stack-82158', '[{"GUID":"1","Title":"Agami","Link":"l","Description":"{\"version\":1,\"notes\":[\"Old.\"]}"}]')`); err != nil {
		t.Fatal(err)
	}
	ledgers := Import(db)
	for source, want := range map[string]string{
		"visionario":      "visionario:film:before visionario:film:coward visionario:film:hope visionario:title:coward visionario:title:hope",
		"citta-fiera":     "citta-fiera:film:1 citta-fiera:film:2 citta-fiera:title:uno",
		"acloserlisten":   "acloserlisten:bandcamp:album:1 acloserlisten:bandcamp:track:2 acloserlisten:bandcamp:track:3 acloserlisten:named:a:b acloserlisten:named:a:bep acloserlisten:title:ab acloserlisten:youtube:x",
		"ptg":             "ptg:1 ptg:title:busy",
		"seadex":          "seadex:5:1 seadex:title:slime",
		"mal-stack-82158": "mal-stack-82158:5:1 mal-stack-82158:title:agami",
	} {
		if got := strings.Join(slices.Sorted(maps.Keys(ledgers[source].Known)), " "); got != want || ledgers[source].Polled.IsZero() {
			t.Errorf("%s knows %s\nwant %s", source, got, want)
		}
	}
	if ledgers["one-piece"] != nil {
		t.Error("a Source with an unreadable date was imported")
	}
	if items := ledgers["visionario"].Items; items[0].Title != "Hope" || items[0].Body != "a &lt; b<br>\nc" || items[0].Date.Day() != 2 || items[1].Link != "https://v/coward/" {
		t.Errorf("%+v", items)
	}
	if body := ledgers["seadex"].Items[0].Body; body != "<h3>Best</h3>" {
		t.Error(body)
	}
	for source, want := range map[string]string{
		"seadex":          `{"1":{"ID":"1","Title":"AniList 1","Link":"l","State":{"Best":["Moxie"],"Dual Audio":["KH"],"Unmuxed Best":null}}}`,
		"mal-stack-82158": `{"1":{"ID":"1","Title":"Agami","Link":"l","State":{"Notes":["Old."]}}}`,
	} {
		if got := string(ledgers[source].Memory["parts"]); got != want {
			t.Errorf("%s remembers %s", source, got)
		}
	}
}
