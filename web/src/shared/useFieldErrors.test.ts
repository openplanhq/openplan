import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { buildFieldError, buildProblem } from "../test/builders";
import { useFieldErrors } from "./useFieldErrors";

const refusal = buildProblem({
  status: 422,
  errors: [buildFieldError("#/config/region", "region is required"), buildFieldError("#/config/size", "size is too big"), buildFieldError("#/name", "name is taken")]
});

describe("useFieldErrors", () => {
  it("shows a refusal's errors on the fields under its prefix", () => {
    const { result } = renderHook(() => useFieldErrors("#/config/"));

    act(() => result.current.show(refusal));

    expect(result.current.errors).toEqual({ region: "region is required", size: "size is too big" });
  });

  it("clears one field's error when it is edited", () => {
    const { result } = renderHook(() => useFieldErrors("#/config/"));
    act(() => result.current.show(refusal));

    act(() => result.current.clear("region"));

    expect(result.current.errors).toEqual({ size: "size is too big" });
  });

  it("clears every error at once", () => {
    const { result } = renderHook(() => useFieldErrors("#/config/"));
    act(() => result.current.show(refusal));

    act(() => result.current.clear());

    expect(result.current.errors).toEqual({});
  });

  it("puts errors found before any request", () => {
    const { result } = renderHook(() => useFieldErrors("#/config/"));

    act(() => result.current.set({ tags: "tags is not valid JSON" }));

    expect(result.current.errors).toEqual({ tags: "tags is not valid JSON" });
  });

  it("shows nothing for a failure that is not a refusal", () => {
    const { result } = renderHook(() => useFieldErrors("#/config/"));
    act(() => result.current.set({ tags: "tags is not valid JSON" }));

    act(() => result.current.show(new TypeError("Failed to fetch")));

    expect(result.current.errors).toEqual({});
  });
});
