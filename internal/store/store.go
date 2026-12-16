// Package store keeps the plugin's own state in a SQLite file of its own: the
// subjects of the events the work list has read, and the names of the AInsel
// groups the plugin observes. It is the plugin's only database: work data is
// read from AInsel each time it is shown, and the one thing that has to outlive
// a pod restart is what an admin configured.
//
// Nothing here holds a secret.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/forge"

	// The pure-Go SQLite driver; the plugin image is distroless with CGO off.
	_ "modernc.org/sqlite"
)

// dbFileName is the SQLite file inside the directory given to Open. The chart
// mounts a volume at that directory, which is what makes the store survive.
const dbFileName = "forgejo.db"

// schema is the whole database: one row per event the work list has ever asked
// about, holding the subject derived from it; and one row per observed AInsel
// group name. Every table is created IF NOT EXISTS, so opening a database that
// predates a table adds it and keeps everything the rows already hold.
const schema = `
CREATE TABLE IF NOT EXISTS event_subjects (
	event_id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	read_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS observed_groups (
	name TEXT PRIMARY KEY
);`

// dropLegacyInstalls is the one migration: the provisioning-era installs table
// is dropped on open. Nothing reads or writes it any more — the plugin only
// observes — and DROP TABLE IF EXISTS tolerates a database that never had it,
// so every start runs the same statement (see TestOpenDropsLegacyInstallsTable).
const dropLegacyInstalls = `DROP TABLE IF EXISTS installs;`

// Store holds the one open database handle. It is safe for concurrent use:
// database/sql hands each query its own connection, and SQLite serialises the
// writes between them.
type Store struct {
	db *sql.DB
}

// Open opens the store in dir, creating the directory and the schema if they
// are not there yet — the state on a fresh start, where the volume is empty.
func Open(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("store: dir is required")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("store: cannot create dir %q: %w", dir, err)
	}

	// busy_timeout makes a write that finds the file locked wait for the
	// lock to clear instead of failing on the spot.
	db, err := sql.Open("sqlite", filepath.Join(dir, dbFileName)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("store: cannot open database in %q: %w", dir, err)
	}
	// One connection, not a pool: SQLite has a single writer, and a query that
	// waits for the write lock on a second connection is exactly the deadlock
	// a pool invites.
	db.SetMaxOpenConns(1)

	ctx := context.Background()
	if _, err := db.ExecContext(ctx, dropLegacyInstalls); err != nil {
		_ = db.Close() // the migration error is the one worth returning
		return nil, fmt.Errorf("store: cannot migrate database in %q: %w", dir, err)
	}
	if _, err := db.ExecContext(ctx, schema); err != nil {
		_ = db.Close() // the exec error is the one worth returning
		return nil, fmt.Errorf("store: cannot create schema in %q: %w", dir, err)
	}
	return &Store{db: db}, nil
}

// Close releases the database handle. Open pairs with it; leaving it open only
// leaks the file on exit.
func (s *Store) Close() error {
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("store: cannot close database: %w", err)
	}
	return nil
}

// ObservedGroups returns the AInsel group names the plugin observes, sorted. The work
// read path calls it on every request, so a SetObservedGroups that just ran is what the
// next page reads — a change applies at once, without a restart. An empty list is the
// answer of a plugin that observes nothing, not an error.
func (s *Store) ObservedGroups(ctx context.Context) ([]string, error) {
	const q = `SELECT name FROM observed_groups ORDER BY name;`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("store: cannot list observed groups: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("store: cannot read an observed group: %w", err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: cannot list observed groups: %w", err)
	}
	return out, nil
}

// SetObservedGroups replaces the whole observed list: the names are trimmed, the empty
// and repeated ones dropped, and the rest sorted, so the same list always reads back the
// same way and two callers setting the same names converge on the same rows. One
// transaction, one answer: a half-written list would observe half the groups.
func (s *Store) SetObservedGroups(ctx context.Context, names []string) error {
	clean := make([]string, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		clean = append(clean, name)
	}
	sort.Strings(clean)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: cannot begin the observed groups write: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM observed_groups;`); err != nil {
		return fmt.Errorf("store: cannot clear the observed groups: %w", err)
	}
	const q = `INSERT INTO observed_groups (name) VALUES (?);`
	for _, name := range clean {
		if _, err := tx.ExecContext(ctx, q, name); err != nil {
			return fmt.Errorf("store: cannot save the observed group %q: %w", name, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: cannot commit the observed groups write: %w", err)
	}
	return nil
}

// subjectChunk is how many event ids one Subjects lookup asks for in its IN
// list. A page of runs names nearly a page of distinct events, and an
// unbounded IN list is a statement the database has to be able to build.
const subjectChunk = 500

// Subjects returns the cached subjects for the event ids named, keyed by event
// id. An id the store has never heard of is simply absent from the map — it is
// the caller's read-miss to answer from the hub. The lookup is chunked, because
// a page of runs can name hundreds of ids at once.
func (s *Store) Subjects(ctx context.Context, eventIDs []string) (map[string]forge.Subject, error) {
	out := make(map[string]forge.Subject, len(eventIDs))
	for start := 0; start < len(eventIDs); start += subjectChunk {
		ids := eventIDs[start:min(start+subjectChunk, len(eventIDs))]

		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = id
		}
		q := `SELECT event_id, data FROM event_subjects WHERE event_id IN (` +
			strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + `);`

		rows, err := s.db.QueryContext(ctx, q, args...)
		if err != nil {
			return nil, fmt.Errorf("store: cannot read event subjects: %w", err)
		}
		for rows.Next() {
			var id, data string
			if err := rows.Scan(&id, &data); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("store: cannot read an event subject: %w", err)
			}
			var subject forge.Subject
			if err := json.Unmarshal([]byte(data), &subject); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("store: cannot decode the subject of event %q: %w", id, err)
			}
			out[id] = subject
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("store: cannot read event subjects: %w", err)
		}
		_ = rows.Close()
	}
	return out, nil
}

// PutSubjects stores what each of these events was about, replacing what an
// earlier read had kept for the same id. The whole map goes in one transaction:
// a page of runs is answered by one write, not by a hundred that a crash can
// halve. A zero subject is stored like any other — it means the event names no
// issue or PR, or the hub no longer has the payload, and that answer is final
// too, so the event should not be fetched again.
func (s *Store) PutSubjects(ctx context.Context, subjects map[string]forge.Subject, readAt time.Time) error {
	if len(subjects) == 0 {
		return nil
	}

	// RFC3339Nano UTC, so the prune's comparison of these strings is a
	// comparison of the moments they name.
	read := readAt.UTC().Format(time.RFC3339Nano)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: cannot begin the event subject write: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	const q = `
INSERT INTO event_subjects (event_id, data, read_at)
VALUES (?, ?, ?)
ON CONFLICT (event_id) DO UPDATE SET
	data = excluded.data,
	read_at = excluded.read_at;`
	for id, subject := range subjects {
		data, err := json.Marshal(subject)
		if err != nil {
			return fmt.Errorf("store: cannot encode the subject of event %q: %w", id, err)
		}
		if _, err := tx.ExecContext(ctx, q, id, string(data), read); err != nil {
			return fmt.Errorf("store: cannot save the subject of event %q: %w", id, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: cannot commit the event subject write: %w", err)
	}
	return nil
}

// PruneSubjects deletes the subjects read before the given moment and returns
// how many went. Events age out of every page's window eventually, and their
// subjects should age out with them rather than sit in the database forever.
func (s *Store) PruneSubjects(ctx context.Context, before time.Time) (int64, error) {
	const q = `DELETE FROM event_subjects WHERE read_at < ?;`
	res, err := s.db.ExecContext(ctx, q, before.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, fmt.Errorf("store: cannot prune event subjects: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: cannot count the pruned event subjects: %w", err)
	}
	return n, nil
}
