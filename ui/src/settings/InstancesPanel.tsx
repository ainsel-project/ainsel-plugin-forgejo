// The Forgejo addresses an install may be created against. The setup wizard's
// Instance step selects over this list and the plan refuses an address outside it,
// so an install cannot point at a host nobody configured. The rows are the draft
// when one is open, so an address half-typed is visible rather than held.

import { Button, Input, Notice } from "@ainsel/plugin-sdk";
import type { ChangeEvent } from "react";
import type { ForgejoInstance } from "../api";
import { cardStyle } from "./model";

export function InstancesPanel({
  instances,
  draftInstances,
  instancePending,
  instanceErrors,
  instanceError,
  instanceSaving,
  editInstance,
  addInstance,
  removeInstance,
  saveInstances,
  discardInstances,
}: {
  instances: ForgejoInstance[];
  draftInstances: ForgejoInstance[];
  instancePending: boolean;
  instanceErrors: Record<string, string>;
  instanceError: string | null;
  instanceSaving: boolean;
  editInstance: (i: number, patch: Partial<ForgejoInstance>) => void;
  addInstance: () => void;
  removeInstance: (i: number) => void;
  saveInstances: () => void;
  discardInstances: () => void;
}) {
  // instancesView is the list of Forgejo addresses this plugin may be installed
  // against. The setup wizard's Instance step selects over it, and the plan
  // refuses an address outside it, so an install cannot point at a host nobody
  // configured. The list is written whole — the same all-or-nothing rule the
  // settings batch follows — and its order is the order the wizard draws.
  return (
    <section style={{ ...cardStyle, overflow: "hidden" }}>
      <div className="stack gap-xs" style={{ padding: "16px 20px" }}>
        <h2 className="flush" style={{ fontSize: 18, fontWeight: 600 }}>
          Forgejo instances
        </h2>
        <p className="text-muted flush" style={{ fontSize: 13, maxWidth: 640 }}>
          The Forgejo addresses an install may be created against. The setup wizard picks from this list, and a plan
          that names an address outside it is refused. An address is stored without its trailing slash; the same address
          twice is one instance, not two.
        </p>
        {instances.length === 0 && !instancePending && (
          <Notice variant="warn">
            No instance is configured, so the setup wizard has nothing to install against. Add the address of your
            Forgejo here first.
          </Notice>
        )}
        {instanceError && <Notice variant="err">{instanceError}</Notice>}
      </div>

      {draftInstances.map((inst, i) => (
        <div
          key={i}
          data-instance-row={i}
          className="cluster top"
          style={{
            padding: "16px 20px",
            borderTop: "1px solid var(--rule-soft)",
          }}
        >
          <div className="stack gap-xs" style={{ flex: "1 1 160px", minWidth: 0 }}>
            <Input
              aria-label={`Instance ${i + 1} name`}
              value={inst.name}
              onChange={(e: ChangeEvent<HTMLInputElement>) => editInstance(i, { name: e.target.value })}
              placeholder="e.g., Primary"
            />
            <Input
              aria-label={`Instance ${i + 1} base URL`}
              className="forgejo-settings-mono"
              value={inst.baseUrl}
              onChange={(e: ChangeEvent<HTMLInputElement>) => editInstance(i, { baseUrl: e.target.value })}
              placeholder="https://forgejo.example.com"
            />
            {instanceErrors[`instances[${i}]`] && (
              <span style={{ fontSize: 12, color: "var(--err, var(--warn))" }}>
                {instanceErrors[`instances[${i}]`]}
              </span>
            )}
          </div>
          {/* Guard: the remove button keeps its own width beside the growing input column. */}
          <div style={{ flex: "0 0 auto" }}>
            <Button onClick={() => removeInstance(i)} disabled={instanceSaving} className="forgejo-instance-remove-btn">
              Remove
            </Button>
          </div>
        </div>
      ))}

      <div
        className="cluster gap-sm"
        style={{
          padding: "16px 20px",
          borderTop: "1px solid var(--rule-soft)",
        }}
      >
        <Button onClick={addInstance} disabled={instanceSaving} className="forgejo-instance-add-btn">
          Add instance
        </Button>
        <Button
          onClick={saveInstances}
          disabled={instanceSaving || !instancePending}
          className="forgejo-instance-save-btn"
        >
          {instanceSaving ? "Saving…" : "Save instances"}
        </Button>
        {instancePending && (
          <Button onClick={discardInstances} disabled={instanceSaving} className="forgejo-instance-discard-btn">
            Discard
          </Button>
        )}
      </div>
    </section>
  );
}
