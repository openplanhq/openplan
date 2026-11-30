import { Ban, Check, Equal, FileText, Hourglass, LoaderCircle, TriangleAlert } from "lucide-react";
import { describe, expect, it } from "vitest";
import { buildRun } from "../../test/builders";
import { failedPhase, runIndicator, runProgressTag } from "./runIndicator";

const planned = { add: 1, change: 0, destroy: 0 };

// An apply run plans, waits for approval, then applies; a plan run only plans;
// an auto-approved apply run applies without a saved plan.
describe("runIndicator for a plan run", () => {
  it("reads planning while it runs", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "running" }))).toMatchObject({ label: "planning", icon: LoaderCircle, tone: "settled" });
  });

  it("reads plan finished with a plan to read", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "completed", plan_summary: planned }))).toMatchObject({ label: "plan finished", icon: FileText });
  });

  it("reads no changes when the plan found none", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "completed" }))).toMatchObject({ label: "no changes", icon: Equal });
  });

  it("reads plan failed, strong, in the failed tone", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "failed" }))).toMatchObject({ label: "plan failed", icon: TriangleAlert, tone: "failed", strong: true });
  });
});

describe("runIndicator for an apply run", () => {
  it("reads planning before it has a plan", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "running" })).label).toBe("planning");
  });

  it("reads waiting for approval, strong, in the attention tone", () => {
    const run = buildRun({ operation: "apply", status: "waiting_approval", plan_summary: planned });

    expect(runIndicator(run)).toMatchObject({ label: "waiting for approval", icon: Hourglass, tone: "attention", strong: true });
  });

  it("reads approved once approved", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "approved", plan_summary: planned })).label).toBe("approved");
  });

  it("reads applying while it runs with a plan", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "running", plan_summary: planned })).label).toBe("applying");
  });

  it("reads applied when it finished with changes", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "completed", plan_summary: planned }))).toMatchObject({ label: "applied", icon: Check });
  });

  it("reads no changes when it finished with nothing to apply", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "completed" }))).toMatchObject({ label: "no changes", icon: Equal });
  });

  it("reads plan failed when it failed before it had a plan", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "failed" })).label).toBe("plan failed");
  });

  it("reads apply failed when it failed with a plan", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "failed", plan_summary: planned })).label).toBe("apply failed");
  });

  it("reads discarded, idle, when its plan was discarded", () => {
    expect(runIndicator(buildRun({ operation: "apply", status: "canceled", plan_summary: planned }))).toMatchObject({ label: "discarded", icon: Ban, tone: "idle", strong: false });
  });
});

describe("runIndicator for a destroy run", () => {
  it("reads planning destroy before it has a plan", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "running" })).label).toBe("planning destroy");
  });

  it("reads destroy waiting for approval", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "waiting_approval", plan_summary: planned })).label).toBe("destroy waiting for approval");
  });

  it("reads destroy approved", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "approved", plan_summary: planned })).label).toBe("destroy approved");
  });

  it("reads destroying while it runs with a plan", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "running", plan_summary: planned })).label).toBe("destroying");
  });

  it("reads destroyed when it finished", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "completed", plan_summary: planned })).label).toBe("destroyed");
  });

  it("reads nothing to destroy when there was nothing", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "completed" }))).toMatchObject({ label: "nothing to destroy", icon: Equal });
  });

  it("reads destroy plan failed when it failed before it had a plan", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "failed" })).label).toBe("destroy plan failed");
  });

  it("reads destroy failed when it failed with a plan", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "failed", plan_summary: planned })).label).toBe("destroy failed");
  });

  it("reads destroy discarded when its plan was discarded", () => {
    expect(runIndicator(buildRun({ operation: "destroy", status: "canceled", plan_summary: planned })).label).toBe("destroy discarded");
  });
});

describe("runIndicator for an auto-approved apply run", () => {
  it("reads applying while it runs, though it has no plan yet", () => {
    expect(runIndicator(buildRun({ operation: "apply", auto_approve: true, status: "running" })).label).toBe("applying");
  });

  it("reads applied when it finished", () => {
    expect(runIndicator(buildRun({ operation: "apply", auto_approve: true, status: "completed" })).label).toBe("applied");
  });

  it("reads apply failed when it failed", () => {
    expect(runIndicator(buildRun({ operation: "apply", auto_approve: true, status: "failed" })).label).toBe("apply failed");
  });
});

describe("runIndicator's step", () => {
  it("adds the step a running run is on", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "running", step: "fetching_source" })).label).toBe("planning · fetching source");
  });

  it("adds the step a failed run failed on", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "failed", step: "initializing" })).label).toBe("plan failed while initializing");
  });

  it("leaves out a step the headline already names", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "running", step: "planning" })).label).toBe("planning");
  });

  it("leaves out the step of a run that finished", () => {
    expect(runIndicator(buildRun({ operation: "plan", status: "completed", step: "saving_plan" })).label).toBe("no changes");
  });

  it("ignores a step from a newer backend that this client doesn't know", () => {
    const run = buildRun({ operation: "plan", status: "running", step: "warming_cache" as never });

    expect(runIndicator(run).label).toBe("planning");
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
