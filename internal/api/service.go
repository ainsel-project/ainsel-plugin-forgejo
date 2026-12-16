// Package api holds the plugin's backend HTTP handlers — the routes declared by
// `api.basePath` in the manifest. The console reaches them only through the AInsel hub
// proxy (which mounts them under /api/v1/plugins/<id>/api), but they are plain handlers with
// no hub-specific assumptions, so they run unchanged when the plugin is started on its own.
package api

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/forge"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/hub"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/work"
)

// defaultWorkWindow is how far back work is read when the caller does not say. A month is
// long enough to hold the work an admin is asking about and short enough that the answer is
// a page rather than an archive.
const defaultWorkWindow = 30 * 24 * time.Hour

// ErrHubNotConfigured is the service saying it read nothing because there is no hub to read
// it from — a plugin started without HUB_URL. It is an error rather than an empty list so a
// console cannot mistake "nothing was read" for "nothing happened".
var ErrHubNotConfigured = errors.New("api: no hub is configured")

// NoGroupsObservedReason is the reason the work and live answers carry when the plugin
// observes no AInsel groups: an empty answer is not an error, and a page that was empty
// because nothing was ever configured says so in words the UI can show, rather than reading
// like a quiet month.
const NoGroupsObservedReason = "no AInsel groups are observed yet — add groups in the plugin's Settings to see its work"

// errStore marks a failure of the plugin's own install store. It matters because it is the
// one failure on this path that is neither the hub's answer nor the caller's fault, and gets
// an answer of its own rather than a 502 that blames a hub that is fine.
var errStore = errors.New("api: install store")

// errSettings marks a failure of the plugin's own settings store, for the same
// reason errStore exists: the plugin's SQLite is neither the hub's answer nor
// the caller's fault, and a 502 blaming a fine hub would send the admin to the
// wrong service.
var errSettings = errors.New("api: settings store")

// GroupSource says which AInsel groups the plugin observes: the group NAMES whose agents'
// work the read path shows. It is called on every request, so a change to the list applies
// at once, without a restart.
type GroupSource interface {
	ObservedGroups(ctx context.Context) ([]string, error)
}

// RoleOf reads the role off an agent's display name: a name that ends with "-refiner",
// "-developer" or "-reviewer" plays that role, and any other name plays none. The role is
// the name's suffix and nothing else — the hub has no notion of a role, and an agent that
// was renamed without the suffix keeps its runs with an empty role rather than being
// dropped.
func RoleOf(agentName string) string {
	for _, role := range []string{"refiner", "developer", "reviewer"} {
		if strings.HasSuffix(agentName, "-"+role) {
			return role
		}
	}
	return ""
}

// WorkService is the plugin's read path to the work AInsel did on Forgejo: the runs the hub
// recorded for the agents of the observed groups, grouped into the issues and pull requests
// they were about, each with the page on the forge a reader can open.
//
// It is shared by design: the API routes in this package and the MCP tools both ask it the
// same questions, and neither talks to the hub on its own. Every method is called as the
// caller on the context (hub.WithCredential) — the hub then answers with exactly what that
// caller may see, including the agent list: a caller who cannot read an observed group is
// not handed its agents, so that group's runs are simply absent rather than a failed page.
// There is no background read here: showing a caller work nobody asked for is not what these
// routes are for.
type WorkService struct {
	// hub is the hub to read runs from, or nil when there is no hub to read from —
	// which every method answers with ErrHubNotConfigured rather than with an empty
	// list that would read like a quiet month.
	hub hub.Client

	// subjects is where the subjects of already-read events are kept, so an event
	// is fetched from the hub at most once. Nil means there is no cache.
	subjects hub.SubjectCache

	// base is the Forgejo address every issue, pull and repository link is built
	// from — the one configured for the plugin (FORGEJO_BASE_URL). Every run of
	// an observed group links on it.
	base string

	// groups says which AInsel groups are observed, read on every request.
	groups GroupSource

	// now is the clock the default window is measured against. A field so a test can
	// name the moment instead of waiting for one.
	now func() time.Time
}

// NewWorkService builds the read path: the hub to ask, the subject cache to read events
// through, the Forgejo the links point at, and the source of the observed group names.
func NewWorkService(h hub.Client, subjects hub.SubjectCache, base string, groups GroupSource) *WorkService {
	return &WorkService{hub: h, subjects: subjects, base: base, groups: groups, now: time.Now}
}

// Filter narrows a Work read. An empty field names no filter rather than an empty value.
type Filter struct {
	// Repo is a repository's full name, "owner/repo".
	Repo string

	// Agent is an agent's name — the runs of that agent and no other.
	Agent string

	// Since is how far back to read. The zero time is the default window.
	Since time.Time
}

// NowRun is a run that has not finished, with the pages on the forge it is about: the issue
// or pull request it is working on, and — when it is working on a pull request that names the
// issue it closes — that issue too, because that is the thread a reader is waiting on.
type NowRun struct {
	work.Run

	URL string

	// IssueURL is empty unless the run's subject is a pull request that says which
	// issue it works on.
	IssueURL string
}

// InvocationWork is the answer to "what is this run about, and what has the rest of the work
// on it cost?": the thread the run belongs to, and what the runs around it add up to.
type InvocationWork struct {
	Item work.Item

	// SiblingsCostUSD is the cost of the item's other runs — the run in question is
	// left out, because the slot showing it is already about that one.
	SiblingsCostUSD float64

	// SiblingsCostKnown is false when any of those runs was never priced, which makes
	// the total unknown rather than short.
	SiblingsCostKnown bool
}

// linkBase is the Forgejo address one run's links are built from: the plugin's configured
// address, the one every run of an observed group is linked on.
func (s *WorkService) linkBase(work.Run) string {
	return s.base
}

// observedGroups is the source's answer, or nil when there is no source — a plugin with
// no source observes nothing.
func (s *WorkService) observedGroups(ctx context.Context) ([]string, error) {
	if s.groups == nil {
		return nil, nil
	}
	return s.groups.ObservedGroups(ctx)
}

// Reason is the empty-answer reason the work and live answers carry, read the way
// their routes read it: empty whenever there is something to show. It is exported
// because the MCP tool that mirrors GET /api/now answers with the same reason.
func (s *WorkService) Reason(ctx context.Context) string {
	return s.emptyReason(ctx)
}

// emptyReason is the reason an empty work or live answer carries: the one moment an empty
// answer is not about a quiet month but about nothing being observed yet. An observed
// group with no runs is still an empty answer with no reason.
func (s *WorkService) emptyReason(ctx context.Context) string {
	groups, err := s.observedGroups(ctx)
	if err != nil || len(groups) > 0 {
		return ""
	}
	return NoGroupsObservedReason
}

// Now returns the runs that are still going, newest first — queued and running, which is what
// AInsel calls work in progress. A run whose event has left the hub carries no subject and so
// no URL: the run is still happening, and the honest answer is that nothing says where.
func (s *WorkService) Now(ctx context.Context) ([]NowRun, error) {
	return s.NowSince(ctx, time.Time{})
}

// NowSince is Now read over a window the caller names: the same runs, the same pages,
// measured back from now to the moment the caller asked for. The zero moment is the default
// window, the same one Work answers with. It is exported because the MCP tools read the same
// window the /api/now route reads, through the same method.
func (s *WorkService) NowSince(ctx context.Context, since time.Time) ([]NowRun, error) {
	if since.IsZero() {
		since = s.now().Add(-defaultWorkWindow)
	}
	// The now page shows work that has not finished: there is no cost to show on it, so
	// the token metrics are not read for it.
	runs, err := s.runs(ctx, since, false)
	if err != nil {
		return nil, err
	}

	out := make([]NowRun, 0, len(runs))
	for _, r := range work.Active(runs) {
		nr := NowRun{Run: r, URL: forge.SubjectURL(s.base, r.Subject)}
		// The issue a pull request is closing is worth a link of its own on the
		// Now page: the pull is the work, the issue is the reason.
		if r.Subject.Kind == forge.KindPull {
			if number, ok := work.LinkedIssue(r.Subject.Title, r.Subject.Branch, r.Subject.Body); ok {
				nr.IssueURL = forge.IssueURL(s.base, r.Subject.Repo, number)
			}
		}
		out = append(out, nr)
	}
	return out, nil
}

// Work returns the repositories with work in them, newest activity first, as work.Build
// groups them: one item per issue or pull request, and every pull request filed under the
// issue it references.
//
// The filters are applied to the runs before that grouping rather than to the answer after
// it, so a filtered list is still a true picture of what is left — an agent's own work, with
// its pulls still nested in the issues they close — and not a full thread with the other
// agents' runs cut out of the middle of it.
func (s *WorkService) Work(ctx context.Context, f Filter) ([]work.RepoGroup, error) {
	since := f.Since
	if since.IsZero() {
		since = s.now().Add(-defaultWorkWindow)
	}

	runs, err := s.runs(ctx, since, true)
	if err != nil {
		return nil, err
	}
	if f.Agent != "" {
		runs = runsOfAgent(runs, f.Agent)
	}

	groups := work.BuildWithBase(runs, s.linkBase)
	if f.Repo != "" {
		groups = groupsWithRepo(groups, f.Repo)
	}
	return groups, nil
}

// Item returns the one issue or pull request a repository is being asked about, including a
// pull request the work list nests under its issue — which is why this searches the nested
// pulls and not only the top level. It returns nil, with no error, when nothing was run under
// that number: "no work here" is the answer, not a failure.
//
// A repository numbers its issues and its pull requests apart, so a number can name one of
// each. The most recently active of them answers, and its subject says which it is; a caller
// that means the other one reads kind off the item it gets back.
func (s *WorkService) Item(ctx context.Context, repo string, number int) (*work.Item, error) {
	groups, err := s.Work(ctx, Filter{Repo: repo})
	if err != nil {
		return nil, err
	}
	// A repository is one group, or none when nothing was run in it.
	if len(groups) == 0 {
		return nil, nil
	}
	for _, it := range readingOrder(groups[0].Items) {
		if it.Subject.Number == number {
			found := it
			return &found, nil
		}
	}
	return nil, nil
}

// AgentWork returns the threads one agent has touched, newest first — the answer to the
// question an agent's panel asks. The pulls stay nested in the issues their runs close, so the
// list reads as work rather than as a run log.
func (s *WorkService) AgentWork(ctx context.Context, agent string) ([]work.Item, error) {
	groups, err := s.Work(ctx, Filter{Agent: agent})
	if err != nil {
		return nil, err
	}
	items := make([]work.Item, 0, len(groups))
	for _, g := range groups {
		items = append(items, g.Items...)
	}
	return items, nil
}

// InvocationWork returns the item a run belongs to and what the item's other runs have cost.
// It returns nil, with no error, when the run is not in this plugin's work: its agent is in
// no observed group, or its event carried no subject, and either way there is nothing here to
// say what it was about.
func (s *WorkService) InvocationWork(ctx context.Context, id string) (*InvocationWork, error) {
	runs, err := s.runs(ctx, s.now().Add(-defaultWorkWindow), true)
	if err != nil {
		return nil, err
	}

	// The run has to be one of the observed agents' before anything is said about it:
	// the work list below would drop another agent's run anyway, and finding it
	// dropped is not the same as never having been asked.
	if !holdsRun(runs, id) {
		return nil, nil
	}

	for _, g := range work.BuildWithBase(runs, s.linkBase) {
		for _, it := range readingOrder(g.Items) {
			if !holdsRun(it.Runs, id) {
				continue
			}
			cost, known := costOf(siblingsOf(it, id))
			return &InvocationWork{
				Item:              it,
				SiblingsCostUSD:   cost,
				SiblingsCostKnown: known,
			}, nil
		}
	}
	// The run is ours but shows no work: its subject has no number, so there is no
	// thread to put it in.
	return nil, nil
}

// -- the reads every answer is built from ---------------------------------------------

// runs reads the runs of the observed groups' agents since a moment, each with the display
// name the hub gave its agent and the role its name's suffix carries.
//
// Which agents to read comes from the observed groups: the hub's agent list — read as the
// caller, so a group the caller cannot read contributes no agents and its runs are simply
// absent — is filtered by the observed group NAMES, and the hub is asked for each named
// agent's invocations rather than every agent's. An agent with no role suffix is kept: its
// runs are work too, shown with an empty role.
//
// costs says whether the answer is a page that shows what a run cost. A page that does not —
// the now page — asks for no costs and the hub's metrics endpoint is never called.
func (s *WorkService) runs(ctx context.Context, since time.Time, costs bool) ([]work.Run, error) {
	if s.hub == nil {
		return nil, ErrHubNotConfigured
	}

	observed, err := s.observedGroups(ctx)
	if err != nil {
		return nil, fmt.Errorf("api: observed groups: %w", err)
	}
	if len(observed) == 0 {
		// Nothing observed, nothing to ask the hub about: an empty answer that
		// asked for nothing, rather than an error.
		return []work.Run{}, nil
	}

	// The agent list is read as the caller: the hub hands back only the agents of
	// the groups this caller may read, so filtering it by the observed group names
	// skips an unreadable group without a refusal of the whole page.
	refs, err := s.hub.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	wanted := make(map[string]bool, len(observed))
	for _, name := range observed {
		wanted[name] = true
	}
	var agents []string
	names := make(map[string]string, len(refs))
	seen := make(map[string]bool, len(refs))
	for _, ref := range refs {
		if ref.ID == "" || !wanted[ref.GroupName] || seen[ref.ID] {
			continue
		}
		seen[ref.ID] = true
		agents = append(agents, ref.ID)
		if ref.Name != "" {
			names[ref.ID] = ref.Name
		}
	}
	if len(agents) == 0 {
		return []work.Run{}, nil
	}
	sort.Strings(agents)

	runs, err := s.hub.Runs(ctx, hub.RunsQuery{
		Agents: agents,
		Since:  since,
		Costs:  costs,
		Cache:  s.subjects,
	})
	if err != nil {
		return nil, err
	}

	// The hub has no notion of a role: a run's role is the suffix of its agent's
	// display name. The page shows an agent by the name the hub gave it, not by the
	// hub's id — an agent the list does not name keeps its id. A run the hub handed
	// back twice is answered once: an invocation id is the run's identity, and a run
	// counted twice would be work counted twice.
	seenRun := make(map[string]bool, len(runs))
	out := make([]work.Run, 0, len(runs))
	for _, r := range runs {
		if r.ID == "" || seenRun[r.ID] {
			continue
		}
		seenRun[r.ID] = true
		if name, ok := names[r.Agent]; ok {
			r.AgentName = name
		} else {
			r.AgentName = r.Agent
		}
		r.Role = RoleOf(r.AgentName)
		out = append(out, r)
	}
	return out, nil
}

// -- the shapes the answers are read out of --------------------------------------------

// runsOfAgent is the runs one agent ran, in the order they came.
func runsOfAgent(runs []work.Run, agent string) []work.Run {
	out := make([]work.Run, 0, len(runs))
	for _, r := range runs {
		if r.Agent == agent {
			out = append(out, r)
		}
	}
	return out
}

// groupsWithRepo is the one group for a repository, or none.
func groupsWithRepo(groups []work.RepoGroup, repo string) []work.RepoGroup {
	out := make([]work.RepoGroup, 0, 1)
	for _, g := range groups {
		if g.Repo == repo {
			out = append(out, g)
		}
	}
	return out
}

// readingOrder lists a repository's items the way the work list shows them: each top-level
// thread, then the pulls filed under it. It is what lets a route that asks for one number find
// a pull request the list itself keeps nested.
func readingOrder(items []work.Item) []work.Item {
	out := make([]work.Item, 0, len(items))
	for _, it := range items {
		out = append(out, it)
		out = append(out, it.PRs...)
	}
	return out
}

// holdsRun reports whether one of these runs is the one asked about.
func holdsRun(runs []work.Run, id string) bool {
	for _, r := range runs {
		if r.ID == id {
			return true
		}
	}
	return false
}

// siblingsOf is an item's runs other than the run asked about — the rest of the work on the
// same issue or pull request.
func siblingsOf(it work.Item, id string) []work.Run {
	out := make([]work.Run, 0, len(it.Runs))
	for _, r := range it.Runs {
		if r.ID != id {
			out = append(out, r)
		}
	}
	return out
}

// costOf adds up the runs whose cost was measured and reports whether all of them were — the
// same pair work.Build reports for an item's own runs, here for the siblings' round. One
// unpriced run makes the total unknown rather than short: a cost nobody measured is an
// absence, not a zero, and a slot that shows one as $0.00 tells the admin their agent was free.
func costOf(runs []work.Run) (float64, bool) {
	var total float64
	known := true
	for _, r := range runs {
		if !r.CostKnown {
			known = false
			continue
		}
		total += r.CostUSD
	}
	return total, known
}
