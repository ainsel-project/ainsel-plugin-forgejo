// The header row: what the page is for, and the two actions on the data it shows. The
// period is the one control that changes what the server returns; the export only reads
// what is shown.

import { Button, Field, Select } from "@ainsel/plugin-sdk";
import { PERIODS } from "./model";
export function Header({
  period,
  onPeriod,
  exportable,
  onExport,
}: {
  period: string;
  onPeriod: (next: string) => void;
  exportable: boolean;
  onExport: () => void;
}) {
  // Bottom-aligned runs: a labelled field sits over its input while the button beside it
  // keeps to the inputs' baseline — `cluster` centres or top-aligns, and has no bottom
  // form, so these two runs keep their own flex on the console gap scale (gap-sm).
  return (
    <div
      style={{
        display: "flex",
        flexWrap: "wrap",
        alignItems: "flex-end",
        justifyContent: "space-between",
        gap: 8,
      }}
    >
      <p className="text-sm text-muted flush">
        Every thread the agents touched, its hand-off stage, and what it cost.
      </p>
      <div style={{ display: "flex", flexWrap: "wrap", alignItems: "flex-end", gap: 8 }}>
        <Field label="Period" htmlFor="forgejo-work-period">
          <Select id="forgejo-work-period" size="sm" value={period} onChange={onPeriod} options={PERIODS} />
        </Field>
        <Button onClick={onExport} disabled={!exportable}>
          Export CSV
        </Button>
      </div>
    </div>
  );
}
