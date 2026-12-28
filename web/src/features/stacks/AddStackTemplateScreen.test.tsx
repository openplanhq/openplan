import { fireEvent, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes, useParams } from "react-router";
import { useStackQuery } from "../../api/queries";
import { describe, expect, it, vi } from "vitest";
import type { Template, TemplateVariable } from "../../api/types";
import type { StackCapabilities } from "../../auth/types";
import { buildMe, buildRevision, buildStackTemplate, buildStackView, buildTemplate, buildVariable, editor } from "../../test/builders";
import { inTurn, invalidFields, json, problem, stubRoutes } from "../../test/fetch";
import type { RecordedRequest } from "../../test/fetch";
import { renderPage } from "../../test/render";
import AddStackTemplateScreen from "./AddStackTemplateScreen";

// Add template, with the search it picks from (TemplateSearch) and the
// fields it draws (VariableFields).

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";
const TEMPLATES = "/v1/tenants/tenant-1/templates";
const ADD = `${STACK}/templates`;
const revisionsOf = (templateID: string) => `${TEMPLATES}/${templateID}/revisions`;
const variablesOf = (revisionID: string) => `/v1/tenants/tenant-1/template-revisions/${revisionID}/variables`;

const page = <T,>(items: T[]) => json({ items, next_cursor: null });
const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500, request_id: "req-7" }, 500);

// It names rev-c its latest, which failed validation.
const network = buildTemplate({ id: "tpl-1", name: "network", repo_owner: "acme", repo_name: "infra", latest_template_revision_id: "rev-c" });
// In the same repository as network.
const dns = buildTemplate({ id: "tpl-2", name: "dns", repo_owner: "acme", repo_name: "infra", root_path: "dns" });
// Registered, but no revision yet: nothing to install.
const unsynced = buildTemplate({ id: "tpl-3", name: "cache", latest_template_revision_id: "" });

// network's revisions, newest first: the newest is invalid, so rev-b
// is the one an install defaults to.
const revBroken = buildRevision({ id: "rev-c", status: "invalid", resolved_commit_sha: "ccccccc000000000000000000000000000000000" });
const revB = buildRevision({ id: "rev-b", resolved_commit_sha: "bbbbbbb000000000000000000000000000000000" });
const revA = buildRevision({ id: "rev-a", resolved_commit_sha: "aaaaaaa000000000000000000000000000000000" });
// A feature branch synced into network (#747), newer than main's commits.
const revFeature = buildRevision({ id: "rev-f", source_ref: "feat/karpenter", resolved_commit_sha: "fffffff000000000000000000000000000000000" });

// Two more than the search shows at once, last first.
const services = ["svc-8", "svc-7", "svc-6", "svc-5", "svc-4", "svc-3", "svc-2", "svc-1"].map((name) => buildTemplate({ id: name, name }));
const firstSixServices = ["svc-1", "svc-2", "svc-3", "svc-4", "svc-5", "svc-6"].map((name) => expect.stringMatching(new RegExp(`^${name}`)) as string);

const region = buildVariable("region", { required: true });
// A structured variable, edited as JSON.
const ids = buildVariable("ids", { type_expression: "list(number)" });
const token = buildVariable("token", { sensitive: true });

type Answer = Response | (() => Response | Promise<Response>);

interface Server {
  capabilities?: Partial<StackCapabilities>;
  templates?: Answer;
  revisions?: Answer;
  /** Each revision's variables, by id. */
  variables?: Record<string, Answer>;
  add?: Answer;
}

/** By default: an operator on Payments; network, dns and a template not yet
    synced; network's revisions as above, rev-b declaring region and ids,
    rev-a only region; dns with one revision declaring nothing. */
function routesWith({
  capabilities = { can_operate: true },
  templates = page<Template>([network, dns, unsynced]),
  revisions = page([revBroken, revB, revA]),
  variables = { "rev-b": page([region, ids]), "rev-a": page([region]) },
  add = json(buildStackTemplate({ id: "st-9" }))
}: Server = {}) {
  return stubRoutes({
    [STACK]: json(buildStackView(capabilities)),
    [TEMPLATES]: templates,
    [revisionsOf("tpl-1")]: revisions,
    [revisionsOf("tpl-2")]: page([buildRevision({ id: "rev-dns", template_id: "tpl-2" })]),
    [variablesOf("rev-dns")]: page<TemplateVariable>([]),
    ...Object.fromEntries(Object.entries(variables).map(([id, answer]) => [variablesOf(id), answer])),
    [ADD]: add
  });
}

// The form at /stacks/stack-1/templates/new, the page an added template opens
// on, and the stack's page, which Cancel goes back to.
function renderAddTemplate(me = buildMe()) {
  return renderPage(
    <Routes>
      <Route path="/stacks/:stackId" element={<StackPage />} />
      <Route path="/stacks/:stackId/templates/new" element={<AddStackTemplateScreen />} />
      <Route path="/stacks/:stackId/templates/st-9/runs" element={<p>the new template's runs</p>} />
    </Routes>,
    { url: "/stacks/stack-1/templates/new", me }
  );
}

// The stack's page, reading the stack as the real one does.
function StackPage() {
  useStackQuery("tenant-1", useParams().stackId ?? "");
  return <p>the stack's page</p>;
}

function searchBox() {
  return screen.findByRole("combobox", { name: "Search templates" });
}

async function search(query: string) {
  const box = await searchBox();
  fireEvent.focus(box);
  fireEvent.change(box, { target: { value: query } });
}

/** Searches for a template by name and picks it. */
async function pick(name: string) {
  await search(name);
  fireEvent.click(await screen.findByRole("option", { name: new RegExp(`^${name}`) }));
}

function field(name: string) {
  return screen.findByRole("textbox", { name });
}

function type(box: HTMLElement, value: string) {
  fireEvent.change(box, { target: { value } });
}

/** Presses Add template once the revision's variables are in and it can be pressed. */
async function add() {
  const button = await screen.findByRole("button", { name: "Add template" });
  await waitFor(() => expect(button).toBeEnabled());
  fireEvent.click(button);
}

function sentAdd(requests: RecordedRequest[]) {
  return waitFor(() => {
    const sent = requests.find((request) => request.method === "POST");
    expect(sent).toBeDefined();
    return sent as RecordedRequest;
  });
}

/** What the open list offers, each choice's text in turn. */
async function offered() {
  await screen.findAllByRole("option");
  return screen.getAllByRole("option").map((option) => option.textContent);
}

/** The line a sensitive variable shows in place of a box. */
function secretNote() {
  return screen.findByText((_, element) => element?.tagName === "P" && /as the secret/.test(element.textContent ?? ""));
}

describe("AddStackTemplateScreen", () => {
  it("says which stack the template is added to", async () => {
    routesWith();

    renderAddTemplate();

    expect(await screen.findByText("to Payments")).toBeInTheDocument();
  });

  // @openspec ui/add-template#choosing-cancel
  it("goes back to the stack on Cancel, adding nothing", async () => {
    const requests = routesWith();
    renderAddTemplate();
    await pick("network");
    type(await field("region *"), "eu-west-1");

    const cancel = screen.getByRole("link", { name: "Cancel" });
    expect(cancel).toHaveAttribute("href", "/stacks/stack-1");
    fireEvent.click(cancel);

    expect(await screen.findByText("the stack's page")).toBeInTheDocument();
    expect(requests.filter((request) => request.method !== "GET")).toEqual([]);
  });

  it("says it is loading the templates until they arrive", () => {
    routesWith({ templates: () => new Promise<Response>(() => {}) });

    renderAddTemplate();

    expect(screen.getByText("Loading templates…")).toBeInTheDocument();
  });

  it("says when the templates fail to load", async () => {
    routesWith({ templates: serverError() });

    renderAddTemplate();

    expect(await screen.findByText("Something went wrong while loading templates.")).toBeInTheDocument();
  });

  it("loads the templates again on Retry", async () => {
    routesWith({ templates: inTurn(serverError(), page([network])) });
    renderAddTemplate();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await searchBox()).toBeInTheDocument();
  });

  it("says the person is not permitted when the server refuses the templates", async () => {
    routesWith({ templates: problem({ type: "about:blank", title: "Forbidden", status: 403 }, 403) });

    renderAddTemplate();

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  it("says no template is registered yet when none has a revision to install", async () => {
    routesWith({ templates: page([unsynced]) });

    renderAddTemplate();

    expect(await screen.findByText("No templates registered yet")).toBeInTheDocument();
  });

  // @openspec ui/add-template#someone-who-may-register-templates
  it("offers to register a template when there is none to add", async () => {
    routesWith({ templates: page([]) });

    renderAddTemplate(editor);

    expect(await screen.findByRole("link", { name: "Register template" })).toHaveAttribute("href", "/templates/new");
  });

  // @openspec ui/add-template#someone-who-may-not-register-templates
  it("says who adds the first template to someone who can't register one", async () => {
    routesWith({ templates: page([]) });

    renderAddTemplate();

    expect(await screen.findByText("Templates appear here once someone who can publish registers one.")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Register template" })).not.toBeInTheDocument();
  });

  // @openspec ui/add-template#a-template-that-never-synced
  it("counts the templates that can be added, and their repositories, under the search", async () => {
    routesWith();

    renderAddTemplate();

    // network and dns, both in acme/infra; cache has no revision yet.
    expect(await searchBox()).toHaveAccessibleDescription("2 templates in 1 repository.");
  });

  // @openspec ui/add-template#before-you-type
  it("offers the first six templates by name before anything is typed", async () => {
    routesWith({ templates: page(services) });
    renderAddTemplate();

    fireEvent.focus(await searchBox());

    expect(await offered()).toEqual(firstSixServices);
  });

  // @openspec ui/add-template#before-you-type
  it("says how many templates there are when it offers only six", async () => {
    routesWith({ templates: page(services) });
    renderAddTemplate();

    fireEvent.focus(await searchBox());

    expect(await screen.findByText("Showing 6 of 8 templates · type to narrow")).toBeInTheDocument();
  });

  // @openspec ui/add-template#what-you-type
  it("narrows the choices to the templates matching the search", async () => {
    routesWith();
    renderAddTemplate();

    await search("dns");

    await waitFor(() => expect(screen.getAllByRole("option").map((option) => option.textContent)).toEqual([expect.stringMatching(/^dns/)]));
  });

  // @openspec ui/add-template#the-best-match
  it("offers a template named for the search above one that only its repository matches", async () => {
    // By name alone, cache would come first.
    const cache = buildTemplate({ id: "tpl-4", name: "cache", repo_owner: "acme", repo_name: "redis" });
    const redis = buildTemplate({ id: "tpl-5", name: "redis-cluster", repo_owner: "acme", repo_name: "infra" });
    routesWith({ templates: page([cache, redis]) });
    renderAddTemplate();

    await search("redis");

    expect(await offered()).toEqual([expect.stringMatching(/^redis-cluster/), expect.stringMatching(/^cache/)]);
  });

  // @openspec ui/add-template#the-best-match
  it("offers a template named for the search above one that only its folder matches", async () => {
    // By name alone, cache would come first, and "redis" is the whole of its folder.
    const cache = buildTemplate({ id: "tpl-4", name: "cache", root_path: "redis" });
    const redis = buildTemplate({ id: "tpl-5", name: "redis-cluster" });
    routesWith({ templates: page([cache, redis]) });
    renderAddTemplate();

    await search("redis");

    expect(await offered()).toEqual([expect.stringMatching(/^redis-cluster/), expect.stringMatching(/^cache/)]);
  });

  // @openspec ui/add-template#two-templates-of-the-same-name
  it("says where the code of each of two templates of one name is, and what it follows", async () => {
    const aws = buildTemplate({ id: "tpl-4", name: "vpc", repo_name: "infra", root_path: "aws/network", source_ref: "main" });
    const legacy = buildTemplate({ id: "tpl-5", name: "vpc", repo_name: "legacy", root_path: "modules/network", source_ref: "v2" });
    routesWith({ templates: page([aws, legacy]) });
    renderAddTemplate();

    await search("vpc");

    expect(await offered()).toEqual([
      expect.stringMatching(/^vpc.*acme\/infra.*aws\/network.*main$/),
      expect.stringMatching(/^vpc.*acme\/legacy.*modules\/network.*v2$/)
    ]);
  });

  // @openspec ui/add-template#more-matches-than-it-shows
  it("offers the six best matches when more templates match", async () => {
    routesWith({ templates: page([dns, ...services]) });
    renderAddTemplate();

    await search("svc");

    await waitFor(async () => expect(await offered()).toEqual(firstSixServices));
  });

  // @openspec ui/add-template#more-matches-than-it-shows
  it("says how many templates match when it offers only six", async () => {
    routesWith({ templates: page([dns, ...services]) });
    renderAddTemplate();

    await search("svc");

    expect(await screen.findByText("6 of 8 matches · keep typing to narrow")).toBeInTheDocument();
  });

  // @openspec ui/add-template#no-match
  it("says when no template matches the search", async () => {
    routesWith();
    renderAddTemplate();

    await search("zzz");

    expect(await screen.findByText("No templates match this search.")).toBeInTheDocument();
  });

  // @openspec ui/add-template#no-match
  it("does not offer to register one, when none matches, to someone who can't", async () => {
    routesWith();
    renderAddTemplate();

    await search("zzz");

    await screen.findByText("No templates match this search.");
    expect(screen.queryByRole("link", { name: "Register template" })).not.toBeInTheDocument();
  });

  // @openspec ui/add-template#no-match
  it("offers to register a template when no template matches the search", async () => {
    routesWith();
    renderAddTemplate(editor);

    await search("zzz");

    expect(await screen.findByRole("link", { name: "Register template" })).toHaveAttribute("href", "/templates/new");
  });

  it("opens the picked template's configuration", async () => {
    routesWith();
    renderAddTemplate();

    await pick("network");

    expect(await screen.findByRole("heading", { name: "Configure network" })).toBeInTheDocument();
  });

  it("defaults to the newest revision on the template's ref that passed validation, marked latest", async () => {
    // rev-b was registered 2026-03-14T05:21Z; the clock is four days on. Only Date is fake.
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T05:21:00Z"));
    try {
      routesWith();
      renderAddTemplate();

      await pick("network");

      // rev-c is the template's latest but invalid, so rev-b leads.
      expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent(/^main.*bbbbbbb.*4 days ago.*latest/);
    } finally {
      vi.useRealTimers();
    }
  });

  it("defaults past a newer commit from another branch", async () => {
    routesWith({ revisions: page([revFeature, revBroken, revB, revA]), variables: { "rev-f": page([]), "rev-b": page([region, ids]), "rev-a": page([region]) } });
    renderAddTemplate();

    await pick("network");

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent(/^main.*bbbbbbb/);
  });

  // @openspec ui/add-template#the-latest-revision
  it("starts on the template's latest revision, marked latest, though its branch and another have newer ones", async () => {
    routesWith({ templates: page([{ ...network, latest_template_revision_id: "rev-a" }]), revisions: page([revFeature, revB, revA]) });
    renderAddTemplate();

    await pick("network");

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent(/^main.*aaaaaaa.*latest/);
  });

  // @openspec ui/add-template#another-revision
  it("offers every revision that passed validation, from every branch, newest first", async () => {
    routesWith({ revisions: page([revFeature, revBroken, revB, revA]) });
    const user = userEvent.setup();
    renderAddTemplate();
    await pick("network");

    await user.click(await screen.findByRole("combobox", { name: "Revision" }));

    // rev-c, ccccccc, failed validation.
    expect(await offered()).toEqual([
      expect.stringMatching(/^feat\/karpenter.*fffffff/),
      expect.stringMatching(/^main.*bbbbbbb/),
      expect.stringMatching(/^main.*aaaaaaa/)
    ]);
  });

  // @openspec ui/add-template#another-revision
  it("offers the revisions of every page the server gives", async () => {
    routesWith({ revisions: inTurn(json({ items: [revB], next_cursor: "c1" }), page([revA])) });
    const user = userEvent.setup();
    renderAddTemplate();
    await pick("network");

    await user.click(await screen.findByRole("combobox", { name: "Revision" }));

    expect(await offered()).toEqual([expect.stringMatching(/bbbbbbb/), expect.stringMatching(/aaaaaaa/)]);
  });

  // @openspec ui/add-template#the-latest-revision
  // @openspec ui/add-template#telling-the-revisions-apart
  it("names the branch, commit and age of each revision it offers, and marks the latest", async () => {
    // Four days after rev-f was registered, and six after rev-b. Only Date is fake.
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T05:21:00Z"));
    try {
      routesWith({ revisions: page([revFeature, { ...revB, created_at: "2026-03-12T05:21:00Z" }]) });
      const user = userEvent.setup();
      renderAddTemplate();
      await pick("network");

      await user.click(await screen.findByRole("combobox", { name: "Revision" }));

      expect(await offered()).toEqual(["feat/karpenterfffffff4 days ago", "mainbbbbbbb6 days agolatest"]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("offers no install until a revision is chosen, when only another branch's is valid", async () => {
    routesWith({ revisions: page([revFeature, revBroken]), variables: { "rev-f": page([]) } });
    renderAddTemplate();

    await pick("network");

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent("Choose a revision");
    expect(screen.queryByRole("button", { name: "Add template" })).not.toBeInTheDocument();
  });

  // @openspec ui/add-template#what-it-asks-for
  it("adds the default revision with the typed config, numbers exact", async () => {
    const requests = routesWith();
    renderAddTemplate();
    await pick("network");
    type(await field("region *"), "eu-west-1");
    type(await field("ids"), "[9007199254740993]");

    await add();

    // 9007199254740993 is 2^53 + 1: a JSON round trip would send 9007199254740992.
    expect(await sentAdd(requests)).toMatchObject({ url: ADD, rawBody: '{"template_revision_id":"rev-b","config":{"region":"eu-west-1","ids":[9007199254740993]}}' });
  });

  // @openspec ui/add-template#once-it-is-added
  it("opens the new template's runs once it is added", async () => {
    routesWith();
    renderAddTemplate();
    await pick("network");

    await add();

    expect(await screen.findByText("the new template's runs")).toBeInTheDocument();
  });

  // @openspec ui/add-template#once-it-is-added
  it("starts no run for the template it adds", async () => {
    const requests = routesWith();
    renderAddTemplate();
    await pick("network");

    await add();

    await screen.findByText("the new template's runs");
    expect(requests.filter((request) => request.method !== "GET").map((request) => request.url)).toEqual([ADD]);
  });

  // @openspec ui/add-template#another-revision
  // @openspec ui/add-template#what-it-asks-for
  // @openspec ui/variables#a-required-value-left-empty
  it("adds the revision chosen in the select", async () => {
    const requests = routesWith();
    const user = userEvent.setup();
    renderAddTemplate();
    await pick("network");
    await user.click(await screen.findByRole("combobox", { name: "Revision" }));
    await user.click(await screen.findByRole("option", { name: /aaaaaaa/ }));
    await waitFor(() => expect(screen.queryByRole("textbox", { name: "ids" })).not.toBeInTheDocument());

    await add();

    expect((await sentAdd(requests)).rawBody).toBe('{"template_revision_id":"rev-a","config":{}}');
  });

  // @openspec ui/add-template#the-revisions-cant-be-loaded
  it("says when the template's revisions fail to load", async () => {
    routesWith({ revisions: serverError() });
    renderAddTemplate();

    await pick("network");

    expect(await screen.findByText("Could not load this template's revisions.")).toBeInTheDocument();
  });

  // @openspec ui/add-template#the-revisions-cant-be-loaded
  it("loads the template's revisions again on Retry", async () => {
    routesWith({ revisions: inTurn(serverError(), page([revB, revA])) });
    renderAddTemplate();
    await pick("network");

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("combobox", { name: "Revision" })).toBeInTheDocument();
  });

  // @openspec ui/add-template#the-variables-cant-be-loaded
  it("says when the revision's variables fail to load, rather than that there are none", async () => {
    routesWith({ variables: { "rev-b": serverError() } });
    renderAddTemplate();

    await pick("network");

    expect(await screen.findByText("Could not load this template's variables.")).toBeInTheDocument();
  });

  // @openspec ui/add-template#the-variables-cant-be-loaded
  it("cannot add a revision whose variables failed to load", async () => {
    routesWith({ variables: { "rev-b": serverError() } });
    renderAddTemplate();
    await pick("network");

    await screen.findByText("Could not load this template's variables.");

    expect(screen.getByRole("button", { name: "Add template" })).toBeDisabled();
  });

  // @openspec ui/add-template#a-revision-that-takes-nothing
  it("says when the revision declares no variables", async () => {
    routesWith();
    renderAddTemplate();

    await pick("dns");

    expect(await screen.findByText("This template declares no variables.")).toBeInTheDocument();
  });

  // @openspec ui/variables#text-that-isnt-json
  it("refuses a structured value that isn't JSON under its field, sending nothing", async () => {
    const requests = routesWith();
    renderAddTemplate();
    await pick("network");
    type(await field("ids"), "[1,");

    await add();

    await screen.findByRole("textbox", { name: "ids", description: "ids is not valid JSON list(number)" });
    expect(requests.filter((request) => request.method === "POST")).toEqual([]);
  });

  // @openspec ui/variables#a-required-value-left-empty
  it("puts the server's reason on the variable it refused", async () => {
    routesWith({ add: invalidFields({ pointer: "#/config/region", detail: "region is required" }) });
    renderAddTemplate();
    await pick("network");

    await add();

    expect(await screen.findByRole("textbox", { name: "region *", description: "region is required" })).toBeInvalid();
  });

  it("does not repeat a refused variable's reason under the button", async () => {
    routesWith({ add: invalidFields({ pointer: "#/config/region", detail: "region is required" }) });
    renderAddTemplate();
    await pick("network");

    await add();

    await screen.findByText("region is required");
    expect(screen.getAllByText("region is required")).toHaveLength(1);
  });

  it("says under the button what the server refused that has no field", async () => {
    routesWith({ add: invalidFields({ pointer: "#/template_revision_id", detail: "template_revision_id is not active" }) });
    renderAddTemplate();
    await pick("network");

    await add();

    expect(await screen.findByRole("alert")).toHaveTextContent("template_revision_id is not active");
  });

  // @openspec ui/every-page#a-request-to-quote
  it("quotes the request ID when the server fails the add", async () => {
    routesWith({ add: serverError() });
    renderAddTemplate();
    await pick("network");

    await add();

    expect(await screen.findByRole("alert")).toHaveTextContent("Internal Server Error Request ID: req-7.");
  });

  // @openspec ui/add-template#you-left-before-it-was-added
  it("leaves someone who went back to the stack there when the add lands", async () => {
    let answerAdd: (response: Response) => void = () => {};
    const requests = routesWith({ add: () => new Promise<Response>((resolve) => (answerAdd = resolve)) });
    renderAddTemplate();
    await pick("network");
    await add();
    fireEvent.click(screen.getByRole("link", { name: "Cancel" }));
    const sent = requests.length;

    answerAdd(json(buildStackTemplate({ id: "st-9" })));

    // The add, once it lands, reads the stack again.
    await waitFor(() => expect(requests.slice(sent).map((request) => request.url)).toEqual([STACK]));
    expect(screen.getByText("the stack's page")).toBeInTheDocument();
  });

  // @openspec ui/every-page#pressing-it-again
  it("cannot add twice while an add is out", async () => {
    routesWith({ add: () => new Promise<Response>(() => {}) });
    renderAddTemplate();
    await pick("network");

    await add();

    await waitFor(() => expect(screen.getByRole("button", { name: "Add template" })).toBeDisabled());
  });

  // @openspec ui/add-template#a-sensitive-value-you-may-set
  it("tells someone who manages access to set a sensitive variable as a secret once the template is added", async () => {
    routesWith({ capabilities: { can_operate: true, can_manage_access: true }, variables: { "rev-b": page([token]) } });
    renderAddTemplate();

    await pick("network");

    expect(await secretNote()).toHaveTextContent("Once added, set it as the secret TF_VAR_token in its Environment.");
  });

  // @openspec ui/add-template#a-sensitive-value-an-owner-sets
  it("tells everyone else an owner sets a sensitive variable once the template is added", async () => {
    routesWith({ variables: { "rev-b": page([token]) } });
    renderAddTemplate();

    await pick("network");

    expect(await secretNote()).toHaveTextContent("Once added, an owner sets it as the secret TF_VAR_token in its Environment.");
  });

  // @openspec ui/add-template#a-sensitive-value-you-may-set
  it("does not link a sensitive variable anywhere before the template is added", async () => {
    routesWith({ capabilities: { can_operate: true, can_manage_access: true }, variables: { "rev-b": page([token]) } });
    renderAddTemplate();
    await pick("network");

    await secretNote();

    // A link would leave the form and lose what was picked and typed.
    expect(screen.queryByRole("link", { name: "Environment" })).not.toBeInTheDocument();
  });

  it("searches again on Change", async () => {
    routesWith();
    renderAddTemplate();
    await pick("network");

    fireEvent.click(await screen.findByRole("button", { name: "Change" }));

    expect(await searchBox()).toHaveFocus();
  });

  // @openspec ui/add-template#another-template
  it("starts the values afresh when another template is picked on Change", async () => {
    // dns declares region too, so its field is there to be empty or not.
    routesWith({ variables: { "rev-b": page([region]), "rev-dns": page([region]) } });
    renderAddTemplate();
    await pick("network");
    type(await field("region *"), "eu-west-1");
    fireEvent.click(screen.getByRole("button", { name: "Change" }));

    await pick("dns");

    await screen.findByRole("heading", { name: "Configure dns" });
    expect(await field("region *")).toHaveValue("");
  });

  // @openspec ui/add-template#the-same-template-again
  it("keeps the values when the same template is picked again on Change", async () => {
    routesWith();
    renderAddTemplate();
    await pick("network");
    type(await field("region *"), "eu-west-1");
    fireEvent.click(screen.getByRole("button", { name: "Change" }));

    await pick("network");

    expect(await field("region *")).toHaveValue("eu-west-1");
  });

  // @openspec ui/add-template#the-same-template-again
  it("keeps the chosen revision when the same template is picked again on Change", async () => {
    routesWith();
    const user = userEvent.setup();
    renderAddTemplate();
    await pick("network");
    await user.click(await screen.findByRole("combobox", { name: "Revision" }));
    await user.click(await screen.findByRole("option", { name: /aaaaaaa/ }));
    fireEvent.click(screen.getByRole("button", { name: "Change" }));

    await pick("network");

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent(/aaaaaaa/);
  });
});
