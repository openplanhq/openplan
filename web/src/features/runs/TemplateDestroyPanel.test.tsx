import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { StackTemplate, TemplateRun } from "../../api/types";
import { problemTypes } from "../../api/types";
import type { StackCapabilities } from "../../auth/types";
import { buildRun, buildStackTemplate, buildStackView } from "../../test/builders";
import { inTurn, json, problem, stubRoutes } from "../../test/fetch";
import type { RecordedRequest } from "../../test/fetch";
import { renderTemplateSection } from "../../test/render";
import TemplateSettingsTab from "../stacks/TemplateSettingsTab";

// Destroy, on the template's Settings tab, where the app mounts it. It only
// plans the destroy; the irreversible click is on the run (RunDetailScreen).

const RUNS = "/v1/tenants/tenant-1/stack-templates/st-1/runs";

const page = <T,>(items: T[]) => json({ items, next_cursor: null });
const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500, request_id: "req-7" }, 500);
const runInFlight = () => problem({ type: problemTypes.runInFlight, title: "Conflict", status: 409, detail: "Run #5 is already in flight." }, 409);

const operator: Partial<StackCapabilities> = { can_operate: true };

type Answer = Response | (() => Response | Promise<Response>);

interface Server {
  capabilities?: Partial<StackCapabilities>;
  template?: Partial<StackTemplate>;
  runs?: Answer;
  start?: Answer;
}

/** By default network (st-1), active, for an operator, with no runs, and a
    start that queues destroy run #9. */
function routesWith({ capabilities = operator, template = {}, runs = page([]), start = json(buildRun({ id: "run-9", run_number: 9, operation: "destroy", status: "queued" })) }: Server = {}) {
  return stubRoutes({
    "/v1/tenants/tenant-1/stacks/stack-1": json(buildStackView(capabilities, [buildStackTemplate(template)])),
    "/v1/tenants/tenant-1/attention": page([]),
    "/v1/tenants/tenant-1/templates/tpl-1/revisions": page([]),
    [RUNS]: runs,
    [`POST ${RUNS}`]: start
  });
}

function renderSettingsTab() {
  return renderTemplateSection("settings", <TemplateSettingsTab />);
}

function destroySection() {
  return screen.findByRole("region", { name: "Destroy" });
}

/** Presses Destroy once the runs have loaded and freed it. */
async function destroy() {
  const control = within(await destroySection()).getByRole("button", { name: "Destroy" });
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

describe("TemplateDestroyPanel", () => {
  // @openspec ui/template-settings#what-destroy-says-it-does
  it("says nothing is removed until the destroy plan is approved", async () => {
    routesWith();

    renderSettingsTab();

    expect(await destroySection()).toHaveTextContent(
      "Plans the removal of everything this template manages. Nothing is removed until that plan is approved, and once it is, it cannot be undone."
    );
  });

  // @openspec ui/template-settings#pressing-destroy
  it("plans a destroy with Destroy", async () => {
    const requests = routesWith();
    renderSettingsTab();

    await destroy();

    expect((await startRequest(requests)).rawBody).toBe('{"operation":"destroy"}');
  });

  // @openspec ui/template-settings#pressing-destroy
  it("takes you to the Runs tab, where the plan is approved, once it starts", async () => {
    routesWith();
    renderSettingsTab();

    await destroy();

    expect(await screen.findByText("the template's runs section")).toBeInTheDocument();
  });

  // @openspec ui/every-page#pressing-it-again
  it("cannot be pressed twice while the destroy is being started", async () => {
    routesWith({ start: () => new Promise<Response>(() => {}) });
    renderSettingsTab();

    await destroy();

    const section = await destroySection();
    await waitFor(() => expect(within(section).getByRole("button", { name: "Destroy" })).toBeDisabled());
  });

  // @openspec ui/template-settings#destroy-is-refused
  it("says why the server refused the destroy", async () => {
    routesWith({ start: runInFlight() });
    renderSettingsTab();

    await destroy();

    expect(await screen.findByRole("alert")).toHaveTextContent("Run #5 is already in flight.");
  });

  // @openspec ui/template-settings#destroy-is-refused
  it("stays on Settings when the destroy is refused", async () => {
    routesWith({ start: runInFlight() });
    renderSettingsTab();

    await destroy();

    await screen.findByRole("alert");
    expect(screen.queryByText("the template's runs section")).not.toBeInTheDocument();
  });

  it("reads the runs again when refused for a run in flight, so it says which run to wait for", async () => {
    routesWith({ runs: inTurn(page([]), page([buildRun({ run_number: 5, status: "running" })])), start: runInFlight() });
    renderSettingsTab();

    await destroy();

    expect(await within(await destroySection()).findByText("Wait for run #5 before destroying.")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-request-to-quote
  it("quotes the request ID when the server fails the destroy", async () => {
    routesWith({ start: serverError() });
    renderSettingsTab();

    await destroy();

    expect(await screen.findByRole("alert")).toHaveTextContent("Internal Server Error Request ID: req-7.");
  });

  // @openspec ui/template-settings#someone-who-may-only-look
  it("says destroying needs operator access to someone who may only view the stack", async () => {
    routesWith({ capabilities: {} });

    renderSettingsTab();

    expect(await destroySection()).toHaveTextContent("Destroying requires operator access.");
  });

  // @openspec ui/template-settings#someone-who-may-only-look
  it("locks Destroy for someone who may only view the stack", async () => {
    routesWith({ capabilities: {} });

    renderSettingsTab();

    expect(within(await destroySection()).getByRole("button", { name: "Destroy" })).toBeDisabled();
  });

  // @openspec ui/template-settings#a-run-is-going
  it("says to wait for a run in flight before destroying", async () => {
    routesWith({ runs: page([buildRun({ run_number: 3, status: "running" })]) });

    renderSettingsTab();

    expect(await within(await destroySection()).findByText("Wait for run #3 before destroying.")).toBeInTheDocument();
  });

  // @openspec ui/template-settings#a-plan-waits
  it("says to apply or discard a plan waiting for approval before destroying", async () => {
    routesWith({ runs: page([buildRun({ run_number: 3, operation: "apply", status: "waiting_approval" })]) });

    renderSettingsTab();

    const section = await destroySection();
    expect(await within(section).findByText("Apply or discard run #3 before destroying.")).toBeInTheDocument();
    expect(within(section).getByRole("button", { name: "Destroy" })).toBeDisabled();
  });

  // @openspec ui/template-settings#a-run-is-going
  it("locks Destroy while a run is in flight", async () => {
    routesWith({ runs: page([buildRun({ run_number: 3, status: "running" })]) });
    renderSettingsTab();

    const section = await destroySection();
    await within(section).findByText("Wait for run #3 before destroying.");

    expect(within(section).getByRole("button", { name: "Destroy" })).toBeDisabled();
  });

  // @openspec ui/template-settings#the-runs-are-still-loading
  it("says Destroy waits for the template's runs while they load", async () => {
    routesWith({ runs: () => new Promise<Response>(() => {}) });

    renderSettingsTab();

    const section = await destroySection();
    expect(section).toHaveTextContent("Loading runs…");
    expect(within(section).getByRole("button", { name: "Destroy" })).toBeDisabled();
  });

  // @openspec ui/template-settings#the-runs-cant-be-loaded
  it("says the runs could not be loaded, and locks Destroy, when they fail", async () => {
    routesWith({ runs: serverError() });
    renderSettingsTab();

    const section = await destroySection();
    await within(section).findByText("This template's runs could not be loaded.");

    expect(within(section).getByRole("button", { name: "Destroy" })).toBeDisabled();
  });

  // @openspec ui/template-settings#a-destroy-is-under-way
  it("says a destroy is already under way while the template is being destroyed", async () => {
    routesWith({ template: { lifecycle: "destroying" } });

    renderSettingsTab();

    const section = await destroySection();
    expect(section).toHaveTextContent("Destroy in progress.");
    expect(within(section).getByRole("button", { name: "Destroy" })).toBeDisabled();
  });

  // A destroy's own plan locks Destroy as any run does, a first destroy's and
  // the next one's after a destroy that failed.
  const destroysInTheWay: [string, Partial<TemplateRun>, string][] = [
    ["a destroy is being planned", { status: "running" }, "Wait for run #7 before destroying."],
    ["a destroy's plan waits for approval", { status: "waiting_approval" }, "Apply or discard run #7 before destroying."]
  ];
  // @openspec ui/template-settings#a-run-is-going
  // @openspec ui/template-settings#a-plan-waits
  it.each(destroysInTheWay)("names the run in the way while %s", async (_, run, reason) => {
    routesWith({ runs: page([buildRun({ run_number: 7, operation: "destroy", ...run })]) });
    renderSettingsTab();

    const section = await destroySection();

    expect(await within(section).findByText(reason)).toBeInTheDocument();
    expect(within(section).getByRole("button", { name: "Destroy" })).toBeDisabled();
  });

  // @openspec ui/template-settings#a-failed-destroy-about-to-be-tried-again
  it.each(destroysInTheWay)("names the run in the way, after a destroy that failed, while %s", async (_, run, reason) => {
    routesWith({ template: { lifecycle: "failed" }, runs: page([buildRun({ run_number: 7, operation: "destroy", ...run })]) });
    renderSettingsTab();

    const section = await destroySection();

    expect(await within(section).findByText(reason)).toBeInTheDocument();
    expect(within(section).getByRole("button", { name: "Destroy" })).toBeDisabled();
  });

  // @openspec ui/template-settings#a-destroy-that-stopped-partway
  it("plans another destroy of a template whose destroy failed", async () => {
    // What the first destroy didn't reach is still up (#576).
    const requests = routesWith({ template: { lifecycle: "failed" } });
    renderSettingsTab();

    await destroy();

    expect((await startRequest(requests)).rawBody).toBe('{"operation":"destroy"}');
  });
});
