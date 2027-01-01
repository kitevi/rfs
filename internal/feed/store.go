package feed

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

// Ledger is all that rfs knows about one Source.
type Ledger struct {
	Polled  time.Time                  // the last poll that succeeded
	Failing Problem                    // why polls have failed since; none if it has no Error
	Items   []Item                     // the feed, newest first
	Known   map[string]bool            // every name of every settled Item
	Waiting map[string]Problem         // Items that cannot be published yet, by GUID
	Memory  map[string]json.RawMessage // what the Flow remembers
}

// Problem is something that keeps failing.
type Problem struct {
	Title string `json:",omitempty"` // of the Item
	Since time.Time
	Error string
}

// still is a Problem that keeps the time it began, if it was there before.
func still(before Problem, now time.Time, title string, err error) Problem {
	if before.Since.IsZero() {
		before.Since = now
	}
	return Problem{title, before.Since, err.Error()}
}

// Store holds the Ledgers: in memory for readers, in SQLite for the next start.
type Store struct {
	db      *sql.DB
	mu      sync.RWMutex
	ledgers map[string]*Ledger // replaced by each poll, never changed in place
}

// Open opens the database at path, or a throwaway one for ":memory:". If it has no
// Ledgers yet, it starts with those that seed makes from whatever else is in it.
func Open(path string, seed func(*sql.DB) map[string]*Ledger) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite has one writer, and ":memory:" is a new database for each connection
	s := &Store{db: db}
	var ledgers []byte
	err = db.QueryRow(`
		CREATE TABLE IF NOT EXISTS ledgers (source TEXT PRIMARY KEY, ledger TEXT NOT NULL);
		SELECT json_group_object(source, json(ledger)) FROM ledgers`).Scan(&ledgers)
	if err == nil {
		if err := json.Unmarshal(ledgers, &s.ledgers); err != nil {
			log.Printf("ledgers: %v", err) // the rest is read, and nobody restarts an rfs that gives up
		}
	}
	if err == nil && len(s.ledgers) == 0 && seed != nil {
		for source, ledger := range seed(db) {
			err = errors.Join(err, s.save(source, ledger))
		}
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Ledger returns what is known about a Source. It must not be changed.
func (s *Store) Ledger(source string) *Ledger {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if ledger, ok := s.ledgers[source]; ok {
		return ledger
	}
	return &Ledger{}
}

func (s *Store) save(source string, ledger *Ledger) error {
	raw, err := json.Marshal(ledger)
	if err != nil {
		return err
	}
	if _, err := s.db.Exec("REPLACE INTO ledgers (source, ledger) VALUES (?, ?)", source, string(raw)); err != nil {
		return fmt.Errorf("save the ledger: %w", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ledgers[source] = ledger
	return nil
}

// Poll reads a Source and publishes what is new. A poll that fails leaves the feed as
// it was; one that is cancelled leaves no trace, and the next start repeats it.
func (s *Store) Poll(ctx context.Context, source Source, get Getter) error {
	old := s.Ledger(source.ID)
	now := time.Now().UTC().Truncate(time.Second)
	p := &Poll{Context: ctx, Now: now, First: old.Polled.IsZero(), get: get, known: map[string]bool{}, memory: old.Memory}
	maps.Copy(p.known, old.Known)
	items, err := run(source.Flow, p)
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	}
	if err = errors.Join(ctx.Err(), err); err != nil {
		failed := *old
		failed.Failing = still(old.Failing, now, "", err)
		return errors.Join(err, s.save(source.ID, &failed))
	}

	ledger := &Ledger{Polled: now, Known: p.known, Waiting: map[string]Problem{}, Memory: p.memory}
	for _, item := range items {
		names := append([]string{item.GUID}, item.Aliases...)
		if item.Title == "" { // the page has changed, and an Alias made from the title says nothing
			names, item.Err = names[:1], cmp.Or(item.Err, errors.New("it has no title"))
		}
		known := slices.ContainsFunc(names, p.Known)
		if item.Err != nil && !known {
			log.Printf("%s: %s waits: %v", source.ID, item.GUID, item.Err)
			ledger.Waiting[item.GUID] = still(old.Waiting[item.GUID], now, cmp.Or(item.Title, item.GUID), item.Err)
			continue
		}
		for _, name := range names {
			ledger.Known[name] = true
		}
		if known || item.Old {
			continue
		}
		if !p.First || item.Date.IsZero() {
			item.Date = now
		}
		log.Printf("%s: new: %s", source.ID, item.Title)
		ledger.Items = append(ledger.Items, item)
	}
	slices.SortStableFunc(ledger.Items, func(a, b Item) int { return b.Date.Compare(a.Date) })
	ledger.Items = append(ledger.Items, old.Items...)
	if source.Keep > 0 {
		ledger.Items = ledger.Items[:min(source.Keep, len(ledger.Items))]
	}
	return s.save(source.ID, ledger)
}

// run keeps a Flow that panics on an unexpected page from ending the whole program.
func run(flow Flow, p *Poll) (items []Item, err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("panic: %v\n%s", r, debug.Stack())
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return flow(p)
}
