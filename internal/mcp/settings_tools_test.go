package mcp

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/api"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/settings"
)

// testSettingsService is the settings path over a fresh store, with no hub to
// reconcile against: a save writes rows and triggers nothing.
func testSettingsService(t *testing.T) *api.SettingsService {
	t.Helper()
	s, err := settings.Open(t.TempDir())
	if err != nil {
		t.Fatalf("settings.Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return api.NewSettingsService(s, nil, nil)
}

func settingsServed(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(NewHandler("0.1.0", testService(t), testObserveService(t), testSetupService(t), testSettingsService(t)))
	t.Cleanup(srv.Close)
	return srv.URL
}

func settingValue(t *testing.T, text, role, field string) (string, bool) {
	t.Helper()
	var out struct {
		Settings []settings.Setting `json:"settings"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("decode settings: %v (%s)", err, text)
	}
	for _, s := range out.Settings {
		if s.Role == role && s.Field == field {
			return s.Value, s.Dirty
		}
	}
	t.Fatalf("no %s.%s in %s", role, field, text)
	return "", false
}

// An edit saved through settings_update is what settings_get reads back, and a
// reset re-adopts the shipped default — the Settings page's save, over MCP.
func TestSettingsToolsRoundTrip(t *testing.T) {
	url := settingsServed(t)

	callSetupOK(t, url, "settings_update", map[string]any{"settings": []any{
		map[string]any{"role": "developer", "field": settings.FieldLLMModel, "value": "qwen4-35b-a3b"},
	}})
	got := callSetupOK(t, url, "settings_get", nil)
	if v, dirty := settingValue(t, got, "developer", settings.FieldLLMModel); v != "qwen4-35b-a3b" || !dirty {
		t.Fatalf("developer.llmModel = %q (dirty %v), want the saved qwen4-35b-a3b", v, dirty)
	}

	callSetupOK(t, url, "settings_update", map[string]any{"settings": []any{
		map[string]any{"role": "developer", "field": settings.FieldLLMModel, "reset": true},
	}})
	got = callSetupOK(t, url, "settings_get", nil)
	if v, dirty := settingValue(t, got, "developer", settings.FieldLLMModel); v != settings.DefaultLLMModel || dirty {
		t.Fatalf("after reset developer.llmModel = %q (dirty %v), want the default", v, dirty)
	}
}

// A refused batch is a tool error carrying the route's {error, fields} body, and
// nothing in the batch is written.
func TestSettingsUpdateRefusesABadBatch(t *testing.T) {
	url := settingsServed(t)
	got := callTool(t, url, adminCaller(t), "settings_update", map[string]any{"settings": []any{
		map[string]any{"role": "developer", "field": settings.FieldLLMModel, "value": "kept-out"},
		map[string]any{"role": "developer", "field": settings.FieldLLMProvider, "value": "nope"},
	}})
	if !got.IsError || !strings.Contains(got.Text, `"fields"`) || !strings.Contains(got.Text, settings.FieldLLMProvider) {
		t.Fatalf("settings_update = %+v, want a tool error naming llmProvider", got)
	}
	after := callSetupOK(t, url, "settings_get", nil)
	if v, _ := settingValue(t, after, "developer", settings.FieldLLMModel); v != settings.DefaultLLMModel {
		t.Fatalf("a refused batch wrote llmModel = %q", v)
	}
}

// The settings tools carry the setup gate: a non-admin caller is refused, and an
// unknown key in an edit is refused rather than ignored.
func TestSettingsToolsRefuseNonAdminsAndUnknownKeys(t *testing.T) {
	url := settingsServed(t)
	for _, name := range []string{"settings_get", "settings_reconcile", "instances_get"} {
		if got := callTool(t, url, setupCallerHeader(t, false, ""), name, nil); !got.IsError || got.Text != "admin only" {
			t.Errorf("%s as a non-admin = %+v, want \"admin only\"", name, got)
		}
	}
	got := callTool(t, url, adminCaller(t), "settings_update", map[string]any{"settings": []any{
		map[string]any{"role": "developer", "field": settings.FieldLLMModel, "value": "x", "typo": true},
	}})
	if !got.IsError || !strings.Contains(got.Text, "typo") {
		t.Fatalf("settings_update with an unknown key = %+v, want it refused", got)
	}
}

// The instance list is replaced whole through instances_update and read back by
// instances_get; settings_reconcile without a hub says so.
func TestInstancesToolsAndReconcileWithoutAHub(t *testing.T) {
	url := settingsServed(t)
	callSetupOK(t, url, "instances_update", map[string]any{"instances": []any{
		map[string]any{"name": "main", "baseUrl": "https://forgejo.example.com/"},
	}})
	got := callSetupOK(t, url, "instances_get", nil)
	if !strings.Contains(got, `"baseUrl":"https://forgejo.example.com"`) {
		t.Fatalf("instances_get = %s, want the normalized address", got)
	}
	if res := callTool(t, url, adminCaller(t), "settings_reconcile", nil); !res.IsError {
		t.Fatalf("settings_reconcile with no hub = %+v, want a refusal", res)
	}
}
