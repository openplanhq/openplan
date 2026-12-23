import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { queryKeys } from "../../api/queryKeys";
import type { StackTemplate, TemplateRevision, TemplateRun } from "../../api/types";
import { buildRevision, buildRun, buildStackTemplate, buildStackView, buildTemplate } from "../../test/builders";
import { inTurn, json, problem, stubRoutes } from "../../test/fetch";
import { renderTemplateSection } from "../../test/render";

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

  it("says the stack failed to load, rather than that the template is not installed, when the read again fails", async () => {
    routesWith(inTurn(stackWith(), serverError()));

    renderPanel();

    expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong while loading this stack.");
  });

  it("reads the stack again on Retry", async () => {
    routesWith(inTurn(stackWith(), serverError(), stackWith(network)));
    renderPanel();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("heading", { level: 2, name: "network" })).toBeInTheDocument();
  });

  // A finished destroy takes the template out of the stack while someone may
  // still be reading its run.
  it("keeps a template it has shown and the stack then lost, as destroyed", async () => {
    routesWith(inTurn(stackWith(network), stackWith()));
    const { queryClient } = renderPanel();
    await screen.findByRole("heading", { level: 2, name: "network" });

    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.stack("tenant-1", "stack-1") }));

    expect(await screen.findByText("destroyed")).toBeInTheDocument();
  });
});

const operator = { can_operate: true };
const rev1 = buildRevision({ id: "rev-1" });
const rev2 = buildRevision({ id: "rev-2" });
const latestIs = (revisionID: string) => json(buildTemplate({ latest_template_revision_id: revisionID }));

/** By default, for an operator: network installed at rev-1, on main as its
    template is, while the template's latest is rev-2; no runs. */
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
  it("links to Change revision when the template has a newer revision", async () => {
    updateRoutes();
    renderPanel();

    fireEvent.click(await screen.findByRole("link", { name: "update available" }));

    expect(await screen.findByText("the template's change-revision section")).toBeInTheDocument();
  });

  it("is absent on the latest revision", async () => {
    updateRoutes({ template: latestIs("rev-1") });

    await renderSettled();

    expect(screen.queryByText("update available")).not.toBeInTheDocument();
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

  it("links to Change revision when the branch the stack was installed from is merged", async () => {
    installedFromAFeatureBranch({ in_latest_history: true });
    renderPanel();

    fireEvent.click(await screen.findByRole("link", { name: "update available" }));

    expect(await screen.findByText("the template's change-revision section")).toBeInTheDocument();
  });

  // Following the template's branch would drop what only the other one has, or
  // might: openplan claims no update it isn't sure of. An api older than the
  // field doesn't send it.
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

  it.each([
    ["the template", { template: serverError }],
    ["its revisions", { revisions: serverError }]
  ])("is absent, with the panel intact, when %s can't be read", async (_, failing) => {
    updateRoutes(failing);

    await renderSettled();

    expect(screen.queryByText("update available")).not.toBeInTheDocument();
    expect(screen.getByText("the template's runs")).toBeInTheDocument();
  });

  it("is not a link while a plan waits for approval", async () => {
    updateRoutes({ runs: page([buildRun({ status: "waiting_approval" })]) });

    await renderSettled();

    expect(screen.getByText("update available")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "update available" })).not.toBeInTheDocument();
  });

  it("is not a link for someone who can't operate the stack", async () => {
    updateRoutes({ stack: json(buildStackView({}, [network])) });

    await renderSettled();

    expect(screen.getByText("update available")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "update available" })).not.toBeInTheDocument();
  });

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
