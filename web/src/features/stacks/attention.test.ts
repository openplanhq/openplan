import { describe, expect, it } from "vitest";
import { buildAttention, buildRun } from "../../test/builders";
import {
  attentionByStackTemplate,
  attentionRunPath,
  attentionSummary,
  failedOperation,
  groupAttentionByStack,
  troubleMarks
} from "./attention";

const payments = { id: "stack-1", name: "Payments", slug: "payments" };
const search = { id: "stack-2", name: "Search", slug: "search" };
const failedApply = buildRun({ operation: "apply", status: "failed", plan_summary: { add: 1, change: 0, destroy: 0 } });
const failedPlan = buildRun({ operation: "apply", status: "failed" });

describe("failedOperation", () => {
  // @openspec ui/needs-attention#an-apply-that-failed
  it("is apply when the failed run had a plan to apply", () => {
    expect(failedOperation(buildAttention("run_failed", { run: failedApply }))).toBe("apply");
  });

  it("is plan when the failed run is not on record", () => {
    expect(failedOperation(buildAttention("run_failed", { run: null }))).toBe("plan");
  });
});

describe("attentionByStackTemplate", () => {
  it("finds each stack template's item by its id", () => {
    const item = buildAttention("waiting_approval", { stack_template: { id: "st-9", key: "dns", workspace_name: "dns", display_name: "", shares_name: false } });

    expect(attentionByStackTemplate([item]).get("st-9")).toBe(item);
  });

  // @openspec ui/installed-template#a-failed-destroy-about-to-be-tried-again
  it("is the waiting plan of a template whose destroy failed and is being destroyed again", () => {
    // In the server's order: waiting plans first, then failures.
    const waiting = buildAttention("waiting_approval");

    expect(attentionByStackTemplate([waiting, buildAttention("destroy_failed")]).get("st-1")).toBe(waiting);
  });
});

describe("attentionSummary", () => {
  it("is null when nothing needs attention", () => {
    expect(attentionSummary([])).toBeNull();
  });

  it("counts stacks, not items, in the lead", () => {
    const items = [buildAttention("waiting_approval", { stack: payments }), buildAttention("waiting_approval", { stack: payments })];

    expect(attentionSummary(items)?.lead).toBe("1 stack needs attention");
  });

  it("uses the plural lead for several stacks", () => {
    const items = [buildAttention("waiting_approval", { stack: payments }), buildAttention("waiting_approval", { stack: search })];

    expect(attentionSummary(items)?.lead).toBe("2 stacks need attention");
  });

  it("counts what failed and what waits, across stacks", () => {
    // One failed apply and one failed destroy make 2 failed; two plans wait.
    const items = [
      buildAttention("run_failed", { stack: search, run: failedApply }),
      buildAttention("waiting_approval", { stack: payments }),
      buildAttention("waiting_approval", { stack: search }),
      buildAttention("destroy_failed", { stack: payments })
    ];

    expect(attentionSummary(items)).toMatchObject({ breakdown: "2 failed, 2 plans to approve", failed: true });
  });

  it("says only what waits when nothing failed", () => {
    const items = [buildAttention("waiting_approval", { stack: payments }), buildAttention("waiting_approval", { stack: search })];

    expect(attentionSummary(items)).toMatchObject({ breakdown: "2 plans to approve", failed: false });
  });

  // @openspec ui/stacks#something-failed
  it("says only what failed when nothing waits", () => {
    expect(attentionSummary([buildAttention("run_failed", { run: failedPlan })])).toMatchObject({ breakdown: "1 failed", failed: true });
  });
});

describe("troubleMarks", () => {
  it("ranks a template's trouble worst first: its apply, its destroy, its plan, then a plan to approve", () => {
    expect(troubleMarks(["waiting", "planFailed", "destroyFailed", "applyFailed"])).toEqual([
      { tone: "destructive", label: "apply failed" },
      { tone: "destructive", label: "destroy failed" },
      { tone: "destructive", label: "plan failed" },
      { tone: "warning", label: "plan to approve" }
    ]);
  });

  it("leaves out what isn't wrong", () => {
    expect(troubleMarks(["waiting"])).toEqual([{ tone: "warning", label: "plan to approve" }]);
  });
});

describe("attentionRunPath", () => {
  it("is where the item's run is read", () => {
    const item = buildAttention("waiting_approval", { run: buildRun({ run_number: 12 }) });

    expect(attentionRunPath(item)).toBe("/stacks/stack-1/templates/st-1/runs/12");
  });

  it("is null for an item with no run", () => {
    expect(attentionRunPath(buildAttention("destroy_failed", { run: null }))).toBeNull();
  });
});

describe("groupAttentionByStack", () => {
  // A stack template named by its id, so the expected orders below read as ids.
  const on = (id: string) => ({ id, key: id, workspace_name: id, display_name: "", shares_name: false });
  const ids = (items: { stack_template: { id: string } }[]) => items.map((item) => item.stack_template.id);

  it("lists a stack's failed applies before its failed plans", () => {
    const groups = groupAttentionByStack([
      buildAttention("run_failed", { stack: payments, stack_template: on("st-3"), run: failedPlan }),
      buildAttention("run_failed", { stack: payments, stack_template: on("st-2"), run: failedApply })
    ]);

    expect(groups.map((group) => group.stack.id)).toEqual(["stack-1"]);
    expect(ids(groups[0].items)).toEqual(["st-2", "st-3"]);
  });

  // @openspec ui/needs-attention#several-stacks-in-one-group
  it("orders stacks by their worst item", () => {
    const groups = groupAttentionByStack([
      buildAttention("run_failed", { stack: payments, run: failedPlan }),
      buildAttention("run_failed", { stack: search, run: failedApply })
    ]);

    expect(groups.map((group) => group.stack.id)).toEqual(["stack-2", "stack-1"]);
  });

  // @openspec ui/needs-attention#several-things-on-one-stack
  // @openspec ui/needs-attention#several-stacks-in-one-group
  it("keeps the server's order among equals", () => {
    const groups = groupAttentionByStack([
      buildAttention("waiting_approval", { stack: search, stack_template: on("st-1") }),
      buildAttention("waiting_approval", { stack: payments, stack_template: on("st-2") }),
      buildAttention("waiting_approval", { stack: search, stack_template: on("st-3") })
    ]);

    expect(groups.map((group) => group.stack.id)).toEqual(["stack-2", "stack-1"]);
    expect(ids(groups[0].items)).toEqual(["st-1", "st-3"]);
  });

  it("ranks a failed run with no run on record as a failed plan", () => {
    const groups = groupAttentionByStack([
      buildAttention("run_failed", { stack: payments, stack_template: on("st-5"), run: null }),
      buildAttention("run_failed", { stack: payments, stack_template: on("st-2"), run: failedApply })
    ]);

    expect(ids(groups[0].items)).toEqual(["st-2", "st-5"]);
  });
});
