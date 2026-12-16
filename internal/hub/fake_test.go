package hub

import (
	"context"
	"testing"
	"time"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/forge"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/work"
)

func newFake() *Fake {
	return &Fake{
		Agents: []Ref{{ID: "a-seed", Name: "apps-refiner", GroupName: "g-1"}},
		Groups: []Ref{{ID: "g-1", Name: "g-1"}},
		SeedRuns: []work.Run{
			{ID: "inv-1", Agent: "a-seed", Connector: "c-1", Start: time.Date(2026, 10, 22, 10, 0, 0, 0, time.UTC),
				Subject: forge.Subject{Repo: "acme/apps", Number: 7, Kind: forge.KindIssue}},
			{ID: "inv-2", Agent: "a-seed", Connector: "c-2", Start: time.Date(2026, 10, 22, 11, 0, 0, 0, time.UTC),
				Subject: forge.Subject{Repo: "acme/docs", Number: 3, Kind: forge.KindIssue}},
		},
	}
}

// TestFakeAnswersSeededLists checks the lists the read path reads come back as
// seeded, in the shape the real hub's answer arrives in.
func TestFakeAnswersSeededLists(t *testing.T) {
	f := newFake()
	ctx := context.Background()

	if got, err := f.ListAgents(ctx); err != nil || len(got) != 1 || got[0].Name != "apps-refiner" {
		t.Errorf("ListAgents = %+v, %v, want the seeded agent", got, err)
	}
	if got, err := f.ListGroups(ctx); err != nil || len(got) != 1 || got[0].ID != "g-1" {
		t.Errorf("ListGroups = %+v, %v, want the seeded group", got, err)
	}
}

// TestFakeRunsNameOnlyTheAskedAgents is what the work list relies on: a page that
// names one agent's runs is answered with that agent's runs and no other's, and a
// query naming no agent answers with nothing.
func TestFakeRunsNameOnlyTheAskedAgents(t *testing.T) {
	f := newFake()
	f.SeedRuns = append(f.SeedRuns, work.Run{
		ID: "inv-3", Agent: "other", Connector: "c-1",
		Start: time.Date(2026, 10, 22, 12, 0, 0, 0, time.UTC),
	})
	ctx := context.Background()

	got, err := f.Runs(ctx, RunsQuery{Agents: []string{"a-seed"}})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("Runs returned %d runs, want the named agent's two: %+v", len(got), got)
	}
	for _, r := range got {
		if r.Agent != "a-seed" {
			t.Errorf("run %+v belongs to another agent", r)
		}
	}

	none, err := f.Runs(ctx, RunsQuery{})
	if err != nil || len(none) != 0 {
		t.Errorf("Runs with no agent named = %+v, %v, want nothing", none, err)
	}
}

// TestFakeRunsNameOnlyTheAskedConnectors is the connector filter: a query that
// names connectors keeps only their runs, and one that names none keeps every run
// of the named agents.
func TestFakeRunsNameOnlyTheAskedConnectors(t *testing.T) {
	f := newFake()
	ctx := context.Background()

	got, err := f.Runs(ctx, RunsQuery{Agents: []string{"a-seed"}, Connectors: []string{"c-2"}})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(got) != 1 || got[0].ID != "inv-2" {
		t.Errorf("Runs = %+v, want only the c-2 run", got)
	}

	all, err := f.Runs(ctx, RunsQuery{Agents: []string{"a-seed"}})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(all) != 2 {
		t.Errorf("Runs without connectors = %+v, want every run of the named agent", all)
	}
}

// TestFakeRunsFilterBySince is the window filter: a zero since asks for the whole
// history, and a moment filters to the runs that started at or after it.
func TestFakeRunsFilterBySince(t *testing.T) {
	f := newFake()
	ctx := context.Background()

	all, err := f.Runs(ctx, RunsQuery{Agents: []string{"a-seed"}})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("Runs with a zero since returned %d runs, want both", len(all))
	}

	recent, err := f.Runs(ctx, RunsQuery{
		Agents: []string{"a-seed"},
		Since:  time.Date(2026, 10, 22, 10, 30, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(recent) != 1 || recent[0].ID != "inv-2" {
		t.Errorf("Runs since 10:30 = %+v, want only inv-2", recent)
	}
}

// TestFakeRecordsCallsInOrder is what a test asserts on to say the read path asked
// the hub in the order it says it did.
func TestFakeRecordsCallsInOrder(t *testing.T) {
	f := newFake()
	ctx := context.Background()

	if _, err := f.ListAgents(ctx); err != nil {
		t.Fatalf("ListAgents: %v", err)
	}
	if _, err := f.Runs(ctx, RunsQuery{Agents: []string{"a-seed"}}); err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if _, err := f.ListGroups(ctx); err != nil {
		t.Fatalf("ListGroups: %v", err)
	}

	want := []string{"ListAgents", "Runs", "ListGroups"}
	if len(f.Calls) != len(want) {
		t.Fatalf("Calls = %v, want %v", f.Calls, want)
	}
	for i, name := range want {
		if f.Calls[i] != name {
			t.Errorf("call %d = %q, want %q", i, f.Calls[i], name)
		}
	}
}

// TestFakeListsAreNotWritable is the fake's hygiene: a caller that sorts or appends
// to what a List answered cannot rewrite the fixture a later assertion reads.
func TestFakeListsAreNotWritable(t *testing.T) {
	f := newFake()
	ctx := context.Background()

	agents, err := f.ListAgents(ctx)
	if err != nil {
		t.Fatalf("ListAgents: %v", err)
	}
	agents[0] = Ref{ID: "hacked"}

	again, err := f.ListAgents(ctx)
	if err != nil {
		t.Fatalf("ListAgents: %v", err)
	}
	if again[0].ID != "a-seed" {
		t.Errorf("the seed was rewritten through the list it was handed: %+v", again)
	}
}

// TestFakeRunsQueriesAreRecorded lets a test assert on what the caller asked the
// hub, not only on what it got back.
func TestFakeRunsQueriesAreRecorded(t *testing.T) {
	f := newFake()
	since := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	if _, err := f.Runs(context.Background(), RunsQuery{Agents: []string{"a-seed"}, Since: since, Costs: true}); err != nil {
		t.Fatalf("Runs: %v", err)
	}
	if len(f.RunsQueries) != 1 {
		t.Fatalf("RunsQueries = %+v, want the one query", f.RunsQueries)
	}
	if f.RunsQueries[0].Since != since || !f.RunsQueries[0].Costs {
		t.Errorf("recorded query = %+v, want the one asked", f.RunsQueries[0])
	}
}
