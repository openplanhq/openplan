import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { StackTemplate } from "../../api/types";
import { problemTypes } from "../../api/types";
import type { StackCapabilities } from "../../auth/types";
import { buildRun, buildStackTemplate, buildStackView } from "../../test/builders";
import { inTurn, json, problem, stubRoutes } from "../../test/fetch";
import type { RecordedRequest } from "../../test/fetch";
import { renderTemplateSection } from "../../test/render";
import TemplateRunsTab from "./TemplateRunsTab";

// A template's Runs tab, and through it the three parts it mounts: the
// toolbar that starts a run (TemplateRunActions), what waits on a person
// (TemplateRunNotices), and every run (TemplateRunHistory).

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";
const RUNS = "/v1/tenants/tenant-1/stack-templates/st-1/runs";

const page = <T,>(items: T[], next_cursor: string | null = null) => json({ items, next_cursor });
const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500, request_id: "req-7" }, 500);
const never = () => new Promise<Response>(() => {});

const operator: Partial<StackCapabilities> = { can_operate: true };
const approver: Partial<StackCapabilities> = { can_operate: true, can_approve: true };

// The run a start answers with: queued, the template's ninth.
const started = buildRun({ id: "run-9", run_number: 9, status: "queued" });

type Answer = Response | (() => Response | Promise<Response>);

interface Server {
  capabilities?: Partial<StackCapabilities>;
  template?: Partial<StackTemplate>;
  runs?: Answer;
  start?: Answer;
}

/** What the server answers: by default network (st-1), active, for an
    operator, with no runs, and a start that queues run #9. */
function routesWith({ capabilities = operator, template = {}, runs = page([]), start = json(started) }: Server = {}) {
  return stubRoutes({
    [STACK]: json(buildStackView(capabilities, [buildStackTemplate(template)])),
    "/v1/tenants/tenant-1/attention": page([]),
    [RUNS]: runs,
    [`POST ${RUNS}`]: start
  });
}

function renderRunsTab() {
  return renderTemplateSection("runs", <TemplateRunsTab />);
}

function button(name: string) {
  return screen.findByRole("button", { name });
}

async function click(name: string) {
  fireEvent.click(await button(name));
}

/** Presses Plan or Apply once the runs have loaded and freed it. */
async function start(name: "Plan" | "Apply") {
  const control = await button(name);
  await waitFor(() => expect(control).toBeEnabled());
  fireEvent.click(control);
}

function startRequest(requests: RecordedRequest[]) {
  return waitFor(() => {
    const sent = requests.find((request) => request.method === "POST");
    expect(sent).toBeDefined();
    return sent as RecordedRequest;
  });
}

/** The history's row for run #number. */
function runRow(number: number) {
  return screen.findByRole("row", { name: new RegExp(`^#${number} `) });
}

describe("TemplateRunsTab: starting a run", () => {
  // @openspec ui/runs#plan
  it("plans with Plan", async () => {
    const requests = routesWith();
    renderRunsTab();

    await start("Plan");

    expect((await startRequest(requests)).rawBody).toBe('{"operation":"plan"}');
  });

  // @openspec ui/runs#apply
  // @openspec ui/runs#nothing-in-the-way
  it("starts an apply that waits for approval with Apply", async () => {
    const requests = routesWith();
    renderRunsTab();

    await start("Apply");

    expect((await startRequest(requests)).rawBody).toBe('{"operation":"apply"}');
  });

  // @openspec ui/runs#auto-apply
  it("applies straight away with Apply when Auto apply is checked", async () => {
    const requests = routesWith({ capabilities: approver });
    renderRunsTab();
    fireEvent.click(await screen.findByRole("checkbox", { name: "Auto apply" }));

    await start("Apply");

    expect((await startRequest(requests)).rawBody).toBe('{"operation":"apply","auto_approve":true}');
  });

  // @openspec ui/runs#plan-with-auto-apply-ticked
  it("only plans with Plan, even when Auto apply is checked", async () => {
    const requests = routesWith({ capabilities: approver });
    renderRunsTab();
    fireEvent.click(await screen.findByRole("checkbox", { name: "Auto apply" }));

    await start("Plan");

    expect((await startRequest(requests)).rawBody).toBe('{"operation":"plan"}');
  });

  // @openspec ui/runs#someone-who-may-not-approve
  it("offers Auto apply only to someone who may approve a plan", async () => {
    routesWith({ capabilities: operator });
    renderRunsTab();

    await button("Plan");

    expect(screen.queryByRole("checkbox", { name: "Auto apply" })).not.toBeInTheDocument();
  });

  // @openspec ui/template-settings#on-runs
  it("has no Destroy beside Plan and Apply, even for someone who may destroy", async () => {
    routesWith({ capabilities: approver });
    renderRunsTab();

    await button("Plan");

    expect(screen.queryByRole("button", { name: "Destroy" })).not.toBeInTheDocument();
  });

  // @openspec ui/runs#coming-back-to-runs
  it("unticks Auto apply for someone who leaves the tab and comes back", async () => {
    routesWith({ capabilities: approver });
    renderRunsTab();
    fireEvent.click(await screen.findByRole("checkbox", { name: "Auto apply" }));

    fireEvent.click(screen.getByRole("link", { name: "Variables" }));
    await screen.findByText("the template's variables section");
    fireEvent.click(screen.getByRole("link", { name: "Runs" }));

    expect(await screen.findByRole("checkbox", { name: "Auto apply" })).not.toBeChecked();
  });

  // @openspec ui/runs#the-run-you-started
  it("lists the run it started", async () => {
    routesWith({ runs: inTurn(page([]), page([started])) });
    renderRunsTab();

    await start("Plan");

    expect(await screen.findByRole("link", { name: "#9" })).toBeInTheDocument();
  });

  // @openspec ui/every-page#pressing-it-again
  it("cannot start a second run while the first start is out", async () => {
    routesWith({ start: never });
    renderRunsTab();

    await start("Plan");

    await waitFor(() => expect(screen.getByRole("button", { name: "Apply" })).toBeDisabled());
  });

  // @openspec ui/runs#a-run-that-cant-be-started
  it("says why the server refused to start a run", async () => {
    routesWith({
      start: problem({ type: problemTypes.runInFlight, title: "Conflict", status: 409, detail: "Run #5 is already in flight." }, 409)
    });
    renderRunsTab();

    await start("Plan");

    expect(await screen.findByRole("alert")).toHaveTextContent("Run #5 is already in flight.");
  });

  // @openspec ui/runs#someone-else-was-first
  it("reads the runs again when refused for a run in flight, so it shows that run", async () => {
    const inFlight = buildRun({ id: "run-5", run_number: 5, status: "running" });
    routesWith({
      runs: inTurn(page([]), page([inFlight])),
      start: problem({ type: problemTypes.runInFlight, title: "Conflict", status: 409, detail: "Run #5 is already in flight." }, 409)
    });
    renderRunsTab();

    await start("Plan");

    expect(await screen.findByText("Wait for run #5 before starting another run.")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-request-to-quote
  it("quotes the request ID when the server fails the start", async () => {
    routesWith({ start: serverError() });
    renderRunsTab();

    await start("Apply");

    expect(await screen.findByRole("alert")).toHaveTextContent("Internal Server Error Request ID: req-7.");
  });
});

describe("TemplateRunsTab: locks", () => {
  // @openspec ui/runs#nothing-in-the-way
  it("leaves Plan free when nothing stops a run", async () => {
    routesWith();
    renderRunsTab();

    await screen.findByText("No runs yet");

    expect(screen.getByRole("button", { name: "Plan" })).toBeEnabled();
  });

  // Everything that locks Plan and Apply, and the reason it shows.
  const locks: [string, Server, string][] = [
    // @openspec ui/runs#someone-who-may-only-look
    ["someone may only view the stack", { capabilities: {} }, "Starting a run requires operator access."],
    // @openspec ui/runs#a-run-is-going
    ["a run is in flight", { runs: page([buildRun({ run_number: 3, status: "running" })]) }, "Wait for run #3 before starting another run."],
    // @openspec ui/runs#a-plan-waits
    ["a plan waits for approval", { runs: page([buildRun({ run_number: 3, operation: "apply", status: "waiting_approval" })]) }, "Apply or discard run #3 before starting another run."],
    // @openspec ui/runs#the-runs-are-still-loading
    ["the runs load", { runs: never }, "Loading runs…"],
    // @openspec ui/runs#the-runs-cant-be-loaded
    ["the runs can't be loaded", { runs: serverError() }, "Plan and Apply wait until the runs load."],
    // @openspec ui/runs#a-destroy-is-under-way
    ["the template is being destroyed", { template: { lifecycle: "destroying" } }, "Destroy in progress."],
    // @openspec ui/runs#a-destroy-that-stopped-partway
    ["its destroy has failed", { template: { lifecycle: "failed" } }, "A template whose destroy failed can only be destroyed again, from Settings."]
  ];

  it.each(locks)("locks Plan and Apply while %s, and says why", async (_, server, reason) => {
    routesWith(server);
    renderRunsTab();

    await screen.findByText(reason);

    expect(screen.getByRole("button", { name: "Plan" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Apply" })).toBeDisabled();
  });
});

describe("TemplateRunsTab: notices", () => {
  const waitingApply = buildRun({
    id: "run-3",
    run_number: 3,
    operation: "apply",
    status: "waiting_approval",
    trigger_actor_display_name: "Grace",
    plan_summary: { add: 1, change: 2, destroy: 0 }
  });

  // @openspec ui/runs#a-plan-to-approve
  it("points to a plan waiting for approval", async () => {
    routesWith({ runs: page([waitingApply]) });

    renderRunsTab();

    expect(await screen.findByText("Plan waiting for approval")).toBeInTheDocument();
  });

  // @openspec ui/runs#a-destroy-to-approve
  it("calls a waiting destroy plan what it is", async () => {
    routesWith({ runs: page([buildRun({ ...waitingApply, operation: "destroy" })]) });

    renderRunsTab();

    expect(await screen.findByText("Destroy plan waiting for approval")).toBeInTheDocument();
  });

  // @openspec ui/runs#a-plan-to-approve
  it("names who planned the waiting run", async () => {
    routesWith({ runs: page([waitingApply]) });

    renderRunsTab();

    expect(await screen.findByText("Planned by Grace")).toBeInTheDocument();
  });

  it("offers the planner's whole name on hover, since a long one is cut to keep the line whole", async () => {
    routesWith({ runs: page([waitingApply]) });

    renderRunsTab();

    expect(await screen.findByText("Planned by Grace")).toHaveAttribute("title", "Planned by Grace");
  });

  // @openspec ui/runs#a-plan-to-approve
  it("dates the waiting plan by how long ago it finished planning", async () => {
    // Finished planning 2026-03-15T09:00Z, seen three days on. Only Date is fake.
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T09:00:00Z"));
    try {
      routesWith({ template: { pending_plan_at: "2026-03-15T09:00:00Z" }, runs: page([waitingApply]) });

      renderRunsTab();

      const time = await screen.findByText("3 days ago");
      expect(time).toHaveAttribute("datetime", "2026-03-15T09:00:00Z");
      expect(time).toHaveAccessibleDescription(/^Planned /);
    } finally {
      vi.useRealTimers();
    }
  });

  // @openspec ui/runs#a-plan-to-approve
  it("says what the waiting plan would change", async () => {
    routesWith({ runs: page([waitingApply]) });

    renderRunsTab();

    // Once in the notice, once in the run's row under it.
    expect(await screen.findAllByRole("img", { name: "1 to add, 2 to change, 0 to destroy" })).toHaveLength(2);
  });

  // @openspec ui/runs#a-plan-to-approve
  it("opens the waiting run with Review plan", async () => {
    routesWith({ runs: page([waitingApply]) });

    renderRunsTab();

    expect(await screen.findByRole("link", { name: "Review plan" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/runs/3");
  });

  it("asks for no review when nothing waits for approval", async () => {
    routesWith({ runs: page([buildRun({ run_number: 3, status: "completed" })]) });
    renderRunsTab();

    await runRow(3);

    expect(screen.queryByRole("link", { name: "Review plan" })).not.toBeInTheDocument();
  });

  // @openspec ui/runs#a-destroy-that-needs-another-try
  it("warns that a destroy failed and resources may remain", async () => {
    routesWith({ template: { lifecycle: "failed" } });

    renderRunsTab();

    expect(await screen.findByText("The destroy run stopped before it finished. Some resources may still exist.")).toBeInTheDocument();
  });

  // @openspec ui/runs#a-destroy-that-needs-another-try
  it("opens the failed destroy with View run", async () => {
    routesWith({ template: { lifecycle: "failed" }, runs: page([buildRun({ run_number: 4, operation: "destroy", status: "failed" })]) });

    renderRunsTab();

    expect(await screen.findByRole("link", { name: "View run" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/runs/4");
  });

  // @openspec ui/runs#a-destroy-that-needs-another-try
  it("opens the failed destroy with View run, not a newer run that failed", async () => {
    // Run #5, an apply that failed after the destroy, is the newer failure.
    routesWith({
      template: { lifecycle: "failed" },
      runs: page([buildRun({ id: "run-5", run_number: 5, operation: "apply", status: "failed" }), buildRun({ run_number: 4, operation: "destroy", status: "failed" })])
    });

    renderRunsTab();

    expect(await screen.findByRole("link", { name: "View run" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/runs/4");
  });

  // @openspec ui/runs#a-destroy-that-needs-another-try
  it("opens the failed destroy with View run while the next destroy waits for approval", async () => {
    routesWith({
      template: { lifecycle: "failed" },
      runs: page([buildRun({ id: "run-5", run_number: 5, operation: "destroy", status: "waiting_approval" }), buildRun({ run_number: 4, operation: "destroy", status: "failed" })])
    });

    renderRunsTab();

    expect(await screen.findByRole("link", { name: "View run" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/runs/4");
  });

  it("offers no run to view for a failed destroy whose run is not listed", async () => {
    routesWith({ template: { lifecycle: "failed" } });
    renderRunsTab();

    await screen.findByText("Destroy failed");

    expect(screen.queryByRole("link", { name: "View run" })).not.toBeInTheDocument();
  });

  // @openspec ui/runs#a-destroy-that-needs-another-try
  it("opens the destroy that failed last with View run when several did", async () => {
    routesWith({
      template: { lifecycle: "failed" },
      runs: page([buildRun({ id: "run-5", run_number: 5, operation: "destroy", status: "failed" }), buildRun({ run_number: 4, operation: "destroy", status: "failed" })])
    });

    renderRunsTab();

    expect(await screen.findByRole("link", { name: "View run" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/runs/5");
  });
});

describe("TemplateRunsTab: history", () => {
  // @openspec ui/runs#a-template-that-never-ran
  it("says a template with no runs has never run", async () => {
    routesWith();

    renderRunsTab();

    expect(await screen.findByText("No runs yet")).toBeInTheDocument();
  });

  it("does not say a template has never run while its runs load", async () => {
    routesWith({ runs: never });
    renderRunsTab();

    await screen.findByText("Loading runs…");

    expect(screen.queryByText("No runs yet")).not.toBeInTheDocument();
  });

  // @openspec ui/runs#one-run-in-the-list
  // @openspec ui/runs#deciding-from-the-list
  it("links each run by its number to its page", async () => {
    routesWith({ runs: page([buildRun({ run_number: 2 })]) });

    renderRunsTab();

    expect(await screen.findByRole("link", { name: "#2" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/runs/2");
  });

  // @openspec ui/runs#deciding-from-the-list
  it("offers no way to approve or discard a waiting plan from the list, even to someone who may", async () => {
    routesWith({ capabilities: approver, runs: page([buildRun({ run_number: 2, operation: "apply", status: "waiting_approval" })]) });
    renderRunsTab();

    const row = await runRow(2);

    expect(within(row).queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Approve|Discard/ })).not.toBeInTheDocument();
  });

  // @openspec ui/runs#one-run-in-the-list
  // @openspec ui/runs#a-plan-that-waits-or-was-approved
  it("says where each run is", async () => {
    routesWith({ runs: page([buildRun({ run_number: 2, operation: "destroy", status: "waiting_approval", plan_summary: { add: 0, change: 0, destroy: 3 } })]) });

    renderRunsTab();

    expect(await runRow(2)).toHaveTextContent("waiting for approval");
  });

  // @openspec ui/runs#a-destroy-in-the-list
  it("marks a destroy run with a destroy tag, a failed one too", async () => {
    routesWith({ runs: page([buildRun({ run_number: 3, operation: "destroy", status: "failed" }), buildRun({ run_number: 2, operation: "apply", status: "failed" })]) });

    renderRunsTab();

    expect(within(await runRow(3)).getByText("destroy", { exact: true })).toBeInTheDocument();
    expect(within(await runRow(2)).queryByText("destroy", { exact: true })).not.toBeInTheDocument();
  });

  // @openspec ui/runs#what-a-run-changes
  it("shows what a planned run would change", async () => {
    routesWith({ runs: page([buildRun({ run_number: 2, plan_summary: { add: 1, change: 2, destroy: 0 } })]) });

    renderRunsTab();

    expect(within(await runRow(2)).getByRole("img", { name: "1 to add, 2 to change, 0 to destroy" })).toBeInTheDocument();
  });

  // @openspec ui/runs#one-run-in-the-list
  it("names who started each run, the whole name in its title for when it is cut", async () => {
    routesWith({ runs: page([buildRun({ run_number: 2, trigger_actor_display_name: "Grace" })]) });

    renderRunsTab();

    expect(await runRow(2)).toHaveTextContent("Grace");
    expect(within(await runRow(2)).getByText("Grace")).toHaveAttribute("title", "Grace");
  });

  // @openspec ui/runs#one-run-in-the-list
  it("says how long ago each run started", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T05:21:00Z"));
    // Real timers again even if an assertion fails, so no later test runs on a fake clock.
    try {
      // buildRun's 2026-03-14T05:21Z.
      routesWith({ runs: page([buildRun({ run_number: 2 })]) });

      renderRunsTab();

      const time = within(await runRow(2)).getByText("4 days ago");
      expect(time.tagName).toBe("TIME");
      expect(time).toHaveAttribute("datetime", "2026-03-14T05:21:00Z");
      expect(time).toHaveAccessibleDescription(/^Started /);
    } finally {
      vi.useRealTimers();
    }
  });

  it("names each column in a header row", async () => {
    routesWith({ runs: page([buildRun({ run_number: 2 })]) });

    renderRunsTab();

    await runRow(2);
    expect(screen.getAllByRole("columnheader").map((header) => header.textContent)).toEqual(["Run", "Status", "Changes", "Started", "By"]);
  });

  it("puts when a run started before who started it, so a cut falls on the name", async () => {
    routesWith({ runs: page([buildRun({ run_number: 2, trigger_actor_display_name: "Grace" })]) });

    renderRunsTab();

    const cells = within(await runRow(2)).getAllByRole("cell");
    expect(cells[3].querySelector("time")).not.toBeNull();
    expect(cells[4]).toHaveTextContent("Grace");
  });

  // @openspec ui/every-page#a-list-that-cant-be-loaded
  it("says when the runs fail to load, rather than that there are none", async () => {
    routesWith({ runs: serverError() });

    renderRunsTab();

    expect(await screen.findByText("Something went wrong while loading this template's runs.")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-list-that-cant-be-loaded
  it("loads the runs again on Retry", async () => {
    routesWith({ runs: inTurn(serverError(), page([buildRun({ run_number: 2 })])) });
    renderRunsTab();

    await click("Retry");

    expect(await screen.findByRole("link", { name: "#2" })).toBeInTheDocument();
  });

  // @openspec ui/runs#more-runs-than-one-page
  it("offers Load more while older runs remain", async () => {
    routesWith({ runs: page([buildRun({ run_number: 2 })], "older") });

    renderRunsTab();

    expect(await button("Load more")).toBeInTheDocument();
  });

  it("offers no Load more on the last page", async () => {
    routesWith({ runs: page([buildRun({ run_number: 2 })]) });
    renderRunsTab();

    await runRow(2);

    expect(screen.queryByRole("button", { name: "Load more" })).not.toBeInTheDocument();
  });

  it("asks for the page after the last one loaded on Load more", async () => {
    const requests = routesWith({ runs: inTurn(page([buildRun({ id: "run-2", run_number: 2 })], "older"), page([buildRun({ id: "run-1", run_number: 1 })])) });
    renderRunsTab();

    await click("Load more");

    await waitFor(() => expect(requests.map((request) => request.url)).toContain(`${RUNS}?cursor=older`));
  });

  // @openspec ui/runs#the-order-of-the-list
  // @openspec ui/runs#more-runs-than-one-page
  it("adds the older runs under the ones shown", async () => {
    routesWith({ runs: inTurn(page([buildRun({ id: "run-2", run_number: 2 })], "older"), page([buildRun({ id: "run-1", run_number: 1 })])) });
    renderRunsTab();

    await click("Load more");

    await screen.findByRole("link", { name: "#1" });
    expect(screen.getAllByRole("link", { name: /^#\d$/ }).map((link) => link.textContent)).toEqual(["#2", "#1"]);
  });

  it("says when older runs fail to load", async () => {
    routesWith({ runs: inTurn(page([buildRun({ run_number: 2 })], "older"), serverError()) });
    renderRunsTab();

    await click("Load more");

    expect(await screen.findByText("More runs couldn't be loaded.")).toBeInTheDocument();
  });

  // @openspec ui/runs#the-next-page-fails
  it("keeps the runs shown when older runs fail to load", async () => {
    routesWith({ runs: inTurn(page([buildRun({ run_number: 2 })], "older"), serverError()) });
    renderRunsTab();

    await click("Load more");

    await screen.findByText("More runs couldn't be loaded.");
    expect(screen.getByRole("link", { name: "#2" })).toBeInTheDocument();
  });

  // @openspec ui/runs#the-next-page-fails
  it("offers to try the older runs again after they fail", async () => {
    routesWith({ runs: inTurn(page([buildRun({ run_number: 2 })], "older"), serverError()) });
    renderRunsTab();

    await click("Load more");

    expect(await button("Try again")).toBeInTheDocument();
  });
});
