/**
 * SettingsPage holds the plugin's one setting: the AInsel groups it observes.
 * The plugin only observes — every figure on the Live and Work pages is read
 * from the agents of the observed groups — so this list is what decides what
 * any page shows, and this page is where it is set (the MCP tool
 * `observe_update` writes the same list).
 *
 * The page is a draft editor over the stored list: GET /observe loads the
 * names, an admin adds (picked from the groups the hub lists for the caller —
 * the hub resolved them onto the plugin context, which is the only group list
 * the UI ever sees) or removes names, and Save sends the whole list with
 * PUT /observe. The server is the authority on both gates: a non-admin's save
 * comes back 403, and a name the hub's group list does not hold comes back 422
 * naming it — either message is shown as it arrived, and nothing stored moves.
 *
 * A non-admin sees the list read-only: the context says who they are
 * (`user.isAdmin`), so the edit controls are not drawn rather than drawn and
 * refused. The refusal is still the backstop — the manifest's page visibility
 * is not a security boundary, the server's gate is.
 */

import { useEffect, useState } from "react";
import { Button, Field, Input, Notice, Panel, Select, usePluginContext } from "@ainsel/plugin-sdk";
import { asApiError, getObserve, putObserve } from "./api";

export function SettingsPage() {
  const { api, user } = usePluginContext();

  // The stored list, or null while it loads; the draft is what Save would send.
  const [stored, setStored] = useState<string[] | null>(null);
  const [draft, setDraft] = useState<string[]>([]);
  const [picked, setPicked] = useState("");
  const [loadError, setLoadError] = useState<string | null>(null);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    let current = true;
    getObserve(api)
      .then((response) => {
        if (!current) return;
        setStored(response.groups);
        setDraft(response.groups);
      })
      .catch((err) => {
        if (current) setLoadError(asApiError(err).message ?? "Could not load the observed groups.");
      });
    return () => {
      current = false;
    };
  }, [api]);

  const isAdmin = user.isAdmin;
  const dirty = stored !== null && draft.join("\u0000") !== stored.join("\u0000");

  // The add-picker draws over the groups the hub lists for the caller, less
  // the ones already in the draft.
  const available = user.groups.map((group) => group.name).filter((name) => !draft.includes(name));

  function addGroup() {
    if (picked === "" || draft.includes(picked)) return;
    setDraft([...draft, picked]);
    setPicked("");
    setSaved(false);
  }

  function removeGroup(name: string) {
    setDraft(draft.filter((group) => group !== name));
    setSaved(false);
  }

  function save() {
    setSaving(true);
    setSaveError(null);
    setSaved(false);
    putObserve(api, draft)
      .then((response) => {
        setStored(response.groups);
        setDraft(response.groups);
        setSaved(true);
      })
      .catch((err) => {
        const failure = asApiError(err);
        setSaveError(failure.message ?? "Could not save the observed groups.");
      })
      .finally(() => setSaving(false));
  }

  function discard() {
    if (stored === null) return;
    setDraft(stored);
    setPicked("");
    setSaveError(null);
    setSaved(false);
  }

  return (
    <Panel className="forgejo-settings" title="Settings">
      <div className="stack gap-sm">
        <p className="text-sm text-muted flush" style={{ maxWidth: 640 }}>
          The AInsel groups whose agents' work this plugin shows. Set them here or over MCP (
          <code className="text-mono">observe_update</code>); a change applies at once, no restart.
        </p>

        {loadError !== null ? (
          <Notice variant="err">{loadError}</Notice>
        ) : stored === null ? (
          <p className="forgejo-status flush">Loading...</p>
        ) : (
          <>
            {draft.length === 0 ? (
              <p className="text-sm text-muted flush">No groups are observed yet — this plugin shows no work.</p>
            ) : (
              <ul className="stack gap-xs flush forgejo-observe-list">
                {draft.map((name) => (
                  <li key={name} className="cluster gap-sm between">
                    <span className="text-mono">{name}</span>
                    {isAdmin ? (
                      <Button className="forgejo-observe-remove" onClick={() => removeGroup(name)}>
                        {`Remove ${name}`}
                      </Button>
                    ) : null}
                  </li>
                ))}
              </ul>
            )}

            {isAdmin ? (
              <div className="cluster gap-sm top">
                {available.length > 0 ? (
                  <div style={{ flex: "1 1 240px", minWidth: 0 }}>
                    <Field label="Group to observe" htmlFor="forgejo-observe-add">
                      <Select
                        id="forgejo-observe-add"
                        value={picked}
                        onChange={setPicked}
                        emptyLabel="Choose a group"
                        options={available.map((name) => ({ value: name, label: name }))}
                      />
                    </Field>
                  </div>
                ) : (
                  <div style={{ flex: "1 1 240px", minWidth: 0 }}>
                    <Field
                      label="Group to observe"
                      htmlFor="forgejo-observe-add"
                      hint="No further groups are listed for you — type the name; the hub refuses one it does not hold."
                    >
                      <Input
                        id="forgejo-observe-add"
                        value={picked}
                        onChange={(e: { target: { value: string } }) => setPicked(e.target.value)}
                        placeholder="group name"
                      />
                    </Field>
                  </div>
                )}
                <Button className="forgejo-observe-add-btn" onClick={addGroup} disabled={picked === ""}>
                  Add
                </Button>
              </div>
            ) : (
              <p className="text-sm text-muted flush">Only an admin can change the observed groups.</p>
            )}

            {isAdmin ? (
              <div className="cluster gap-sm">
                <Button onClick={save} disabled={!dirty || saving}>
                  {saving ? "Saving..." : "Save"}
                </Button>
                <Button onClick={discard} disabled={!dirty || saving}>
                  Discard
                </Button>
                {saved ? <span className="text-sm text-muted">Saved.</span> : null}
              </div>
            ) : null}

            {saveError !== null ? <Notice variant="err">{saveError}</Notice> : null}
          </>
        )}
      </div>
    </Panel>
  );
}
