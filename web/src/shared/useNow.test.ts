import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useNow } from "./useNow";

const START = Date.parse("2026-12-02T17:29:00Z");

function setHidden(hidden: boolean) {
  Object.defineProperty(document, "hidden", { configurable: true, get: () => hidden });
  document.dispatchEvent(new Event("visibilitychange"));
}

describe("useNow", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(START);
  });

  afterEach(() => {
    // The document's own getter again, from the prototype.
    Reflect.deleteProperty(document, "hidden");
    vi.useRealTimers();
  });

  it("gives every reader the time it is now", () => {
    const first = renderHook(() => useNow());
    const second = renderHook(() => useNow());

    expect(first.result.current).toBe(START);
    expect(second.result.current).toBe(START);
  });

  it("holds still between ticks", () => {
    const { result } = renderHook(() => useNow());

    act(() => vi.advanceTimersByTime(14_999));

    expect(result.current).toBe(START);
  });

  it("moves every reader on together every 15 seconds", () => {
    const first = renderHook(() => useNow());
    const second = renderHook(() => useNow());

    act(() => vi.advanceTimersByTime(15_000));

    expect(first.result.current).toBe(START + 15_000);
    expect(second.result.current).toBe(START + 15_000);
  });

  it("stands still while the page is hidden", () => {
    const { result } = renderHook(() => useNow());

    act(() => setHidden(true));
    act(() => vi.advanceTimersByTime(60_000));

    expect(result.current).toBe(START);
  });

  it("catches up as soon as the page is shown again", () => {
    const { result } = renderHook(() => useNow());
    act(() => setHidden(true));
    act(() => vi.advanceTimersByTime(60_000));

    act(() => setHidden(false));

    expect(result.current).toBe(START + 60_000);
  });

  it("leaves no timer running once nobody reads it", () => {
    const first = renderHook(() => useNow());
    const second = renderHook(() => useNow());

    first.unmount();
    second.unmount();

    expect(vi.getTimerCount()).toBe(0);
  });
});
