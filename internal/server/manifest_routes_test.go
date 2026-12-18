package server

import (
	"slices"
	"strings"
	"testing"

	forgejo "github.com/ainsel-project/ainsel-plugin-forgejo"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/manifest"
)

// routes builds a manifest that declares the paths New mounts, with one field
// left for a test to break.
func routes(apiBase, mcpPath, uiEntry string) *manifest.Manifest {
	m := &manifest.Manifest{ID: "forgejo", DisplayName: "Forgejo", Version: "0.1.0", PluginAPI: "1.1"}
	if apiBase != "" {
		m.API = &manifest.APISpec{BasePath: apiBase}
	}
	if mcpPath != "" {
		m.MCP = &manifest.MCPSpec{Path: mcpPath}
	}
	if uiEntry != "" {
		m.UI = &manifest.UISpec{Entry: uiEntry}
	}
	return m
}

// TestCheckManifestRoutes pins the startup cross-check: the manifest is what the
// hub proxies by, the mounts are what the binary serves, and a manifest that
// renames a path without the route moving produces a plugin that looks healthy
// and answers nothing. Every mismatch has to say which side to fix.
func TestCheckManifestRoutes(t *testing.T) {
	tests := []struct {
		name       string
		m          *manifest.Manifest
		wantErr    string // substring of the joined error; "" means no error wanted
		wantAbsent string // substring that must NOT appear in the error
	}{
		{
			name: "all three match the mounts",
			m:    routes("/api", "/mcp", "/ui/index.js"),
		},
		{
			name:       "api.basePath renamed",
			m:          routes("/apis", "/mcp", "/ui/index.js"),
			wantErr:    `api.basePath is "/apis"`,
			wantAbsent: "mcp.path",
		},
		{
			name:    "api section missing",
			m:       routes("", "/mcp", "/ui/index.js"),
			wantErr: `api.basePath`,
		},
		{
			name:    "mcp.path renamed",
			m:       routes("/api", "/mcp/v2", "/ui/index.js"),
			wantErr: `mcp.path is "/mcp/v2"`,
		},
		{
			name:    "mcp section missing",
			m:       routes("/api", "", "/ui/index.js"),
			wantErr: `mcp.path`,
		},
		{
			name:    "ui.entry outside the served prefix",
			m:       routes("/api", "/mcp", "/plugins/forgejo/index.js"),
			wantErr: `ui.entry is "/plugins/forgejo/index.js"`,
		},
		{
			name:    "ui.entry is the bare prefix",
			m:       routes("/api", "/mcp", "/ui"),
			wantErr: `ui.entry is "/ui"`,
		},
		{
			name:    "ui section missing",
			m:       routes("/api", "/mcp", ""),
			wantErr: `ui.entry`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckManifestRoutes(tt.m)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("CheckManifestRoutes = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("CheckManifestRoutes = nil, want an error mentioning %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want it to mention %q", err, tt.wantErr)
			}
			// A mismatch must not drag the other checks' wording along, or the
			// message stops telling the author which line to edit.
			if tt.wantAbsent != "" && strings.Contains(err.Error(), tt.wantAbsent) {
				t.Errorf("error = %v, should not mention %q", err, tt.wantAbsent)
			}
		})
	}

	t.Run("two mismatches are both reported", func(t *testing.T) {
		// Both problems at once, so a copier who renamed two paths fixes both on
		// the first run instead of one per restart.
		err := CheckManifestRoutes(routes("/apis", "/mcp/v2", "/ui/index.js"))
		if err == nil {
			t.Fatal("CheckManifestRoutes = nil, want both mismatches")
		}
		for _, want := range []string{`api.basePath is "/apis"`, `mcp.path is "/mcp/v2"`} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want it to mention %q", err, want)
			}
		}
	})
}

// TestCheckManifestRoutesShippedManifest runs the check against the manifest this
// plugin ships and embeds: it is the manifest the server serves, so it has to pass
// the check that same server applies to a plugin's manifest at register time.
func TestCheckManifestRoutesShippedManifest(t *testing.T) {
	m, err := manifest.Parse(forgejo.ManifestJSON)
	if err != nil {
		t.Fatalf("parse embedded manifest: %v", err)
	}
	if err := CheckManifestRoutes(m); err != nil {
		t.Errorf("the shipped manifest fails its own route check: %v", err)
	}
}

// TestShippedManifestIsValid checks the manifest the plugin ships with against
// the platform rules: it must parse, identify itself as the forgejo plugin,
// target a plugin API the host accepts, name the component each of its pages
// renders, fill known slots, and ask for the permissions it uses.
func TestShippedManifestIsValid(t *testing.T) {
	m, err := manifest.Parse(forgejo.ManifestJSON)
	if err != nil {
		t.Fatalf("Parse(shipped manifest) = error, want none: %v", err)
	}
	if m.ID != "forgejo" {
		t.Errorf("manifest ID = %q, want %q", m.ID, "forgejo")
	}
	ok, err := manifest.Compatible(m.PluginAPI, manifest.HostAPIVersion)
	if err != nil {
		t.Fatalf("Compatible(%q, %q) = error, want none: %v", m.PluginAPI, manifest.HostAPIVersion, err)
	}
	if !ok {
		t.Errorf("Compatible(%q, %q) = false, want true", m.PluginAPI, manifest.HostAPIVersion)
	}
	if m.UI == nil {
		t.Fatal("manifest has no ui spec, want pages and slots to be set")
	}

	// The console imports the bundle once and resolves each page by the name in
	// ui.pages[].component, so every page has to name an export the bundle has.
	// Three pages and nothing else: Live, Work and Settings. Settings is no one's
	// secret — a non-admin reads the observed-groups list there, the edit controls
	// are what the page hides from them — so no page carries an admin visibility.
	wantPages := []struct {
		path       string
		component  string
		visibility string
	}{
		{"/now", "LivePage", ""},
		{"/work", "WorkPage", ""},
		{"/settings", "SettingsPage", ""},
	}
	byPath := make(map[string]manifest.Page, len(m.UI.Pages))
	for _, page := range m.UI.Pages {
		byPath[page.Path] = page
	}
	if len(m.UI.Pages) != len(wantPages) {
		t.Errorf("manifest has %d pages, want exactly %d: %+v", len(m.UI.Pages), len(wantPages), m.UI.Pages)
	}
	for _, want := range wantPages {
		page, ok := byPath[want.path]
		if !ok {
			t.Fatalf("manifest has no page at path %q: %+v", want.path, m.UI.Pages)
		}
		if page.Component != want.component {
			t.Errorf("page %q component = %q, want %q", want.path, page.Component, want.component)
		}
		if page.Visibility != want.visibility {
			t.Errorf("page %q visibility = %q, want %q", want.path, page.Visibility, want.visibility)
		}
	}

	// Only the four slot ids AInsel accepts, and this plugin fills two of them.
	for slot, component := range map[string]string{
		"invocation.panel": "ForgejoInvocationPanel",
		"agent.panel":      "ForgejoAgentPanel",
	} {
		if got := m.UI.Slots[slot]; got != component {
			t.Errorf(`ui.slots[%q] = %q, want %q`, slot, got, component)
		}
	}
	if len(m.UI.Slots) != 2 {
		t.Errorf("manifest fills %d slots, want the invocation and the agent panel", len(m.UI.Slots))
	}

	// What the plugin asks for is the whole ask, and every entry of it is the
	// whole ask in miniature: an entry the platform does not know is refused by
	// Parse, and one it knows but this plugin never calls is a grant no admin
	// needs to weigh. The three are exactly the reads internal/hub makes on the
	// hub, and each maps to a route rule in the hub's plugin route gate:
	// agents:read for GET /api/v1/agents (ListAgents), invocations:read for GET
	// /api/v1/invocations and /api/v1/events/{id} (Runs), observability:read for
	// GET /api/v1/observability/metrics/tokens/by-event (the token metrics).
	// There is no groups permission to ask for: the hub's vocabulary has none,
	// and GET /api/v1/groups is listed there as a route the plugin credential
	// does not reach at all — the observed-groups write stores the names it is
	// given and reads only the caller's agent list, which agents:read reaches.
	wantPermissions := []string{
		"invocations:read",
		"observability:read",
		"agents:read",
	}
	got := append([]string(nil), m.Permissions...)
	slices.Sort(got)
	slices.Sort(wantPermissions)
	if !slices.Equal(got, wantPermissions) {
		t.Errorf("manifest permissions = %v, want %v", got, wantPermissions)
	}

	// The plugin contributes no skill rows: every route of an observation-only
	// plugin has an MCP tool, and a skill document would be a second, stale way
	// to say the same thing.
	if len(m.Skills) != 0 {
		t.Errorf("manifest declares %d skills (%+v), want none", len(m.Skills), m.Skills)
	}

	// Every API route has an MCP tool (the parity test in internal/mcp pins the
	// tools themselves); this pins the audience each is exposed to: the six
	// reads answer any caller, the one write is for the operator.
	wantAudience := map[string]string{
		"list_now":            manifest.AudienceBoth,
		"list_work":           manifest.AudienceBoth,
		"get_work_item":       manifest.AudienceBoth,
		"get_agent_work":      manifest.AudienceBoth,
		"get_invocation_work": manifest.AudienceBoth,
		"observe_get":         manifest.AudienceBoth,
		"observe_update":      manifest.AudienceOperator,
	}
	if m.MCP == nil {
		t.Fatal("manifest has no mcp spec, want the seven tools' audiences")
	}
	if len(m.MCP.Audience) != len(wantAudience) {
		t.Errorf("manifest declares %d tool audiences (%v), want %d", len(m.MCP.Audience), m.MCP.Audience, len(wantAudience))
	}
	for tool, want := range wantAudience {
		if got := m.MCP.Audience[tool]; got != want {
			t.Errorf("mcp.audience[%q] = %q, want %q", tool, got, want)
		}
	}
}

// TestShippedManifestRejectsUnknownField checks that the shipped manifest is
// still parsed strictly: a key the schema does not know about must be rejected,
// not silently dropped.
func TestShippedManifestRejectsUnknownField(t *testing.T) {
	// Take the shipped manifest and append an "extra" member before the
	// closing brace.
	body := strings.TrimSpace(string(forgejo.ManifestJSON))
	if !strings.HasSuffix(body, "}") {
		t.Fatalf("shipped manifest does not end with '}': %q", body)
	}
	data := strings.TrimSuffix(body, "}") + `,"extra":1}`

	_, err := manifest.Parse([]byte(data))
	if err == nil {
		t.Fatal("Parse(manifest with unknown field) = nil error, want rejection")
	}
	if !strings.Contains(err.Error(), "unknown field") {
		t.Errorf("Parse error = %v, want it to contain %q", err, "unknown field")
	}
}
