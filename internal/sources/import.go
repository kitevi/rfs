package sources

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"regexp"
	"strings"
	"time"

	"github.com/kitevi/rfs/internal/feed"
)

// Import makes Ledgers from the tables that rfs kept before it had them. It can go once
// every server has run a version that has it.
func Import(db *sql.DB) map[string]*feed.Ledger {
	rows, err := db.Query(`
		SELECT source_id,
			json_group_array(json_object('GUID', guid, 'Title', title, 'Link', link, 'Body', description, 'Date', pub_date) ORDER BY pub_date DESC),
			coalesce((SELECT checkpoint FROM announcement_state a WHERE a.source_id = s.source_id), '{}'),
			coalesce((SELECT baseline FROM change_state c WHERE c.source_id = s.source_id), '[]')
		FROM snapshots s
		WHERE source_id NOT IN ('ptg', 'film') OR replies >= 100
		GROUP BY source_id`)
	if err != nil {
		log.Printf("nothing to import: %v", err)
		return nil
	}
	defer rows.Close()
	ledgers := map[string]*feed.Ledger{}
	for rows.Next() {
		var source string
		var items, checkpoint, baseline []byte
		if err := rows.Scan(&source, &items, &checkpoint, &baseline); err != nil {
			log.Printf("import: %v", err)
			continue
		}
		ledger := &feed.Ledger{Polled: time.Now().UTC(), Known: map[string]bool{}}
		parts, err := oldParts(baseline)
		if err := errors.Join(err, json.Unmarshal(items, &ledger.Items), settled(source, checkpoint, ledger.Known)); err != nil {
			log.Printf("import %s: %v", source, err)
			continue
		}
		if parts != nil {
			ledger.Memory = map[string]json.RawMessage{"parts": parts}
		}
		for i, item := range ledger.Items {
			if source != "seadex" && !strings.HasPrefix(source, "mal-stack-") { // theirs was HTML already
				ledger.Items[i].Body = feed.Text(string(item.Body))
			}
			ledger.Known[item.GUID] = true
			ledger.Known[titleAlias(source, item.Title)] = true
		}
		log.Printf("import %s: %d items, %d names", source, len(ledger.Items), len(ledger.Known))
		ledgers[source] = ledger
	}
	return ledgers
}

// oldParts turns the baseline of a Source of changes into what changes remembers.
func oldParts(baseline []byte) (json.RawMessage, error) {
	var old []struct{ GUID, Title, Link, Description string }
	if err := json.Unmarshal(baseline, &old); err != nil || len(old) == 0 {
		return nil, err
	}
	names := strings.NewReplacer(`"UnmuxedBest"`, `"Unmuxed Best"`, `"DualAudio"`, `"Dual Audio"`, `"version":1,"notes"`, `"Notes"`)
	parts := map[string]part{}
	for _, o := range old {
		p := part{ID: o.GUID, Title: o.Title, Link: o.Link}
		if err := json.Unmarshal([]byte(names.Replace(o.Description)), &p.State); err != nil {
			return nil, err
		}
		parts[p.ID] = p
	}
	return json.Marshal(parts)
}

var albumKey = regexp.MustCompile(`^\d+$`)

// settled adds the names that a checkpoint holds besides those of published Items.
func settled(source string, checkpoint []byte, known map[string]bool) error {
	switch source {
	case "visionario":
		var state struct{ Seen []string }
		err := json.Unmarshal(checkpoint, &state)
		for _, id := range state.Seen {
			known["visionario:film:"+id] = true
		}
		return err
	case "citta-fiera":
		var state struct{ Announced []string }
		err := json.Unmarshal(checkpoint, &state)
		for _, id := range state.Announced {
			known["citta-fiera:film:"+id] = true
		}
		return err
	case "acloserlisten":
		var state struct {
			Announced []string            // an album's ID, track:ID, youtube:ID or named:NAME
			Tracks    map[string]string   // the ID of each track that stands for a release
			Names     map[string][]string // of each album
		}
		err := json.Unmarshal(checkpoint, &state)
		for _, key := range state.Announced {
			for _, name := range state.Names[key] {
				known["acloserlisten:named:"+name] = true
			}
			if albumKey.MatchString(key) {
				key = "bandcamp:album:" + key
			}
			known["acloserlisten:"+strings.Replace(key, "track:", "bandcamp:track:", 1)] = true
		}
		for id := range state.Tracks {
			known["acloserlisten:bandcamp:track:"+id] = true
		}
		return err
	}
	return nil
}
