package store

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/forge"
)

// fillTime is the timestamp the fixture rows use. UTC with sub-second
// precision: a stored time has to come back equal to the one that went in.
var fillTime = time.Date(2026, 10, 24, 12, 34, 56, 789000000, time.UTC)

// openTest opens a store in a fresh temp directory and closes it when the test
// ends. Every store test starts from an empty database, so what it reads back is
// only ever what it wrote.
func openTest(t *testing.T) *Store {
	t.Helper()

	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return s
}

// openTestAt opens the store in a directory the test already prepared, and
// closes it when the test ends.
func openTestAt(t *testing.T, dir string) *Store {
	t.Helper()

	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open(%q): %v", dir, err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return s
}

// TestOpenDropsLegacyInstallsTable is the upgrade over a store that still has
// the provisioning-era installs table: the plugin starts without an error, the
// table is gone (nothing reads or writes it any more), and everything the
// observation-only store keeps — the event subject cache and the observed
// groups — is intact.
func TestOpenDropsLegacyInstallsTable(t *testing.T) {
	dir := t.TempDir()

	// A database of the provisioning era: an installs table with rows in it,
	// plus the event_subjects and observed_groups tables the current schema
	// shares with it, with rows in those too.
	db, err := sql.Open("sqlite", dir+"/forgejo.db")
	if err != nil {
		t.Fatalf("open legacy database: %v", err)
	}
	const legacy = `
CREATE TABLE installs (
	slug TEXT PRIMARY KEY,
	data TEXT NOT NULL
);
CREATE TABLE event_subjects (
	event_id TEXT PRIMARY KEY,
	data TEXT NOT NULL,
	read_at TEXT NOT NULL
);
CREATE TABLE observed_groups (
	name TEXT PRIMARY KEY
);
INSERT INTO installs (slug, data) VALUES ('apps', '{"slug":"apps"}');
INSERT INTO event_subjects (event_id, data, read_at) VALUES ('evt-1', '{"repo":"o/r","number":1,"kind":"issue"}', '2026-10-24T12:34:56.789Z');
INSERT INTO observed_groups (name) VALUES ('forgejo-apps');`
	if _, err := db.Exec(legacy); err != nil {
		t.Fatalf("create the legacy schema: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Opening it must not fail: a store that refuses to start over a table it
	// no longer reads bricks every upgrade.
	s := openTestAt(t, dir)
	ctx := context.Background()

	var tables int
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'installs';`,
	).Scan(&tables); err != nil {
		t.Fatalf("look for the installs table: %v", err)
	}
	if tables != 0 {
		t.Errorf("the installs table survived Open, want it dropped")
	}

	// The event subject cache kept its rows.
	want := map[string]forge.Subject{"evt-1": {Repo: "o/r", Number: 1, Kind: forge.KindIssue}}
	got, err := s.Subjects(ctx, []string{"evt-1"})
	if err != nil {
		t.Fatalf("Subjects: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Subjects returned %+v, want %+v", got, want)
	}

	// And so did the observed groups.
	groups, err := s.ObservedGroups(ctx)
	if err != nil {
		t.Fatalf("ObservedGroups: %v", err)
	}
	if want := []string{"forgejo-apps"}; !reflect.DeepEqual(groups, want) {
		t.Errorf("observed groups = %v, want %v", groups, want)
	}
}

// TestSubjectsRoundTrip is the event subject cache's own round trip: two subjects
// put together — one of them the zero subject, meaning "this event names no issue
// or PR" — come back exactly as they went in, and an id that was never put is
// simply absent rather than an error or a made-up zero.
func TestSubjectsRoundTrip(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()

	issue := forge.Subject{Repo: "o/r", Number: 1, Kind: forge.KindIssue, Title: "One", Body: "b1"}
	want := map[string]forge.Subject{"evt-1": issue, "evt-2": {}}
	if err := s.PutSubjects(ctx, want, fillTime); err != nil {
		t.Fatalf("PutSubjects: %v", err)
	}

	got, err := s.Subjects(ctx, []string{"evt-1", "evt-2", "evt-3"})
	if err != nil {
		t.Fatalf("Subjects: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("Subjects returned %d subjects, want 2: %+v", len(got), got)
	}
	if !reflect.DeepEqual(got["evt-1"], issue) {
		t.Errorf("evt-1 came back as %+v, want %+v", got["evt-1"], issue)
	}
	if back, ok := got["evt-2"]; !ok || back != (forge.Subject{}) {
		t.Errorf("evt-2 came back as %+v (present: %v), want the zero subject", back, ok)
	}
	if _, ok := got["evt-3"]; ok {
		t.Errorf("Subjects returned a subject for an id that was never put: %+v", got["evt-3"])
	}
}

// TestSubjectsChunksLargeLookups covers the chunked IN list: a page of runs can
// name nearly a page of distinct events, and a lookup of far more ids than one
// chunk still has to answer for all of them.
func TestSubjectsChunksLargeLookups(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()

	const n = 1200
	want := make(map[string]forge.Subject, n)
	ids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("evt-%d", i)
		want[id] = forge.Subject{Repo: "o/r", Number: i, Kind: forge.KindIssue, Title: id}
		ids = append(ids, id)
	}
	if err := s.PutSubjects(ctx, want, fillTime); err != nil {
		t.Fatalf("PutSubjects: %v", err)
	}

	got, err := s.Subjects(ctx, ids)
	if err != nil {
		t.Fatalf("Subjects: %v", err)
	}
	if len(got) != n {
		t.Fatalf("Subjects returned %d subjects, want %d", len(got), n)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Subjects did not return what was put")
	}
}

// TestPruneSubjects is the retention the cache depends on: a subject of an event
// old enough to have fallen out of any page's window is deleted, and a recent one
// survives — and the count names exactly what went.
func TestPruneSubjects(t *testing.T) {
	s := openTest(t)
	ctx := context.Background()

	now := time.Now().UTC().Truncate(time.Second)
	if err := s.PutSubjects(ctx, map[string]forge.Subject{
		"old": {},
	}, now.Add(-50*24*time.Hour)); err != nil {
		t.Fatalf("PutSubjects(old): %v", err)
	}
	if err := s.PutSubjects(ctx, map[string]forge.Subject{
		"recent": {Repo: "o/r", Number: 1, Kind: forge.KindIssue},
	}, now.Add(-10*24*time.Hour)); err != nil {
		t.Fatalf("PutSubjects(recent): %v", err)
	}

	deleted, err := s.PruneSubjects(ctx, now.Add(-45*24*time.Hour))
	if err != nil {
		t.Fatalf("PruneSubjects: %v", err)
	}
	if deleted != 1 {
		t.Errorf("PruneSubjects deleted %d rows, want 1", deleted)
	}

	got, err := s.Subjects(ctx, []string{"old", "recent"})
	if err != nil {
		t.Fatalf("Subjects: %v", err)
	}
	if _, ok := got["old"]; ok {
		t.Errorf("the row read 50 days ago survived a prune at 45 days")
	}
	if _, ok := got["recent"]; !ok {
		t.Errorf("the row read 10 days ago did not survive the prune")
	}
}

// TestSubjectsTableOnExistingDatabase covers the upgrade path: a database that
// was created before the event_subjects table existed is not recreated, and
// opening it with this code adds the missing table, because the schema runs
// IF NOT EXISTS on every open.
func TestSubjectsTableOnExistingDatabase(t *testing.T) {
	dir := t.TempDir()

	db, err := sql.Open("sqlite", dir+"/forgejo.db")
	if err != nil {
		t.Fatalf("open pre-subjects database: %v", err)
	}
	// No tables at all: an empty database file.
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	s := openTestAt(t, dir)
	ctx := context.Background()

	want := map[string]forge.Subject{"evt-1": {Repo: "o/r", Number: 1, Kind: forge.KindIssue}}
	if err := s.PutSubjects(ctx, want, fillTime); err != nil {
		t.Fatalf("PutSubjects into a database opened over the old schema: %v", err)
	}
	got, err := s.Subjects(ctx, []string{"evt-1"})
	if err != nil {
		t.Fatalf("Subjects: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Subjects returned %+v, want %+v", got, want)
	}
}

// TestObservedGroupsRoundTrip is the observed-groups list's whole contract: what a
// write sets reads back whole, trimmed, deduped and sorted, and the list is replaced
// whole — a name that is not in the new list is gone, so an emptied list observes
// nothing.
func TestObservedGroupsRoundTrip(t *testing.T) {
	st := openTest(t)
	ctx := context.Background()

	got, err := st.ObservedGroups(ctx)
	if err != nil {
		t.Fatalf("ObservedGroups: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("observed groups = %v, want none on a fresh store", got)
	}

	if err := st.SetObservedGroups(ctx, []string{" forgejo-apps ", "forgejo-ai", "forgejo-apps", "  "}); err != nil {
		t.Fatalf("SetObservedGroups: %v", err)
	}
	got, err = st.ObservedGroups(ctx)
	if err != nil {
		t.Fatalf("ObservedGroups: %v", err)
	}
	if want := []string{"forgejo-ai", "forgejo-apps"}; !reflect.DeepEqual(got, want) {
		t.Errorf("observed groups = %v, want %v (trimmed, deduped, sorted)", got, want)
	}

	// The write replaces the whole list: what the new list does not name is gone.
	if err := st.SetObservedGroups(ctx, []string{"forgejo-gaming"}); err != nil {
		t.Fatalf("SetObservedGroups: %v", err)
	}
	got, err = st.ObservedGroups(ctx)
	if err != nil {
		t.Fatalf("ObservedGroups: %v", err)
	}
	if want := []string{"forgejo-gaming"}; !reflect.DeepEqual(got, want) {
		t.Errorf("observed groups = %v, want %v (the list is replaced, not merged)", got, want)
	}

	// An emptied list observes nothing — and is not an error.
	if err := st.SetObservedGroups(ctx, nil); err != nil {
		t.Fatalf("SetObservedGroups(nil): %v", err)
	}
	got, err = st.ObservedGroups(ctx)
	if err != nil {
		t.Fatalf("ObservedGroups: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("observed groups = %v, want none", got)
	}
}

// TestObservedGroupsSurviveReopen is why the list lives in the store: the groups an
// admin set are read on every request of the next start, and the work view says what
// it observes from them.
func TestObservedGroupsSurviveReopen(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := st.SetObservedGroups(context.Background(), []string{"forgejo-apps"}); err != nil {
		t.Fatalf("SetObservedGroups: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	st2, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = st2.Close() })
	got, err := st2.ObservedGroups(context.Background())
	if err != nil {
		t.Fatalf("ObservedGroups: %v", err)
	}
	if want := []string{"forgejo-apps"}; !reflect.DeepEqual(got, want) {
		t.Errorf("observed groups after reopen = %v, want %v", got, want)
	}
}
