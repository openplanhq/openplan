import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { StackTemplate, TemplateRevision, TemplateVariable } from "../../api/types";
import type { StackCapabilities } from "../../auth/types";
import { buildRevision, buildStackTemplate, buildStackView, buildTemplate, buildVariable } from "../../test/builders";
import { inTurn, invalidFields, json, jsonText, problem, stubRoutes } from "../../test/fetch";
import type { RecordedRequest } from "../../test/fetch";
import { renderTemplateSection } from "../../test/render";
import ChangeRevisionScreen from "./ChangeRevisionScreen";

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";
const TEMPLATE = "/v1/tenants/tenant-1/templates/tpl-1";
const REVISIONS = "/v1/tenants/tenant-1/templates/tpl-1/revisions";
const CHANGE = "/v1/tenants/tenant-1/stack-templates/st-1/change-revision";
const variablesOf = (revisionID: string) => `/v1/tenants/tenant-1/template-revisions/${revisionID}/variables`;

const page = <T,>(items: T[]) => json({ items, next_cursor: null });
const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500);

// network (st-1) is installed at rev-1. Newest first, as the API lists them:
// rev-3 and rev-2 are the other active revisions, rev-0 is invalid.
const rev3 = buildRevision({ id: "rev-3", resolved_commit_sha: "3333333aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", commit_subject: "Add a zone" });
const rev2 = buildRevision({ id: "rev-2", resolved_commit_sha: "2222222aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", commit_subject: "Drop legacy" });
const rev1 = buildRevision({ id: "rev-1", resolved_commit_sha: "1111111aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", commit_subject: "First" });
const rev0 = buildRevision({ id: "rev-0", status: "invalid", resolved_commit_sha: "0000000aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", commit_subject: "Broken" });
// A feature branch synced into the template (#747), newer than main's latest.
const feature = buildRevision({ id: "feat-1", source_ref: "feat/karpenter", resolved_commit_sha: "fffffffaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", commit_subject: "Try Karpenter" });

const region = buildVariable("region");
// A structured variable, edited as JSON.
const ids = buildVariable("ids", { type_expression: "list(number)" });
const legacy = buildVariable("legacy");
const zone = buildVariable("zone");

// 9007199254740993 is 2^53 + 1, the first integer a float64 cannot hold.
const INSTALLED = '{"region":"eu-west-1","ids":[9007199254740993],"legacy":"x"}';

const operator: Partial<StackCapabilities> = { can_operate: true };

/** The stack with network (st-1) installed under configText, sent as that exact text. */
function stackRead(configText: string, capabilities: Partial<StackCapabilities> = operator, template: Partial<StackTemplate> = {}) {
  const view = JSON.stringify(buildStackView(capabilities, [buildStackTemplate(template)]));
  return jsonText(view.replace('"config":{}', `"config":${configText}`));
}

type Answer = Response | (() => Response | Promise<Response>);

interface Server {
  stack?: Answer;
  /** The template, which names its latest revision: rev-3 by default. */
  template?: Answer;
  revisions?: Answer;
  /** Each revision's variables, by id. */
  variables?: Record<string, Answer>;
  change?: Answer;
}

/** By default: installed at rev-1 as INSTALLED for an operator; rev-1
    declares region, ids and legacy, rev-3 drops legacy and adds zone, rev-2
    keeps only region. */
function routesWith({
  stack = stackRead(INSTALLED),
  template = json(buildTemplate({ latest_template_revision_id: "rev-3" })),
  revisions = page([rev3, rev2, rev1, rev0]),
  variables = { "rev-1": page([region, ids, legacy]), "rev-3": page([region, ids, zone]), "rev-2": page([region]) },
  change = json(buildStackTemplate())
}: Server = {}) {
  return stubRoutes({
    [STACK]: stack,
    [TEMPLATE]: template,
    "/v1/tenants/tenant-1/attention": page([]),
    "/v1/tenants/tenant-1/stack-templates/st-1/runs": page([]),
    [REVISIONS]: revisions,
    ...Object.fromEntries(Object.entries(variables).map(([id, answer]) => [variablesOf(id), answer])),
    [CHANGE]: change
  });
}

function renderChangeRevision() {
  return renderTemplateSection("change-revision", <ChangeRevisionScreen />);
}

function changeButton() {
  return screen.findByRole("button", { name: "Change revision" });
}

async function changeRevision() {
  fireEvent.click(await changeButton());
}

function sentChange(requests: RecordedRequest[]) {
  return waitFor(() => {
    const sent = requests.find((request) => request.url === CHANGE);
    expect(sent).toBeDefined();
    return sent as RecordedRequest;
  });
}

describe("ChangeRevisionScreen", () => {
  it("says it is loading the revisions until they arrive", async () => {
    routesWith({ revisions: () => new Promise<Response>(() => {}) });

    renderChangeRevision();

    expect(await screen.findByText("Loading revisions…")).toBeInTheDocument();
  });

  it("leads back to the template's Settings in its trail", async () => {
    routesWith();

    renderChangeRevision();

    const trail = await screen.findByRole("navigation", { name: "Change revision" });

    expect(within(trail).getByRole("link", { name: "Settings" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/settings");
  });

  it("proposes the template's latest revision", async () => {
    routesWith();

    renderChangeRevision();

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent(/Add a zone.*main.*3333333/);
  });

  it("proposes the template's latest, past a newer commit from another branch", async () => {
    routesWith({ revisions: page([feature, rev3, rev2, rev1, rev0]) });

    renderChangeRevision();

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent(/^Add a zone/);
  });

  it("chooses nothing when the only other revision is another branch's", async () => {
    // The stack already runs the template's latest, rev-1.
    routesWith({ template: json(buildTemplate({ latest_template_revision_id: "rev-1" })), revisions: page([feature, rev1]) });

    renderChangeRevision();

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent("Choose a revision");
    expect(await changeButton()).toBeDisabled();
  });

  it("lists the installed revision among the others, marked current", async () => {
    routesWith();
    const user = userEvent.setup();
    renderChangeRevision();

    await user.click(await screen.findByRole("combobox", { name: "Revision" }));

    // rev-1, "First", is the one installed.
    expect(await screen.findByRole("option", { name: /First/ })).toHaveTextContent(/current$/);
  });

  it("does not offer the installed revision as one to change to", async () => {
    routesWith();
    const user = userEvent.setup();
    renderChangeRevision();

    await user.click(await screen.findByRole("combobox", { name: "Revision" }));

    expect(await screen.findByRole("option", { name: /First/ })).toHaveAttribute("aria-disabled", "true");
  });

  it("does not mark the proposed latest current", async () => {
    routesWith();
    const user = userEvent.setup();
    renderChangeRevision();

    await user.click(await screen.findByRole("combobox", { name: "Revision" }));

    // rev-3, "Add a zone", is latest and proposed, not installed.
    expect(await screen.findByRole("option", { name: /Add a zone/ })).not.toHaveTextContent("current");
  });

  it("says there is nothing to change to when the installed revision is the only active one", async () => {
    // rev-0 is invalid, so it cannot be installed.
    routesWith({ revisions: page([rev1, rev0]), variables: { "rev-1": page([region]) } });

    renderChangeRevision();

    expect(await screen.findByText("No other active revisions available.")).toBeInTheDocument();
  });

  it("says which variables are new in the proposed revision", async () => {
    routesWith();

    renderChangeRevision();

    expect(await screen.findByText((_, element) => element?.tagName === "LI" && element.textContent === "zone is new in this revision.")).toBeInTheDocument();
  });

  it("says which variables the proposed revision drops, with their values", async () => {
    routesWith();

    renderChangeRevision();

    expect(
      await screen.findByText((_, element) => element?.tagName === "LI" && element.textContent === "legacy is no longer used and will be dropped.")
    ).toBeInTheDocument();
  });

  describe("for a stack installed from another branch", () => {
    const WARNING = "Moving to main may drop changes made on feat/karpenter.";

    /** Installed at feat-1, which main's latest, rev-3, contains or not. */
    function installedOnFeature(inLatest: Partial<TemplateRevision>, target = page([region, ids, zone])) {
      return routesWith({
        stack: stackRead(INSTALLED, operator, { desired_template_revision_id: "feat-1", source_ref: "feat/karpenter" }),
        revisions: page([{ ...feature, ...inLatest }, rev3, rev2]),
        variables: { "feat-1": page([region, ids, legacy]), "rev-3": target, "rev-2": page([region]) }
      });
    }

    it("warns first that an unmerged branch's changes may be dropped", async () => {
      installedOnFeature({ in_latest_history: false });

      renderChangeRevision();

      // The notes are one list, the config's below it.
      const notes = (await screen.findByText(/may drop changes/)).closest("ul") as HTMLElement;
      const [first, second] = within(notes).getAllByRole("listitem");
      expect(first).toHaveTextContent(WARNING);
      expect(second).toHaveTextContent("zone is new in this revision.");
    });

    it("warns when the change does nothing else to the config", async () => {
      installedOnFeature({ in_latest_history: false }, page([region, ids, legacy]));

      renderChangeRevision();

      expect(await screen.findByText(/may drop changes/)).toHaveTextContent(WARNING);
    });

    // The template was pointed at the stack's branch, which hasn't synced: its
    // latest is still main's, and that is what the line names.
    it("warns while the template's latest is still the branch it followed before", async () => {
      routesWith({
        stack: stackRead(INSTALLED, operator, { desired_template_revision_id: "feat-1", source_ref: "feat/karpenter" }),
        template: json(buildTemplate({ latest_template_revision_id: "rev-3", source_ref: "feat/karpenter" })),
        revisions: page([{ ...feature, in_latest_history: false }, rev3, rev2]),
        variables: { "feat-1": page([region, ids, legacy]), "rev-3": page([region, ids, zone]) }
      });

      renderChangeRevision();

      expect(await screen.findByText(/may drop changes/)).toHaveTextContent(WARNING);
    });

    it("stops warning once another revision than the latest is chosen", async () => {
      const user = userEvent.setup();
      installedOnFeature({ in_latest_history: false });
      renderChangeRevision();
      await screen.findByText(/may drop changes/);

      await user.click(screen.getByRole("combobox", { name: "Revision" }));
      await user.click(await screen.findByRole("option", { name: /Drop legacy/ }));

      await waitFor(() => expect(screen.queryByText(/may drop changes/)).not.toBeInTheDocument());
    });

    it.each([
      ["is merged", { in_latest_history: true }],
      ["isn't known to be merged", { in_latest_history: null }],
      ["comes without an answer", { in_latest_history: undefined }]
    ])("doesn't warn when the branch %s", async (_, inLatest) => {
      installedOnFeature(inLatest);

      renderChangeRevision();

      await changeButton();
      expect(screen.queryByText(/may drop changes/)).not.toBeInTheDocument();
    });
  });

  it("carries the installed values over into the proposed revision's fields", async () => {
    routesWith();

    renderChangeRevision();

    expect(await screen.findByRole("textbox", { name: "ids" })).toHaveValue("[\n  9007199254740993\n]");
  });

  it("changes to the proposed revision with the carried config, exact, and without what it drops", async () => {
    const requests = routesWith();
    renderChangeRevision();

    await changeRevision();

    // legacy is dropped; zone is left empty, so its default applies.
    expect((await sentChange(requests)).rawBody).toBe('{"target_template_revision_id":"rev-3","config":{"region":"eu-west-1","ids":[9007199254740993]}}');
  });

  it("sends a value typed for a new variable", async () => {
    const requests = routesWith();
    renderChangeRevision();
    fireEvent.change(await screen.findByRole("textbox", { name: "zone" }), { target: { value: "a" } });

    await changeRevision();

    expect((await sentChange(requests)).rawBody).toBe('{"target_template_revision_id":"rev-3","config":{"zone":"a","region":"eu-west-1","ids":[9007199254740993]}}');
  });

  it("opens the template's runs once the revision is changed", async () => {
    routesWith();
    renderChangeRevision();

    await changeRevision();

    expect(await screen.findByText("the template's runs section")).toBeInTheDocument();
  });

  it("changes to the revision chosen in the select", async () => {
    const requests = routesWith();
    const user = userEvent.setup();
    renderChangeRevision();
    await user.click(await screen.findByRole("combobox", { name: "Revision" }));
    await user.click(await screen.findByRole("option", { name: /Drop legacy/ }));
    await screen.findByText((_, element) => element?.tagName === "LI" && element.textContent === "ids is no longer used and will be dropped.");

    await changeRevision();

    expect((await sentChange(requests)).rawBody).toBe('{"target_template_revision_id":"rev-2","config":{"region":"eu-west-1"}}');
  });

  it("says a variable the proposed revision makes sensitive will not carry over, and names its secret", async () => {
    routesWith({ variables: { "rev-1": page([region, ids]), "rev-3": page([buildVariable("region", { sensitive: true }), ids]) } });

    renderChangeRevision();

    expect(
      await screen.findByText(
        (_, element) => element?.tagName === "LI" && element.textContent === "region is now sensitive, so its value won't carry over. Set it as the secret TF_VAR_region."
      )
    ).toBeInTheDocument();
  });

  it("does not send the value of a variable the proposed revision makes sensitive", async () => {
    const requests = routesWith({ variables: { "rev-1": page([region, ids]), "rev-3": page([buildVariable("region", { sensitive: true }), ids]) } });
    renderChangeRevision();

    await changeRevision();

    expect((await sentChange(requests)).rawBody).toBe('{"target_template_revision_id":"rev-3","config":{"ids":[9007199254740993]}}');
  });

  it("links a sensitive variable to the template's Environment for someone who manages access", async () => {
    routesWith({
      stack: stackRead(INSTALLED, { can_operate: true, can_manage_access: true }),
      variables: { "rev-1": page([region]), "rev-3": page([buildVariable("token", { sensitive: true })]) }
    });
    renderChangeRevision();

    const note = await screen.findByText((_, element) => element?.tagName === "P" && /as the secret/.test(element.textContent ?? ""));

    expect(within(note).getByRole("link", { name: "Environment" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/environment");
  });

  it("refuses a structured value that isn't JSON under its field, sending nothing", async () => {
    const requests = routesWith();
    renderChangeRevision();
    fireEvent.change(await screen.findByRole("textbox", { name: "ids" }), { target: { value: "[1," } });

    await changeRevision();

    await screen.findByRole("textbox", { name: "ids", description: "ids is not valid JSON list(number)" });
    expect(requests.filter((request) => request.url === CHANGE)).toEqual([]);
  });

  it("puts the server's reason on the variable it refused", async () => {
    routesWith({ change: invalidFields({ pointer: "#/config/zone", detail: "zone is required" }) });
    renderChangeRevision();

    await changeRevision();

    expect(await screen.findByRole("textbox", { name: "zone", description: "zone is required" })).toBeInvalid();
  });

  it("says under the button what the server refused about a variable the form does not show", async () => {
    // legacy is in the stored config, but the proposed revision has no field for it.
    routesWith({ change: invalidFields({ pointer: "#/config/legacy", detail: "legacy is not declared" }) });
    renderChangeRevision();

    await changeRevision();

    expect(await screen.findByRole("alert")).toHaveTextContent("legacy is not declared");
  });

  it("cannot change twice while a change is out", async () => {
    routesWith({ change: () => new Promise<Response>(() => {}) });
    renderChangeRevision();

    await changeRevision();

    await waitFor(async () => expect(await changeButton()).toBeDisabled());
  });

  it("offers Cancel back to the template's Settings", async () => {
    routesWith();

    renderChangeRevision();

    expect(await screen.findByRole("link", { name: "Cancel" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/settings");
  });

  it("says why a template whose destroy failed cannot change revision", async () => {
    routesWith({ stack: stackRead(INSTALLED, operator, { lifecycle: "failed" }) });

    renderChangeRevision();

    expect(await screen.findByText("A template whose destroy failed cannot change revision.")).toBeInTheDocument();
  });

  it("offers no change for a template that is being destroyed", async () => {
    routesWith({ stack: stackRead(INSTALLED, operator, { lifecycle: "destroying" }) });
    renderChangeRevision();

    await screen.findByText("Destroy in progress.");

    expect(screen.queryByRole("button", { name: "Change revision" })).not.toBeInTheDocument();
  });

  it("says when the template naming its latest fails to load", async () => {
    routesWith({ template: serverError() });

    renderChangeRevision();

    expect(await screen.findByText("Something went wrong while loading revisions.")).toBeInTheDocument();
  });

  it("says when the revisions fail to load", async () => {
    routesWith({ revisions: serverError() });

    renderChangeRevision();

    expect(await screen.findByText("Something went wrong while loading revisions.")).toBeInTheDocument();
  });

  it("says loading failed, rather than calling every variable new, when the installed revision's variables fail to load", async () => {
    routesWith({ variables: { "rev-1": serverError(), "rev-3": page([region, ids, zone]) } });

    renderChangeRevision();

    expect(await screen.findByText("Something went wrong while loading revisions.")).toBeInTheDocument();
  });

  it("says loading failed, rather than calling every variable dropped, when the proposed revision's variables fail to load", async () => {
    routesWith({ variables: { "rev-1": page([region, ids, legacy]), "rev-3": serverError() } });

    renderChangeRevision();

    expect(await screen.findByText("Something went wrong while loading revisions.")).toBeInTheDocument();
  });

  it("loads the revisions again on Retry", async () => {
    routesWith({ revisions: inTurn(serverError(), page<TemplateRevision>([rev3, rev1])) });
    renderChangeRevision();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await changeButton()).toBeInTheDocument();
  });

  it("says the page is not found when the server does not know the template", async () => {
    routesWith({ revisions: problem({ type: "about:blank", title: "Not Found", status: 404 }, 404) });

    renderChangeRevision();

    expect(await screen.findByRole("heading", { name: "Page not found" })).toBeInTheDocument();
  });

  it("says when the proposed revision declares no variables", async () => {
    routesWith({ variables: { "rev-1": page<TemplateVariable>([]), "rev-3": page<TemplateVariable>([]) } });

    renderChangeRevision();

    expect(await screen.findByText("This revision declares no variables.")).toBeInTheDocument();
  });
});
