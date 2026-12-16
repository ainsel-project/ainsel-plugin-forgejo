package hub

import (
	"context"
	"time"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/forge"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/work"
)

// Client is the hub as this plugin needs it: the runs the plugin shows work from,
// the agents whose runs those are, and the groups the observed-groups write is
// validated against. It is the contract the API and the MCP tools code against —
// HTTPClient is the one that talks to a real hub, Fake is the one the tests hand
// them.
//
// Everything on it is called as a caller: with a credential on the context
// (WithCredential) the call is made as that user. AInsel decides what they may
// see — a group the caller cannot read contributes no agents, and its runs are
// simply absent.
type Client interface {
	// Runs lists the runs the hub recorded as the query asks — each with the issue or
	// pull request it was about and, when the query asks for costs, what it cost. A
	// query that names no agent reads nothing and returns no runs.
	Runs(ctx context.Context, q RunsQuery) ([]work.Run, error)

	// ListAgents returns the agents the caller may see, with the group each lives
	// in by name: the read path picks the agents to read by filtering this list by
	// the observed group names.
	ListAgents(ctx context.Context) ([]Ref, error)

	// ListGroups returns the AInsel groups the caller may see, as the caller:
	// the hub lists a group to any authenticated user, so this is the whole group
	// list, not a filtered one. It is what the observed-groups write is validated
	// against — a group the caller cannot see is a group the plugin refuses to
	// observe on the caller's behalf.
	ListGroups(ctx context.Context) ([]Ref, error)
}

// SubjectCache keeps what each event was about, so an event is read from the hub once.
// The plugin's own store answers it: an event payload never changes once received, so
// the subject derived from it never changes either — and a page load should not pay a
// full payload fetch for a question that was answered on the last one.
type SubjectCache interface {
	Subjects(ctx context.Context, eventIDs []string) (map[string]forge.Subject, error)
	PutSubjects(ctx context.Context, subjects map[string]forge.Subject, readAt time.Time) error
}

// RunsQuery names the reads one Runs call is prepared to make. It is a struct rather
// than three arguments because the three are not the same kind of thing: two of them
// scope what the hub is asked for, and one says whether a whole endpoint is worth
// reading at all.
//
// Every field narrows the read. A Runs call that names nothing is a call that wants
// nothing, so it asks the hub nothing rather than reading everything and filtering.
type RunsQuery struct {
	// Connectors are the runs whose event came from these connectors; an empty
	// list names no connector and keeps every run of the named agents — the work
	// read path names agents, not connectors.
	Connectors []string

	// Agents are the agents whose invocations to read. The hub's invocation listing
	// is read once, paginated to the end, and only the invocations of these agents
	// are kept. None → no runs.
	Agents []string

	// Since is how far back to read.
	Since time.Time

	// Costs says whether to read the token cost metrics. False leaves every run's cost
	// unknown — the now page shows work that has not finished, where a cost is not
	// asked for and the endpoint is not worth a round trip.
	Costs bool

	// Cache is where the subjects of already-read events are kept and read back, so
	// an event is fetched from the hub at most once. Nil means there is no cache: the
	// hub answers for every event, as it always did.
	Cache SubjectCache
}

// Ref is one AInsel resource reduced to what the plugin does with it: the id to act
// on it by and the name to show or refer to it with. Which of the two a caller needs
// differs per resource and is spelled out on the method that returns it.
//
// The tags are the hub's list items' field names: a Ref is what an item is decoded
// into, with everything the plugin does not use left off.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`

	// GroupName and GroupID are where the resource lives — the agent list carries
	// them, and the work read path picks the agents to read by group NAME. A
	// caller who cannot read a group is not handed its agents at all, so a group
	// the caller may not see is simply absent from a list read as that caller.
	GroupName string `json:"groupName,omitempty"`
	GroupID   string `json:"groupId,omitempty"`
}
