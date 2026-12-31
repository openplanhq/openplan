// Adds the DOM matchers (toBeInTheDocument, toBeDisabled, ...) to expect, and
// unmounts what a test rendered: without Vitest globals, Testing Library
// cannot register that cleanup itself.
import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach } from "vitest";

afterEach(cleanup);

// jsdom lays nothing out, so it has no ResizeObserver and no animations: a
// table's frame observes its own size, which never changes in a test. With
// an observer present, Base UI's ScrollArea also waits on the animations
// running in its viewport, of which there are none.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
};
Element.prototype.getAnimations ??= () => [];
// Nor does its window scroll.
window.scrollTo = () => {};
