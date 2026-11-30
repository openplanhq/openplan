import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { StackTemplate, TemplateRun, TemplateVariable } from "../../api/types";
import type { StackCapabilities } from "../../auth/types";
import { buildRun, buildStackTemplate, buildStackView, buildVariable } from "../../test/builders";
import { inTurn, invalidFields, json, jsonText, problem, stubRoutes } from "../../test/fetch";
import type { RecordedRequest } from "../../test/fetch";
import { renderTemplateSection } from "../../test/render";
import TemplateVariablesTab from "./TemplateVariablesTab";

// The installed template's variables editor, and through it the panel it
// draws (StackTemplateConfigPanel) and the fields (VariableFields).

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";
const VARIABLES = "/v1/tenants/tenant-1/template-revisions/rev-1/variables";
const RUNS = "/v1/tenants/tenant-1/stack-templates/st-1/runs";
const CONFIG = "/v1/tenants/tenant-1/stack-templates/st-1/config";

const page = <T,>(items: T[]) => json({ items, next_cursor: null });

const region = buildVariable("region", { required: true, description: "Where the network lives." });
// A structured variable, edited as JSON.
const ids = buildVariable("ids", { type_expression: "list(number)" });
const dbPassword = buildVariable("db_password", { sensitive: true });

// 9007199254740993 is 2^53 + 1, the first integer a float64 cannot hold: a
// JSON.parse would read it as 9007199254740992.
const INSTALLED = '{"region":"eu-west-1","ids":[9007199254740993]}';

const operator: Partial<StackCapabilities> = { can_operate: true };

/** The stack with network (st-1) installed under configText, sent as that
    exact text so its numbers reach the screen as the server wrote them. */
function stackRead(configText: string, capabilities: Partial<StackCapabilities> = operator, template: Partial<StackTemplate> = {}) {
  const view = JSON.stringify(buildStackView(capabilities, [buildStackTemplate(template)]));
  return jsonText(view.replace('"config":{}', `"config":${configText}`));
}

type Answer = Response | (() => Response | Promise<Response>);

interface Server {
  stack?: Answer;
  variables?: Answer;
  runs?: TemplateRun[];
  save?: Answer;
}

/** What the server answers: by default, network installed as INSTALLED for
    an operator, declaring region and ids, with no runs. */
function routesWith({ stack = stackRead(INSTALLED), variables = page([region, ids]), runs = [], save = json(buildStackTemplate()) }: Server = {}) {
  return stubRoutes({
    [STACK]: stack,
    "/v1/tenants/tenant-1/attention": page([]),
    [RUNS]: page(runs),
    [VARIABLES]: variables,
    [CONFIG]: save
  });
}

function renderVariablesTab() {
  return renderTemplateSection("variables", <TemplateVariablesTab />);
}

function field(name: string) {
  return screen.findByRole("textbox", { name });
}

function type(box: HTMLElement, value: string) {
  fireEvent.change(box, { target: { value } });
}

function save() {
  fireEvent.click(screen.getByRole("button", { name: "Save variables" }));
}

function saveRequest(requests: RecordedRequest[]) {
  return waitFor(() => {
    const sent = requests.find((request) => request.method === "PUT");
    expect(sent).toBeDefined();
    return sent as RecordedRequest;
  });
}

/** The line a sensitive variable shows in place of a box. */
function secretNote() {
  return screen.findByText((_, element) => element?.tagName === "P" && /as the secret/.test(element.textContent ?? ""));
}

describe("TemplateVariablesTab", () => {
  it("says it is loading the variables until they arrive", async () => {
    routesWith({ variables: () => new Promise<Response>(() => {}) });

    renderVariablesTab();

    expect(await screen.findByText("Loading variables…")).toBeInTheDocument();
  });

  it("edits the variables of the revision the template is set to", async () => {
    // Only rev-2's variables are answered; asking for another revision's would fail the read.
    stubRoutes({
      [STACK]: stackRead(INSTALLED, operator, { desired_template_revision_id: "rev-2" }),
      "/v1/tenants/tenant-1/attention": page([]),
      [RUNS]: page([]),
      "/v1/tenants/tenant-1/template-revisions/rev-2/variables": page<TemplateVariable>([buildVariable("zone")])
    });

    renderVariablesTab();

    expect(await field("zone")).toBeInTheDocument();
  });

  it("fills a field with the installed value", async () => {
    routesWith();

    renderVariablesTab();

    expect(await field("region *")).toHaveValue("eu-west-1");
  });

  it("shows a structured variable's installed value as JSON, its numbers exact", async () => {
    routesWith();

    renderVariablesTab();

    expect(await field("ids")).toHaveValue("[\n  9007199254740993\n]");
  });

  it("names a structured variable's type over its box", async () => {
    routesWith();

    renderVariablesTab();

    expect(await field("ids")).toHaveAccessibleDescription("list(number)");
  });

  it("names the type of a variable declared without one as any", async () => {
    routesWith({ variables: page([buildVariable("tags", { type_expression: "" })]) });

    renderVariablesTab();

    expect(await field("tags")).toHaveAccessibleDescription("any");
  });

  it("puts a variable's description under its box", async () => {
    routesWith();

    renderVariablesTab();

    expect(await field("region *")).toHaveAccessibleDescription("Where the network lives.");
  });

  it("says when the template declares no variables", async () => {
    routesWith({ variables: page([]) });

    renderVariablesTab();

    expect(await screen.findByText("This template declares no variables.")).toBeInTheDocument();
  });

  it("cannot be saved until a value changes", async () => {
    routesWith();
    renderVariablesTab();

    await field("region *");

    expect(screen.getByRole("button", { name: "Save variables" })).toBeDisabled();
  });

  it("cannot be saved after a structured value is only re-spaced", async () => {
    routesWith();
    renderVariablesTab();

    type(await field("ids"), "[9007199254740993]");

    expect(screen.getByRole("button", { name: "Save variables" })).toBeDisabled();
  });

  it("saves the config with the edit, a big installed number kept exact", async () => {
    const requests = routesWith();
    renderVariablesTab();
    type(await field("region *"), "us-east-1");

    save();

    // ids went round the screen untouched, so it must come back digit for digit.
    expect(await saveRequest(requests)).toMatchObject({ url: CONFIG, rawBody: '{"config":{"region":"us-east-1","ids":[9007199254740993]}}' });
  });

  it("saves numbers typed into a structured variable as written", async () => {
    const requests = routesWith();
    renderVariablesTab();
    type(await field("ids"), "[9007199254740995, 1.50]");

    save();

    // As typed, re-spaced: neither rounded to 9007199254740996 nor shortened to 1.5.
    expect((await saveRequest(requests)).rawBody).toBe('{"config":{"region":"eu-west-1","ids":[9007199254740995,1.50]}}');
  });

  it("leaves a cleared variable out of the config, so its default applies", async () => {
    const requests = routesWith();
    renderVariablesTab();
    type(await field("region *"), "  ");

    save();

    expect((await saveRequest(requests)).rawBody).toBe('{"config":{"ids":[9007199254740993]}}');
  });

  it("never saves a value for a sensitive variable, even one stored before it was marked", async () => {
    const requests = routesWith({ stack: stackRead('{"region":"eu-west-1","db_password":"hunter2"}'), variables: page([region, dbPassword]) });
    renderVariablesTab();
    type(await field("region *"), "us-east-1");

    save();

    expect((await saveRequest(requests)).rawBody).toBe('{"config":{"region":"us-east-1"}}');
  });

  it("offers no box for a sensitive variable", async () => {
    routesWith({ variables: page([region, dbPassword]) });
    renderVariablesTab();

    await field("region *");

    expect(screen.queryByRole("textbox", { name: "db_password" })).not.toBeInTheDocument();
  });

  it("tells someone who manages access to set a sensitive variable as a secret in the template's Environment", async () => {
    routesWith({ stack: stackRead(INSTALLED, { can_operate: true, can_manage_access: true }), variables: page([dbPassword]) });

    renderVariablesTab();

    expect(await secretNote()).toHaveTextContent("Set it as the secret TF_VAR_db_password in Environment.");
  });

  it("links a sensitive variable to the template's Environment for someone who manages access", async () => {
    routesWith({ stack: stackRead(INSTALLED, { can_operate: true, can_manage_access: true }), variables: page([dbPassword]) });
    renderVariablesTab();

    const note = await secretNote();

    expect(within(note).getByRole("link", { name: "Environment" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/environment");
  });

  it("tells everyone else an owner sets a sensitive variable, with no link", async () => {
    routesWith({ variables: page([dbPassword]) });
    renderVariablesTab();

    const note = await secretNote();

    expect([note.textContent, within(note).queryByRole("link")]).toEqual(["An owner sets it as the secret TF_VAR_db_password in Environment.", null]);
  });

  it("refuses a structured value that isn't JSON under its field", async () => {
    routesWith();
    renderVariablesTab();
    type(await field("ids"), "[1,");

    save();

    expect(await screen.findByRole("textbox", { name: "ids", description: "ids is not valid JSON list(number)" })).toBeInvalid();
  });

  it("sends nothing while a structured value isn't JSON", async () => {
    const requests = routesWith();
    renderVariablesTab();
    type(await field("ids"), "[1,");

    save();

    await screen.findByText("ids is not valid JSON");
    expect(requests.filter((request) => request.method === "PUT")).toEqual([]);
  });

  it("puts the server's reason on the variable it refused", async () => {
    routesWith({ save: invalidFields({ pointer: "#/config/region", detail: "region must be a known AWS region" }) });
    renderVariablesTab();
    type(await field("region *"), "mars-1");

    save();

    expect(await screen.findByRole("textbox", { name: "region *", description: "region must be a known AWS region Where the network lives." })).toBeInvalid();
  });

  it("does not repeat a refused variable's reason under Save", async () => {
    routesWith({ save: invalidFields({ pointer: "#/config/region", detail: "region must be a known AWS region" }) });
    renderVariablesTab();
    type(await field("region *"), "mars-1");

    save();

    // Once, under the field: the line under Save has nothing left to say.
    await screen.findByText("region must be a known AWS region");
    expect(screen.getAllByText("region must be a known AWS region")).toHaveLength(1);
  });

  it("says under Save what the server refused about a variable the form does not show", async () => {
    routesWith({ save: invalidFields({ pointer: "#/config/zone", detail: "zone is required" }) });
    renderVariablesTab();
    type(await field("region *"), "us-east-1");

    save();

    expect(await screen.findByRole("alert")).toHaveTextContent("zone is required");
  });

  it("clears a variable's reason once it is edited", async () => {
    routesWith({ save: invalidFields({ pointer: "#/config/region", detail: "region must be a known AWS region" }) });
    renderVariablesTab();
    type(await field("region *"), "mars-1");
    save();
    await screen.findByText("region must be a known AWS region");

    type(await field("region *"), "us-east-1");

    expect(screen.queryByText("region must be a known AWS region")).not.toBeInTheDocument();
  });

  it("quotes the request ID when the server fails the save", async () => {
    routesWith({ save: problem({ type: "about:blank", title: "Internal Server Error", status: 500, request_id: "req-7" }, 500) });
    renderVariablesTab();
    type(await field("region *"), "us-east-1");

    save();

    expect(await screen.findByRole("alert")).toHaveTextContent("Internal Server Error Request ID: req-7.");
  });

  it("keeps the edit after a refused save, so it can be fixed and sent again", async () => {
    routesWith({ save: invalidFields({ pointer: "#/config/region", detail: "region must be a known AWS region" }) });
    renderVariablesTab();
    type(await field("region *"), "mars-1");

    save();

    await screen.findByText("region must be a known AWS region");
    expect(screen.getByRole("textbox", { name: /^region/ })).toHaveValue("mars-1");
  });

  it("cannot be saved twice while a save is out", async () => {
    routesWith({ save: () => new Promise<Response>(() => {}) });
    renderVariablesTab();
    type(await field("region *"), "us-east-1");

    save();

    await waitFor(() => expect(screen.getByRole("button", { name: "Save variables" })).toBeDisabled());
  });

  it("reads the stack back after a save, so the panel shows what was stored", async () => {
    const requests = routesWith();
    renderVariablesTab();
    type(await field("region *"), "us-east-1");

    save();

    // Once to draw the panel, once more after the save.
    await waitFor(() => expect(requests.filter((request) => request.url === STACK)).toHaveLength(2));
  });

  it("says editing needs operator access to someone who may only view the stack", async () => {
    routesWith({ stack: stackRead(INSTALLED, {}) });

    renderVariablesTab();

    expect(await screen.findByText("Editing requires operator access.")).toBeInTheDocument();
  });

  it("locks the fields for someone who may only view the stack", async () => {
    routesWith({ stack: stackRead(INSTALLED, {}) });

    renderVariablesTab();

    expect(await field("region *")).toBeDisabled();
  });

  it("locks Save for someone who may only view the stack, even after an edit", async () => {
    routesWith({ stack: stackRead(INSTALLED, {}) });
    renderVariablesTab();

    // A disabled box takes no typing; a change event stands in for an edit that got through.
    type(await field("region *"), "us-east-1");

    expect(screen.getByRole("button", { name: "Save variables" })).toBeDisabled();
  });

  it("says why the config cannot change while the template is being destroyed", async () => {
    routesWith({ stack: stackRead(INSTALLED, operator, { lifecycle: "destroying" }) });

    renderVariablesTab();

    expect(await screen.findByText("Destroy in progress.")).toBeInTheDocument();
  });

  it("says to wait for a run in flight before changing the config", async () => {
    routesWith({ runs: [buildRun({ status: "running", run_number: 3 })] });

    renderVariablesTab();

    expect(await screen.findByText("Wait for run #3 before changing the config.")).toBeInTheDocument();
  });

  it("says to apply or discard a plan waiting for approval before changing the config", async () => {
    routesWith({ runs: [buildRun({ status: "waiting_approval", run_number: 3 })] });

    renderVariablesTab();

    expect(await screen.findByText("Apply or discard run #3 before changing the config.")).toBeInTheDocument();
  });

  it("locks the fields while a run is in flight", async () => {
    routesWith({ runs: [buildRun({ status: "running", run_number: 3 })] });
    renderVariablesTab();

    await screen.findByText("Wait for run #3 before changing the config.");

    expect(screen.getByRole("textbox", { name: "region *" })).toBeDisabled();
  });

  it("says when the variables fail to load, rather than that there are none", async () => {
    routesWith({ variables: problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500) });

    renderVariablesTab();

    expect(await screen.findByText("Something went wrong while loading the template's variables.")).toBeInTheDocument();
  });

  it("loads the variables again on Retry", async () => {
    routesWith({ variables: inTurn(problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500), page([region])) });
    renderVariablesTab();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await field("region *")).toBeInTheDocument();
  });
});
