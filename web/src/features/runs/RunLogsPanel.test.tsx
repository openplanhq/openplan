import { act, fireEvent, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";
import type { TemplateRunExecution, TemplateRunLog } from "../../api/types";
import { buildRun, buildRunLog } from "../../test/builders";
import { FakeEventSource, stubEventSource } from "../../test/eventSource";
import { inTurn, page, problem } from "../../test/fetch";
import type { RecordedRequest } from "../../test/fetch";
import { renderRunPage, runPath, serveRun } from "../../test/runPage";

// A run's Logs view, on the run's page (RunLogsPanel, drawn with LogSteps):
// one row per command under the phase that ran it, each opening on its log,
// stored or streamed live.

const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500);
const text = (body: string) => new Response(body, { status: 200, headers: { "content-type": "text/plain" } });

// A finished plan with nothing listed: it opens on its logs.
const finishedPlan = buildRun();
// A plan still planning.
const planning = buildRun({ status: "running", step: "planning" });

const init = buildRunLog("init-1", { command: "init", command_line: "tofu init" });
const plan = buildRunLog("plan-1", { seq: 2, command_line: "tofu plan" });
const livePlan = buildRunLog("plan-1", { seq: 2, command_line: "tofu plan", state: "live" });
const apply = buildRunLog("apply-1", { run_phase: "apply", command: "apply", command_line: "tofu apply" });

/** Opens run #1, finished unless run says otherwise, with these logs and bodies. */
function renderLogs(logs: TemplateRunLog[], { run = finishedPlan, bodies = {} }: { run?: typeof finishedPlan; bodies?: Record<string, Response> } = {}) {
  const requests = serveRun(run, { logs: page(logs), bodies });
  renderRunPage();
  return requests;
}

/** The row of the command whose line starts with command. */
function command(line: string) {
  return screen.findByRole("button", { name: new RegExp(`^${line}`) });
}

function logsRegion() {
  return screen.findByRole("region", { name: "Logs" });
}

function phaseHeader(phase: "Plan" | "Apply") {
  return screen.findByRole("heading", { level: 5, name: new RegExp(`^${phase}`) });
}

/** Each phase's command lines, phase by phase: each phase lists its commands. */
function commandsByPhase() {
  const region = screen.getByRole("region", { name: "Logs" });
  return within(region)
    .getAllByRole("list")
    .map((list) => within(list).getAllByRole("button").map((row) => row.textContent));
}

function bodyRequested(requests: RecordedRequest[], name: string) {
  return requests.some((request) => request.url === runPath("logs", name));
}

describe("RunLogsPanel: the list", () => {
  // @openspec ui/run#still-loading
  it("says it is loading the logs until they arrive", async () => {
    serveRun(finishedPlan, { logs: () => new Promise<Response>(() => {}) });

    renderRunPage();

    expect(await screen.findByText("Loading logs…")).toBeInTheDocument();
  });

  // @openspec ui/run#the-logs-cant-be-loaded
  it("says when the logs fail to load", async () => {
    serveRun(finishedPlan, { logs: serverError() });

    renderRunPage();

    expect(await screen.findByText("Could not load this run's logs.")).toBeInTheDocument();
  });

  // @openspec ui/run#no-commands-yet
  it("says a finished run has no logs", async () => {
    renderLogs([]);

    expect(await logsRegion()).toHaveTextContent("No logs.");
  });

  // @openspec ui/run#no-commands-yet
  it("says a run still working has no logs yet", async () => {
    renderLogs([], { run: planning });

    expect(await logsRegion()).toHaveTextContent("No logs yet.");
  });

  // @openspec ui/run#the-commands-of-a-run
  it("lists each command that ran, in the order it ran", async () => {
    renderLogs([init, plan], { bodies: { "plan-1": text("") } });

    const region = await logsRegion();

    expect(within(region).getAllByRole("button").map((row) => row.textContent)).toEqual(["tofu init", "tofu plan"]);
  });

  // @openspec ui/run#the-commands-of-a-run
  it("groups the commands under the phase that ran them", async () => {
    renderLogs([init, plan, apply], { run: buildRun({ operation: "apply" }), bodies: { "apply-1": text("") } });

    await phaseHeader("Apply");

    expect(commandsByPhase()).toEqual([
      ["tofu init", "tofu plan"],
      ["tofu apply"]
    ]);
  });

  // @openspec ui/run#who-started-the-plan-and-who-approved-the-apply
  it("says who started the plan, and when", async () => {
    const executions: TemplateRunExecution[] = [{ phase: "plan", actor: "user-1", actor_display_name: "Ada", started_at: "2026-03-14T05:21:00Z" }];
    renderLogs([plan], { run: buildRun({ executions }), bodies: { "plan-1": text("") } });

    expect(await phaseHeader("Plan")).toHaveTextContent("started by Ada · 14 Mar, 05:21");
  });

  // @openspec ui/run#who-started-the-plan-and-who-approved-the-apply
  it("says who approved the apply that followed the plan", async () => {
    const executions: TemplateRunExecution[] = [
      { phase: "plan", actor: "user-1", actor_display_name: "Ada", started_at: "2026-03-14T05:21:00Z" },
      { phase: "apply", actor: "user-2", actor_display_name: "Grace", started_at: "2026-03-14T06:00:00Z" }
    ];
    renderLogs([plan, apply], { run: buildRun({ operation: "apply", executions }), bodies: { "apply-1": text("") } });

    expect(await phaseHeader("Apply")).toHaveTextContent("approved by Grace · 14 Mar, 06:00");
  });

  // @openspec ui/run#who-started-the-plan-and-who-approved-the-apply
  it("says who started an auto-approved apply, which no plan came before", async () => {
    const executions: TemplateRunExecution[] = [{ phase: "apply", actor: "user-2", actor_display_name: "Grace", started_at: "2026-03-14T06:00:00Z" }];
    renderLogs([apply], { run: buildRun({ operation: "apply", auto_approve: true, executions }), bodies: { "apply-1": text("") } });

    expect(await phaseHeader("Apply")).toHaveTextContent("started by Grace · 14 Mar, 06:00");
  });

  // @openspec ui/run#how-long-a-command-took
  it("times each command by when it started and how long it took", async () => {
    // planning ran from 05:21:03 to 05:21:15: twelve seconds.
    const executions: TemplateRunExecution[] = [
      {
        phase: "plan",
        actor: "user-1",
        actor_display_name: "Ada",
        started_at: "2026-03-14T05:21:00Z",
        steps: [{ step: "planning", started_at: "2026-03-14T05:21:03Z", finished_at: "2026-03-14T05:21:15Z" }]
      }
    ];
    renderLogs([plan], { run: buildRun({ executions }), bodies: { "plan-1": text("") } });

    expect(await command("tofu plan")).toHaveTextContent("tofu plan05:21:03·12s");
  });

  it("gives a phase's start the exact-time card", async () => {
    const executions: TemplateRunExecution[] = [
      { phase: "plan", actor: "user-1", actor_display_name: "Ada", started_at: "2026-03-14T05:21:00Z" },
      { phase: "apply", actor: "user-2", actor_display_name: "Grace", started_at: "2026-03-14T06:00:00Z" }
    ];
    renderLogs([plan, apply], { run: buildRun({ operation: "apply", executions }), bodies: { "apply-1": text("") } });

    await userEvent.hover(within(await phaseHeader("Apply")).getByText("14 Mar, 06:00"));

    // 14 March 2026 was a Saturday.
    expect(await screen.findByText("Approved Saturday, 14 March 2026")).toBeInTheDocument();
  });

  it("opens a step's log from its time, which is no tab stop of its own", async () => {
    // init is the earlier command, so its log starts closed.
    const executions: TemplateRunExecution[] = [
      {
        phase: "plan",
        actor: "user-1",
        actor_display_name: "Ada",
        started_at: "2026-03-14T05:21:00Z",
        steps: [{ step: "initializing", started_at: "2026-03-14T05:21:01Z", finished_at: "2026-03-14T05:21:02Z" }]
      }
    ];
    renderLogs([init, plan], { run: buildRun({ executions }), bodies: { "init-1": text("initialized"), "plan-1": text("") } });
    const row = await command("tofu init");
    const time = within(row).getByText("05:21:01");

    await userEvent.click(time);

    expect(row).toHaveAttribute("aria-expanded", "true");
    expect(time).not.toHaveAttribute("tabindex");
  });
});

describe("RunLogsPanel: a stored log", () => {
  // @openspec ui/run#the-newest-command
  it("opens the latest command's log on its own", async () => {
    renderLogs([init, plan], { bodies: { "plan-1": text("Plan: 1 to add, 0 to change, 0 to destroy.") } });

    expect(await screen.findByText("Plan: 1 to add, 0 to change, 0 to destroy.")).toBeInTheDocument();
  });

  // @openspec ui/run#the-newest-command
  it("leaves the earlier logs closed", async () => {
    renderLogs([init, plan], { bodies: { "plan-1": text("planned") } });

    await screen.findByText("planned");

    expect(await command("tofu init")).toHaveAttribute("aria-expanded", "false");
  });

  it("fetches no closed log", async () => {
    const requests = renderLogs([init, plan], { bodies: { "plan-1": text("planned") } });

    await screen.findByText("planned");

    expect(bodyRequested(requests, "init-1")).toBe(false);
  });

  // @openspec ui/run#an-earlier-command
  it("opens an earlier command's log on a click", async () => {
    renderLogs([init, plan], { bodies: { "init-1": text("Terraform has been successfully initialized!"), "plan-1": text("planned") } });

    fireEvent.click(await command("tofu init"));

    expect(await screen.findByText("Terraform has been successfully initialized!")).toBeInTheDocument();
  });

  // The page asks for the logs again as the run moves on; the test asks for
  // that read rather than wait for it.
  // @openspec ui/run#the-next-command-starts-while-you-read
  it("opens the next command's log without closing the one being read", async () => {
    serveRun(planning, { logs: inTurn(page([init]), page([init, plan])), bodies: { "init-1": text("initialized"), "plan-1": text("planned") } });
    const { queryClient } = renderRunPage();
    await screen.findByText("initialized");

    await act(() => queryClient.invalidateQueries());

    expect(await screen.findByText("planned")).toBeInTheDocument();
    expect(screen.getByText("initialized")).toBeInTheDocument();
  });

  it("says when a log has no output", async () => {
    renderLogs([plan], { bodies: { "plan-1": text("") } });

    expect(await screen.findByText("No log body")).toBeInTheDocument();
  });

  // @openspec ui/run#one-log-cant-be-loaded
  it("says when a log fails to load", async () => {
    renderLogs([plan], { bodies: { "plan-1": serverError() } });

    expect(await screen.findByText("Could not load this log.")).toBeInTheDocument();
  });

  // @openspec ui/run#a-log-that-was-lost
  it("says a log was lost, and why", async () => {
    renderLogs([buildRunLog("plan-1", { state: "lost", lost_reason: "executor_gone" })]);

    expect(await screen.findByText("Log lost: the executor stopped")).toBeInTheDocument();
  });

  it("fetches no body for a lost log", async () => {
    const requests = renderLogs([buildRunLog("plan-1", { state: "lost", lost_reason: "executor_gone" })]);

    await screen.findByText("Log lost: the executor stopped");

    expect(bodyRequested(requests, "plan-1")).toBe(false);
  });
});

describe("RunLogsPanel: a live log", () => {
  let opened: FakeEventSource[];

  beforeEach(() => {
    opened = stubEventSource();
  });

  /** Opens planning run #1 with plan-1 live, and waits for its stream to open. */
  async function followLivePlan(bodies: Record<string, Response> = {}) {
    const requests = renderLogs([init, livePlan], { run: planning, bodies });
    await screen.findByText("Streaming");
    return { requests, send: (type: string, data?: unknown) => act(() => opened[0].emit(type, data)) };
  }

  // @openspec ui/run#a-command-at-work
  it("follows the running command's log", async () => {
    await followLivePlan();

    expect(opened.map((source) => source.url)).toEqual(["/v1/tenants/tenant-1/template-runs/run-1/logs/plan-1/events"]);
  });

  // @openspec ui/run#a-command-at-work
  it("shows the output as it streams", async () => {
    const { send } = await followLivePlan();

    send("log", { data: "Refreshing state...", offset: 0, end: 19 });

    expect(await screen.findByText("Refreshing state...")).toBeInTheDocument();
  });

  it("says the log is streaming while the command runs", async () => {
    await followLivePlan();

    expect(screen.getByText("Streaming")).toBeInTheDocument();
  });

  // @openspec ui/run#one-log-cant-be-loaded
  it("says the live log failed once the browser gives up on it", async () => {
    const { send } = await followLivePlan();
    opened[0].readyState = FakeEventSource.CLOSED;

    send("error");

    expect(await screen.findByText("Could not load this log.")).toBeInTheDocument();
  });

  // @openspec ui/run#more-than-can-be-followed
  it("says where live output stops when the log outgrows the stream", async () => {
    const { send } = await followLivePlan();

    send("log_truncated");

    expect(await screen.findByText("Live output stops here; load the full log once the command finishes.")).toBeInTheDocument();
  });

  it("says the log was lost when it ends lost", async () => {
    const { send } = await followLivePlan();

    send("log_end", { state: "lost" });

    expect(await screen.findByText("Log lost.")).toBeInTheDocument();
  });

  it("stops saying it is streaming once the log ends", async () => {
    const { send } = await followLivePlan();

    send("log_end", { state: "complete" });

    expect(screen.queryByText("Streaming")).not.toBeInTheDocument();
  });

  it("offers no full log when the stream carried every byte", async () => {
    const { send } = await followLivePlan();
    send("log", { data: "done", offset: 0, end: 4 });

    send("log_end", { state: "complete" });

    expect(screen.queryByRole("button", { name: "Load the full log" })).not.toBeInTheDocument();
  });

  // @openspec ui/run#some-of-it-was-missed
  it("says output went missing when the stream skipped bytes", async () => {
    // The second piece starts at byte 10, but the first ended at 4.
    const { send } = await followLivePlan();
    send("log", { data: "abcd", offset: 0, end: 4 });
    send("log", { data: "klmn", offset: 10, end: 14 });

    send("log_end", { state: "complete" });

    expect(await screen.findByText("Some output didn't stream.")).toBeInTheDocument();
  });

  // @openspec ui/run#some-of-it-was-missed
  it("offers the full log when the stream skipped bytes", async () => {
    const { send } = await followLivePlan();
    send("log", { data: "klmn", offset: 10, end: 14 });

    send("log_end", { state: "complete" });

    expect(await screen.findByRole("button", { name: "Load the full log" })).toBeInTheDocument();
  });

  // @openspec ui/run#some-of-it-was-missed
  it("says output went missing when the stream ended before the log did", async () => {
    // Four bytes streamed of a log that holds ten.
    const stored = buildRunLog("plan-1", { seq: 2, command_line: "tofu plan", size_bytes: 10 });
    serveRun(planning, { logs: inTurn(page([livePlan]), page([stored])) });
    const { queryClient } = renderRunPage();
    await screen.findByText("Streaming");
    act(() => opened[0].emit("log", { data: "abcd", offset: 0, end: 4 }));
    act(() => opened[0].emit("log_end", { state: "complete" }));

    await act(() => queryClient.invalidateQueries());

    expect(await screen.findByText("Some output didn't stream.")).toBeInTheDocument();
  });

  // @openspec ui/run#more-than-can-be-followed
  it("offers no full log while the command of a truncated stream still runs", async () => {
    const { send } = await followLivePlan();

    send("log_truncated");

    await screen.findByText("Live output stops here; load the full log once the command finishes.");
    expect(screen.queryByRole("button", { name: "Load the full log" })).not.toBeInTheDocument();
  });

  // @openspec ui/run#more-than-can-be-followed
  it("offers the full log once a truncated stream ends", async () => {
    const { send } = await followLivePlan();
    send("log_truncated");

    send("log_end", { state: "complete" });

    expect(await screen.findByRole("button", { name: "Load the full log" })).toBeInTheDocument();
  });

  it("does not say output went missing after a truncated stream, which said so already", async () => {
    const { send } = await followLivePlan();
    send("log_truncated");

    send("log_end", { state: "complete" });

    await screen.findByRole("button", { name: "Load the full log" });
    expect(screen.queryByText("Some output didn't stream.")).not.toBeInTheDocument();
  });

  // @openspec ui/run#loading-the-full-log
  it("shows the stored log in place of the stream on Load the full log", async () => {
    const { send } = await followLivePlan({ "plan-1": text("the whole plan output") });
    send("log_truncated");
    send("log_end", { state: "complete" });

    fireEvent.click(await screen.findByRole("button", { name: "Load the full log" }));

    expect(await screen.findByText("the whole plan output")).toBeInTheDocument();
  });

  // @openspec ui/run#loading-the-full-log
  it("takes away what streamed on Load the full log", async () => {
    const { send } = await followLivePlan({ "plan-1": text("the whole plan output") });
    send("log", { data: "Refreshing state...", offset: 0, end: 19 });
    send("log_truncated");
    send("log_end", { state: "complete" });

    fireEvent.click(await screen.findByRole("button", { name: "Load the full log" }));

    await screen.findByText("the whole plan output");
    expect(screen.queryByText("Refreshing state...")).not.toBeInTheDocument();
  });

  it("closes the stream when the log is closed", async () => {
    await followLivePlan();

    fireEvent.click(await command("tofu plan"));

    expect(opened[0].readyState).toBe(FakeEventSource.CLOSED);
  });
});
