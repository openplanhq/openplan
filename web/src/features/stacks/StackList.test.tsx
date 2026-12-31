import { screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { StackActivity, StackListItem } from "../../api/types";
import { buildStackListItem } from "../../test/builders";
import { renderPage } from "../../test/render";
import StackList from "./StackList";

const NOW = "2026-03-14T05:21:00Z";

function renderRow(stack: Partial<StackListItem> = {}, search = "") {
  renderPage(<StackList stacks={[buildStackListItem(stack)]} search={search} />);
  return within(screen.getByRole("listitem"));
}

const at = (kind: StackActivity["kind"], time: string): Partial<StackListItem> => ({ activity: { kind, at: time } });

/** The letters a search marked, as they are drawn, joined by "|". */
function marked() {
  return screen.queryAllByRole("mark").map((mark) => mark.textContent).join("|");
}

describe("StackList", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(Date.parse(NOW));
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  // @openspec ui/stacks#choosing-a-stack
  it("links a stack's name to its page", () => {
    const row = renderRow({ id: "stack-7", name: "Payments" });

    expect(row.getByRole("link", { name: "Payments" })).toHaveAttribute("href", "/stacks/stack-7");
  });

  // @openspec ui/stacks#what-a-row-says
  it("shows a slug someone chose", () => {
    const row = renderRow({ name: "Shared networking", slug: "net-core", slug_is_derived: false });

    expect(row.getByText("net-core")).toBeInTheDocument();
  });

  // @openspec ui/stacks#what-a-row-says
  it("leaves out a slug the name gives", () => {
    const row = renderRow({ name: "Payments", slug: "payments", slug_is_derived: true });

    expect(row.queryByText("payments")).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#what-a-row-says
  it("shows a stack's tags", () => {
    const row = renderRow({ tags: { env: "production", team: "platform" } });

    expect(row.getByText("env: production")).toBeInTheDocument();
    expect(row.getByText("team: platform")).toBeInTheDocument();
  });

  // As it is read: what the number counts comes after it, for screen readers,
  // and the exact moment after the time.
  // @openspec ui/stacks#what-a-row-says
  it("says nothing else about a stack", () => {
    renderRow({
      name: "Shared networking",
      slug: "net-core",
      slug_is_derived: false,
      tags: { env: "production" },
      applied_template_count: 2,
      ...at("ran", "2026-03-14T05:18:00Z")
    });

    expect(screen.getByRole("listitem").textContent).toBe(
      "Shared networkingnet-core22 templates appliedRan 3 minutes agoRan Saturday, 14 March 2026, 05:18:00 UTCenv: production"
    );
  });

  // @openspec ui/stacks#what-the-number-means
  it.each([
    [0, "0 templates applied"],
    [1, "1 template applied"],
    [12, "12 templates applied"]
  ])("says what the number %i counts, to someone who points at it and to a screen reader", (applied, words) => {
    const row = renderRow({ applied_template_count: applied });

    expect(row.getByTitle(words)).toBeInTheDocument();
    expect(row.getByText(words)).toBeInTheDocument();
    expect(row.getByText(String(applied))).toHaveAttribute("aria-hidden", "true");
  });

  // @openspec ui/stacks#a-run-that-is-going
  // @openspec ui/stacks#a-stack-that-ran-last
  // @openspec ui/stacks#a-stack-that-changed-last
  // @openspec ui/stacks#a-stack-with-nothing-on-it-yet
  it.each([
    ["running", "2026-03-14T05:18:00Z", "Running now"],
    ["ran", "2026-03-14T05:18:00Z", "Ran 3 minutes ago"],
    ["changed", "2026-03-14T05:20:00Z", "Changed 1 minute ago"],
    ["created", "2026-03-13T05:18:00Z", "Never ran"]
  ] as const)("says what last happened on a stack: %s", (kind, time, words) => {
    renderRow(at(kind, time));

    expect(screen.getByRole("listitem")).toHaveTextContent(words);
  });

  it("gives the exact moment a stack ran", () => {
    const row = renderRow(at("ran", "2026-03-14T05:18:00Z"));

    expect(row.getByText("3 minutes ago")).toHaveAccessibleDescription("Ran Saturday, 14 March 2026, 05:18:00 UTC");
  });

  it("says when a stack that never ran was created", () => {
    const row = renderRow(at("created", "2026-03-13T05:18:00Z"));

    expect(row.getByText("Never ran")).toHaveAccessibleDescription("Created Friday, 13 March 2026, 05:18:00 UTC");
  });

  // @openspec ui/stacks#where-it-matched
  it("marks what a search matched in the name, the slug and the tags", () => {
    renderRow({ name: "Shared networking", slug: "net-core", slug_is_derived: false, tags: { env: "production" } }, "net prod");

    expect(marked()).toBe("net|net|prod");
  });

  it("marks a tag typed without its space", () => {
    renderRow({ name: "Payments", tags: { env: "production" } }, "env:prod");

    expect(marked()).toBe("env:|prod");
  });

  it("marks nothing without a search", () => {
    renderRow({ name: "Payments" });

    expect(marked()).toBe("");
  });

  // An api from before the upgrade says neither.
  it("leaves out what an older api doesn't say", () => {
    const row = renderRow({ name: "Payments", applied_template_count: undefined, activity: undefined });

    expect(row.getByRole("link", { name: "Payments" })).toBeInTheDocument();
    expect(screen.getByRole("listitem")).toHaveTextContent(/^Payments$/);
  });
});
