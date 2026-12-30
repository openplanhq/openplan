import { describe, expect, it } from "vitest";
import { buildPlanChange, buildRun } from "../../test/builders";
import { ACTION_ORDER, actionLook, changeReason, changesNote, defaultRunView, diffLines, isApplied } from "./planChanges";

describe("ACTION_ORDER", () => {
  it("reads what removes something first, as the API sorts the list", () => {
    expect(ACTION_ORDER).toEqual(["replace", "destroy", "update", "create", "forget", "import", "move"]);
  });
});

describe("actionLook", () => {
  it("draws a create as + in the success tone", () => {
    expect(actionLook("create")).toMatchObject({ glyph: "+", past: "created", tone: "text-success", removes: false });
  });

  it("draws a replace as ±, since tofu's -/+ would not fit one column, and marks it as removing", () => {
    expect(actionLook("replace")).toMatchObject({ glyph: "±", tone: "text-destructive", removes: true });
  });

  it("marks a destroy as removing", () => {
    expect(actionLook("destroy")).toMatchObject({ glyph: "−", past: "destroyed", removes: true });
  });

  it("draws a forget muted, since it changes only the record", () => {
    expect(actionLook("forget")).toMatchObject({ past: "forgotten", tone: "text-muted-foreground", removes: false });
  });

  it("keeps the words of an action the API passed through raw", () => {
    expect(actionLook("taint")).toEqual({ glyph: "·", present: "taint", past: "taint", tone: "text-muted-foreground", removes: false });
  });
});

describe("isApplied", () => {
  // @openspec ui/run#once-it-is-applied
  it.each(["apply", "destroy"] as const)("is true for a completed %s run", (operation) => {
    expect(isApplied(buildRun({ operation, status: "completed" }))).toBe(true);
  });

  it("is false for a completed plan run, whose list is only intent", () => {
    expect(isApplied(buildRun({ operation: "plan", status: "completed" }))).toBe(false);
  });

  // @openspec ui/run#an-apply-that-didnt-finish
  it.each(["failed", "canceled", "waiting_approval"] as const)("is false for a %s apply run", (status) => {
    expect(isApplied(buildRun({ operation: "apply", status }))).toBe(false);
  });
});

describe("defaultRunView", () => {
  const complete = { state: "complete" as const, total: 2 };

  it("opens a failed run on its logs, even with a list", () => {
    expect(defaultRunView(buildRun({ status: "failed", plan_changes: complete }))).toBe("logs");
  });

  it("opens a running run on its logs, which are what moves", () => {
    expect(defaultRunView(buildRun({ status: "running", plan_changes: complete }))).toBe("logs");
  });

  it("opens a plan waiting for approval on its changes", () => {
    expect(defaultRunView(buildRun({ operation: "apply", status: "waiting_approval", plan_changes: complete }))).toBe("changes");
  });

  // @openspec ui/run#changes-to-read
  it("opens a finished run with a truncated list on its changes", () => {
    expect(defaultRunView(buildRun({ status: "completed", plan_changes: { state: "truncated", total: 5000 } }))).toBe("changes");
  });

  // @openspec ui/run#no-changes-to-read
  it("opens a run whose list is unavailable on its logs", () => {
    expect(defaultRunView(buildRun({ status: "completed", plan_changes: { state: "unavailable", total: null } }))).toBe("logs");
  });

  // @openspec ui/run#no-changes-to-read
  it("opens a run with nothing to change on its logs", () => {
    expect(defaultRunView(buildRun({ status: "completed", plan_changes: null }))).toBe("logs");
  });
});

describe("changesNote", () => {
  it("points to the log when the list is unavailable", () => {
    const run = buildRun({ plan_changes: { state: "unavailable", total: null } });

    expect(changesNote(run)).toBe("openplan can't list this plan's changes; the plan log has them all.");
  });

  it("is null when there is a list to show", () => {
    expect(changesNote(buildRun({ plan_changes: { state: "complete", total: 1 } }))).toBeNull();
  });

  it("is null for an auto-approved apply with a list to show", () => {
    expect(changesNote(buildRun({ operation: "apply", auto_approve: true, status: "completed", plan_changes: { state: "complete", total: 1 } }))).toBeNull();
  });

  // @openspec ui/run#a-run-with-auto-apply-that-is-still-at-work
  it("says an auto-approved apply's list comes if its plan has changes, while it runs", () => {
    // Planning, or applying a plan with nothing to change: both have no list.
    const run = buildRun({ operation: "apply", auto_approve: true, status: "running" });

    expect(changesNote(run)).toBe("Changes appear here if this run's plan has any.");
  });

  // @openspec ui/run#a-run-with-auto-apply-that-failed-early
  it("points a failed auto-approved apply with no list to its log", () => {
    const run = buildRun({ operation: "apply", auto_approve: true, status: "failed" });

    expect(changesNote(run)).toBe("This run failed before it listed any changes; its log says what happened.");
  });

  it("points a canceled auto-approved apply with no list to its log", () => {
    // Canceled part-way, it may have changed resources it never counted.
    const run = buildRun({ operation: "apply", auto_approve: true, status: "canceled", plan_summary: { add: 0, change: 0, destroy: 0 } });

    expect(changesNote(run)).toBe("This run was canceled before it listed any changes; its log says what happened.");
  });

  // @openspec ui/run#a-plan-with-nothing-to-change
  it("says an auto-approved apply with no list and no counts changed nothing", () => {
    const run = buildRun({ operation: "apply", auto_approve: true, status: "completed", plan_summary: { add: 0, change: 0, destroy: 0 } });

    expect(changesNote(run)).toBe("This apply changed nothing.");
  });

  it("points an auto-approved apply from before the list to its log", () => {
    // It counted a create, yet recorded no list: only a run that planned and
    // applied in one command does.
    const run = buildRun({ operation: "apply", auto_approve: true, status: "completed", plan_summary: { add: 1, change: 0, destroy: 0 } });

    expect(changesNote(run)).toBe("This run applied before openplan listed an auto-approved apply's changes; its log says what it changed.");
  });

  it("says a failed plan changes nothing", () => {
    expect(changesNote(buildRun({ status: "failed" }))).toBe("The plan failed, so this run changes nothing.");
  });

  it("says the list comes when the plan finishes, while it runs", () => {
    expect(changesNote(buildRun({ status: "running" }))).toBe("Changes appear here when the plan finishes.");
  });

  // @openspec ui/run#a-plan-with-nothing-to-change
  it("says a finished plan without a list changes nothing", () => {
    expect(changesNote(buildRun({ status: "completed" }))).toBe("This plan changes nothing.");
  });
});

describe("changeReason", () => {
  // @openspec ui/run#what-happens-to-one-resource
  it("names the one attribute forcing a replace", () => {
    expect(changeReason(buildPlanChange({ action: "replace", replace_paths: [["ami"]] }))).toBe("ami forces replacement");
  });

  it("names several forcing paths, indexes in brackets, with the plural verb", () => {
    const change = buildPlanChange({ action: "replace", replace_paths: [["network_interface", 0, "subnet_id"], ["ami"]] });

    expect(changeReason(change)).toBe("network_interface[0].subnet_id, ami force replacement");
  });

  it("explains a replace with no forcing path by its reason", () => {
    expect(changeReason(buildPlanChange({ action: "replace", action_reason: "replace_because_tainted" }))).toBe("tainted");
  });

  it("shows the one short value an update changes, strings quoted", () => {
    const change = buildPlanChange({ before: { size: "small", tags: {} }, after: { size: "large", tags: {} } });

    expect(changeReason(change)).toBe('size "small" → "large"');
  });

  it("shows a number an update changes bare", () => {
    expect(changeReason(buildPlanChange({ before: { count: 1 }, after: { count: 2 } }))).toBe("count 1 → 2");
  });

  // @openspec ui/run#a-sensitive-value
  it("shows masks as words, not quoted strings", () => {
    const change = buildPlanChange({ before: { password: "(sensitive)" }, after: { password: "(known after apply)" } });

    expect(changeReason(change)).toBe("password (sensitive) → (known after apply)");
  });

  // @openspec ui/run#a-sensitive-value-that-changes
  it("says that a sensitive value changes, showing neither value", () => {
    const change = buildPlanChange({ before: { password: "(sensitive)" }, after: { password: "(sensitive, changed)" } });

    expect(changeReason(change)).toBe("password (sensitive, changed)");
  });

  // @openspec ui/run#one-of-the-runs-secrets-for-another
  it("still shows what can be shown of a value whose secret changes", () => {
    const change = buildPlanChange({ before: { url: "db://******@host" }, after: { url: "(sensitive, changed)" } });

    expect(changeReason(change)).toBe('url "db://******@host" → (sensitive, changed)');
  });

  // @openspec ui/run#values-too-large-to-show
  it.each([
    ["both sides are", "(too large to show)", "(too large to show)"],
    ["the side before is", "(too large to show)", { size: "large" }],
    ["the side after is", { size: "small" }, "(too large to show)"]
  ])("says that an update is too large to show when %s", (_, before, after) => {
    expect(changeReason(buildPlanChange({ before, after }))).toBe("too large to show");
  });

  it("says that a resource is replaced when the paths that force it are too large to show", () => {
    expect(changeReason(buildPlanChange({ action: "replace", replace_paths: "(too large to show)" }))).toBe("");
  });

  it("names an attribute going from unset without its values", () => {
    expect(changeReason(buildPlanChange({ before: { name: null }, after: { name: "web" } }))).toBe("name");
  });

  it("names the attribute alone when its value is longer than 24 characters", () => {
    // 25 characters.
    const change = buildPlanChange({ before: { description: "" }, after: { description: "abcdefghijklmnopqrstuvwxy" } });

    expect(changeReason(change)).toBe("description");
  });

  it("names two changed attributes in alphabetical order", () => {
    expect(changeReason(buildPlanChange({ before: { b: 1, a: 1 }, after: { b: 2, a: 2 } }))).toBe("a, b");
  });

  // @openspec ui/run#what-happens-to-one-resource
  it("names three changed attributes and counts the rest", () => {
    const change = buildPlanChange({ before: { a: 1, b: 1, c: 1, d: 1, e: 1 }, after: { a: 2, b: 2, c: 2, d: 2, e: 2 } });

    expect(changeReason(change)).toBe("a, b, c and 2 more");
  });

  // @openspec ui/run#what-happens-to-one-resource
  it("explains a destroy by its reason", () => {
    const change = buildPlanChange({ action: "destroy", action_reason: "delete_because_no_resource_config" });

    expect(changeReason(change)).toBe("no longer in the configuration");
  });

  it("says nothing for a reason it doesn't know, which the format says to treat as none", () => {
    expect(changeReason(buildPlanChange({ action: "destroy", action_reason: "delete_because_something_new" }))).toBe("");
  });

  it("says nothing for a create, whatever its reason", () => {
    expect(changeReason(buildPlanChange({ action: "create", action_reason: "replace_because_tainted" }))).toBe("");
  });

  // @openspec ui/run#a-resource-the-plan-stops-managing
  it("says a forget leaves the resource running", () => {
    expect(changeReason(buildPlanChange({ action: "forget" }))).toBe("left running, dropped from the state");
  });

  // @openspec ui/run#a-resource-that-is-moved-or-imported
  it("says where a moved resource came from", () => {
    const change = buildPlanChange({ action: "move", address: "aws_instance.new", previous_address: "aws_instance.old" });

    expect(changeReason(change)).toBe("moved from aws_instance.old");
  });

  it("says nothing of a previous address equal to the current one", () => {
    expect(changeReason(buildPlanChange({ action: "move", previous_address: "aws_instance.web" }))).toBe("");
  });

  // @openspec ui/run#a-resource-that-is-moved-or-imported
  it("says what an import imports", () => {
    expect(changeReason(buildPlanChange({ action: "import", importing_id: "i-0abc" }))).toBe("imported (i-0abc)");
  });

  it("joins an update's change and its move with a dot", () => {
    const change = buildPlanChange({ previous_address: "aws_instance.old", before: { count: 1 }, after: { count: 2 } });

    expect(changeReason(change)).toBe("count 1 → 2 · moved from aws_instance.old");
  });
});

describe("diffLines", () => {
  it("lists every attribute of a create as added, in key order", () => {
    const change = buildPlanChange({ action: "create", before: null, after: { name: "web", count: 2 } });

    expect(diffLines(change)).toEqual({
      lines: [
        { sign: "+", key: "count", text: "2", forcesReplacement: false },
        { sign: "+", key: "name", text: '"web"', forcesReplacement: false }
      ],
      unchanged: 0
    });
  });

  it("lists every attribute of a destroy as going to null", () => {
    const change = buildPlanChange({ action: "destroy", before: { ami: "ami-1" }, after: null });

    expect(diffLines(change).lines).toEqual([{ sign: "-", key: "ami", text: '"ami-1" -> null', forcesReplacement: false }]);
  });

  it("lists only what an update changes, and counts the rest", () => {
    const change = buildPlanChange({ before: { size: "small", count: 1, region: "eu" }, after: { size: "large", count: 1, region: "eu" } });

    expect(diffLines(change)).toEqual({
      lines: [{ sign: "~", key: "size", text: '"small" -> "large"', forcesReplacement: false }],
      unchanged: 2
    });
  });

  it("marks the attribute a replace path starts at as forcing the replacement", () => {
    const change = buildPlanChange({
      action: "replace",
      replace_paths: [["network_interface", 0, "subnet_id"]],
      before: { network_interface: [{ subnet_id: "a" }], size: "small" },
      after: { network_interface: [{ subnet_id: "b" }], size: "large" }
    });

    expect(diffLines(change).lines.map((line) => [line.key, line.forcesReplacement])).toEqual([
      ["network_interface", true],
      ["size", false]
    ]);
  });

  it("treats a null value as absent, so null to a value is an addition", () => {
    expect(diffLines(buildPlanChange({ before: { name: null }, after: { name: "web" } })).lines[0]).toMatchObject({ sign: "+", text: '"web"' });
  });

  it("neither lists nor counts an attribute null on both sides", () => {
    expect(diffLines(buildPlanChange({ before: { name: null }, after: { name: null } }))).toEqual({ lines: [], unchanged: 0 });
  });
});
