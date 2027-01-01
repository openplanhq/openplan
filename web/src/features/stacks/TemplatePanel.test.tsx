import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { isTerminalRunStatus } from "../../api/polling";
import { queryKeys } from "../../api/queryKeys";
import type { AttentionItem, StackTemplate, TemplateRevision, TemplateRun } from "../../api/types";
import type { StackCapabilities } from "../../auth/types";
import { buildAttention, buildRevision, buildRun, buildStackTemplate, buildStackView, buildTemplate } from "../../test/builders";
import { inTurn, json, problem, stubRoutes } from "../../test/fetch";
import { renderTemplateSection } from "../../test/render";
import { renderRunPage, runPath, serveRun, TEMPLATE_RUNS } from "../../test/runPage";

// The template's panel at /stacks/stack-1/templates/st-1, over its Runs tab,
// as it finds st-1 in the stack: there, there only once the stack is read
// again (just added, or added from another tab), never there, or gone.

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";

const network = buildStackTemplate({ id: "st-1", workspace_name: "network" });

const page = <T,>(items: T[]) => json({ items, next_cursor: null });
const stackWith = (...templates: StackTemplate[]) => json(buildStackView({}, templates));
const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500);

/** The stack's reads, in turn, with no runs and nothing needing attention. */
function routesWith(stack: () => Response | Promise<Response>) {
  return stubRoutes({
    [STACK]: stack,
    "/v1/tenants/tenant-1/attention": page([]),
    "/v1/tenants/tenant-1/stack-templates/st-1/runs": page([])
  });
}

function renderPanel() {
  return renderTemplateSection("runs", <p>the template's runs</p>);
}

const notInstalled = "That template is not installed on this stack.";

describe("TemplatePanel", () => {
  // @openspec ui/installed-template#a-template-added-a-moment-ago
  it("shows the template once the stack, read again, has it", async () => {
    routesWith(inTurn(stackWith(), stackWith(network)));

    renderPanel();

    expect(await screen.findByRole("heading", { level: 2, name: "network" })).toBeInTheDocument();
  });

  it("says it is loading while the stack is read again for a template it lacks", async () => {
    let reads = 0;
    // The first read lacks the template; the next never answers.
    routesWith(() => (reads++ === 0 ? stackWith() : new Promise<Response>(() => {})));

    renderPanel();

    expect(await screen.findByText("Loading template…")).toBeInTheDocument();
  });

  // @openspec ui/installed-template#a-template-that-isnt-on-the-stack
  it("says the template is not installed when the stack, read again, still lacks it", async () => {
    routesWith(() => stackWith());

    renderPanel();

    expect(await screen.findByText(notInstalled)).toBeInTheDocument();
  });

  it("reads the stack again only once for a template it lacks", async () => {
    const requests = routesWith(() => stackWith());
    renderPanel();

    await screen.findByText(notInstalled);

    expect(requests.filter((request) => request.url === STACK)).toHaveLength(2);
  });

  // @openspec ui/installed-template#looking-again-fails
  it("says the stack failed to load, rather than that the template is not installed, when the read again fails", async () => {
    routesWith(inTurn(stackWith(), serverError()));

    renderPanel();

    expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong while loading this stack.");
  });

  // @openspec ui/installed-template#looking-again-fails
  it("reads the stack again on Retry", async () => {
    routesWith(inTurn(stackWith(), serverError(), stackWith(network)));
    renderPanel();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("heading", { level: 2, name: "network" })).toBeInTheDocument();
  });

  // A finished destroy takes the template out of the stack while someone may
  // still be reading its run.
  // The stack goes on being read, every 1.5 s while another template runs.
  describe("as the stack goes on being read", () => {
    beforeEach(() => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
    });

    afterEach(() => {
      vi.useRealTimers();
    });

    const busy = buildStackTemplate({ id: "st-2", active_run: buildRun({ status: "running" }) });

    /** The stack's first two answers, and then none. */
    function thenNoAnswer(first: Response, second: Response) {
      const answers = [first, second];
      const requests = routesWith(() => answers.shift() ?? new Promise<Response>(() => {}));
      return () => requests.filter((request) => request.url === STACK).length;
    }

    it("goes on saying the template is not installed", async () => {
      const reads = thenNoAnswer(stackWith(busy), stackWith(busy));
      renderPanel();
      await screen.findByText(notInstalled);

      await act(() => vi.advanceTimersByTimeAsync(1600));

      expect(reads()).toBe(3);
      expect(screen.getByText(notInstalled)).toBeInTheDocument();
    });

    it("goes on offering Retry when looking again failed", async () => {
      const reads = thenNoAnswer(stackWith(busy), serverError());
      renderPanel();
      await screen.findByRole("button", { name: "Retry" });

      await act(() => vi.advanceTimersByTimeAsync(1600));

      expect(reads()).toBe(3);
      expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
    });
  });

  // @openspec ui/installed-template#its-destroy-ends-while-you-read-the-run
  it("keeps a template it has shown and the stack then lost, as destroyed", async () => {
    routesWith(inTurn(stackWith(network), stackWith()));
    const { queryClient } = renderPanel();
    await screen.findByRole("heading", { level: 2, name: "network" });

    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.stack("tenant-1", "stack-1") }));

    expect(await screen.findByText("destroyed")).toBeInTheDocument();
  });

  // The runs are read again on their own while one moves (queries.test.tsx);
  // here the read is asked for, and the rest is as that run left it.
  // @openspec ui/installed-template#its-destroy-ends-while-you-read-the-run
  it("says destroyed over the run being read, and drops the tabs, once the destroy ends, without a reload", async () => {
    let ended = false;
    const run = () => buildRun({ operation: "destroy", status: ended ? "completed" : "running", plan_summary: { add: 0, change: 0, destroy: 3 } });
    serveRun(run(), {
      also: {
        [STACK]: () => (ended ? stackWith() : stackWith({ ...network, lifecycle: "destroying" })),
        [TEMPLATE_RUNS]: () => page([run()]),
        [runPath()]: () => json(run())
      }
    });
    const { queryClient } = renderRunPage();
    await screen.findByRole("heading", { name: /Run #1/ });

    ended = true;
    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.templateRuns("tenant-1", "st-1") }));

    const header = screen.getByRole("heading", { level: 2, name: "network" }).parentElement;
    await waitFor(() => expect(header).toHaveTextContent("destroyed"));
    expect(screen.queryByRole("navigation", { name: "Template sections" })).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { name: /Run #1/ })).toBeInTheDocument();
  });
});

const operator = { can_operate: true };
const rev1 = buildRevision({ id: "rev-1", content_hash: "one" });
const rev2 = buildRevision({ id: "rev-2", content_hash: "two" });
const latestIs = (revisionID: string) => json(buildTemplate({ latest_template_revision_id: revisionID }));

/** By default, for an operator: network installed at rev-1, on main as its
    template is, while the template's latest is rev-2, where its code is
    different; no runs. */
function updateRoutes({
  stack = json(buildStackView(operator, [network])),
  template = latestIs("rev-2"),
  revisions = page([rev2, rev1]),
  runs = page<TemplateRun>([])
}: Partial<Record<"stack" | "template" | "revisions" | "runs", Response | (() => Response)>> = {}) {
  return stubRoutes({
    [STACK]: stack,
    "/v1/tenants/tenant-1/attention": page([]),
    "/v1/tenants/tenant-1/stack-templates/st-1/runs": runs,
    "/v1/tenants/tenant-1/templates/tpl-1": template,
    "/v1/tenants/tenant-1/templates/tpl-1/revisions": revisions
  });
}

/** Renders the panel and waits for its reads to settle, so that a notice
    which isn't there is missing rather than still to come. */
async function renderSettled() {
  const view = renderPanel();
  await screen.findByRole("heading", { level: 2, name: "network" });
  await waitFor(() => {
    expect(["success", "error"]).toContain(view.queryClient.getQueryState(queryKeys.templateRevisions("tenant-1", "tpl-1"))?.status);
    expect(view.queryClient.isFetching()).toBe(0);
  });
  return view;
}

describe("TemplatePanel's update notice", () => {
  // @openspec ui/installed-template#a-newer-revision
  it("links to Change revision when the template has a newer revision", async () => {
    updateRoutes();
    renderPanel();

    fireEvent.click(await screen.findByRole("link", { name: "update available" }));

    expect(await screen.findByText("the template's change-revision section")).toBeInTheDocument();
  });

  // @openspec ui/installed-template#nothing-newer-to-follow
  it("is absent on the latest revision", async () => {
    // Without a hash, only its id says that it is the latest.
    updateRoutes({ template: latestIs("rev-1"), revisions: page([rev2, { ...rev1, content_hash: "" }]) });

    await renderSettled();

    expect(screen.queryByText("update available")).not.toBeInTheDocument();
  });

  // Someone changed the template and undid it again, say.
  // @openspec ui/installed-template#a-newer-revision-with-the-same-code
  it("is absent when the template is the same in its latest revision", async () => {
    updateRoutes({ revisions: page([{ ...rev2, content_hash: "one" }, rev1]) });

    await renderSettled();

    expect(screen.queryByText("update available")).not.toBeInTheDocument();
  });

  // What the code was isn't known, so it may be different.
  // @openspec ui/installed-template#a-revision-from-before-openplan-compared-them
  it.each([
    ["neither says", { content_hash: "" }, { content_hash: "" }],
    ["the one here doesn't say", { content_hash: "" }, { content_hash: "two" }],
    ["the latest doesn't say", { content_hash: "one" }, { content_hash: "" }],
    ["an older api says nothing of", { content_hash: undefined }, { content_hash: undefined }]
  ])("links to Change revision when %s what its code was", async (_, here, latest) => {
    updateRoutes({ revisions: page([{ ...rev2, ...latest }, { ...rev1, ...here }]) });

    renderPanel();

    expect(await screen.findByRole("link", { name: "update available" })).toBeInTheDocument();
  });

  /** network installed at rev-1, first synced from feat/karpenter, which
      the template's latest contains or not as inLatest says. */
  function installedFromAFeatureBranch(inLatest: Partial<TemplateRevision>) {
    const onFeature = { source_ref: "feat/karpenter" };
    updateRoutes({
      stack: json(buildStackView(operator, [{ ...network, ...onFeature }])),
      revisions: page([rev2, { ...rev1, ...onFeature, ...inLatest }])
    });
  }

  // @openspec ui/installed-template#from-a-branch-that-was-merged-since
  it("links to Change revision when the branch the stack was installed from is merged", async () => {
    installedFromAFeatureBranch({ in_latest_history: true });
    renderPanel();

    fireEvent.click(await screen.findByRole("link", { name: "update available" }));

    expect(await screen.findByText("the template's change-revision section")).toBeInTheDocument();
  });

  it("is absent when the merged branch left the template as its latest has it", async () => {
    installedFromAFeatureBranch({ in_latest_history: true, content_hash: "two" });

    await renderSettled();

    expect(screen.queryByText("update available")).not.toBeInTheDocument();
  });

  // Following the template's branch would drop what only the other one has, or
  // might: openplan claims no update it isn't sure of. An api older than the
  // field doesn't send it.
  // @openspec ui/installed-template#from-a-branch-that-wasnt-merged
  it.each([
    ["isn't merged", { in_latest_history: false }],
    ["isn't known to be merged", { in_latest_history: null }],
    ["comes without an answer", { in_latest_history: undefined }]
  ])("is absent when the branch the stack was installed from %s", async (_, inLatest) => {
    installedFromAFeatureBranch(inLatest);

    await renderSettled();

    expect(screen.queryByText("update available")).not.toBeInTheDocument();
  });

  // The template now follows the branch the stack runs, but until that branch
  // syncs, its latest is still main's: following it would drop the branch.
  it("is absent while the template's latest is still the branch it followed before", async () => {
    const onFeature = { source_ref: "feat/karpenter" };
    updateRoutes({
      stack: json(buildStackView(operator, [{ ...network, ...onFeature }])),
      template: json(buildTemplate({ latest_template_revision_id: "rev-2", ...onFeature })),
      revisions: page([rev2, { ...rev1, ...onFeature, in_latest_history: false }])
    });

    await renderSettled();

    expect(screen.queryByText("update available")).not.toBeInTheDocument();
  });

  // @openspec ui/installed-template#nothing-newer-to-follow
  it("is absent when only another branch has a newer revision", async () => {
    updateRoutes({ template: latestIs("rev-1"), revisions: page([buildRevision({ id: "rev-3", source_ref: "feat/karpenter" }), rev1]) });

    await renderSettled();

    expect(screen.queryByText("update available")).not.toBeInTheDocument();
  });

  it("is absent when the newer revision failed validation", async () => {
    updateRoutes({ revisions: page([{ ...rev2, status: "invalid" as const }, rev1]) });

    await renderSettled();

    expect(screen.queryByText("update available")).not.toBeInTheDocument();
  });

  // Someone else moved the stack to a revision synced since this page read the
  // template's: what it knows as latest is older than what runs.
  it("is absent once the stack runs a revision newer than the ones read", async () => {
    let installed: StackTemplate = { ...network, desired_template_revision_id: "rev-2" };
    updateRoutes({ stack: () => json(buildStackView(operator, [installed])) });
    const { queryClient } = await renderSettled();

    installed = { ...network, desired_template_revision_id: "rev-3", live_state: "matches" };
    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.stack("tenant-1", "stack-1") }));

    // The header has drawn the stack as read again.
    expect(await screen.findByText("applied")).toBeInTheDocument();
    expect(screen.queryByText("update available")).not.toBeInTheDocument();
  });

  // @openspec ui/installed-template#when-openplan-cant-tell
  it.each([
    ["the template", { template: serverError }],
    ["its revisions", { revisions: serverError }]
  ])("is absent, with the panel intact, when %s can't be read", async (_, failing) => {
    updateRoutes(failing);

    await renderSettled();

    expect(screen.queryByText("update available")).not.toBeInTheDocument();
    expect(screen.getByText("the template's runs")).toBeInTheDocument();
  });

  // @openspec ui/installed-template#when-the-revision-cant-be-changed
  it("is not a link while a plan waits for approval", async () => {
    updateRoutes({ runs: page([buildRun({ status: "waiting_approval" })]) });

    await renderSettled();

    expect(screen.getByText("update available")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "update available" })).not.toBeInTheDocument();
  });

  // @openspec ui/installed-template#when-the-revision-cant-be-changed
  it("is not a link while a run is going", async () => {
    updateRoutes({ runs: page([buildRun({ status: "running" })]) });

    await renderSettled();

    expect(screen.getByText("update available")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "update available" })).not.toBeInTheDocument();
  });

  // @openspec ui/installed-template#when-the-revision-cant-be-changed
  it("is not a link for someone who can't operate the stack", async () => {
    updateRoutes({ stack: json(buildStackView({}, [network])) });

    await renderSettled();

    expect(screen.getByText("update available")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "update available" })).not.toBeInTheDocument();
  });

  // @openspec ui/installed-template#when-the-revision-cant-be-changed
  it.each(["destroying", "failed"])("is not a link while the template is %s", async (lifecycle) => {
    updateRoutes({ stack: json(buildStackView(operator, [{ ...network, lifecycle }])) });

    await renderSettled();

    expect(screen.getByText("update available")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "update available" })).not.toBeInTheDocument();
  });

  it("goes once the template is destroyed", async () => {
    let installed = [network];
    updateRoutes({ stack: () => json(buildStackView(operator, installed)) });
    const { queryClient } = renderPanel();
    await screen.findByText("update available");

    installed = [];
    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.stack("tenant-1", "stack-1") }));

    expect(await screen.findByText("destroyed")).toBeInTheDocument();
    expect(screen.queryByText("update available")).not.toBeInTheDocument();
  });
});

describe("TemplatePanel's header", () => {
  /** st-1 as installed, with what needs attention and its runs. */
  function installed(stackTemplate: StackTemplate, { attention = [], runs = [] }: { attention?: AttentionItem[]; runs?: TemplateRun[] } = {}) {
    return stubRoutes({
      [STACK]: stackWith(stackTemplate),
      "/v1/tenants/tenant-1/attention": page(attention),
      "/v1/tenants/tenant-1/stack-templates/st-1/runs": page(runs)
    });
  }

  // @openspec ui/installed-template#on-one-of-its-tabs
  it("names the template, its state and its branch", async () => {
    installed({ ...network, source_ref: "feat/vpc", live_state: "matches" });
    renderPanel();

    const header = (await screen.findByRole("heading", { level: 2, name: "network" })).parentElement;

    expect(header).toHaveTextContent("applied");
    expect(header).toHaveTextContent("feat/vpc");
  });

  // @openspec ui/installed-template#on-another-of-its-tabs
  it("stays on another tab of the template", async () => {
    installed({ ...network, source_ref: "feat/vpc", live_state: "matches" });
    renderPanel();

    fireEvent.click(await screen.findByRole("link", { name: "Variables" }));
    await screen.findByText("the template's variables section");

    const header = screen.getByRole("heading", { level: 2, name: "network" }).parentElement;
    expect(header).toHaveTextContent("applied");
    expect(header).toHaveTextContent("feat/vpc");
  });

  // In the server's order: waiting plans first, then failures.
  // @openspec ui/installed-template#a-failed-destroy-about-to-be-tried-again
  it("says a plan waits over a destroy that failed", async () => {
    installed(
      { ...network, lifecycle: "failed", active_run: buildRun({ operation: "destroy", status: "waiting_approval" }) },
      { attention: [buildAttention("waiting_approval"), buildAttention("destroy_failed")] }
    );
    renderPanel();

    expect(await screen.findByText("waiting for approval")).toBeInTheDocument();
    expect(screen.queryByText("destroy failed")).not.toBeInTheDocument();
  });

  /** The header says before while the template's newest run is as first; then
      the run is as then, the stack has what it left, and the runs are read
      again. They are on their own while one moves (queries.test.tsx). */
  async function asItsRunMoves(before: string, first: TemplateRun[], then: TemplateRun, left: Partial<StackTemplate> = {}, attention: AttentionItem[] = []) {
    const unfinished = (run?: TemplateRun) => (run && !isTerminalRunStatus(run.status) ? run : null);
    let moved = false;
    stubRoutes({
      [STACK]: () => stackWith(moved ? { ...network, active_run: unfinished(then), ...left } : { ...network, active_run: unfinished(first[0]) }),
      "/v1/tenants/tenant-1/attention": () => page(moved ? attention : []),
      "/v1/tenants/tenant-1/stack-templates/st-1/runs": () => page(moved ? [then] : first)
    });
    const { queryClient } = renderPanel();
    await screen.findByText(before);
    await waitFor(() => expect(queryClient.getQueryState(queryKeys.templateRuns("tenant-1", "st-1"))?.status).toBe("success"));

    moved = true;
    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.templateRuns("tenant-1", "st-1") }));
  }

  const applyRun = (overrides: Partial<TemplateRun>) => buildRun({ operation: "apply", ...overrides });

  // @openspec ui/installed-template#a-run-starts-while-you-look
  it("says planning once a run starts, without a reload", async () => {
    await asItsRunMoves("not applied", [], applyRun({ status: "running" }));

    expect(await screen.findByText("planning")).toBeInTheDocument();
  });

  // @openspec ui/installed-template#a-destroy-begins-while-you-look
  it("says destroying once a destroy begins to remove what the template made, without a reload", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const destroy = buildRun({ operation: "destroy", status: "running", plan_summary: { add: 0, change: 0, destroy: 2 } });
    let begun = false;
    stubRoutes({
      [STACK]: () => stackWith({ ...network, live_state: "matches", active_run: destroy, lifecycle: begun ? "destroying" : "active" }),
      "/v1/tenants/tenant-1/attention": () => page([]),
      "/v1/tenants/tenant-1/stack-templates/st-1/runs": () => page([destroy])
    });
    renderPanel();
    await screen.findByText("applying");

    begun = true;
    await act(() => vi.advanceTimersByTimeAsync(1600));
    vi.useRealTimers();

    expect(screen.getByText("destroying")).toBeInTheDocument();
  });

  // @openspec ui/installed-template#a-plan-starts-to-wait-while-you-look
  it("says a plan waits once its run starts waiting, without a reload", async () => {
    await asItsRunMoves("planning", [applyRun({ status: "running" })], applyRun({ status: "waiting_approval" }));

    expect(await screen.findByText("waiting for approval")).toBeInTheDocument();
  });

  // @openspec ui/installed-template#an-apply-ends-while-you-look
  it("says applied once the run that applied it ends, without a reload", async () => {
    await asItsRunMoves("planning", [applyRun({ status: "running" })], applyRun({ status: "completed" }), { live_state: "matches" });

    expect(await screen.findByText("applied")).toBeInTheDocument();
  });

  // @openspec ui/installed-template#a-run-fails-while-you-look
  it("says plan failed once the run fails, without a reload", async () => {
    const failed = applyRun({ status: "failed" });

    await asItsRunMoves("planning", [applyRun({ status: "running" })], failed, {}, [buildAttention("run_failed", { run: failed })]);

    expect(await screen.findByText("plan failed")).toBeInTheDocument();
  });
});

describe("TemplatePanel's tabs", () => {
  /** The tabs of network, for someone with capabilities on the stack. */
  async function tabsFor(capabilities: Partial<StackCapabilities>, section = "runs", at = section) {
    stubRoutes({
      [STACK]: json(buildStackView(capabilities, [network])),
      "/v1/tenants/tenant-1/attention": page([]),
      "/v1/tenants/tenant-1/stack-templates/st-1/runs": page([])
    });
    renderTemplateSection(section, <p>the open section</p>, { at });
    return within(await screen.findByRole("navigation", { name: "Template sections" }));
  }

  // @openspec ui/installed-template#someone-who-only-views-the-stack
  it("are Runs, Variables, Cloud credentials and Settings for someone who may only view the stack", async () => {
    const tabs = await tabsFor({});

    expect(tabs.getAllByRole("link").map((tab) => tab.textContent)).toEqual(["Runs", "Variables", "Cloud credentials", "Settings"]);
  });

  // @openspec ui/installed-template#someone-who-manages-the-stacks-access
  it("have Environment too for someone who manages the stack's access", async () => {
    const tabs = await tabsFor({ can_manage_access: true });

    expect(tabs.getAllByRole("link").map((tab) => tab.textContent)).toEqual(["Runs", "Variables", "Environment", "Cloud credentials", "Settings"]);
  });

  // @openspec ui/installed-template#someone-who-only-views-the-stack
  it("lead to this template's own pages", async () => {
    const tabs = await tabsFor({ can_manage_access: true });

    expect(tabs.getAllByRole("link").map((tab) => tab.getAttribute("href"))).toEqual([
      "/stacks/stack-1/templates/st-1/runs",
      "/stacks/stack-1/templates/st-1/variables",
      "/stacks/stack-1/templates/st-1/environment",
      "/stacks/stack-1/templates/st-1/cloud-credentials",
      "/stacks/stack-1/templates/st-1/settings"
    ]);
  });

  // @openspec ui/installed-template#the-tab-that-is-open
  it("mark the one that is open", async () => {
    const tabs = await tabsFor({}, "variables");

    expect(tabs.getByRole("link", { current: "page" })).toHaveTextContent("Variables");
  });

  // @openspec ui/installed-template#the-tab-that-is-open
  it("mark Runs while a run is read", async () => {
    const tabs = await tabsFor({}, "runs/:runNumber", "runs/12");

    expect(tabs.getByRole("link", { current: "page" })).toHaveTextContent("Runs");
  });

  // @openspec ui/installed-template#the-tab-that-is-open
  it("mark Settings on Change revision", async () => {
    const tabs = await tabsFor({}, "change-revision");

    expect(tabs.getByRole("link", { current: "page" })).toHaveTextContent("Settings");
  });
});
