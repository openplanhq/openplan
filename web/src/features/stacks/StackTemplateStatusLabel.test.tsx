import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { TemplateRun } from "../../api/types";
import { buildAttention, buildRun, buildStackTemplate } from "../../test/builders";
import StackTemplateStatusLabel, { stackTemplateEvent } from "./StackTemplateStatusLabel";

// 14 March 2026, 05:21 UTC; the tests run in UTC (vite.config.ts).
const AT = "2026-03-14T05:21:00Z";

const planned = { add: 1, change: 0, destroy: 0 };

// What a run of a template that was applied before is doing, in the run
// table's own word.
const going: [string, Partial<TemplateRun>, string][] = [
  ["a run that hasn't started", { operation: "apply", status: "queued" }, "queued"],
  ["a plan", { operation: "plan", status: "running" }, "planning"],
  ["an apply that still plans", { operation: "apply", status: "running" }, "planning"],
  ["an approved apply that hasn't begun", { operation: "apply", status: "approved", plan_summary: planned }, "approved"],
  ["an apply", { operation: "apply", status: "running", plan_summary: planned }, "applying"],
  ["an apply that needs no approval", { operation: "apply", status: "running", auto_approve: true }, "applying"],
  ["a destroy that still plans", { operation: "destroy", status: "running" }, "planning"]
];

describe("StackTemplateStatusLabel", () => {
  // @openspec ui/installed-template#a-run-that-is-going
  // @openspec ui/installed-template#a-run-that-hasnt-begun
  it.each(going)("says what %s is doing, over the live state", (_, run, word) => {
    render(<StackTemplateStatusLabel stackTemplate={buildStackTemplate({ live_state: "matches", active_run: buildRun(run) })} attention={undefined} />);

    expect(screen.getByText(word)).toHaveAttribute("data-tone", "settled");
    expect(screen.queryByText("applied")).not.toBeInTheDocument();
  });

  // @openspec ui/installed-template#the-first-apply-is-going
  it("says applying for a first apply, rather than not applied", () => {
    const first = buildStackTemplate({ live_state: "never", active_run: buildRun({ operation: "apply", status: "running", plan_summary: planned }) });

    render(<StackTemplateStatusLabel stackTemplate={first} attention={undefined} />);

    expect(screen.getByText("applying")).toBeInTheDocument();
    expect(screen.queryByText("not applied")).not.toBeInTheDocument();
  });

  it("says planning while a failed destroy is planned again, rather than destroy failed", () => {
    const again = buildStackTemplate({ lifecycle: "failed", live_state: "matches", active_run: buildRun({ operation: "destroy", status: "running" }) });

    render(<StackTemplateStatusLabel stackTemplate={again} attention={buildAttention("destroy_failed")} />);

    expect(screen.getByText("planning")).toBeInTheDocument();
    expect(screen.queryByText("destroy failed")).not.toBeInTheDocument();
  });

  // The attention list can still name the failure a new run has put behind it.
  it("says what a new run is doing over the last one's failure", () => {
    const again = buildStackTemplate({ active_run: buildRun({ operation: "apply", status: "running" }) });

    render(<StackTemplateStatusLabel stackTemplate={again} attention={buildAttention("run_failed")} />);

    expect(screen.getByText("planning")).toBeInTheDocument();
    expect(screen.queryByText("plan failed")).not.toBeInTheDocument();
  });

  // @openspec ui/installed-template#a-plan-that-waits
  it("shows a plan waiting for approval over the live state, in the attention tone", () => {
    const waiting = buildStackTemplate({ live_state: "matches", active_run: buildRun({ operation: "apply", status: "waiting_approval", plan_summary: planned }) });

    render(<StackTemplateStatusLabel stackTemplate={waiting} attention={undefined} />);

    expect(screen.getByText("waiting for approval")).toHaveAttribute("data-tone", "attention");
  });

  // The attention list is read on its own, so it can still name a plan that
  // someone else has just discarded.
  it("goes by the stack once a plan no longer waits", () => {
    render(<StackTemplateStatusLabel stackTemplate={buildStackTemplate({ live_state: "matches", active_run: null })} attention={buildAttention("waiting_approval")} />);

    expect(screen.getByText("applied")).toBeInTheDocument();
  });

  // An api from before the field leaves it out.
  it("shows the live state when the api says nothing of runs", () => {
    render(<StackTemplateStatusLabel stackTemplate={buildStackTemplate({ live_state: "matches" })} attention={undefined} />);

    expect(screen.getByText("applied")).toBeInTheDocument();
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
  it("says destroying for a destroy under way, whose run only says applying", () => {
    const destroying = buildStackTemplate({ lifecycle: "destroying", live_state: "matches", active_run: buildRun({ operation: "destroy", status: "running", plan_summary: planned }) });

    render(<StackTemplateStatusLabel stackTemplate={destroying} attention={undefined} />);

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

  // @openspec ui/stack-page#a-plan-that-waits
  it("is the waiting plan, over the last apply", () => {
    const waiting = buildStackTemplate({ last_applied_at: "2026-01-02T00:00:00Z", live_state: "matches", pending_plan_at: AT, active_run: buildRun({ status: "waiting_approval" }) });

    expect(stackTemplateEvent(waiting, undefined)).toEqual({ verb: "Planned", at: AT });
  });

  it("is the failed run, over the last apply", () => {
    const applied = buildStackTemplate({ last_applied_at: "2026-01-02T00:00:00Z", live_state: "matches" });

    expect(stackTemplateEvent(applied, buildAttention("run_failed", { at: AT }))).toEqual({ verb: "Failed", at: AT });
  });

  it("is nothing for a failed destroy whose time is unknown", () => {
    expect(stackTemplateEvent(buildStackTemplate({ lifecycle: "failed", last_applied_at: AT }), undefined)).toBeNull();
  });

  it("is nothing for a template nobody has applied", () => {
    expect(stackTemplateEvent(buildStackTemplate({ live_state: "never" }), undefined)).toBeNull();
  });
});
