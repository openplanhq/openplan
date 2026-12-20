import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { AttentionItem } from "../../api/types";
import { buildAttention, buildRun } from "../../test/builders";
import { json, problem, stubFetch } from "../../test/fetch";
import { renderPage } from "../../test/render";
import StackAttentionScreen from "./StackAttentionScreen";

const attentionPage = (...items: AttentionItem[]) => json({ items, next_cursor: null });

function renderAttention() {
  return renderPage(<StackAttentionScreen />, { url: "/stacks/attention" });
}

function group(name: string) {
  return screen.getByRole("region", { name });
}

// A plan on payments/network, run 4, waiting for Ada to approve: 1 to add, 2 to change.
const waitingPlan = buildAttention("waiting_approval", {
  at: "2026-03-14T05:21:00Z",
  run: buildRun({ run_number: 4, status: "waiting_approval", trigger_actor_display_name: "Ada", plan_summary: { add: 1, change: 2, destroy: 0 } })
});

// A failed apply: an apply run that had a plan to apply.
const failedApply = buildAttention("run_failed", {
  stack_template: { id: "st-2", key: "dns", workspace_name: "dns", display_name: "", shares_name: false },
  run: buildRun({ run_number: 7, operation: "apply", status: "failed", plan_summary: { add: 1, change: 0, destroy: 0 } })
});

// A failed plan run.
const failedPlan = buildAttention("run_failed", {
  stack_template: { id: "st-3", key: "cache", workspace_name: "cache", display_name: "", shares_name: false },
  run: buildRun({ run_number: 2, operation: "plan", status: "failed" })
});

const search = { id: "stack-2", name: "Search", slug: "search" };
const on = (id: string, key: string) => ({ id, key, workspace_name: key, display_name: "", shares_name: false });
const stackHeadings = (region: HTMLElement) => within(region).getAllByRole("heading", { level: 3 }).map((heading) => heading.textContent);
// A row's link is named "<stack> / <template>" and shows the template alone.
const rowTexts = (region: HTMLElement) => within(region).getAllByRole("link", { name: / \/ / }).map((link) => link.textContent);

describe("StackAttentionScreen", () => {
  it("says it is loading until the list arrives", () => {
    stubFetch(() => new Promise<Response>(() => {}));

    renderAttention();

    expect(screen.getByRole("status")).toHaveTextContent("Loading…");
  });

  it("says nothing needs attention when the list is empty", async () => {
    stubFetch(attentionPage());

    renderAttention();

    expect(await screen.findByRole("heading", { name: "Nothing needs attention" })).toBeInTheDocument();
  });

  it("offers the way back to the stacks when nothing needs attention", async () => {
    stubFetch(attentionPage());

    renderAttention();

    expect(await screen.findByRole("link", { name: "Back to stacks" })).toHaveAttribute("href", "/stacks");
  });

  it("lists a waiting plan under Waiting for approval", async () => {
    stubFetch(attentionPage(waitingPlan));
    renderAttention();
    await screen.findByRole("heading", { name: "Waiting for approval" });

    expect(within(group("Waiting for approval")).getByRole("link", { name: "Payments / network" })).toBeInTheDocument();
  });

  it("names who planned a waiting plan", async () => {
    stubFetch(attentionPage(waitingPlan));

    renderAttention();

    expect(await screen.findByText("Planned by Ada")).toBeInTheDocument();
  });

  it("names the planner by subject when they have no display name", async () => {
    stubFetch(attentionPage({ ...waitingPlan, run: buildRun({ trigger_actor: "user-42", trigger_actor_display_name: "" }) }));

    renderAttention();

    expect(await screen.findByText("Planned by user-42")).toBeInTheDocument();
  });

  it("shows what a waiting plan would change", async () => {
    stubFetch(attentionPage(waitingPlan));

    renderAttention();

    expect(await screen.findByRole("img", { name: "1 to add, 2 to change, 0 to destroy" })).toBeInTheDocument();
  });

  it("dates a waiting plan by how long ago it was planned", async () => {
    // waitingPlan's 2026-03-14T05:21Z, seen four days on. Only Date is fake.
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T05:21:00Z"));
    try {
      stubFetch(attentionPage(waitingPlan));

      renderAttention();

      expect(await screen.findByText("4 days ago")).toHaveAccessibleDescription(/^Planned /);
    } finally {
      vi.useRealTimers();
    }
  });

  it("dates a failed run as when it failed", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T05:21:00Z"));
    try {
      stubFetch(attentionPage({ ...failedApply, at: "2026-03-14T05:21:00Z" }));

      renderAttention();

      expect(await screen.findByText("4 days ago")).toHaveAccessibleDescription(/^Failed /);
    } finally {
      vi.useRealTimers();
    }
  });

  it("links a waiting plan to its run for review", async () => {
    stubFetch(attentionPage(waitingPlan));

    renderAttention();

    expect(await screen.findByRole("link", { name: "Review plan" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/runs/4");
  });

  it("links the item's name to its template", async () => {
    stubFetch(attentionPage(waitingPlan));

    renderAttention();

    expect(await screen.findByRole("link", { name: "Payments / network" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1");
  });

  it("names a template by its display name when it has one", async () => {
    stubFetch(attentionPage({ ...waitingPlan, stack_template: { id: "st-1", key: "network", workspace_name: "network", display_name: "Core network", shares_name: false } }));

    renderAttention();

    expect(await screen.findByRole("link", { name: "Payments / Core network" })).toBeInTheDocument();
  });

  it("tags a template with its key when another install in its stack shares its name", async () => {
    stubFetch(attentionPage({ ...waitingPlan, stack_template: { id: "st-1", key: "eu-west", workspace_name: "meg_payments_000000st", display_name: "whoami", shares_name: true } }));

    renderAttention();

    expect(await screen.findByRole("link", { name: "Payments / whoami · eu-west" })).toBeInTheDocument();
  });

  it("lists a failed destroy under Destroy failed, saying resources may remain", async () => {
    stubFetch(attentionPage(buildAttention("destroy_failed", { run: buildRun({ run_number: 9, operation: "destroy", status: "failed" }) })));
    renderAttention();
    await screen.findByRole("heading", { name: "Destroy failed" });

    expect(within(group("Destroy failed")).getByText("The destroy run stopped before it finished. Some resources may still exist.")).toBeInTheDocument();
  });

  it("links a failed run to it with View run", async () => {
    stubFetch(attentionPage(failedApply));

    renderAttention();

    expect(await screen.findByRole("link", { name: "View run" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-2/runs/7");
  });

  it("offers no run link for a failed template with no run on record", async () => {
    stubFetch(attentionPage(buildAttention("destroy_failed", { run: null })));
    renderAttention();
    await screen.findByRole("heading", { name: "Destroy failed" });

    expect(screen.queryByRole("link", { name: "View run" })).not.toBeInTheDocument();
  });

  it("says a failed apply may have made some changes", async () => {
    stubFetch(attentionPage(failedApply));
    renderAttention();
    await screen.findByRole("heading", { name: "Plan or apply failed" });

    expect(within(group("Plan or apply failed")).getByText("The apply failed. Some changes may have been made.")).toBeInTheDocument();
  });

  it("says a failed plan changed nothing", async () => {
    stubFetch(attentionPage(failedPlan));
    renderAttention();
    await screen.findByRole("heading", { name: "Plan or apply failed" });

    expect(within(group("Plan or apply failed")).getByText("The plan failed. Nothing was changed.")).toBeInTheDocument();
  });

  it("leaves out the groups that have nothing in them", async () => {
    stubFetch(attentionPage(failedPlan));
    renderAttention();
    await screen.findByRole("heading", { name: "Plan or apply failed" });

    expect(screen.queryByRole("heading", { name: "Waiting for approval" })).not.toBeInTheDocument();
  });

  it("orders the groups failed destroys, then failed runs, then waiting", async () => {
    stubFetch(attentionPage(failedPlan, buildAttention("destroy_failed", { stack_template: on("st-4", "vpc") }), waitingPlan));
    renderAttention();
    await screen.findByRole("heading", { name: "Waiting for approval" });

    expect(screen.getAllByRole("heading", { level: 2 }).map((heading) => heading.textContent)).toEqual([
      "Destroy failed",
      "Plan or apply failed",
      "Waiting for approval"
    ]);
  });

  it("names each stack once in a group, its rows under it", async () => {
    stubFetch(
      attentionPage(
        buildAttention("waiting_approval", { stack_template: on("st-1", "network") }),
        buildAttention("waiting_approval", { stack: search, stack_template: on("st-3", "cache") }),
        buildAttention("waiting_approval", { stack_template: on("st-2", "dns") })
      )
    );
    renderAttention();
    await screen.findByRole("heading", { name: "Waiting for approval" });

    expect(stackHeadings(group("Waiting for approval"))).toEqual(["Payments", "Search"]);
    expect(within(group("Waiting for approval")).getAllByText("Payments")).toHaveLength(1);
    expect(rowTexts(group("Waiting for approval"))).toEqual(["network", "dns", "cache"]);
  });

  it("links a stack's heading to the stack", async () => {
    stubFetch(attentionPage(waitingPlan));
    renderAttention();
    await screen.findByRole("heading", { name: "Waiting for approval" });

    expect(within(screen.getByRole("heading", { level: 3, name: "Payments" })).getByRole("link")).toHaveAttribute("href", "/stacks/stack-1");
  });

  it("lists a stack's failed apply before its failed plan", async () => {
    stubFetch(attentionPage(failedPlan, failedApply));
    renderAttention();
    await screen.findByRole("heading", { name: "Plan or apply failed" });

    expect(rowTexts(group("Plan or apply failed"))).toEqual(["dns", "cache"]);
  });

  it("orders a group's stacks by their worst item", async () => {
    stubFetch(attentionPage(failedPlan, { ...failedApply, stack: search }));
    renderAttention();
    await screen.findByRole("heading", { name: "Plan or apply failed" });

    expect(stackHeadings(group("Plan or apply failed"))).toEqual(["Search", "Payments"]);
  });

  it("heads a stack in each group it has trouble in", async () => {
    stubFetch(attentionPage(waitingPlan, buildAttention("destroy_failed", { stack_template: on("st-4", "vpc") })));
    renderAttention();
    await screen.findByRole("heading", { name: "Destroy failed" });

    expect(stackHeadings(group("Destroy failed"))).toEqual(["Payments"]);
    expect(stackHeadings(group("Waiting for approval"))).toEqual(["Payments"]);
  });

  it("says the list failed to load when the server fails", async () => {
    stubFetch(problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500));

    renderAttention();

    expect(await screen.findByText("Something went wrong while loading what needs attention.")).toBeInTheDocument();
  });

  it("loads the list again on Retry", async () => {
    stubFetch(problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500), attentionPage());
    renderAttention();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("heading", { name: "Nothing needs attention" })).toBeInTheDocument();
  });

  it("says the person is not permitted when the server refuses", async () => {
    stubFetch(problem({ type: "about:blank", title: "Forbidden", status: 403 }, 403));

    renderAttention();

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });
});
