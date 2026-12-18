package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/hub"
)

// ObserveSetter is the write half of the observed-groups store: SetObservedGroups
// replaces the whole list. The store is the implementation; the service is written
// against the one method it needs.
type ObserveSetter interface {
	SetObservedGroups(ctx context.Context, names []string) error
}

// ObserveState is the observed-groups answer: the group NAMES the plugin observes,
// and — on the write only — the warnings about groups it could not confirm. It is
// the shape both transports answer with — the route's body and the MCP tool's
// text are the same JSON.
type ObserveState struct {
	Groups []string `json:"groups"`

	// Warnings names each stored group for which the caller's own agent list
	// shows no agent — the write's "saved, but check this" half. The read leaves
	// it nil, so GET /api/observe answers {"groups":[...]} alone.
	Warnings []string `json:"warnings,omitempty"`
}

// ObserveService is the observed-groups list's read and write: which AInsel groups
// the plugin observes, read on every work request and edited in the console or over
// MCP. It is shared by design, like WorkService: the routes and the MCP tools run
// the same code and refuse the same way.
type ObserveService struct {
	// hub is the hub the write reads the caller's agent list from, to warn about
	// a group with no visible agent. Nil means there is no hub to read: the read
	// answers, the write is refused.
	hub hub.Client

	// groups is the source the read answers from — the store, in the running
	// plugin — read on every call so a change applies at once.
	groups GroupSource

	// setter is where the write goes, nil when nothing can be stored.
	setter ObserveSetter
}

// NewObserveService builds the observed-groups service.
func NewObserveService(h hub.Client, groups GroupSource, setter ObserveSetter) *ObserveService {
	return &ObserveService{hub: h, groups: groups, setter: setter}
}

// Get answers the observed groups. It is a read of the plugin's own store and asks
// the hub for nothing, so it answers for any caller — the list itself is not
// secret, and the work view reads it on every page anyway.
func (s *ObserveService) Get(ctx context.Context) (ObserveState, error) {
	groups, err := s.observedGroups(ctx)
	if err != nil {
		return ObserveState{}, fmt.Errorf("api: observed groups: %w", err)
	}
	if groups == nil {
		groups = []string{}
	}
	return ObserveState{Groups: groups}, nil
}

// Update replaces the observed list. It is admin-only — the same gate the
// console's own admin routes use — and stores the names as given (trimmed,
// deduped, sorted): the hub's group list is a route the plugin credential does
// not reach, so no name is refused. Instead the write reads the agent list as
// the caller and answers with a warning for each group it shows no agent in —
// a group is observed either way, and the warning is the "check this name" half
// of the answer.
func (s *ObserveService) Update(ctx context.Context, caller *hub.Caller, names []string) (ObserveState, error) {
	if err := adminCallerAllowed(caller); err != nil {
		return ObserveState{}, err
	}

	clean := normalizeGroups(names)

	if s.hub == nil {
		return ObserveState{}, ErrHubNotConfigured
	}
	if s.setter == nil {
		return ObserveState{}, errStore
	}

	// Read the agents first: the read that fails is an error the caller can retry,
	// and nothing is stored until it answers.
	agents, err := s.hub.ListAgents(ctx)
	if err != nil {
		return ObserveState{}, err
	}

	if err := s.setter.SetObservedGroups(ctx, clean); err != nil {
		return ObserveState{}, fmt.Errorf("%w: %v", errStore, err)
	}

	visible := make(map[string]bool, len(agents))
	for _, agent := range agents {
		visible[agent.GroupName] = true
	}
	warnings := []string{}
	for _, name := range clean {
		if !visible[name] {
			warnings = append(warnings, fmt.Sprintf("no agents visible in group %s (typo, or not created yet?)", name))
		}
	}
	return ObserveState{Groups: clean, Warnings: warnings}, nil
}

// observedGroups reads the source, or nothing when there is no source.
func (s *ObserveService) observedGroups(ctx context.Context) ([]string, error) {
	if s.groups == nil {
		return nil, nil
	}
	return s.groups.ObservedGroups(ctx)
}

// adminCallerAllowed is the write gate's caller rule as an error: the observed
// groups are an admin's to set, on either transport. The HTTP handler answers it
// before the service is reached; the MCP tool leaves it to the service, so both
// refuse with the same "admin only" the console reads.
func adminCallerAllowed(caller *hub.Caller) error {
	if caller == nil || caller.Kind != "user" || !caller.IsAdmin {
		return &answerError{status: http.StatusForbidden, message: "admin only"}
	}
	return nil
}

// normalizeGroups is the list's cleaning: trimmed, the empty ones dropped, repeats
// answered once, sorted — so the same names always store the same way, and the
// warnings a write answers are in the order the list is stored.
func normalizeGroups(names []string) []string {
	out := make([]string, 0, len(names))
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// observeGetHandler serves GET /api/observe: the observed-groups read any caller
// may make.
func observeGetHandler(svc *ObserveService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serve(w, r, func(ctx context.Context) (any, error) {
			return svc.Get(ctx)
		})
	})
}

// observePutHandler serves PUT /api/observe: the admin-only write.
func observePutHandler(svc *ObserveService) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serve(w, r, func(ctx context.Context) (any, error) {
			var body struct {
				Groups []string `json:"groups"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				return nil, badRequest("invalid json")
			}
			caller, _ := hub.CallerFromRequest(r)
			return svc.Update(ctx, &caller, body.Groups)
		})
	})
}
