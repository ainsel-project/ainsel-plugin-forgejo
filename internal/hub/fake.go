package hub

import (
	"context"
	"sync"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/work"
)

var _ Client = (*Fake)(nil)

// Fake is a Client that answers from what a test seeded and writes down what it was
// asked to do, so a test of the read path can assert on the calls the hub would have
// received without running a hub.
//
// Seeds are read by the List and Runs methods and are meant to be set before the
// fake is handed to anything. Both are read and written under a mutex, which is what
// makes the fake safe when the code under test calls the hub from more than one
// goroutine — read the records once those calls have returned.
type Fake struct {
	// SeedRuns is what Runs answers with. It cannot be named Runs: the method of
	// that name owns the name.
	SeedRuns []work.Run

	// RunsQueries records the query every Runs call was asked with, in order, so a test
	// can assert on what the caller read rather than only on what it got back.
	RunsQueries []RunsQuery

	// Agents and Groups are what the matching List methods return; Groups is what
	// the observed-groups write validates against.
	Agents []Ref
	Groups []Ref

	// Calls names every method that was called, in order, the lists included.
	Calls []string

	mu sync.Mutex
}

// Runs answers with the seeded runs whose agent the caller named, whose connector the
// caller named (when it named one), and whose start falls in the caller's window — Start
// at or after since, with a zero since asking for the whole history. The filters are not
// decoration: they are what make a test of the work list prove that a caller who asked
// for one agent's runs does not get another's, and a caller who asked for recent work
// does not get work from before the question was asked.
//
// The real client reads each named agent's invocations from the hub, which filters by
// agent; this fake filters its seeds the same way, so a page that asks for the observed
// agents' runs is answered with exactly those. Naming no agent answers with nothing, as
// the real client does. Naming no connector keeps every run of the named agents: the work
// read path names agents, not connectors. Costs names whether the real client reads the
// metrics endpoint: a seeded run carries its own cost either way.
func (f *Fake) Runs(_ context.Context, q RunsQuery) ([]work.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("Runs")
	f.RunsQueries = append(f.RunsQueries, q)

	if len(q.Agents) == 0 {
		return nil, nil
	}

	wantAgent := make(map[string]bool, len(q.Agents))
	for _, id := range q.Agents {
		wantAgent[id] = true
	}
	want := make(map[string]bool, len(q.Connectors))
	for _, id := range q.Connectors {
		want[id] = true
	}
	var out []work.Run
	for _, run := range f.SeedRuns {
		if !wantAgent[run.Agent] {
			continue
		}
		if len(want) > 0 && !want[run.Connector] {
			continue
		}
		if !q.Since.IsZero() && run.Start.Before(q.Since) {
			continue
		}
		out = append(out, run)
	}
	return out, nil
}

func (f *Fake) ListAgents(ctx context.Context) ([]Ref, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("ListAgents")
	return refsOf(f.Agents), nil
}

// ListGroups answers with the seeded group list — the groups the caller may see, the
// same shape the real client decodes from the hub's one-array answer.
func (f *Fake) ListGroups(_ context.Context) ([]Ref, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("ListGroups")
	return refsOf(f.Groups), nil
}

// record notes that a method was called. The caller holds the lock: every method takes
// it once and reads its seed, records and returns under that one hold.
func (f *Fake) record(method string) {
	f.Calls = append(f.Calls, method)
}

// refsOf hands out a seeded list as a copy, so a caller that appends to or sorts what it
// read cannot rewrite the fixture a later assertion reads. The Refs inside are shared:
// they are values, and nothing here edits one in place.
func refsOf(in []Ref) []Ref {
	if in == nil {
		return nil
	}
	return append([]Ref(nil), in...)
}
