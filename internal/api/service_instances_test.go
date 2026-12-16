package api

import (
	"context"
	"testing"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/hub"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/work"
)

// The second Forgejo: the address a plugin used to link the second install's runs on.
// It survives only to prove the rule it no longer follows — every run of an observed
// group links on the one configured address, whichever repository it happened in.
const testBase2 = "https://forge-two.example.test"

// TestAllLinksComeFromTheConfiguredBase is the observation-only link rule: the plugin
// has one Forgejo address (FORGEJO_BASE_URL), and every run's page — on the work list
// and on the Now page alike — is built from it, even when the runs come from agents in
// several observed groups.
func TestAllLinksComeFromTheConfiguredBase(t *testing.T) {
	const (
		connectorA = "c-a"
		connectorB = "c-b"
		repoA      = "team-a/alpha"
		repoB      = "team-b/beta"
	)

	spy := &spyClient{Fake: &hub.Fake{
		Agents: []hub.Ref{
			{ID: "agent-a", Name: "alpha-developer", GroupName: groupApps},
			{ID: "agent-b", Name: "beta-developer", GroupName: groupOther},
		},
		SeedRuns: []work.Run{
			{
				ID: "run-a", Agent: "agent-a", Status: "running", Connector: connectorA,
				Start:   at(9, 0),
				Subject: pullOf(repoA, 2, "fix(#5): on the first forge", "fix/5-first-forge"),
			},
			{
				// A pull on the second repository whose title names the issue it
				// closes: both of its links belong on the configured forge too.
				ID: "run-b", Agent: "agent-b", Status: "running", Connector: connectorB,
				Start:   at(10, 0),
				Subject: pullOf(repoB, 2, "fix(#5): on the second forge", "fix/5-second-forge"),
			},
		},
	}}

	svc := NewWorkService(spy, testStore(t), testBase, groupList(groupApps, groupOther))

	groups, err := svc.Work(context.Background(), Filter{})
	if err != nil {
		t.Fatalf("Work: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("got %d repo groups, want 2: %+v", len(groups), groups)
	}
	urls := map[string]string{}
	for _, g := range groups {
		if len(g.Items) != 1 {
			t.Fatalf("repo %s has %d items, want 1", g.Repo, len(g.Items))
		}
		urls[g.Repo] = g.Items[0].PRs[0].URL
	}
	if want := testBase + "/" + repoA + "/pulls/2"; urls[repoA] != want {
		t.Errorf("%s link = %q, want %q", repoA, urls[repoA], want)
	}
	if want := testBase + "/" + repoB + "/pulls/2"; urls[repoB] != want {
		t.Errorf("%s link = %q, want the configured base %q", repoB, urls[repoB], want)
	}
	if testBase2 == testBase {
		t.Fatal("fixture error: the two addresses must differ")
	}

	out, err := svc.Now(context.Background())
	if err != nil {
		t.Fatalf("Now: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("Now returned %d runs, want 2: %+v", len(out), out)
	}
	for _, r := range out {
		if r.URL == "" || r.IssueURL == "" {
			t.Errorf("run %s links = (%q, %q), want both built", r.ID, r.URL, r.IssueURL)
		}
		if got := r.URL[:len(testBase)]; got != testBase {
			t.Errorf("run %s URL = %q, want it built from %q", r.ID, r.URL, testBase)
		}
		if got := r.IssueURL[:len(testBase)]; got != testBase {
			t.Errorf("run %s issueUrl = %q, want it built from %q", r.ID, r.IssueURL, testBase)
		}
	}
}
