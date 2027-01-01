import { readFileSync } from "node:fs";
import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { isTerminalRunStatus } from "../../api/polling";
import type { AttentionItem, StackTemplate, TemplateRun } from "../../api/types";
import { buildAttention, buildRun, buildStackTemplate } from "../../test/builders";
import StackTemplateStatusLabel from "./StackTemplateStatusLabel";

interface AppliedCase {
  name: string;
  lifecycle: StackTemplate["lifecycle"];
  live_state: StackTemplate["live_state"];
  latest_run: Pick<TemplateRun, "operation" | "status"> | null;
  attention: AttentionItem["kind"] | null;
  applied: boolean;
}

// The server counts a stack's applied templates, and this label says whether one
// is. Both read these cases (internal/app/applied_test.go), so the two can't
// come to disagree. Read, never imported: the image builds web/ alone, and
// type-checks its tests, so an import from outside would break it.
const cases = JSON.parse(readFileSync("../testdata/applied_cases.json", "utf8")) as AppliedCase[];

describe("a template's status, by the cases the server counts applied templates with", () => {
  // @openspec ui/stacks#how-many-are-applied
  it.each(cases)("$name: applied is $applied", ({ lifecycle, live_state, latest_run, attention, applied }) => {
    const run = latest_run && buildRun(latest_run);
    render(
      <StackTemplateStatusLabel
        stackTemplate={buildStackTemplate({ lifecycle, live_state, active_run: run && !isTerminalRunStatus(run.status) ? run : null })}
        attention={attention === null ? undefined : buildAttention(attention, { run })}
      />
    );

    expect(screen.queryByText("applied") !== null).toBe(applied);
  });
});
