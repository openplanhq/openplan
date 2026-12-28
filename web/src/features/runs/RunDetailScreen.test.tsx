import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { describe, expect, it } from "vitest";
import { problemTypes } from "../../api/types";
import type { TemplateRunExecution } from "../../api/types";
import { buildPlanChange, buildRun, buildRunLog } from "../../test/builders";
import { inTurn, json, page, problem } from "../../test/fetch";
import type { RecordedRequest } from "../../test/fetch";
import { renderPage } from "../../test/render";
import { TEMPLATE_RUNS, renderRunPage, runPath, serveRun } from "../../test/runPage";
import TemplatePanel from "../stacks/TemplatePanel";
import TemplateRunsTab from "../stacks/TemplateRunsTab";
import RunDetailScreen from "./RunDetailScreen";

// A run's page: its header and facts, the actions on it, which view it opens
// on, and how it is found. The Changes and Logs views have their own tests.

const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500, request_id: "req-7" }, 500);
const never = () => new Promise<Response>(() => {});

// An apply whose plan waits for approval: +1 ~2 -0, its changes listed.
const waitingApply = buildRun({
  operation: "apply",
  status: "waiting_approval",
  plan_summary: { add: 1, change: 2, destroy: 0 },
  plan_changes: { state: "complete", total: 1 }
});
// A destroy plan waiting for approval, removing three resources.
const waitingDestroy = buildRun({ operation: "destroy", status: "waiting_approval", plan_summary: { add: 0, change: 0, destroy: 3 } });
// An apply's plan, started by Ada, that Grace discarded at 06:05.
const discardedByGrace = buildRun({
  operation: "apply",
  status: "canceled",
  completed_at: "2026-03-14T06:05:00Z",
  discarded_by: "user-2",
  discarded_by_display_name: "Grace",
  plan_summary: { add: 1, change: 2, destroy: 0 }
});
const runningApply = buildRun({ operation: "apply", status: "running", step: "applying" });
const runningPlan = buildRun({ operation: "plan", status: "running", step: "planning" });

// The run's plan, started by name at 05:21, and the apply that followed it at
// 06:00, started by name (approving the plan, when a plan came first).
const planBy = (name: string): TemplateRunExecution => ({ phase: "plan", actor: "user-1", actor_display_name: name, started_at: "2026-03-14T05:21:00Z" });
const applyBy = (name: string): TemplateRunExecution => ({ phase: "apply", actor: "user-2", actor_display_name: name, started_at: "2026-03-14T06:00:00Z" });

function button(name: string) {
  return screen.findByRole("button", { name });
}

async function click(name: string) {
  fireEvent.click(await button(name));
}

function sent(requests: RecordedRequest[], path: string) {
  return waitFor(() => {
    const request = requests.find((candidate) => candidate.method === "POST" && candidate.url === path);
    expect(request).toBeDefined();
    return request as RecordedRequest;
  });
}

function posts(requests: RecordedRequest[]) {
  return requests.filter((request) => request.method === "POST");
}

/** The value of one of the run's facts, named by its term. */
function fact(term: string) {
  return screen.findByRole("definition", { name: term });
}

/** Runs, in the trail above the run (the template's tabs have a Runs too). */
async function trailToRuns() {
  return within(await screen.findByRole("navigation", { name: "Run" })).getByRole("link", { name: "Runs" });
}

function confirmation() {
  return screen.findByRole("group", { name: "Confirm" });
}

function viewButton(name: "Changes" | "Logs") {
  return within(screen.getByRole("group", { name: "Run views" })).getByRole("button", { name });
}

describe("RunDetailScreen: the run", () => {
  // @openspec ui/run#still-loading
  it("says it is loading the run until it arrives", async () => {
    serveRun(buildRun(), { read: never });

    renderRunPage();

    expect(await screen.findByText("Loading run…")).toBeInTheDocument();
  });

  // @openspec ui/run#which-run
  it("titles the page with the run's number", async () => {
    serveRun(buildRun({ run_number: 7 }));

    renderRunPage(7);

    expect(await screen.findByRole("heading", { name: "Run #7" })).toBeInTheDocument();
  });

  // @openspec ui/run#which-run
  it("says where the run is", async () => {
    serveRun(waitingDestroy);

    renderRunPage();

    expect(await screen.findByText("waiting for approval")).toBeInTheDocument();
  });

  // @openspec ui/run#a-destroy
  it("marks a destroy run beside its title", async () => {
    serveRun(waitingDestroy);

    renderRunPage();

    const title = await screen.findByRole("heading", { name: /^Run #/ });
    expect(within(title.parentElement!).getByText("destroy", { exact: true })).toBeInTheDocument();
  });

  it("marks no other run", async () => {
    serveRun(waitingApply);

    renderRunPage();

    await screen.findByRole("heading", { name: /^Run #/ });
    expect(screen.queryByText("destroy", { exact: true })).not.toBeInTheDocument();
  });

  // @openspec ui/run#when-it-ran
  // @openspec ui/run#a-run-that-hasnt-finished
  // @openspec ui/run#who-started-it
  it("dates when the run started", async () => {
    // buildRun's 2026-03-14T05:21Z, in UTC.
    serveRun(buildRun());

    renderRunPage();

    expect(await fact("Started")).toHaveTextContent("14 Mar, 05:21");
  });

  it("shows when the run started, exactly, on hover", async () => {
    // buildRun's 2026-03-14T05:21Z, a Saturday, in UTC.
    serveRun(buildRun());
    renderRunPage();

    const started = within((await fact("Started")) as HTMLElement).getByText("14 Mar, 05:21");
    await userEvent.hover(started);

    expect(await screen.findByText("Started Saturday, 14 March 2026")).toBeInTheDocument();
    expect(started).not.toHaveAttribute("title");
  });

  // @openspec ui/run#a-run-that-hasnt-finished
  it("says a run still waiting has not finished", async () => {
    serveRun(waitingApply);

    renderRunPage();

    expect(await fact("Finished")).toHaveTextContent("Not finished");
  });

  // @openspec ui/run#when-it-ran
  it("dates when a finished run finished", async () => {
    serveRun(buildRun({ completed_at: "2026-03-14T06:05:00Z" }));

    renderRunPage();

    expect(await fact("Finished")).toHaveTextContent("14 Mar, 06:05");
  });

  // @openspec ui/run#how-much-it-changes
  it("shows what the run's plan changes", async () => {
    serveRun(waitingApply);
    renderRunPage();

    const changes = await fact("Changes");

    expect(within(changes as HTMLElement).getByRole("img")).toHaveAccessibleName("1 to add, 2 to change, 0 to destroy");
  });

  // @openspec ui/run#who-started-it
  it("names who started the run", async () => {
    serveRun(buildRun({ trigger_actor_display_name: "Grace" }));

    renderRunPage();

    expect(await fact("Started by")).toHaveTextContent("Grace");
  });

  // @openspec ui/run#who-approved-it
  it("names who approved the run's plan, and when", async () => {
    serveRun(buildRun({ operation: "apply", status: "running", step: "applying", executions: [planBy("Ada"), applyBy("Grace")] }));

    renderRunPage();

    // applyBy's 2026-03-14T06:00Z, in UTC.
    expect(await fact("Approved by")).toHaveTextContent("Grace · 14 Mar, 06:00");
  });

  it("shows when the plan was approved, exactly, on hover", async () => {
    serveRun(buildRun({ operation: "apply", status: "running", step: "applying", executions: [planBy("Ada"), applyBy("Grace")] }));
    renderRunPage();

    await userEvent.hover(within((await fact("Approved by")) as HTMLElement).getByText("14 Mar, 06:00"));

    // 14 March 2026 was a Saturday.
    expect(await screen.findByText("Approved Saturday, 14 March 2026")).toBeInTheDocument();
  });

  it("names no approver while the plan waits for approval", async () => {
    serveRun(buildRun({ ...waitingApply, executions: [planBy("Ada")] }));

    renderRunPage();

    await fact("Started by");
    expect(screen.queryByRole("definition", { name: "Approved by" })).not.toBeInTheDocument();
  });

  // @openspec ui/run#a-run-with-auto-apply
  it("names whoever started an auto-approved apply as its approver, as they started it", async () => {
    serveRun(buildRun({ operation: "apply", auto_approve: true, trigger_actor_display_name: "Grace", executions: [applyBy("Grace")] }));

    renderRunPage();

    // buildRun's created_at, 2026-03-14T05:21Z in UTC: auto-approve is given
    // with the request, not when the apply's workflow starts (06:00).
    expect(await fact("Approved by")).toHaveTextContent("Grace · auto-approved · 14 Mar, 05:21");
  });

  // @openspec ui/run#a-run-with-auto-apply
  it("names the approver of an auto-approved apply still queued, before any workflow carries it", async () => {
    serveRun(buildRun({ operation: "apply", status: "queued", auto_approve: true, trigger_actor_display_name: "Grace", executions: [] }));

    renderRunPage();

    expect(await fact("Approved by")).toHaveTextContent("Grace · auto-approved · 14 Mar, 05:21");
  });

  // @openspec ui/run#who-discarded-it
  it("names who discarded the run's plan, and when", async () => {
    serveRun(discardedByGrace);

    renderRunPage();

    // discardedByGrace's 2026-03-14T06:05Z, in UTC.
    expect(await fact("Discarded by")).toHaveTextContent("Grace · 14 Mar, 06:05");
  });

  it("shows when the plan was discarded, exactly, on hover", async () => {
    serveRun(discardedByGrace);
    renderRunPage();

    await userEvent.hover(within((await fact("Discarded by")) as HTMLElement).getByText("14 Mar, 06:05"));

    // 14 March 2026 was a Saturday.
    expect(await screen.findByText("Discarded Saturday, 14 March 2026")).toBeInTheDocument();
  });

  it("names nobody as discarding a run that ended another way", async () => {
    serveRun(buildRun({ operation: "apply", status: "failed", completed_at: "2026-03-14T06:05:00Z" }));

    renderRunPage();

    await fact("Finished");
    expect(screen.queryByRole("definition", { name: "Discarded by" })).not.toBeInTheDocument();
  });

  // @openspec ui/run#which-code-it-ran
  it("names the ref and short commit the run ran", async () => {
    serveRun(buildRun({ source_ref: "release", resolved_commit_sha: "4f2a9c1e0000000000000000000000000000000b" }));

    renderRunPage();

    expect(await fact("Source")).toHaveTextContent("release @ 4f2a9c1");
  });

  // @openspec ui/run#an-old-run
  it("finds a run beyond the loaded runs by its number", async () => {
    serveRun(buildRun({ run_number: 40 }), { listed: [], also: { [`${TEMPLATE_RUNS}/40`]: json(buildRun({ run_number: 40 })) } });

    renderRunPage(40);

    expect(await screen.findByRole("heading", { name: "Run #40" })).toBeInTheDocument();
  });

  // @openspec ui/run#a-number-no-run-has
  it("says the template has no run by that number", async () => {
    serveRun(buildRun(), { listed: [], also: { [`${TEMPLATE_RUNS}/40`]: problem({ type: "about:blank", title: "Not Found", status: 404 }, 404) } });

    renderRunPage(40);

    expect(await screen.findByText("This template has no run #40.")).toBeInTheDocument();
  });

  // @openspec ui/run#the-run-cant-be-loaded
  it("says when the run fails to load", async () => {
    serveRun(buildRun(), { read: serverError() });

    renderRunPage();

    expect(await screen.findByText("Something went wrong while loading the run.")).toBeInTheDocument();
  });

  // @openspec ui/run#the-run-cant-be-loaded
  it("loads the run again on Retry", async () => {
    serveRun(buildRun(), { read: inTurn(serverError(), json(buildRun())) });
    renderRunPage();

    await click("Retry");

    expect(await screen.findByRole("heading", { name: "Run #1" })).toBeInTheDocument();
  });

  // @openspec ui/run#back-to-the-runs
  it("leads back to the template's runs in its trail", async () => {
    serveRun(buildRun());
    renderRunPage();

    fireEvent.click(await trailToRuns());

    expect(await screen.findByText("the template's runs section")).toBeInTheDocument();
  });

  it("opens from its number in the Runs tab's history", async () => {
    const second = buildRun({ id: "run-2", run_number: 2 });
    serveRun(buildRun(), {
      listed: [second, buildRun()],
      also: { "/v1/tenants/tenant-1/template-runs/run-2": json(second), "/v1/tenants/tenant-1/template-runs/run-2/logs": page([]) }
    });
    renderPage(
      <Routes>
        <Route path="/stacks/:stackId/templates/:stackTemplateId" element={<TemplatePanel />}>
          <Route path="runs" element={<TemplateRunsTab />} />
          <Route path="runs/:runNumber" element={<RunDetailScreen />} />
        </Route>
      </Routes>,
      { url: "/stacks/stack-1/templates/st-1/runs" }
    );

    fireEvent.click(await screen.findByRole("link", { name: "#2" }));

    expect(await screen.findByRole("heading", { name: "Run #2" })).toBeInTheDocument();
  });
});

describe("RunDetailScreen: a failed run", () => {
  const failedPlan = buildRun({
    status: "failed",
    command_error: "Error: Invalid region \"mars-1\"",
    failed_command: "plan",
    failed_command_line: "tofu plan",
    error_summary: "activity RunTerraform failed: exit status 1"
  });
  const logs = page([buildRunLog("init-1", { command: "init", command_line: "tofu init" }), buildRunLog("plan-1", { command_line: "tofu plan" })]);

  // @openspec ui/run#a-command-that-failed
  it("names the command that failed", async () => {
    serveRun(failedPlan, { logs });

    renderRunPage();

    expect(await screen.findByText("tofu plan failed")).toBeInTheDocument();
  });

  it("names the command that failed even when its log never got a row", async () => {
    // Both of the plan's row writes failed, so init logged last (#536).
    serveRun(failedPlan, { logs: page([buildRunLog("init-1", { command: "init", command_line: "tofu init" })]) });

    renderRunPage();

    expect(await screen.findByRole("heading", { level: 4, name: "tofu plan failed" })).toBeInTheDocument();
  });

  it("names no command for a run that failed before openplan recorded it", async () => {
    serveRun({ ...failedPlan, failed_command: "", failed_command_line: "" }, { logs });

    renderRunPage();

    expect(await screen.findByRole("heading", { level: 4, name: "The command failed" })).toBeInTheDocument();
  });

  it("makes the failure a heading under the run's, so heading navigation reaches it", async () => {
    serveRun(failedPlan, { logs });

    renderRunPage();

    expect(await screen.findByRole("heading", { level: 4, name: "tofu plan failed" })).toBeInTheDocument();
  });

  it("says which failure Show details belongs to", async () => {
    serveRun(failedPlan, { logs });
    renderRunPage();

    const showDetails = await button("Show details");

    await waitFor(() => expect(showDetails).toHaveAccessibleDescription("tofu plan failed"));
  });

  // @openspec ui/run#a-command-that-failed
  it("shows what the failed command printed", async () => {
    serveRun(failedPlan, { logs });

    renderRunPage();

    expect(await screen.findByText("Error: Invalid region \"mars-1\"")).toBeInTheDocument();
  });

  // @openspec ui/run#what-openplan-says-about-it
  it("keeps the workflow's error behind Show details", async () => {
    serveRun(failedPlan, { logs });
    renderRunPage();

    await button("Show details");

    expect(screen.queryByText("activity RunTerraform failed: exit status 1")).not.toBeInTheDocument();
  });

  // @openspec ui/run#what-openplan-says-about-it
  it("shows the workflow's error on Show details", async () => {
    serveRun(failedPlan, { logs });
    renderRunPage();

    await click("Show details");

    expect(screen.getByText("activity RunTerraform failed: exit status 1")).toBeInTheDocument();
  });

  // @openspec ui/run#ending-a-run-that-has-died
  // @openspec ui/run#a-run-that-failed-outside-a-command
  it("shows the error of a run that failed outside any command", async () => {
    serveRun(buildRun({ status: "failed", error_summary: "the executor stopped answering" }));

    renderRunPage();

    expect(await screen.findByText("the executor stopped answering")).toBeInTheDocument();
  });
});

describe("RunDetailScreen: approving a plan", () => {
  // @openspec ui/every-page#approving-or-discarding-a-plan
  // @openspec ui/run#someone-who-may-approve
  // @openspec ui/run#approving-a-plan
  it("approves the plan with Approve", async () => {
    const requests = serveRun(waitingApply);
    renderRunPage();

    await click("Approve");

    expect((await sent(requests, runPath("approve"))).body).toEqual({});
  });

  it("shows the run approved once the server takes the approval", async () => {
    serveRun(waitingApply);
    renderRunPage();

    await click("Approve");

    expect(await screen.findByText("approved")).toBeInTheDocument();
  });

  // @openspec ui/run#nothing-to-decide
  it("takes Approve away once the plan is approved", async () => {
    serveRun(waitingApply);
    renderRunPage();

    await click("Approve");

    await screen.findByText("approved");
    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
  });

  // @openspec ui/run#approving-while-you-read-the-changes
  it("turns to the logs once approved, where the apply's output comes next", async () => {
    serveRun(waitingApply, { changes: page([buildPlanChange()]) });
    renderRunPage();

    await click("Approve");

    await waitFor(() => expect(viewButton("Logs")).toHaveAttribute("aria-pressed", "true"));
  });

  // @openspec ui/run#a-decision-that-is-refused
  it("says why the server refused the approval", async () => {
    serveRun(waitingApply, {
      approve: problem({ type: problemTypes.planStale, title: "Conflict", status: 409, detail: "The config changed since this plan; plan again." }, 409)
    });
    renderRunPage();

    await click("Approve");

    expect(await screen.findByRole("alert")).toHaveTextContent("The config changed since this plan; plan again.");
  });

  // @openspec ui/run#someone-who-may-only-operate
  it("offers no Approve to someone who may not approve", async () => {
    serveRun(waitingApply, { capabilities: { can_operate: true } });
    renderRunPage();

    await button("Discard");

    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
  });

  // @openspec ui/run#nothing-to-decide
  it.each(["queued", "running", "approved", "completed", "failed", "canceled"] as const)("offers neither Approve nor Discard on a run that is %s", async (status) => {
    serveRun(buildRun({ operation: "apply", status, plan_summary: { add: 1, change: 0, destroy: 0 } }));
    renderRunPage();

    await screen.findByRole("heading", { name: "Run #1" });

    expect(screen.queryByRole("button", { name: /Approve|Discard/ })).not.toBeInTheDocument();
  });

  // @openspec ui/every-page#approving-or-discarding-a-plan
  // @openspec ui/run#someone-who-may-approve
  // @openspec ui/run#discarding-a-plan
  it("discards the plan with Discard", async () => {
    const requests = serveRun(waitingApply);
    renderRunPage();

    await click("Discard");

    expect((await sent(requests, runPath("discard"))).body).toEqual({ reason: "discarded from run detail" });
  });

  // @openspec ui/run#a-decision-that-is-refused
  it("says why the server refused the discard", async () => {
    serveRun(waitingApply, {
      discard: problem({ type: problemTypes.runNotDiscardable, title: "Conflict", status: 409, detail: "Only a plan waiting for approval can be discarded." }, 409)
    });
    renderRunPage();

    await click("Discard");

    expect(await screen.findByRole("alert")).toHaveTextContent("Only a plan waiting for approval can be discarded.");
  });

  // @openspec ui/run#someone-who-may-only-look
  it("offers neither Approve nor Discard to someone who may only view the stack", async () => {
    serveRun(waitingApply, { capabilities: {} });
    renderRunPage();

    await screen.findByRole("heading", { name: "Run #1" });

    expect(screen.queryByRole("button", { name: /Approve|Discard/ })).not.toBeInTheDocument();
  });

  // @openspec ui/run#discarding-a-plan
  it("reads discarded once its plan is discarded", async () => {
    serveRun(waitingApply, { read: inTurn(json(waitingApply), json(discardedByGrace)) });
    renderRunPage();

    await click("Discard");

    expect(await screen.findByText("discarded")).toBeInTheDocument();
  });
});

describe("RunDetailScreen: approving a destroy", () => {
  // @openspec ui/run#a-destroy-that-waits
  it("offers Destroy, not Approve, on a destroy plan", async () => {
    serveRun(waitingDestroy);
    renderRunPage();

    await button("Destroy");

    expect(screen.queryByRole("button", { name: "Approve" })).not.toBeInTheDocument();
  });

  // @openspec ui/every-page#before-it-does-it
  // @openspec ui/run#choosing-destroy
  it("asks before destroying, naming how many resources go", async () => {
    serveRun(waitingDestroy);
    renderRunPage();

    await click("Destroy");

    expect(await confirmation()).toHaveTextContent("Destroy 3 resources?");
  });

  // @openspec ui/run#choosing-destroy
  it("names a single resource in the singular", async () => {
    serveRun(buildRun({ ...waitingDestroy, plan_summary: { add: 0, change: 0, destroy: 1 } }));
    renderRunPage();

    await click("Destroy");

    expect(await confirmation()).toHaveTextContent("Destroy 1 resource?");
  });

  // @openspec ui/run#choosing-destroy
  it("warns that the destroy cannot be undone", async () => {
    serveRun(waitingDestroy);
    renderRunPage();

    await click("Destroy");

    expect(await confirmation()).toHaveTextContent("Approving this plan destroys these resources. This action cannot be undone.");
  });

  it("approves the destroy plan on Confirm destroy", async () => {
    const requests = serveRun(waitingDestroy);
    renderRunPage();
    await click("Destroy");

    await click("Confirm destroy");

    expect((await sent(requests, runPath("approve"))).url).toBe(runPath("approve"));
  });

  it("puts the question away on Cancel", async () => {
    serveRun(waitingDestroy);
    renderRunPage();
    await click("Destroy");

    await click("Cancel");

    expect(screen.queryByRole("group", { name: "Confirm" })).not.toBeInTheDocument();
  });

  it("approves nothing on Cancel", async () => {
    const requests = serveRun(waitingDestroy);
    renderRunPage();
    await click("Destroy");

    await click("Cancel");

    expect(posts(requests)).toEqual([]);
  });

  // @openspec ui/run#a-decision-that-is-refused
  it("says why the server refused the destroy", async () => {
    serveRun(waitingDestroy, {
      approve: problem({ type: problemTypes.runNotApprovable, title: "Conflict", status: 409, detail: "This plan was already discarded." }, 409)
    });
    renderRunPage();
    await click("Destroy");

    await click("Confirm destroy");

    expect(await screen.findByRole("alert")).toHaveTextContent("This plan was already discarded.");
  });

  it("puts the question away once the destroy is refused", async () => {
    serveRun(waitingDestroy, {
      approve: problem({ type: problemTypes.runNotApprovable, title: "Conflict", status: 409, detail: "This plan was already discarded." }, 409)
    });
    renderRunPage();
    await click("Destroy");

    await click("Confirm destroy");

    await screen.findByRole("alert");
    expect(screen.queryByRole("group", { name: "Confirm" })).not.toBeInTheDocument();
  });

  // @openspec ui/run#someone-who-may-only-operate
  it("offers no Destroy to someone who may not approve", async () => {
    serveRun(waitingDestroy, { capabilities: { can_operate: true } });
    renderRunPage();

    await button("Discard");

    expect(screen.queryByRole("button", { name: "Destroy" })).not.toBeInTheDocument();
  });
});

describe("RunDetailScreen: ending a run", () => {
  // @openspec ui/run#a-run-queued-or-at-work
  it("offers End run on a run still queued", async () => {
    serveRun(buildRun({ operation: "apply", status: "queued" }));

    renderRunPage();

    expect(await button("End run")).toBeInTheDocument();
  });

  // @openspec ui/every-page#before-it-does-it
  // @openspec ui/run#a-run-queued-or-at-work
  it("asks before ending a run", async () => {
    serveRun(runningApply);
    renderRunPage();

    await click("End run");

    expect(await confirmation()).toHaveTextContent("End run #1?");
  });

  // @openspec ui/run#choosing-end-run
  it("tells someone ending a plan that a run still working is refused", async () => {
    serveRun(runningPlan);
    renderRunPage();

    await click("End run");

    expect(await confirmation()).toHaveTextContent("Only for a run whose workflow is gone; a run still working is refused.");
  });

  // @openspec ui/run#choosing-end-run
  it("tells someone ending an apply to plan again before relying on the stack", async () => {
    serveRun(runningApply);
    renderRunPage();

    await click("End run");

    expect(await confirmation()).toHaveTextContent(
      "Only for a run whose workflow is gone. If its apply had started, the infrastructure may have changed: plan again before relying on this stack."
    );
  });

  // @openspec ui/run#choosing-end-run
  it("tells someone ending a destroy to plan again before relying on the stack", async () => {
    serveRun(buildRun({ operation: "destroy", status: "running", step: "applying" }));
    renderRunPage();

    await click("End run");

    expect(await confirmation()).toHaveTextContent("plan again before relying on this stack.");
  });

  // @openspec ui/run#ending-a-run-that-has-died
  it("ends the run once confirmed", async () => {
    const requests = serveRun(runningApply);
    renderRunPage();
    await click("End run");

    fireEvent.click(within(await confirmation()).getByRole("button", { name: "End run" }));

    expect((await sent(requests, runPath("end"))).body).toEqual({ reason: "ended from run detail" });
  });

  // @openspec ui/run#ending-a-run-that-still-works
  it("says why the server refused to end a run still working", async () => {
    serveRun(runningApply, { end: problem({ type: "about:blank", title: "Conflict", status: 409, detail: "The run's workflow is still running." }, 409) });
    renderRunPage();
    await click("End run");

    fireEvent.click(within(await confirmation()).getByRole("button", { name: "End run" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("The run's workflow is still running.");
  });

  // @openspec ui/run#someone-who-may-not-operate
  it("offers no End run to someone who may not operate the stack", async () => {
    serveRun(runningApply, { capabilities: { can_approve: true } });
    renderRunPage();

    await screen.findByRole("heading", { name: "Run #1" });

    expect(screen.queryByRole("button", { name: "End run" })).not.toBeInTheDocument();
  });

  // @openspec ui/run#a-run-that-has-finished
  it("offers no End run on a finished run", async () => {
    serveRun(buildRun({ status: "completed" }));
    renderRunPage();

    await screen.findByRole("heading", { name: "Run #1" });

    expect(screen.queryByRole("button", { name: "End run" })).not.toBeInTheDocument();
  });
});

describe("RunDetailScreen: views", () => {
  // @openspec ui/run#changes-to-read
  it("opens a plan whose changes are listed on its changes", async () => {
    serveRun(waitingApply, { changes: page([buildPlanChange()]) });
    renderRunPage();

    await screen.findByRole("group", { name: "Run views" });

    expect(viewButton("Changes")).toHaveAttribute("aria-pressed", "true");
  });

  // @openspec ui/run#opening-a-run-at-work
  it("opens a run still applying on its logs, though its changes are listed", async () => {
    serveRun(buildRun({ ...runningApply, plan_summary: { add: 1, change: 0, destroy: 0 }, plan_changes: { state: "complete", total: 1 } }));
    renderRunPage();

    await screen.findByRole("group", { name: "Run views" });

    expect(viewButton("Logs")).toHaveAttribute("aria-pressed", "true");
  });

  // @openspec ui/run#opening-an-approved-run
  it("opens an approved run on its logs, though its changes are listed", async () => {
    serveRun(buildRun({ ...waitingApply, status: "approved" }));
    renderRunPage();

    await screen.findByRole("group", { name: "Run views" });

    expect(viewButton("Logs")).toHaveAttribute("aria-pressed", "true");
  });

  // @openspec ui/run#opening-a-run-that-failed
  it("opens a failed run on its logs", async () => {
    serveRun(buildRun({ operation: "apply", status: "failed", plan_summary: { add: 1, change: 0, destroy: 0 }, plan_changes: { state: "complete", total: 1 } }));
    renderRunPage();

    await screen.findByRole("group", { name: "Run views" });

    expect(viewButton("Logs")).toHaveAttribute("aria-pressed", "true");
  });

  // @openspec ui/run#choosing-the-other
  it("turns to the logs on Logs", async () => {
    serveRun(waitingApply, { changes: page([buildPlanChange()]) });
    renderRunPage();
    await screen.findByRole("group", { name: "Run views" });

    fireEvent.click(viewButton("Logs"));

    expect(await screen.findByRole("region", { name: "Logs" })).toBeInTheDocument();
  });

  // @openspec ui/run#a-plan-with-nothing-to-change
  // @openspec ui/run#choosing-the-other
  it("turns to the changes on Changes", async () => {
    serveRun(buildRun({ status: "completed" }));
    renderRunPage();
    await screen.findByRole("group", { name: "Run views" });

    fireEvent.click(viewButton("Changes"));

    expect(await screen.findByText("This plan changes nothing.")).toBeInTheDocument();
  });

  // @openspec ui/run#choosing-the-other
  it("puts the changes away on Logs", async () => {
    serveRun(waitingApply, { changes: page([buildPlanChange()]) });
    renderRunPage();
    await button("aws_instance.web");

    fireEvent.click(viewButton("Logs"));

    await screen.findByRole("region", { name: "Logs" });
    expect(screen.queryByRole("button", { name: "aws_instance.web" })).not.toBeInTheDocument();
  });

  // @openspec ui/run#choosing-the-other
  it("puts the logs away on Changes", async () => {
    serveRun(buildRun({ status: "completed" }));
    renderRunPage();
    await screen.findByRole("group", { name: "Run views" });

    fireEvent.click(viewButton("Changes"));

    await screen.findByText("This plan changes nothing.");
    expect(screen.queryByRole("region", { name: "Logs" })).not.toBeInTheDocument();
  });

  // The page reads the run again on its own; the test asks for that read
  // rather than wait for it.
  // @openspec ui/run#the-run-moves-on-while-you-read
  it("stays on the logs it opened on once the plan is ready", async () => {
    serveRun(runningPlan, { read: inTurn(json(runningPlan), json(waitingApply)), changes: page([buildPlanChange()]) });
    const { queryClient } = renderRunPage();
    await screen.findByText("planning");

    await act(() => queryClient.invalidateQueries());

    await screen.findByText("waiting for approval");
    expect(viewButton("Logs")).toHaveAttribute("aria-pressed", "true");
  });

  // @openspec ui/run#the-run-moves-on-while-you-read
  it("stays on the changes someone turned to once the run fails", async () => {
    const failed = buildRun({ operation: "apply", status: "failed" });
    serveRun(runningApply, { read: inTurn(json(runningApply), json(failed)) });
    const { queryClient } = renderRunPage();
    await screen.findByRole("group", { name: "Run views" });
    fireEvent.click(viewButton("Changes"));

    await act(() => queryClient.invalidateQueries());

    await screen.findByText("plan failed");
    expect(viewButton("Changes")).toHaveAttribute("aria-pressed", "true");
  });
});
