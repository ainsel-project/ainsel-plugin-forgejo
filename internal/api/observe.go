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

// ObserveState is the observed-groups answer: the group NAMES the plugin observes.
// It is the shape both transports answer with — the route's body and the MCP tool's
// text are the same JSON.
type ObserveState struct {
	Groups []string `json:"groups"`
}

// ObserveService is the observed-groups list's read and write: which AInsel groups
// the plugin observes, read on every work request and edited in the console or over
// MCP. It is shared by design, like WorkService: the routes and the MCP tools run
// the same code and refuse the same way.
type ObserveService struct {
	// hub is the hub whose group list the write is validated against, read as the
	// caller. Nil means there is no hub to validate against: the read answers, the
	// write is refused.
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

// Update replaces the observed list. It is admin-only — the same gate the setup
// routes use, on either transport — and refuses a name the hub's group list, read
// as the caller, does not contain: the plugin observes groups that exist and that
// this caller may see, and a 422 naming the unknown ones is the answer a caller
// can act on. Nothing is stored when any name is refused.
func (s *ObserveService) Update(ctx context.Context, caller *hub.Caller, names []string) (ObserveState, error) {
	if err := setupCallerAllowed(caller); err != nil {
		return ObserveState{}, err
	}

	clean := normalizeGroups(names)

	if s.hub == nil {
		return ObserveState{}, ErrHubNotConfigured
	}
	refs, err := s.hub.ListGroups(ctx)
	if err != nil {
		return ObserveState{}, err
	}
	known := make(map[string]bool, len(refs))
	for _, ref := range refs {
		known[ref.Name] = true
	}
	var unknown []string
	for _, name := range clean {
		if !known[name] {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		return ObserveState{}, &answerError{
			status:  http.StatusUnprocessableEntity,
			message: fmt.Sprintf("unknown groups: %s", strings.Join(unknown, ", ")),
		}
	}

	if s.setter == nil {
		return ObserveState{}, errStore
	}
	if err := s.setter.SetObservedGroups(ctx, clean); err != nil {
		return ObserveState{}, fmt.Errorf("%w: %v", errStore, err)
	}
	return ObserveState{Groups: clean}, nil
}

// observedGroups reads the source, or nothing when there is no source.
func (s *ObserveService) observedGroups(ctx context.Context) ([]string, error) {
	if s.groups == nil {
		return nil, nil
	}
	return s.groups.ObservedGroups(ctx)
}

// normalizeGroups is the list's cleaning: trimmed, the empty ones dropped, repeats
// answered once, sorted — so the same names always validate and store the same
// way, and the unknown list a refusal names is in the order it is answered.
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

// NewObserve serves the observed-groups routes: the read any caller may make and
// the admin-only write. They are plain handlers like the work routes — mounted
// under the manifest's api.basePath, reached through the hub proxy with the
// caller and the credential on the request.
func NewObserve(svc *ObserveService) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/observe", func(w http.ResponseWriter, r *http.Request) {
		serve(w, r, func(ctx context.Context) (any, error) {
			return svc.Get(ctx)
		})
	})

	mux.HandleFunc("PUT /api/observe", func(w http.ResponseWriter, r *http.Request) {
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

	return mux
}
