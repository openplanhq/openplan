import { describe, expect, it } from "vitest";
import { buildRun } from "../../test/builders";
import { destroyLockReason, lifecycleLockReason, revisionLockReason, startRunLockReason, variablesLockReason } from "./lockReasons";

type LockState = Parameters<typeof startRunLockReason>[0];

// An operator on an active template whose runs loaded with none in flight:
// every control is usable. Each test changes the one fact its claim is about.
function lockState(overrides: Partial<LockState> = {}): LockState {
  return { canOperate: true, lifecycle: "active", runs: "success", activeRun: null, ...overrides };
}

describe("lifecycleLockReason", () => {
  it("is empty for an active template", () => {
    expect(lifecycleLockReason("active", "config")).toBe("");
  });

  it("says a destroy is in progress", () => {
    expect(lifecycleLockReason("destroying", "run")).toBe("Destroy in progress.");
  });

  it("lets a template whose destroy failed be destroyed again", () => {
    expect(lifecycleLockReason("failed", "destroy")).toBe("");
  });

  it("refuses any other run after a failed destroy, saying a destroy is what is left", () => {
    expect(lifecycleLockReason("failed", "run")).toBe("A template whose destroy failed can only be destroyed again, from Settings.");
  });

  it("names the change refused after a failed destroy", () => {
    expect(lifecycleLockReason("failed", "revision")).toBe("A template whose destroy failed cannot change revision.");
  });

  it("refuses any change to a template in a lifecycle it doesn't know", () => {
    expect(lifecycleLockReason("archived", "config")).toBe("Only an active template can change its config.");
  });

  it("says only an active template can be destroyed", () => {
    expect(lifecycleLockReason("archived", "destroy")).toBe("Only an active template can be destroyed.");
  });
});

describe("startRunLockReason", () => {
  it("is empty when nothing locks it", () => {
    expect(startRunLockReason(lockState())).toBe("");
  });

  // @openspec ui/runs#several-things-in-the-way
  it("asks for operator access first, over every other lock", () => {
    const state = lockState({ canOperate: false, lifecycle: "destroying", runs: "error", activeRun: buildRun({ status: "running" }) });

    expect(startRunLockReason(state)).toBe("Starting a run requires operator access.");
  });

  // @openspec ui/runs#several-things-in-the-way
  it("gives the lifecycle's reason over the runs'", () => {
    expect(startRunLockReason(lockState({ lifecycle: "destroying", runs: "pending" }))).toBe("Destroy in progress.");
  });

  it("waits while the runs load", () => {
    expect(startRunLockReason(lockState({ runs: "pending" }))).toBe("Loading runs…");
  });

  it("waits when the runs could not be loaded, in the toolbar's words", () => {
    expect(startRunLockReason(lockState({ runs: "error" }))).toBe("Plan and Apply wait until the runs load.");
  });

  it("asks to wait for a run in flight", () => {
    const state = lockState({ activeRun: buildRun({ status: "running", run_number: 7 }) });

    expect(startRunLockReason(state)).toBe("Wait for run #7 before starting another run.");
  });

  it("asks to apply or discard a plan waiting for approval", () => {
    const state = lockState({ activeRun: buildRun({ status: "waiting_approval", run_number: 7 }) });

    expect(startRunLockReason(state)).toBe("Apply or discard run #7 before starting another run.");
  });
});

describe("variablesLockReason", () => {
  it("asks for operator access to edit", () => {
    expect(variablesLockReason(lockState({ canOperate: false }))).toBe("Editing requires operator access.");
  });

  it("does not wait for the runs to load", () => {
    expect(variablesLockReason(lockState({ runs: "pending" }))).toBe("");
  });

  it("locks while a run is in flight", () => {
    const state = lockState({ activeRun: buildRun({ status: "queued", run_number: 3 }) });

    expect(variablesLockReason(state)).toBe("Wait for run #3 before changing the config.");
  });
});

describe("revisionLockReason", () => {
  it("asks for operator access to change revision", () => {
    expect(revisionLockReason(lockState({ canOperate: false }))).toBe("Changing the revision requires operator access.");
  });

  it("does not wait for runs that could not be loaded", () => {
    expect(revisionLockReason(lockState({ runs: "error" }))).toBe("");
  });

  it("locks while a run is in flight", () => {
    const state = lockState({ activeRun: buildRun({ status: "approved", run_number: 2 }) });

    expect(revisionLockReason(state)).toBe("Wait for run #2 before changing the revision.");
  });
});

describe("destroyLockReason", () => {
  it("asks for operator access to destroy", () => {
    expect(destroyLockReason(lockState({ canOperate: false }))).toBe("Destroying requires operator access.");
  });

  it("says the runs could not be loaded, outside the toolbar", () => {
    expect(destroyLockReason(lockState({ runs: "error" }))).toBe("This template's runs could not be loaded.");
  });

  it("locks while a run is in flight", () => {
    const state = lockState({ activeRun: buildRun({ status: "running", run_number: 4 }) });

    expect(destroyLockReason(state)).toBe("Wait for run #4 before destroying.");
  });

  it("locks a template whose destroy failed while its next destroy is in flight", () => {
    const state = lockState({ lifecycle: "failed", activeRun: buildRun({ status: "waiting_approval", run_number: 5 }) });

    expect(destroyLockReason(state)).toBe("Apply or discard run #5 before destroying.");
  });
});

describe("while a destroy is at work", () => {
  // The destroy's own run is in flight for as long as it destroys.
  const controls: [string, typeof startRunLockReason][] = [
    ["Plan and Apply", startRunLockReason],
    ["Variables", variablesLockReason],
    ["Change revision", revisionLockReason],
    ["Destroy", destroyLockReason]
  ];

  // @openspec ui/runs#several-things-in-the-way
  // @openspec ui/runs#a-destroy-is-under-way
  // @openspec ui/variables#a-destroy-is-under-way
  // @openspec ui/template-settings#a-destroy-is-under-way
  it.each(controls)("locks %s for the destroy, not for the run that carries it", (_, lockReasonOf) => {
    const state = lockState({ lifecycle: "destroying", activeRun: buildRun({ operation: "destroy", status: "running", run_number: 7 }) });

    expect(lockReasonOf(state)).toBe("Destroy in progress.");
  });
});
