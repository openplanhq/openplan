import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { buildAttention, buildRun, buildStackTemplate } from "../../test/builders";
import StackTemplateStatusLabel, { stackTemplateEvent } from "./StackTemplateStatusLabel";

// 14 March 2026, 05:21 UTC; the tests run in UTC (vite.config.ts).
const AT = "2026-03-14T05:21:00Z";

describe("StackTemplateStatusLabel", () => {
  // @openspec ui/installed-template#a-plan-that-waits
  it("shows a plan waiting for approval over the live state, in the attention tone", () => {
    render(<StackTemplateStatusLabel stackTemplate={buildStackTemplate({ live_state: "matches" })} attention={buildAttention("waiting_approval")} />);

    expect(screen.getByText("waiting for approval")).toHaveAttribute("data-tone", "attention");
  });

  // @openspec ui/installed-template#a-plan-or-an-apply-that-failed
  it("shows a failed plan over the live state, in the failed tone", () => {
    const attention = buildAttention("run_failed", { run: buildRun({ operation: "plan", status: "failed" }) });

    render(<StackTemplateStatusLabel stackTemplate={buildStackTemplate({ live_state: "matches" })} attention={attention} />);

    expect(screen.getByText("plan failed")).toHaveAttribute("data-tone", "failed");
  });

  // @openspec ui/installed-template#a-plan-or-an-apply-that-failed
  it("shows a failed apply when the failed run had a plan to apply", () => {
    const run = buildRun({ operation: "apply", status: "failed", plan_summary: { add: 1, change: 0, destroy: 0 } });

    render(<StackTemplateStatusLabel stackTemplate={buildStackTemplate()} attention={buildAttention("run_failed", { run })} />);

    expect(screen.getByText("apply failed")).toBeInTheDocument();
  });

  it("shows a failed plan when the failed run is not on record", () => {
    render(<StackTemplateStatusLabel stackTemplate={buildStackTemplate()} attention={buildAttention("run_failed", { run: null })} />);

    expect(screen.getByText("plan failed")).toBeInTheDocument();
  });

  // @openspec ui/installed-template#changed-since-the-last-apply
  it("shows the live state without attention", () => {
    render(<StackTemplateStatusLabel stackTemplate={buildStackTemplate({ live_state: "differs" })} attention={undefined} />);

    expect(screen.getByText("changed")).toHaveAttribute("data-tone", "attention");
  });

  // @openspec ui/installed-template#a-destroy-that-stopped-partway
  it("shows a failed destroy from the lifecycle, in the failed tone", () => {
    const failed = buildStackTemplate({ lifecycle: "failed", live_state: "matches" });

    render(<StackTemplateStatusLabel stackTemplate={failed} attention={buildAttention("destroy_failed")} />);

    expect(screen.getByText("destroy failed")).toHaveAttribute("data-tone", "failed");
  });

  // @openspec ui/installed-template#still-set-to-what-was-applied
  it("shows an applied template in the success tone", () => {
    render(<StackTemplateStatusLabel stackTemplate={buildStackTemplate({ live_state: "matches" })} attention={undefined} />);

    expect(screen.getByText("applied")).toHaveAttribute("data-tone", "success");
  });

  // @openspec ui/installed-template#a-destroy-under-way
  it("keeps a destroy in progress in the settled tone", () => {
    render(<StackTemplateStatusLabel stackTemplate={buildStackTemplate({ lifecycle: "destroying" })} attention={undefined} />);

    expect(screen.getByText("destroying")).toHaveAttribute("data-tone", "settled");
  });

  // @openspec ui/installed-template#never-applied
  it("shows a template nobody has applied in the muted idle tone", () => {
    render(<StackTemplateStatusLabel stackTemplate={buildStackTemplate({ live_state: "never" })} attention={undefined} />);

    expect(screen.getByText("not applied")).toHaveAttribute("data-tone", "idle");
  });
});

describe("stackTemplateEvent", () => {
  it("is the last apply for an applied template", () => {
    expect(stackTemplateEvent(buildStackTemplate({ last_applied_at: AT, live_state: "matches" }), undefined)).toEqual({ verb: "Applied", at: AT });
  });

  // @openspec ui/stacks#when-it-was-planned-or-failed
  // @openspec ui/stack-page#a-plan-that-waits
  it("is the waiting plan, over the last apply", () => {
    const applied = buildStackTemplate({ last_applied_at: "2026-01-02T00:00:00Z", live_state: "matches" });

    expect(stackTemplateEvent(applied, buildAttention("waiting_approval", { at: AT }))).toEqual({ verb: "Planned", at: AT });
  });

  it("is a waiting plan without its time when that is unknown", () => {
    expect(stackTemplateEvent(buildStackTemplate(), buildAttention("waiting_approval"))).toEqual({ verb: "Planned" });
  });

  // @openspec ui/stacks#when-it-was-planned-or-failed
  it("is the failed run, over the last apply", () => {
    const applied = buildStackTemplate({ last_applied_at: "2026-01-02T00:00:00Z", live_state: "matches" });

    expect(stackTemplateEvent(applied, buildAttention("run_failed", { at: AT }))).toEqual({ verb: "Failed", at: AT });
  });

  it("is nothing for a failed destroy whose time is unknown", () => {
    expect(stackTemplateEvent(buildStackTemplate({ lifecycle: "failed", last_applied_at: AT }), undefined)).toBeNull();
  });

  it("is nothing while a destroy runs", () => {
    expect(stackTemplateEvent(buildStackTemplate({ lifecycle: "destroying", last_applied_at: AT }), undefined)).toBeNull();
  });

  it("is nothing for a template nobody has applied", () => {
    expect(stackTemplateEvent(buildStackTemplate({ live_state: "never" }), undefined)).toBeNull();
  });
});
