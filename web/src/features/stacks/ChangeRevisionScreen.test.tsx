import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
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

  // @openspec ui/change-revision#not-on-the-latest
  it("proposes the template's latest revision", async () => {
    routesWith();

    renderChangeRevision();

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent(/Add a zone.*main.*3333333/);
  });

  // @openspec ui/change-revision#not-on-the-latest
  it("proposes the template's latest, past a newer commit from another branch", async () => {
    routesWith({ revisions: page([feature, rev3, rev2, rev1, rev0]) });

    renderChangeRevision();

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent(/^Add a zone/);
  });

  // @openspec ui/change-revision#already-on-the-latest
  it("chooses nothing when the only other revision is another branch's", async () => {
    // The stack already runs the template's latest, rev-1.
    routesWith({ template: json(buildTemplate({ latest_template_revision_id: "rev-1" })), revisions: page([feature, rev1]) });

    renderChangeRevision();

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent("Choose a revision");
    expect(await changeButton()).toBeDisabled();
  });

  // @openspec ui/change-revision#already-on-the-latest
  it("chooses nothing for a template on its latest, though older ones of its branch can be chosen", async () => {
    // rev-3 is the latest, on main like rev-2 and rev-1.
    routesWith({ stack: stackRead(INSTALLED, operator, { desired_template_revision_id: "rev-3" }) });

    renderChangeRevision();

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent("Choose a revision");
    expect(await changeButton()).toBeDisabled();
  });

  // @openspec ui/change-revision#the-revision-it-is-on
  it("lists the installed revision among the others, marked current", async () => {
    routesWith();
    const user = userEvent.setup();
    renderChangeRevision();

    await user.click(await screen.findByRole("combobox", { name: "Revision" }));

    // rev-1, "First", is the one installed.
    expect(await screen.findByRole("option", { name: /First/ })).toHaveTextContent(/current$/);
  });

  // @openspec ui/change-revision#what-you-can-choose-from
  it("lists every revision that passed validation, from every branch, newest first", async () => {
    routesWith({ revisions: page([feature, rev3, rev2, rev1, rev0]) });
    const user = userEvent.setup();
    renderChangeRevision();

    await user.click(await screen.findByRole("combobox", { name: "Revision" }));

    // rev-0, "Broken", failed validation.
    await screen.findAllByRole("option");
    expect(screen.getAllByRole("option").map((option) => option.textContent)).toEqual([
      expect.stringMatching(/^Try Karpenter.*feat\/karpenter/),
      expect.stringMatching(/^Add a zone/),
      expect.stringMatching(/^Drop legacy/),
      expect.stringMatching(/^First/)
    ]);
  });

  // @openspec ui/change-revision#what-you-can-choose-from
  it("lists the revisions of every page the server gives", async () => {
    routesWith({ revisions: inTurn(json({ items: [rev3], next_cursor: "c1" }), page([rev2, rev1])) });
    const user = userEvent.setup();
    renderChangeRevision();

    await user.click(await screen.findByRole("combobox", { name: "Revision" }));

    await screen.findAllByRole("option");
    expect(screen.getAllByRole("option").map((option) => option.textContent)).toEqual([
      expect.stringMatching(/^Add a zone/),
      expect.stringMatching(/^Drop legacy/),
      expect.stringMatching(/^First/)
    ]);
  });

  // @openspec ui/change-revision#telling-the-revisions-apart
  // @openspec ui/change-revision#which-is-the-latest
  it("names the subject line, branch, commit and age of each revision, and marks the latest", async () => {
    // Four days after feat-1 was registered, and six after rev-3. Only Date is fake.
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T05:21:00Z"));
    try {
      routesWith({ revisions: page([feature, { ...rev3, created_at: "2026-03-12T05:21:00Z" }]) });
      const user = userEvent.setup();
      renderChangeRevision();

      await user.click(await screen.findByRole("combobox", { name: "Revision" }));

      await screen.findAllByRole("option");
      expect(screen.getAllByRole("option").map((option) => option.textContent)).toEqual([
        "Try Karpenterfeat/karpenterfffffff4 days ago",
        "Add a zonemain33333336 days agolatest"
      ]);
    } finally {
      vi.useRealTimers();
    }
  });

  // @openspec ui/change-revision#the-revision-it-is-on
  it("does not offer the installed revision as one to change to", async () => {
    routesWith();
    const user = userEvent.setup();
    renderChangeRevision();

    await user.click(await screen.findByRole("combobox", { name: "Revision" }));

    expect(await screen.findByRole("option", { name: /First/ })).toHaveAttribute("aria-disabled", "true");
  });

  // @openspec ui/change-revision#the-revision-it-is-on
  it("does not mark the proposed latest current", async () => {
    routesWith();
    const user = userEvent.setup();
    renderChangeRevision();

    await user.click(await screen.findByRole("combobox", { name: "Revision" }));

    // rev-3, "Add a zone", is latest and proposed, not installed.
    expect(await screen.findByRole("option", { name: /Add a zone/ })).not.toHaveTextContent("current");
  });

  // @openspec ui/change-revision#nothing-to-move-to
  it("says there is nothing to change to when the installed revision is the only active one", async () => {
    // rev-0 is invalid, so it cannot be installed.
    routesWith({ revisions: page([rev1, rev0]), variables: { "rev-1": page([region]) } });

    renderChangeRevision();

    expect(await screen.findByText("No other active revisions available.")).toBeInTheDocument();
  });

  // @openspec ui/change-revision#nothing-to-move-to
  it("offers no list of revisions when there is nothing to change to", async () => {
    routesWith({ revisions: page([rev1, rev0]), variables: { "rev-1": page([region]) } });
    renderChangeRevision();

    await screen.findByText("No other active revisions available.");

    expect(screen.queryByRole("combobox", { name: "Revision" })).not.toBeInTheDocument();
  });

  // @openspec ui/change-revision#a-new-variable
  it("says which variables are new in the proposed revision", async () => {
    routesWith();

    renderChangeRevision();

    expect(await screen.findByText((_, element) => element?.tagName === "LI" && element.textContent === "zone is new in this revision.")).toBeInTheDocument();
  });

  // @openspec ui/change-revision#a-variable-that-is-dropped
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

    // @openspec ui/change-revision#leaving-a-branch-that-isnt-merged
    // @openspec ui/change-revision#leaving-a-branch-merged-by-squash-or-rebase
    it("warns first that an unmerged branch's changes may be dropped", async () => {
      installedOnFeature({ in_latest_history: false });

      renderChangeRevision();

      // The notes are one list, the config's below it.
      const notes = (await screen.findByText(/may drop changes/)).closest("ul") as HTMLElement;
      const [first, second] = within(notes).getAllByRole("listitem");
      expect(first).toHaveTextContent(WARNING);
      expect(second).toHaveTextContent("zone is new in this revision.");
    });

    // @openspec ui/change-revision#leaving-a-branch-that-isnt-merged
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

    // @openspec ui/change-revision#leaving-a-branch-that-is-merged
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

  // @openspec ui/change-revision#a-value-both-revisions-take
  it("carries the installed values over into the proposed revision's fields", async () => {
    routesWith();

    renderChangeRevision();

    expect(await screen.findByRole("textbox", { name: "ids" })).toHaveValue("[\n  9007199254740993\n]");
  });

  // @openspec ui/change-revision#a-new-variable
  it("asks for the new variables first", async () => {
    routesWith();
    renderChangeRevision();

    await screen.findByRole("textbox", { name: "zone" });

    expect(screen.getAllByRole("textbox")).toEqual([
      screen.getByRole("textbox", { name: "zone" }),
      screen.getByRole("textbox", { name: "region" }),
      screen.getByRole("textbox", { name: "ids" })
    ]);
  });

  // @openspec ui/variables#a-box-left-empty
  // @openspec ui/change-revision#a-value-both-revisions-take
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

  // @openspec ui/change-revision#once-it-is-changed
  it("opens the template's runs once the revision is changed", async () => {
    routesWith();
    renderChangeRevision();

    await changeRevision();

    expect(await screen.findByText("the template's runs section")).toBeInTheDocument();
  });

  // @openspec ui/change-revision#once-it-is-changed
  it("starts no run when it changes the revision", async () => {
    const requests = routesWith();
    renderChangeRevision();

    await changeRevision();

    await screen.findByText("the template's runs section");
    expect(requests.filter((request) => request.method !== "GET").map((request) => request.url)).toEqual([CHANGE]);
  });

  // @openspec ui/change-revision#a-variable-that-is-dropped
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

  // @openspec ui/change-revision#a-variable-that-is-now-sensitive
  it("says a variable the proposed revision makes sensitive will not carry over, and names its secret", async () => {
    routesWith({ variables: { "rev-1": page([region, ids]), "rev-3": page([buildVariable("region", { sensitive: true }), ids]) } });

    renderChangeRevision();

    expect(
      await screen.findByText(
        (_, element) => element?.tagName === "LI" && element.textContent === "region is now sensitive, so its value won't carry over. Set it as the secret TF_VAR_region."
      )
    ).toBeInTheDocument();
  });

  // @openspec ui/change-revision#a-variable-that-is-now-sensitive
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

  // @openspec ui/variables#text-that-isnt-json
  it("refuses a structured value that isn't JSON under its field, sending nothing", async () => {
    const requests = routesWith();
    renderChangeRevision();
    fireEvent.change(await screen.findByRole("textbox", { name: "ids" }), { target: { value: "[1," } });

    await changeRevision();

    await screen.findByRole("textbox", { name: "ids", description: "ids is not valid JSON list(number)" });
    expect(requests.filter((request) => request.url === CHANGE)).toEqual([]);
  });

  // @openspec ui/variables#a-required-value-left-empty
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

  // @openspec ui/change-revision#a-run-in-the-way
  it("says under the button which run stands in the way when the server refuses the change", async () => {
    routesWith({
      change: problem(
        {
          type: "https://openplan.run/problems/run-in-flight",
          title: "Another run is in progress",
          status: 409,
          detail: "Run #4 is still running. Wait for it to finish or discard it."
        },
        409
      )
    });
    renderChangeRevision();

    await changeRevision();

    expect(await screen.findByRole("alert")).toHaveTextContent("Run #4 is still running. Wait for it to finish or discard it.");
  });

  // @openspec ui/every-page#pressing-it-again
  it("cannot change twice while a change is out", async () => {
    routesWith({ change: () => new Promise<Response>(() => {}) });
    renderChangeRevision();

    await changeRevision();

    await waitFor(async () => expect(await changeButton()).toBeDisabled());
  });

  // @openspec ui/change-revision#choosing-cancel
  it("goes back to the template's Settings on Cancel, changing nothing", async () => {
    const requests = routesWith();
    renderChangeRevision();

    const cancel = await screen.findByRole("link", { name: "Cancel" });
    expect(cancel).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/settings");
    fireEvent.click(cancel);

    expect(await screen.findByText("the template's settings section")).toBeInTheDocument();
    expect(requests.filter((request) => request.method !== "GET")).toEqual([]);
  });

  // @openspec ui/change-revision#a-destroy-that-stopped-partway
  it("says why a template whose destroy failed cannot change revision", async () => {
    routesWith({ stack: stackRead(INSTALLED, operator, { lifecycle: "failed" }) });

    renderChangeRevision();

    expect(await screen.findByText("A template whose destroy failed cannot change revision.")).toBeInTheDocument();
  });

  // @openspec ui/change-revision#a-destroy-is-under-way
  it("offers no change for a template that is being destroyed", async () => {
    routesWith({ stack: stackRead(INSTALLED, operator, { lifecycle: "destroying" }) });
    renderChangeRevision();

    await screen.findByText("Destroy in progress.");

    expect(screen.queryByRole("button", { name: "Change revision" })).not.toBeInTheDocument();
  });

  // @openspec ui/change-revision#a-destroy-that-stopped-partway
  it("offers no change for a template whose destroy failed", async () => {
    routesWith({ stack: stackRead(INSTALLED, operator, { lifecycle: "failed" }) });
    renderChangeRevision();

    await screen.findByText("A template whose destroy failed cannot change revision.");

    expect(screen.queryByRole("button", { name: "Change revision" })).not.toBeInTheDocument();
  });

  it("says when the template naming its latest fails to load", async () => {
    routesWith({ template: serverError() });

    renderChangeRevision();

    expect(await screen.findByText("Something went wrong while loading revisions.")).toBeInTheDocument();
  });

  // @openspec ui/change-revision#the-two-cant-be-compared
  it("says when the revisions fail to load", async () => {
    routesWith({ revisions: serverError() });

    renderChangeRevision();

    expect(await screen.findByText("Something went wrong while loading revisions.")).toBeInTheDocument();
  });

  // @openspec ui/change-revision#the-two-cant-be-compared
  it("says loading failed, rather than calling every variable new, when the installed revision's variables fail to load", async () => {
    routesWith({ variables: { "rev-1": serverError(), "rev-3": page([region, ids, zone]) } });

    renderChangeRevision();

    expect(await screen.findByText("Something went wrong while loading revisions.")).toBeInTheDocument();
  });

  // @openspec ui/change-revision#the-two-cant-be-compared
  it("says loading failed, rather than calling every variable dropped, when the proposed revision's variables fail to load", async () => {
    routesWith({ variables: { "rev-1": page([region, ids, legacy]), "rev-3": serverError() } });

    renderChangeRevision();

    expect(await screen.findByText("Something went wrong while loading revisions.")).toBeInTheDocument();
  });

  // @openspec ui/change-revision#the-two-cant-be-compared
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
