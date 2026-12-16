package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/hub"
)

// callerHeader builds the header the hub leaves on a request it proxied for an
// authenticated caller: the caller's context, JSON in base64url without padding.
func callerHeader(caller hub.Caller) http.Header {
	body, err := json.Marshal(caller)
	if err != nil {
		panic(err)
	}
	return http.Header{"X-Ainsel-Context": {base64.RawURLEncoding.EncodeToString(body)}}
}

// adminCaller is the console admin the hub proxies for: a user, an admin.
func adminCaller() hub.Caller {
	return hub.Caller{PluginID: "forgejo", Kind: "user", Sub: "00u1", Username: "alice", IsAdmin: true}
}

// doObserve issues a request to the observe handler the way the hub proxy would.
func doObserve(t *testing.T, h http.Handler, method, body string, header http.Header) *httptest.ResponseRecorder {
	t.Helper()

	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "/api/observe", reader)
	req.Header.Set("X-Ainsel-Credential", testCredential)
	for name, values := range header {
		for _, v := range values {
			req.Header.Add(name, v)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestGetObserve answers the observed list — empty, not missing, when nothing is
// observed yet.
func TestGetObserve(t *testing.T) {
	h := NewAPI(nil, NewObserveService(&hub.Fake{}, groupList(groupApps), nil))

	rec := doGet(t, h, "/api/observe", testCredential)
	var state ObserveState
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatalf("body is not JSON: %v (%q)", err, rec.Body.String())
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if len(state.Groups) != 1 || state.Groups[0] != groupApps {
		t.Errorf("groups = %v, want [%s]", state.Groups, groupApps)
	}

	// No source observing anything answers an empty list, not a missing one.
	empty := NewAPI(nil, NewObserveService(&hub.Fake{}, groupList(), nil))
	rec = doGet(t, empty, "/api/observe", testCredential)
	if strings.TrimSpace(rec.Body.String()) != `{"groups":[]}` {
		t.Errorf("empty body = %q, want {\"groups\":[]}", rec.Body.String())
	}
}

// TestPutObserveRequiresAdmin is review finding 6: a non-admin edit — over HTTP or
// MCP — is refused with a 403 and nothing is stored.
func TestPutObserveRequiresAdmin(t *testing.T) {
	setter := &recordingSetter{}
	h := NewAPI(nil, NewObserveService(&hub.Fake{}, groupList(), setter))

	cases := map[string]http.Header{
		"no caller": nil,
		"plain user": callerHeader(hub.Caller{
			PluginID: "forgejo", Kind: "user", Sub: "00u2", Username: "bob",
		}),
		"agent": callerHeader(hub.Caller{
			PluginID: "forgejo", Kind: "agent", Sub: "a-1", Username: "apps-developer", IsAdmin: true,
		}),
	}
	for name, header := range cases {
		rec := doObserve(t, h, http.MethodPut, `{"groups":["`+groupApps+`"]}`, header)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403 (body %q)", name, rec.Code, rec.Body.String())
		}
	}
	if len(setter.set) != 0 {
		t.Errorf("a refused write stored %v, want nothing stored", setter.set)
	}
}

// TestPutObserveWarnsAboutGroupsWithoutAgents stores every name as given — the
// hub's group list is a route the plugin credential does not reach, so nothing
// is refused — and answers a warning for each group in which the caller's agent
// list shows no agent.
func TestPutObserveWarnsAboutGroupsWithoutAgents(t *testing.T) {
	setter := &recordingSetter{}
	h := NewAPI(nil, NewObserveService(&hub.Fake{Agents: []hub.Ref{
		{ID: "a-1", Name: "apps-refiner", GroupName: groupApps},
	}}, groupList(), setter))

	rec := doObserve(t, h, http.MethodPut, `{"groups":["ghost","`+groupApps+`","nope"]}`, callerHeader(adminCaller()))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var state ObserveState
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if len(state.Groups) != 3 {
		t.Errorf("groups = %v, want every name stored as given", state.Groups)
	}
	wantWarnings := []string{
		"no agents visible in group ghost (typo, or not created yet?)",
		"no agents visible in group nope (typo, or not created yet?)",
	}
	if len(state.Warnings) != len(wantWarnings) {
		t.Fatalf("warnings = %v, want %v", state.Warnings, wantWarnings)
	}
	for i, want := range wantWarnings {
		if state.Warnings[i] != want {
			t.Errorf("warnings[%d] = %q, want %q", i, state.Warnings[i], want)
		}
	}
	if len(setter.set) != 1 || len(setter.set[0]) != 3 {
		t.Errorf("stored = %v, want the one cleaned list", setter.set)
	}
}

// TestPutObserveStoresTheCleanedList is the write that lands: trimmed, deduped and
// sorted, replaced whole.
func TestPutObserveStoresTheCleanedList(t *testing.T) {
	setter := &recordingSetter{}
	h := NewAPI(nil, NewObserveService(&hub.Fake{Agents: []hub.Ref{
		{ID: "a-1", Name: "apps-refiner", GroupName: groupApps},
		{ID: "a-2", Name: "ai-developer", GroupName: "forgejo-ai"},
	}}, groupList(), setter))

	rec := doObserve(t, h, http.MethodPut, `{"groups":[" forgejo-ai ","`+groupApps+`","forgejo-ai",""]}`, callerHeader(adminCaller()))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	var state ObserveState
	if err := json.Unmarshal(rec.Body.Bytes(), &state); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if len(state.Groups) != 2 || state.Groups[0] != "forgejo-ai" || state.Groups[1] != groupApps {
		t.Errorf("groups = %v, want [forgejo-ai %s] sorted", state.Groups, groupApps)
	}
	if len(setter.set) != 1 || len(setter.set[0]) != 2 {
		t.Errorf("stored = %v, want the one cleaned list", setter.set)
	}
}

// TestPutThenWorkUsesNewGroups is the no-restart rule: a list set through the API
// is what the very next work read observes.
func TestPutThenWorkUsesNewGroups(t *testing.T) {
	st := testStore(t)
	spy := newSpy()
	workAPI := NewAPI(NewWorkService(spy, st, testBase, st), nil)
	observeAPI := NewAPI(nil, NewObserveService(&hub.Fake{Agents: []hub.Ref{
		{ID: "a-1", Name: "apps-refiner", GroupName: groupApps},
	}}, st, st))

	// Before anything is observed the work view is empty and says why.
	rec := doGet(t, workAPI, "/api/work", testCredential)
	var empty struct {
		Repos  []decodedGroup `json:"repos"`
		Reason string         `json:"reason"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if len(empty.Repos) != 0 || empty.Reason != NoGroupsObservedReason {
		t.Errorf("empty work answer = %+v, want no repos and the not-observed-yet reason", empty)
	}

	rec = doObserve(t, observeAPI, http.MethodPut, `{"groups":["`+groupApps+`"]}`, callerHeader(adminCaller()))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}

	// The very next work read observes the new groups, with no restart.
	rec = doGet(t, workAPI, "/api/work", testCredential)
	var after struct {
		Repos  []decodedGroup `json:"repos"`
		Reason string         `json:"reason"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &after); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if len(after.Repos) == 0 {
		t.Fatalf("work answer has no repos after the list was set: %q", rec.Body.String())
	}
	if after.Reason != "" {
		t.Errorf("reason = %q, want none once groups are observed", after.Reason)
	}
}

// recordingSetter records what was stored, and is the setter a test reads instead
// of a database.
type recordingSetter struct {
	set [][]string
}

func (s *recordingSetter) SetObservedGroups(_ context.Context, names []string) error {
	s.set = append(s.set, names)
	return nil
}
