import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useDebounce } from "./useDebounce";

describe("useDebounce", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("holds the old value until the new one has stood for the delay", () => {
    const { result, rerender } = renderHook(({ value }) => useDebounce(value, 300), { initialProps: { value: "a" } });
    rerender({ value: "ab" });

    act(() => vi.advanceTimersByTime(299));

    expect(result.current).toBe("a");
  });

  it("gives the new value once it has stood for the delay", () => {
    const { result, rerender } = renderHook(({ value }) => useDebounce(value, 300), { initialProps: { value: "a" } });
    rerender({ value: "ab" });

    act(() => vi.advanceTimersByTime(300));

    expect(result.current).toBe("ab");
  });

  it("starts the wait again on every change", () => {
    const { result, rerender } = renderHook(({ value }) => useDebounce(value, 300), { initialProps: { value: "a" } });
    rerender({ value: "ab" });
    act(() => vi.advanceTimersByTime(200));
    rerender({ value: "abc" });

    act(() => vi.advanceTimersByTime(200));

    expect(result.current).toBe("a");
  });
});
