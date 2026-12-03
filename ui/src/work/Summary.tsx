// The strip above the table. It counts every row of the period whatever the filters
// show — the strip answers "how much work is there", the filters answer "which of it
// am I looking at" — and there is nothing to say before the answer has rows.

import { Panel } from "@ainsel/plugin-sdk";
import type { Row } from "./model";

export function Summary({ rows, summary }: { rows: Row[]; summary: { label: string; value: string }[] }) {
  return (
    <>
      {rows.length > 0 && (
        <Panel className="forgejo-work-summary">
          {/* Each cell keeps its own flex basis and rule; the label-over-value stack
              inside it uses the console's tightest gap. */}
          <div className="cluster gap-xs stretch">
            {summary.map((stat) => (
              <div
                key={stat.label}
                className="stack gap-xs"
                style={{
                  flex: "1 1 160px",
                  padding: "14px 20px",
                  borderRight: "1px solid var(--rule-soft)",
                  minWidth: 0,
                }}
              >
                <span className="text-sm text-soft text-strong">{stat.label}</span>
                <span
                  className="forgejo-work-stat-value"
                  style={{ fontSize: 20, fontWeight: 600, fontVariantNumeric: "tabular-nums" }}
                >
                  {stat.value}
                </span>
              </div>
            ))}
          </div>
        </Panel>
      )}
    </>
  );
}
