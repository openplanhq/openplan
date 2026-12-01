import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { useInlineStep } from "./useInlineStep";

function stepFor(id: string) {
  return renderHook(({ id: current }) => useInlineStep<string>(current), { initialProps: { id } });
}

afterEach(() => {
  document.body.innerHTML = "";
});

describe("useInlineStep", () => {
  it("opens when asked", () => {
    const { result } = stepFor("tpl-1");

    act(() => result.current.ask());

    expect(result.current.open).toBe(true);
  });

  it("closes when the panel moves to another template", () => {
    const { result, rerender } = stepFor("tpl-1");
    act(() => result.current.ask());

    rerender({ id: "tpl-2" });

    expect(result.current.open).toBe(false);
  });

  it("is closed on coming back to the template it was asked about", () => {
    const { result, rerender } = stepFor("tpl-1");
    act(() => result.current.ask());
    rerender({ id: "tpl-2" });

    rerender({ id: "tpl-1" });

    expect(result.current.open).toBe(false);
  });

  it("shows a refusal for the template it was about", () => {
    const { result } = stepFor("tpl-1");

    act(() => result.current.refuse("The template is in use."));

    expect(result.current.refusal).toBe("The template is in use.");
  });

  it("drops a refusal when the panel moves to another template", () => {
    const { result, rerender } = stepFor("tpl-1");
    act(() => result.current.refuse("The template is in use."));

    rerender({ id: "tpl-2" });

    expect(result.current.refusal).toBeNull();
  });

  it("keeps a refusal that lands after the person moved on off the template now on screen", () => {
    const { result, rerender } = stepFor("tpl-1");
    act(() => result.current.ask());
    const askedIn = result.current;
    rerender({ id: "tpl-2" });

    act(() => askedIn.refuse("The template is in use."));

    expect(result.current.refusal).toBeNull();
  });

  it("clears a refusal when asked again", () => {
    const { result } = stepFor("tpl-1");
    act(() => result.current.refuse("The template is in use."));

    act(() => result.current.ask());

    expect(result.current.refusal).toBeNull();
  });

  it("is no longer open for an answer that lands after the person moved on", () => {
    const { result, rerender } = stepFor("tpl-1");
    act(() => result.current.ask());
    // What the answer's callback closed over, from the render it was asked in.
    const askedIn = result.current;

    rerender({ id: "tpl-2" });

    expect(askedIn.stillOpen()).toBe(false);
  });

  it("is no longer open for an answer once the step was closed", () => {
    const { result } = stepFor("tpl-1");
    act(() => result.current.ask());
    const askedIn = result.current;

    act(() => result.current.close());

    expect(askedIn.stillOpen()).toBe(false);
  });

  it("is still here for an answer while the same template is on screen, even with the step closed", () => {
    const { result } = stepFor("tpl-1");
    act(() => result.current.ask());
    const askedIn = result.current;

    act(() => result.current.close());

    expect(askedIn.stillHere()).toBe(true);
  });

  it("is no longer here once another template is on screen", () => {
    const { result, rerender } = stepFor("tpl-1");
    const askedIn = result.current;

    rerender({ id: "tpl-2" });

    expect(askedIn.stillHere()).toBe(false);
  });

  it("puts focus back on the button that opened it when cancelled", () => {
    const { result } = stepFor("tpl-1");
    const trigger = document.body.appendChild(document.createElement("button"));
    result.current.triggerRef.current = trigger;
    act(() => result.current.ask());

    act(() => result.current.cancel());

    expect([result.current.open, document.activeElement]).toEqual([false, trigger]);
  });
});
