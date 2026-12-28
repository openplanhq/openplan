import { Ban, Check, Clock, Equal, FileText, Hourglass, LoaderCircle, TriangleAlert } from "lucide-react";
import { describe, expect, it } from "vitest";
import { buildRun } from "../../test/builders";
import { failedPhase, runIndicator, runProgressTag } from "./runIndicator";

const planned = { add: 1, change: 0, destroy: 0 };

describe("runIndicator for a queued run", () => {
  // @openspec ui/runs#a-run-that-hasnt-begun
  it("reads queued, grey, whatever it will do", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "queued" }))).toMatchObject({ label: "queued", icon: Clock, tone: "settled", strong: false });
    expect(runIndicator(buildRun({ operation: "destroy", status: "queued" })).label).toBe("queued");
    expect(runIndicator(buildRun({ operation: "plan", status: "queued" })).label).toBe("queued");
  });
});

// An apply run plans, waits for approval, then applies; a plan run only plans;
// an auto-approved apply run applies without a saved plan.
describe("runIndicator for a plan run", () => {
  // @openspec ui/runs#a-run-at-work
  it("reads planning while it runs", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "running" }))).toMatchObject({ label: "planning", icon: LoaderCircle, tone: "settled" });
  });

  // @openspec ui/runs#a-run-that-did-what-was-asked
  it("reads planned with a plan to read", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "completed", plan_summary: planned }))).toMatchObject({ label: "planned", icon: FileText });
  });

  // @openspec ui/runs#a-run-that-found-nothing-to-change
  it("reads no changes when the plan found none", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "completed" }))).toMatchObject({ label: "no changes", icon: Equal });
  });

  // @openspec ui/runs#a-run-that-failed
  it("reads plan failed, strong, in the failed tone", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "failed" }))).toMatchObject({ label: "plan failed", icon: TriangleAlert, tone: "failed", strong: true });
  });
});

describe("runIndicator for an apply run", () => {
  // @openspec ui/runs#a-run-at-work
  it("reads planning before it has a plan", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "running" })).label).toBe("planning");
  });

  // @openspec ui/runs#a-plan-that-waits-or-was-approved
  it("reads waiting for approval, strong, in the attention tone", () => {
    const run = buildRun({ operation: "apply", status: "waiting_approval", plan_summary: planned });

    expect(runIndicator(run)).toMatchObject({ label: "waiting for approval", icon: Hourglass, tone: "attention", strong: true });
  });

  // @openspec ui/runs#a-plan-that-waits-or-was-approved
  it("reads approved once approved", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "approved", plan_summary: planned })).label).toBe("approved");
  });

  // @openspec ui/runs#a-run-at-work
  it("reads applying while it runs with a plan", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "running", plan_summary: planned })).label).toBe("applying");
  });

  // @openspec ui/runs#a-run-that-did-what-was-asked
  it("reads applied when it finished with changes", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "completed", plan_summary: planned }))).toMatchObject({ label: "applied", icon: Check });
  });

  // @openspec ui/runs#a-run-that-found-nothing-to-change
  it("reads no changes when it finished with nothing to apply", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "completed" }))).toMatchObject({ label: "no changes", icon: Equal });
  });

  // @openspec ui/runs#a-run-that-failed
  it("reads plan failed when it failed before it had a plan", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "failed" })).label).toBe("plan failed");
  });

  // @openspec ui/runs#a-run-that-failed
  it("reads apply failed when it failed with a plan", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "failed", plan_summary: planned })).label).toBe("apply failed");
  });

  // @openspec ui/runs#a-plan-that-was-discarded
  it("reads discarded, idle, when its plan was discarded", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "canceled", plan_summary: planned }))).toMatchObject({ label: "discarded", icon: Ban, tone: "idle", strong: false });
  });
});

// The operation is the destroy tag's to say, so a destroy reads as an apply
// would, except when it finished with changes: then it destroyed them.
describe("runIndicator for a destroy run", () => {
  // @openspec ui/runs#a-run-at-work
  it("reads planning before it has a plan", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "running" })).label).toBe("planning");
  });

  // @openspec ui/runs#a-plan-that-waits-or-was-approved
  it("reads waiting for approval", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "waiting_approval", plan_summary: planned }))).toMatchObject({ label: "waiting for approval", icon: Hourglass, tone: "attention", strong: true });
  });

  // @openspec ui/runs#a-plan-that-waits-or-was-approved
  it("reads approved", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "approved", plan_summary: planned })).label).toBe("approved");
  });

  // @openspec ui/runs#a-run-at-work
  it("reads applying while it runs with a plan", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "running", plan_summary: planned })).label).toBe("applying");
  });

  // @openspec ui/runs#a-run-that-did-what-was-asked
  it("reads destroyed when it finished", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "completed", plan_summary: planned }))).toMatchObject({ label: "destroyed", icon: Check });
  });

  // @openspec ui/runs#a-run-that-found-nothing-to-change
  it("reads no changes when there was nothing to destroy", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "completed" }))).toMatchObject({ label: "no changes", icon: Equal });
  });

  // @openspec ui/runs#a-run-that-failed
  it("reads plan failed when it failed before it had a plan", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "failed" })).label).toBe("plan failed");
  });

  // @openspec ui/runs#a-run-that-failed
  it("reads apply failed when it failed with a plan", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "failed", plan_summary: planned })).label).toBe("apply failed");
  });

  // @openspec ui/runs#a-plan-that-was-discarded
  it("reads discarded, idle, when its plan was discarded", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "canceled", plan_summary: planned }))).toMatchObject({ label: "discarded", icon: Ban, tone: "idle" });
  });
});

describe("runIndicator for an auto-approved apply run", () => {
  // @openspec ui/runs#a-run-with-auto-apply
  it("reads applying while it runs, though it has no plan yet", () => {
    expect(runIndicator(buildRun({ operation: "apply", auto_approve: true, status: "running" })).label).toBe("applying");
  });

  // @openspec ui/runs#a-run-with-auto-apply
  it("reads applied when it finished", () => {
    expect(runIndicator(buildRun({ operation: "apply", auto_approve: true, status: "completed" })).label).toBe("applied");
  });

  // @openspec ui/runs#a-run-with-auto-apply
  it("reads apply failed when it failed", () => {
    expect(runIndicator(buildRun({ operation: "apply", auto_approve: true, status: "failed" })).label).toBe("apply failed");
  });
});

describe("runIndicator and the step", () => {
  // @openspec ui/runs#what-a-status-leaves-out
  it("never names the step a running run is on", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "running", step: "fetching_source" })).label).toBe("planning");
  });

  // @openspec ui/runs#what-a-status-leaves-out
  it("never names the step a failed run failed on", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "failed", step: "initializing" })).label).toBe("plan failed");
  });
});

describe("failedPhase", () => {
  it("is plan for a plan run, whatever it planned", () => {
    expect(failedPhase({ operation: "plan", plan_summary: planned, auto_approve: false })).toBe("plan");
  });

  it("is plan for an apply run that failed with no plan", () => {
    expect(failedPhase({ operation: "apply", plan_summary: null, auto_approve: false })).toBe("plan");
  });

  it("is apply for an apply run that failed with a plan", () => {
    expect(failedPhase({ operation: "destroy", plan_summary: planned, auto_approve: false })).toBe("apply");
  });

  // @openspec ui/needs-attention#an-apply-that-failed
  it("is apply for an auto-approved apply run, which never plans on its own", () => {
    expect(failedPhase({ operation: "apply", plan_summary: null, auto_approve: true })).toBe("apply");
  });
});

describe("runProgressTag", () => {
  it("changes when the step changes within one status", () => {
    const before = runProgressTag({ status: "running", step: "initializing" });

    expect(runProgressTag({ status: "running", step: "planning" })).not.toBe(before);
  });

  it("changes when the status changes on the same step", () => {
    const before = runProgressTag({ status: "running", step: "applying" });

    expect(runProgressTag({ status: "completed", step: "applying" })).not.toBe(before);
  });

  it("stays the same while the run stays put", () => {
    expect(runProgressTag({ status: "running", step: "planning" })).toBe(runProgressTag({ status: "running", step: "planning" }));
  });
});
