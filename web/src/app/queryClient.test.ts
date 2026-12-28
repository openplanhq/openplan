import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createQueryClient } from "./queryClient";

describe("createQueryClient", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  // @openspec ui/every-page#a-page-that-fails-to-load
  it("retries a failed read three times, backing off as polling does, before failing it", async () => {
    const queryFn = vi.fn().mockRejectedValue(new Error("offline"));
    const settled = createQueryClient().fetchQuery({ queryKey: ["k"], queryFn }).catch((error: Error) => error.message);

    // The three retries wait 1.5s, 2s and 2.5s (nextPollDelayMs of 1, 2, 3
    // failures): 6s in all.
    await vi.advanceTimersByTimeAsync(6000);

    expect([queryFn.mock.calls.length, await settled]).toEqual([4, "offline"]);
  });

  // @openspec ui/every-page#a-page-that-fails-to-load
  it("has not made its last retry before the back-off has run", async () => {
    const queryFn = vi.fn().mockRejectedValue(new Error("offline"));
    void createQueryClient().fetchQuery({ queryKey: ["k"], queryFn }).catch(() => undefined);

    await vi.advanceTimersByTimeAsync(5999);

    expect(queryFn.mock.calls.length).toBe(3);
  });
});
