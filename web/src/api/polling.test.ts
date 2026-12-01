import { describe, expect, it } from "vitest";
import { buildRun } from "../test/builders";
import { isMovingRun, isSyncSettled, isTerminalRunStatus, nextPollDelayMs } from "./polling";

describe("isSyncSettled", () => {
  it("is false while a sync runs", () => {
    expect(isSyncSettled("syncing")).toBe(false);
  });

  it.each(["stalled", "up_to_date", "synced", "invalid", "failed"] as const)("is true once a sync is %s", (status) => {
    expect(isSyncSettled(status)).toBe(true);
  });
});

describe("isTerminalRunStatus", () => {
  it.each(["completed", "failed", "canceled"] as const)("is true for %s", (status) => {
    expect(isTerminalRunStatus(status)).toBe(true);
  });

  it.each(["queued", "running", "waiting_approval", "approved"] as const)("is false for %s", (status) => {
    expect(isTerminalRunStatus(status)).toBe(false);
  });
});

describe("isMovingRun", () => {
  it.each(["queued", "running", "approved"] as const)("is true for a %s run", (status) => {
    expect(isMovingRun(buildRun({ status }))).toBe(true);
  });

  it("is false for a plan waiting for approval, which can wait for days", () => {
    expect(isMovingRun(buildRun({ status: "waiting_approval" }))).toBe(false);
  });

  it("is false for a finished run", () => {
    expect(isMovingRun(buildRun({ status: "completed" }))).toBe(false);
  });
});

describe("nextPollDelayMs", () => {
  it("polls after 1.5s with no failures", () => {
    expect(nextPollDelayMs(0)).toBe(1500);
  });

  it("backs off half a second per failure", () => {
    // 1500 + 3 × 500.
    expect(nextPollDelayMs(3)).toBe(3000);
  });

  it("never waits longer than 5s", () => {
    // 1500 + 7 × 500 = 5000 exactly; 8 failures would be 5500.
    expect([nextPollDelayMs(7), nextPollDelayMs(8), nextPollDelayMs(100)]).toEqual([5000, 5000, 5000]);
  });
});
