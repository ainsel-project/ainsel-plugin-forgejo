package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/api"
	"github.com/ainsel-project/ainsel-plugin-forgejo/internal/settings"
	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

// The five settings tools are the Settings page over MCP: read and edit the role
// settings, read and replace the Forgejo instance list, and "Check now". They wrap
// the same api.SettingsService the page's routes serve from — a save through a tool
// reconciles exactly what a save on the page does — and they carry the same gate as
// the setup tools: an admin user with a credential, or "admin only". Their audience
// is "operator" in the manifest, so the hub never merges them into an agent's tools.

func settingsGetTool() mcp.Tool {
	return mcp.NewTool("settings_get",
		mcp.WithDescription("Read the plugin's settings: every (role, field) with its effective value, whether an admin edited it (dirty), and the shipped default behind it. Provider keys always read empty — the plugin keeps no copy; their home is the role's agents."),
		readOnlyHints(),
	)
}

func settingsUpdateTool() mcp.Tool {
	return mcp.NewTool("settings_update",
		mcp.WithDescription("Edit the plugin's settings, the same save the Settings page makes: each entry sets a field's value for a role (or resets it to the shipped default), the batch is validated as a whole — a refused batch writes nothing and names each bad field — and a saved batch is reconciled straight onto the installs' agents, personas, MCP rows or triggers it touches. Read settings_get first for the field names. A provider key entry is written onto the role's agents and never stored here."),
		mcp.WithArray("settings", mcp.Required(),
			mcp.Description("The edits, one per (role, field)."),
			mcp.Items(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"role":  map[string]any{"type": "string", "description": "refiner, developer or reviewer."},
					"field": map[string]any{"type": "string", "description": "A field name as settings_get lists it, e.g. llmModel."},
					"value": map[string]any{"type": "string", "description": "The new value. Ignored on a reset."},
					"reset": map[string]any{"type": "boolean", "description": "true re-adopts the shipped default and clears the edit."},
				},
				"required":             []string{"role", "field"},
				"additionalProperties": false,
			}),
		),
		writeHints(),
	)
}

func settingsReconcileTool() mcp.Tool {
	return mcp.NewTool("settings_reconcile",
		mcp.WithDescription("\"Check now\": run one drift pass over every install — agents, personas, MCP rows and triggers set back to what the settings say — and ask the hub whether each role's (provider, model) pair can serve a request. Answers what was corrected, what the hub refused, and each LLM check."),
		writeHints(),
	)
}

func instancesGetTool() mcp.Tool {
	return mcp.NewTool("instances_get",
		mcp.WithDescription("List the Forgejo instances the plugin is configured for (name and address) — the only addresses setup_plan and setup_apply accept."),
		readOnlyHints(),
	)
}

func instancesUpdateTool() mcp.Tool {
	return mcp.NewTool("instances_update",
		mcp.WithDescription("Replace the whole Forgejo instance list. A refused list names each bad row and changes nothing; an empty list clears it. Answers the stored list with normalized addresses."),
		mcp.WithArray("instances", mcp.Required(),
			mcp.Description("The full list of instances to keep."),
			mcp.Items(map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":    map[string]any{"type": "string", "description": "The label the wizard shows."},
					"baseUrl": map[string]any{"type": "string", "description": "The instance's address, e.g. https://forgejo.example.com."},
				},
				"required":             []string{"name", "baseUrl"},
				"additionalProperties": false,
			}),
		),
		writeHints(),
	)
}

// writeHints marks the settings writes: they change state the plugin owns and
// reconcile it onto hub resources, without deleting anything of their own.
func writeHints() mcp.ToolOption {
	return func(t *mcp.Tool) {
		mcp.WithReadOnlyHintAnnotation(false)(t)
		mcp.WithDestructiveHintAnnotation(false)(t)
		mcp.WithIdempotentHintAnnotation(true)(t)
		mcp.WithOpenWorldHintAnnotation(true)(t)
	}
}

// settingsResult renders a service answer as tool output: a refused save is the
// same {error, fields} JSON the route answers its 400 with, anything else the
// route's own refusal text.
func settingsResult(v any, err error) (*mcp.CallToolResult, error) {
	if err != nil {
		var invalid *api.InvalidSettingsError
		if errors.As(err, &invalid) {
			body, mErr := json.Marshal(invalid)
			if mErr != nil {
				return mcp.NewToolResultError("could not encode the answer"), nil
			}
			return mcp.NewToolResultError(string(body)), nil
		}
		return mcp.NewToolResultError(setupErrorText(err)), nil
	}
	return jsonResult(v)
}

// decodeArg reads one structured argument by re-encoding it into dst: the client
// sends JSON, mcp-go hands it over as maps and slices, and this is the one place
// that turns it back into the service's types, refusing unknown keys.
func decodeArg(req mcp.CallToolRequest, name string, dst any) error {
	raw, ok := req.GetArguments()[name]
	if !ok || raw == nil {
		return fmt.Errorf("%s is required", name)
	}
	body, err := json.Marshal(raw)
	if err != nil {
		return fmt.Errorf("%s: %v", name, err)
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%s: %v", name, err)
	}
	return nil
}

func settingsGetHandler(svc *api.SettingsService) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if _, refused := setupCaller(ctx); refused != nil {
			return refused, nil
		}
		out, err := svc.All(ctx)
		return settingsResult(struct {
			Settings []settings.Setting `json:"settings"`
		}{out}, err)
	}
}

func settingsUpdateHandler(svc *api.SettingsService) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if _, refused := setupCaller(ctx); refused != nil {
			return refused, nil
		}
		var edits []api.SettingEdit
		if err := decodeArg(req, "settings", &edits); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		out, err := svc.Update(ctx, api.EditsOf(edits))
		return settingsResult(out, err)
	}
}

func settingsReconcileHandler(svc *api.SettingsService) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if _, refused := setupCaller(ctx); refused != nil {
			return refused, nil
		}
		sum, err := svc.Reconcile(ctx)
		return settingsResult(sum, err)
	}
}

func instancesGetHandler(svc *api.SettingsService) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if _, refused := setupCaller(ctx); refused != nil {
			return refused, nil
		}
		out, err := svc.Instances(ctx)
		return settingsResult(struct {
			Instances []settings.Instance `json:"instances"`
		}{out}, err)
	}
}

func instancesUpdateHandler(svc *api.SettingsService) mcpserver.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if _, refused := setupCaller(ctx); refused != nil {
			return refused, nil
		}
		var list []settings.Instance
		if err := decodeArg(req, "instances", &list); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		out, err := svc.SaveInstances(ctx, list)
		return settingsResult(struct {
			Instances []settings.Instance `json:"instances"`
		}{out}, err)
	}
}
