import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { AttentionItem, StackListItem, StackTemplate } from "../../api/types";
import type { Me, StackCapabilities } from "../../auth/types";
import { buildAttention, buildMe, buildRun, buildStackTemplate, buildStackView, viewer } from "../../test/builders";
import { inTurn, json, problem, stubRoutes } from "../../test/fetch";
import { renderPage } from "../../test/render";
import StacksListScreen from "./StacksListScreen";

const STACKS = "/v1/tenants/tenant-1/stacks";
const ATTENTION = "/v1/tenants/tenant-1/attention";

function buildStackListItem(overrides: Partial<StackListItem> = {}): StackListItem {
  return { ...buildStackView().stack, template_count: 0, ...overrides };
}

const payments = buildStackListItem({ id: "stack-1", name: "Payments", template_count: 2 });
const staging = buildStackListItem({ id: "stack-2", name: "Staging", slug: "staging", template_count: 0 });

const page = <T,>(items: T[], next_cursor: string | null = null) => json({ items, next_cursor });
const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500);

/** A stack as its own read returns it, for the preview. */
function stackRead(stack: StackListItem, capabilities: Partial<StackCapabilities> = {}, templates: StackTemplate[] = []) {
  const view = buildStackView(capabilities, templates);
  return json({ ...view, stack: { ...view.stack, id: stack.id, name: stack.name } });
}

/** The stacks index with payments and staging, nothing needing attention, and their reads for the preview. */
function routesWith(overrides: Record<string, Response | (() => Response | Promise<Response>)> = {}) {
  return stubRoutes({
    [STACKS]: page([payments, staging]),
    [ATTENTION]: page<AttentionItem>([]),
    [`${STACKS}/stack-1`]: stackRead(payments),
    [`${STACKS}/stack-2`]: stackRead(staging),
    ...overrides
  });
}

const stackCreator = buildMe({ global_capabilities: { can_create_stack: true, can_manage_templates: false, can_read_templates: true, can_manage_platform_access: false } });

function renderStacks(url = "/stacks", me: Me = buildMe()) {
  return renderPage(<StacksListScreen />, { url, me });
}

function stackRow(name: string) {
  return within(screen.getByRole("list", { name: "Stacks" })).getByRole("link", { name: new RegExp(`^${name}`) });
}

function preview() {
  return screen.getByRole("heading", { level: 2 });
}

describe("StacksListScreen", () => {
  // @openspec ui/every-page#still-loading
  it("says it is loading the stacks until they arrive", () => {
    stubRoutes({ [STACKS]: () => new Promise<Response>(() => {}), [ATTENTION]: page([]) });

    renderStacks();

    expect(screen.getByRole("status")).toHaveTextContent("Loading stacks…");
  });

  it("offers Create stack to someone who may create one", async () => {
    routesWith();

    renderStacks("/stacks", stackCreator);

    expect(await screen.findByRole("link", { name: "Create stack" })).toHaveAttribute("href", "/stacks/new");
  });

  it("does not offer Create stack to someone who may not", async () => {
    routesWith();
    renderStacks();

    await screen.findByRole("list", { name: "Stacks" });

    expect(screen.queryByRole("link", { name: "Create stack" })).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#the-order-of-the-list
  // @openspec ui/stacks#choosing-a-stack
  it("lists the stacks in the order the server gives them", async () => {
    routesWith();
    renderStacks();

    const list = await screen.findByRole("list", { name: "Stacks" });

    expect(within(list).getAllByRole("link").map((link) => link.getAttribute("href"))).toEqual(["/stacks?stack=stack-1", "/stacks?stack=stack-2"]);
  });

  // @openspec ui/stacks#no-stack-in-the-address
  it("selects the first stack when the URL names none", async () => {
    routesWith();
    renderStacks();

    await screen.findByRole("list", { name: "Stacks" });

    expect(stackRow("Payments")).toHaveAttribute("aria-current", "true");
  });

  it("previews the first stack when the URL names none", async () => {
    routesWith();
    renderStacks();

    await screen.findByRole("list", { name: "Stacks" });

    expect(preview()).toHaveTextContent("Payments");
  });

  // @openspec ui/stacks#a-stack-in-the-address
  it("selects the stack the URL names", async () => {
    routesWith();
    renderStacks("/stacks?stack=stack-2");

    await screen.findByRole("list", { name: "Stacks" });

    expect(preview()).toHaveTextContent("Staging");
  });

  // @openspec ui/stacks#a-stack-in-the-address
  it("marks the row of the stack the URL names", async () => {
    routesWith();
    renderStacks("/stacks?stack=stack-2");

    await screen.findByRole("list", { name: "Stacks" });

    expect(stackRow("Staging")).toHaveAttribute("aria-current", "true");
  });

  // @openspec ui/stacks#choosing-a-stack
  it("previews a stack once it is chosen from the list", async () => {
    routesWith();
    renderStacks();
    await screen.findByRole("list", { name: "Stacks" });

    fireEvent.click(stackRow("Staging"));

    expect(preview()).toHaveTextContent("Staging");
  });

  // @openspec ui/stacks#how-many-templates-a-stack-has
  it("counts a stack's templates on its row", async () => {
    routesWith();
    renderStacks();

    await screen.findByRole("list", { name: "Stacks" });

    expect(stackRow("Payments")).toHaveTextContent("2 templates");
  });

  it("says a stack with no templates has none", async () => {
    routesWith();
    renderStacks();

    await screen.findByRole("list", { name: "Stacks" });

    expect(stackRow("Staging")).toHaveTextContent("No templates");
  });

  // @openspec ui/stacks#a-stack-with-a-slug-of-its-own
  it("shows a slug someone chose beside the stack's name", async () => {
    routesWith({ [STACKS]: page([buildStackListItem({ name: "Payments EU", slug: "pay-eu", slug_is_derived: false })]) });
    renderStacks();

    await screen.findByRole("list", { name: "Stacks" });

    expect(stackRow("Payments EU")).toHaveTextContent("pay-eu");
  });

  // @openspec ui/stacks#one-stack-with-trouble
  it("chips a stack's row with the plans waiting on it", async () => {
    routesWith({ [ATTENTION]: page([buildAttention("waiting_approval", { stack: { id: "stack-2", name: "Staging", slug: "staging" } })]) });
    renderStacks();

    expect(await within(await screen.findByRole("list", { name: "Stacks" })).findByText("1 plan to approve")).toBeInTheDocument();
  });

  const onStaging = { id: "stack-2", name: "Staging", slug: "staging" };
  const appliedThenFailed = buildRun({ operation: "apply", status: "failed", plan_summary: { add: 1, change: 0, destroy: 0 } });

  // @openspec ui/stacks#one-stack-with-several-troubles
  it("chips a stack's row with its worst trouble, then how many more", async () => {
    // Two failed applies lead; the destroy and the two waiting plans make 3 more.
    routesWith({
      [ATTENTION]: page([
        buildAttention("waiting_approval", { stack: onStaging }),
        buildAttention("run_failed", { stack: onStaging, run: appliedThenFailed }),
        buildAttention("destroy_failed", { stack: onStaging }),
        buildAttention("run_failed", { stack: onStaging, run: appliedThenFailed }),
        buildAttention("waiting_approval", { stack: onStaging })
      ])
    });
    renderStacks();

    const row = await screen.findByRole("link", { name: /^Staging/ });
    expect(await within(row).findByText("2 applies failed")).toBeInTheDocument();
    expect(within(row).getByText("+3")).toBeInTheDocument();
    expect(within(row).queryByText("destroy failed")).not.toBeInTheDocument();
    expect(within(row).queryByText("2 plans to approve")).not.toBeInTheDocument();
    expect(row).toHaveAccessibleName(/2 applies failed\s*, destroy failed, 2 plans to approve/);
    expect(row).not.toHaveAccessibleName(/\+3/);
  });

  it("shows no count when a row has one kind of trouble", async () => {
    routesWith({
      [ATTENTION]: page([
        buildAttention("run_failed", { stack: onStaging, run: appliedThenFailed }),
        buildAttention("run_failed", { stack: onStaging, run: appliedThenFailed })
      ])
    });
    renderStacks();

    const row = await screen.findByRole("link", { name: /^Staging/ });
    expect(await within(row).findByText("2 applies failed")).toBeInTheDocument();
    expect(within(row).queryByText(/^\+\d/)).not.toBeInTheDocument();
  });

  // Two items on two stacks: one waiting plan on payments, one failed destroy on staging.
  const onTwoStacks = page([
    buildAttention("waiting_approval"),
    buildAttention("destroy_failed", { stack: { id: "stack-2", name: "Staging", slug: "staging" }, stack_template: { id: "st-9", key: "dns", workspace_name: "dns", display_name: "", shares_name: false } })
  ]);

  // @openspec ui/stacks#how-many-stacks-need-attention
  it("says how many stacks need attention, linking to the list of what does", async () => {
    routesWith({ [ATTENTION]: onTwoStacks });

    renderStacks();

    expect(await screen.findByRole("link", { name: /^2 stacks need attention/ })).toHaveAttribute("href", "/stacks/attention");
  });

  // @openspec ui/stacks#how-much-failed-and-how-much-waits
  it("says how many failed and how many plans wait", async () => {
    routesWith({ [ATTENTION]: onTwoStacks });

    renderStacks();

    expect(await screen.findByText("1 failed, 1 plan to approve")).toBeInTheDocument();
  });

  // @openspec ui/stacks#something-failed
  it("marks the summary failed when anything failed", async () => {
    routesWith({ [ATTENTION]: onTwoStacks });

    renderStacks();

    expect(await screen.findByRole("link", { name: /^2 stacks need attention/ })).toHaveAttribute("data-tone", "failed");
  });

  // @openspec ui/stacks#plans-only-wait
  it("marks the summary waiting when nothing failed", async () => {
    routesWith({ [ATTENTION]: page([buildAttention("waiting_approval")]) });

    renderStacks();

    expect(await screen.findByRole("link", { name: /^1 stack needs attention/ })).toHaveAttribute("data-tone", "attention");
  });

  // @openspec ui/stacks#all-is-well
  it("shows no summary when nothing needs attention", async () => {
    routesWith();
    renderStacks();

    await screen.findByRole("list", { name: "Stacks" });

    expect(screen.queryByRole("link", { name: /needs? attention/ })).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#attention-cant-be-read
  it("still lists the stacks when what needs attention fails to load", async () => {
    routesWith({ [ATTENTION]: serverError() });
    renderStacks();

    expect(await screen.findByRole("list", { name: "Stacks" })).toBeInTheDocument();
  });

  // @openspec ui/stacks#someone-who-may-create-stacks
  it("tells someone who may create a stack that there are none yet, and how to make one", async () => {
    routesWith({ [STACKS]: page([]) });

    renderStacks("/stacks", stackCreator);

    expect(await screen.findByText("Create a stack for each environment you deploy to, such as prod or staging.")).toBeInTheDocument();
  });

  // The header's, and the one under the message.
  // @openspec ui/stacks#someone-who-may-create-stacks
  it("offers Create stack when there are no stacks", async () => {
    routesWith({ [STACKS]: page([]) });
    renderStacks("/stacks", stackCreator);

    await screen.findByRole("heading", { name: "No stacks yet" });

    expect(screen.getAllByRole("link", { name: "Create stack" }).map((link) => link.getAttribute("href"))).toEqual(["/stacks/new", "/stacks/new"]);
  });

  // @openspec ui/stacks#a-platform-viewer
  it("tells a platform viewer, who sees every stack, when there will be one", async () => {
    routesWith({ [STACKS]: page([]) });

    renderStacks("/stacks", viewer);

    expect(await screen.findByText("Stacks appear here once someone creates one.")).toBeInTheDocument();
  });

  // @openspec ui/stacks#someone-with-no-role
  it("tells someone with no role anywhere that they have no access, in place of the empty state", async () => {
    routesWith({ [STACKS]: page([]) });

    renderStacks("/stacks", buildMe());

    expect(await screen.findByRole("heading", { name: "You don't have access to any stacks" })).toBeInTheDocument();
    expect(screen.queryByText("No stacks yet")).not.toBeInTheDocument();
  });

  it("lists the stacks someone can see even where their capabilities say they have no role", async () => {
    // An older api, in an upgrade, makes a stack readable before its templates.
    routesWith();

    renderStacks("/stacks", buildMe());

    expect(await screen.findByRole("list", { name: "Stacks" })).toBeInTheDocument();
  });

  it("offers no Create stack in the empty state to someone who may not create one", async () => {
    routesWith({ [STACKS]: page([]) });
    renderStacks("/stacks", viewer);

    await screen.findByRole("heading", { name: "No stacks yet" });

    expect(screen.queryByRole("link", { name: "Create stack" })).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#filter-by-name
  it("sends the filter to the server", async () => {
    const requests = routesWith({ [STACKS]: inTurn(page([payments, staging]), page([staging])) });
    renderStacks();
    await screen.findByRole("list", { name: "Stacks" });

    fireEvent.change(screen.getByRole("searchbox", { name: "Filter stacks" }), { target: { value: " stag " } });

    // Staging is selected once the filtered answer, without Payments, is shown.
    await screen.findByRole("link", { name: /^Staging/, current: true });
    // " stag ", trimmed.
    expect(requests.map((request) => request.url)).toContain(`${STACKS}?q=stag`);
  });

  // @openspec ui/stacks#filter-by-name
  it("lists only the stacks the server matched to the filter", async () => {
    routesWith({ [STACKS]: inTurn(page([payments, staging]), page([staging])) });
    renderStacks();
    await screen.findByRole("list", { name: "Stacks" });

    fireEvent.change(screen.getByRole("searchbox", { name: "Filter stacks" }), { target: { value: "stag" } });

    // Staging is selected once the filtered answer, without Payments, is shown.
    await screen.findByRole("link", { name: /^Staging/, current: true });
    expect(within(screen.getByRole("list", { name: "Stacks" })).getAllByRole("link")).toHaveLength(1);
  });

  // @openspec ui/stacks#no-match
  it("says when no stack matches the filter, rather than that there are none", async () => {
    routesWith({ [STACKS]: inTurn(page([payments, staging]), page([])) });
    renderStacks();
    await screen.findByRole("list", { name: "Stacks" });

    fireEvent.change(screen.getByRole("searchbox", { name: "Filter stacks" }), { target: { value: "zzz" } });

    expect(await screen.findByText("No stacks match this filter.")).toBeInTheDocument();
  });

  it("asks for the next page from where the last one ended", async () => {
    const requests = routesWith({ [STACKS]: inTurn(page([payments], "cursor-2"), page([staging])) });
    renderStacks();

    fireEvent.click(await screen.findByRole("button", { name: "Load more" }));

    await screen.findByRole("link", { name: /^Staging/ });
    expect(requests.map((request) => request.url)).toContain(`${STACKS}?cursor=cursor-2`);
  });

  // @openspec ui/stacks#more-stacks-than-one-page
  it("adds the next page under the stacks already shown", async () => {
    routesWith({ [STACKS]: inTurn(page([payments], "cursor-2"), page([staging])) });
    renderStacks();

    fireEvent.click(await screen.findByRole("button", { name: "Load more" }));

    await screen.findByRole("link", { name: /^Staging/ });
    expect(within(screen.getByRole("list", { name: "Stacks" })).getAllByRole("link").map((link) => link.getAttribute("href"))).toEqual([
      "/stacks?stack=stack-1",
      "/stacks?stack=stack-2"
    ]);
  });

  it("offers no Load more on the last page", async () => {
    routesWith();
    renderStacks();

    await screen.findByRole("list", { name: "Stacks" });

    expect(screen.queryByRole("button", { name: "Load more" })).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#the-next-page-fails
  it("offers to try again when the next page fails", async () => {
    routesWith({ [STACKS]: inTurn(page([payments], "cursor-2"), serverError()) });
    renderStacks();

    fireEvent.click(await screen.findByRole("button", { name: "Load more" }));

    expect(await screen.findByText("More stacks couldn't be loaded.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  // @openspec ui/stacks#the-next-page-fails
  it("keeps the stacks already shown when the next page fails", async () => {
    routesWith({ [STACKS]: inTurn(page([payments], "cursor-2"), serverError()) });
    renderStacks();

    fireEvent.click(await screen.findByRole("button", { name: "Load more" }));

    await screen.findByText("More stacks couldn't be loaded.");
    expect(stackRow("Payments")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-list-that-cant-be-loaded
  it("says the stacks failed to load", async () => {
    routesWith({ [STACKS]: serverError() });

    renderStacks();

    expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong while loading stacks.");
  });

  it("keeps Create stack in the header when the stacks fail to load", async () => {
    routesWith({ [STACKS]: serverError() });
    renderStacks("/stacks", stackCreator);

    await screen.findByRole("alert");

    expect(screen.getByRole("link", { name: "Create stack" })).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-list-that-cant-be-loaded
  it("loads the stacks again on Retry", async () => {
    routesWith({ [STACKS]: inTurn(serverError(), page([payments])) });
    renderStacks();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("list", { name: "Stacks" })).toBeInTheDocument();
  });

  it("says the person is not permitted when the server refuses the list", async () => {
    routesWith({ [STACKS]: problem({ type: "about:blank", title: "Forbidden", status: 403 }, 403) });

    renderStacks();

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });
});

// A link names a stack the list hasn't loaded: the first page holds Payments
// alone, and Archive is further on (#404).
describe("StacksListScreen with a link to a stack beyond the loaded pages", () => {
  const archive = buildStackListItem({ id: "stack-3", name: "Archive" });
  const ARCHIVE = `${STACKS}/stack-3`;
  const notFound = (status: number) => problem({ type: "about:blank", title: "Not Found", status }, status);

  function routesBeyond(archiveRead: Response | (() => Response | Promise<Response>) = stackRead(archive)) {
    return routesWith({ [STACKS]: page([payments], "cursor-2"), [ARCHIVE]: archiveRead });
  }

  // @openspec ui/stacks#a-stack-the-list-hasnt-loaded
  it("previews the stack the URL names", async () => {
    routesBeyond();

    renderStacks("/stacks?stack=stack-3");

    expect(await screen.findByRole("heading", { level: 2, name: "Archive" })).toBeInTheDocument();
  });

  // @openspec ui/stacks#a-stack-the-list-hasnt-loaded
  it("selects no row in the list", async () => {
    routesBeyond();
    renderStacks("/stacks?stack=stack-3");

    await screen.findByRole("heading", { level: 2, name: "Archive" });

    expect(screen.queryByRole("link", { current: true })).not.toBeInTheDocument();
  });

  it("says it is loading the stack until it arrives", async () => {
    routesBeyond(() => new Promise<Response>(() => {}));
    renderStacks("/stacks?stack=stack-3");

    await screen.findByRole("list", { name: "Stacks" });

    expect(screen.getByRole("status")).toHaveTextContent("Loading stack…");
  });

  it.each([403, 404])("previews the first stack when the one the URL names answers %i", async (status) => {
    routesBeyond(notFound(status));
    renderStacks("/stacks?stack=stack-3");

    await screen.findByRole("list", { name: "Stacks" });

    expect(await screen.findByRole("link", { name: /^Payments/, current: true })).toBeInTheDocument();
  });

  it("says the stack failed to load", async () => {
    routesBeyond(serverError());

    renderStacks("/stacks?stack=stack-3");

    expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong while loading this stack.");
  });

  it("reads the stack again on Retry", async () => {
    routesBeyond(inTurn(serverError(), stackRead(archive)));
    renderStacks("/stacks?stack=stack-3");

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("heading", { level: 2, name: "Archive" })).toBeInTheDocument();
  });

  it("keeps the preview to the stacks a filter matched", async () => {
    routesWith({ [STACKS]: inTurn(page([payments], "cursor-2"), page([staging])), [ARCHIVE]: stackRead(archive) });
    renderStacks("/stacks?stack=stack-3");
    await screen.findByRole("heading", { level: 2, name: "Archive" });

    fireEvent.change(screen.getByRole("searchbox", { name: "Filter stacks" }), { target: { value: "stag" } });

    expect(await screen.findByRole("heading", { level: 2, name: "Staging" })).toBeInTheDocument();
  });
});

describe("StacksListScreen's preview", () => {
  function templatesTable() {
    return screen.findByRole("table");
  }

  it("says it is loading the stack's templates until they arrive", async () => {
    routesWith({ [`${STACKS}/stack-1`]: () => new Promise<Response>(() => {}) });
    renderStacks();

    await screen.findByRole("list", { name: "Stacks" });

    expect(screen.getByRole("status")).toHaveTextContent("Loading templates…");
  });

  it("says the stack's templates failed to load", async () => {
    routesWith({ [`${STACKS}/stack-1`]: serverError() });

    renderStacks();

    expect(await screen.findByText("Something went wrong while loading this stack's templates.")).toBeInTheDocument();
  });

  it("says a stack with no templates has none yet", async () => {
    routesWith();

    renderStacks();

    expect(await screen.findByRole("heading", { level: 4, name: "No templates in this stack yet" })).toBeInTheDocument();
  });

  it("links each template to its page on the stack", async () => {
    routesWith({ [`${STACKS}/stack-1`]: stackRead(payments, {}, [buildStackTemplate({ id: "st-1", workspace_name: "network" })]) });
    renderStacks();

    const table = await templatesTable();

    expect(within(table).getByRole("link", { name: "network" })).toHaveAttribute("href", "/stacks/stack-1/templates/st-1");
  });

  // @openspec ui/stacks#a-plan-that-waits
  it("makes a waiting plan's status the link to review it", async () => {
    routesWith({
      [`${STACKS}/stack-1`]: stackRead(payments, {}, [buildStackTemplate({ id: "st-1", pending_plan_run_id: "run-4" })]),
      [ATTENTION]: page([buildAttention("waiting_approval", { run: buildRun({ id: "run-4", run_number: 4, status: "waiting_approval" }) })])
    });
    renderStacks();

    const table = await templatesTable();

    const status = within(table).getByRole("link", { name: "waiting for approval" });
    expect(status).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/runs/4");
    expect(status).toHaveAttribute("title", "Review plan #4");
  });

  // @openspec ui/stacks#a-run-that-failed
  it("makes a failed run's status the link to that run", async () => {
    routesWith({
      [`${STACKS}/stack-1`]: stackRead(payments, {}, [buildStackTemplate({ id: "st-1" })]),
      [ATTENTION]: page([buildAttention("run_failed", { run: buildRun({ run_number: 3, status: "failed" }) })])
    });
    renderStacks();

    const table = await templatesTable();

    const status = within(table).getByRole("link", { name: "plan failed" });
    expect(status).toHaveAttribute("href", "/stacks/stack-1/templates/st-1/runs/3");
    expect(status).toHaveAttribute("title", "View run #3");
  });

  // @openspec ui/stacks#a-status-that-needs-nobody
  it("leaves a status that needs nobody as plain text", async () => {
    routesWith({ [`${STACKS}/stack-1`]: stackRead(payments, {}, [buildStackTemplate({ last_applied_at: "2026-11-28T08:40:12Z", live_state: "matches" })]) });
    renderStacks();

    const table = await templatesTable();

    expect(within(table).getByText("applied").closest("a")).toBeNull();
  });

  it("leaves a failed destroy with no run on record as plain text, not a dead link", async () => {
    routesWith({
      [`${STACKS}/stack-1`]: stackRead(payments, {}, [buildStackTemplate({ id: "st-1", lifecycle: "failed" })]),
      [ATTENTION]: page([buildAttention("destroy_failed")])
    });
    renderStacks();

    const table = await templatesTable();

    expect(within(table).getByText("destroy failed").closest("a")).toBeNull();
  });

  // @openspec ui/stacks#where-a-templates-code-is
  it("names a template's repository and folder under its name, linking to the folder at the ref of the revision it is set to", async () => {
    // A browser on https has a clipboard; jsdom has none, as plain http.
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText: () => Promise.resolve() } });
    routesWith({ [`${STACKS}/stack-1`]: stackRead(payments, {}, [buildStackTemplate({ root_path: "modules/vm", source_ref: "release/2" })]) });
    renderStacks();

    const table = await templatesTable();
    const link = within(table).getByRole("link", { name: "Repository: acme/infra/modules/vm, on GitHub (opens in a new tab)" });

    expect(link).toHaveAttribute("href", "https://github.com/acme/infra/tree/release/2/modules/vm");
    expect(within(table).getByRole("button", { name: "Copy repository and folder" })).toBeInTheDocument();
  });

  it("keeps the whole repository and folder in the link's title, for when the cell cuts it", async () => {
    routesWith({ [`${STACKS}/stack-1`]: stackRead(payments, {}, [buildStackTemplate({ root_path: "./modules/vm/" })]) });
    renderStacks();

    const table = await templatesTable();

    expect(within(within(table).getByRole("link", { name: /^Repository:/ })).getByTitle("acme/infra/modules/vm")).toBeInTheDocument();
  });

  it("links to the ref itself for a module at the repository root", async () => {
    // A browser on https has a clipboard; jsdom has none, as plain http.
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText: () => Promise.resolve() } });
    routesWith({ [`${STACKS}/stack-1`]: stackRead(payments, {}, [buildStackTemplate({ root_path: "." })]) });
    renderStacks();

    const table = await templatesTable();

    expect(within(table).getByRole("link", { name: /^Repository: ?acme\/infra,/ })).toHaveAttribute("href", "https://github.com/acme/infra/tree/main");
    expect(within(table).getByRole("button", { name: "Copy repository" })).toBeInTheDocument();
  });

  it("links no repository when the template's revision can't be found", async () => {
    routesWith({ [`${STACKS}/stack-1`]: stackRead(payments, {}, [buildStackTemplate({ repo_owner: "", repo_name: "", root_path: "" })]) });
    renderStacks();

    const table = await templatesTable();

    expect(within(table).queryByRole("link", { name: /^Repository:/ })).not.toBeInTheDocument();
    expect(within(table).queryByRole("button", { name: /^Copy/ })).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#when-it-was-applied
  it("says how long ago a template was applied", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-12-02T17:29:00Z"));
    // Real timers again even if an assertion fails, so no later test runs on a fake clock.
    try {
      const applied = buildStackTemplate({ last_applied_at: "2026-11-28T08:40:12Z", live_state: "matches" });
      routesWith({ [`${STACKS}/stack-1`]: stackRead(payments, {}, [applied]) });
      renderStacks();

      const table = await templatesTable();

      expect(within(table).getByText("4 days ago").tagName).toBe("TIME");
    } finally {
      vi.useRealTimers();
    }
  });

  it("dates nothing for a template nobody has applied, as its status already says", async () => {
    routesWith({ [`${STACKS}/stack-1`]: stackRead(payments, {}, [buildStackTemplate({ live_state: "never" })]) });
    renderStacks();

    const table = await templatesTable();

    expect(within(table).getByText("not applied")).toBeInTheDocument();
    expect(within(table).queryByText("Never applied")).not.toBeInTheDocument();
  });

  it("has three columns, whether or not a plan waits, and no action links", async () => {
    routesWith({
      [`${STACKS}/stack-1`]: stackRead(payments, {}, [
        buildStackTemplate({ id: "st-1", workspace_name: "network", pending_plan_run_id: "run-4" }),
        buildStackTemplate({ id: "st-2", workspace_name: "dns" })
      ]),
      [ATTENTION]: page([buildAttention("waiting_approval", { run: buildRun({ id: "run-4", run_number: 4, status: "waiting_approval" }) })])
    });
    renderStacks();

    const table = await templatesTable();
    await within(table).findByRole("link", { name: "waiting for approval" });

    expect(table.querySelectorAll("col")).toHaveLength(3);
    expect(within(table).queryByText("Review plan")).not.toBeInTheDocument();
    expect(within(table).queryByText("View run")).not.toBeInTheDocument();
  });

  it("offers Add template to someone who may operate the stack", async () => {
    routesWith({ [`${STACKS}/stack-1`]: stackRead(payments, { can_operate: true }, [buildStackTemplate()]) });
    renderStacks();

    await templatesTable();

    expect(screen.getByRole("link", { name: "Add template" })).toHaveAttribute("href", "/stacks/stack-1/templates/new");
  });

  it("does not offer Add template to someone who may only view the stack", async () => {
    routesWith({ [`${STACKS}/stack-1`]: stackRead(payments, {}, [buildStackTemplate()]) });
    renderStacks();

    await templatesTable();

    expect(screen.queryByRole("link", { name: "Add template" })).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#someone-who-manages-the-stacks-access
  it("links to the stack's Environment and Access for someone who manages its access", async () => {
    routesWith({ [`${STACKS}/stack-1`]: stackRead(payments, { can_manage_access: true }) });
    renderStacks();

    await screen.findByRole("link", { name: "Access" });

    expect(screen.getByRole("link", { name: "Environment" })).toHaveAttribute("href", "/stacks/stack-1/environment");
    expect(screen.getByRole("link", { name: "Access" })).toHaveAttribute("href", "/stacks/stack-1/access");
  });

  // @openspec ui/stacks#settings
  it("leaves the stack's Settings to its own page", async () => {
    routesWith({ [`${STACKS}/stack-1`]: stackRead(payments, { can_manage_access: true }) });
    renderStacks();

    await screen.findByRole("link", { name: "Access" });

    expect(screen.queryByRole("link", { name: "Settings" })).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#someone-who-only-views-the-stack
  it("links to the stack's Cloud credentials for anyone who can view it", async () => {
    routesWith();
    renderStacks();

    expect(await screen.findByRole("link", { name: "Cloud credentials" })).toHaveAttribute("href", "/stacks/stack-1/cloud-credentials");
  });

  // @openspec ui/stacks#someone-who-only-views-the-stack
  it("does not link to Environment or Access for someone who cannot manage the stack's access", async () => {
    routesWith();
    renderStacks();

    await screen.findByRole("heading", { level: 4, name: "No templates in this stack yet" });

    expect(screen.queryByRole("link", { name: "Environment" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Access" })).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#open-the-stack
  it("opens the stack's own page", async () => {
    routesWith();

    renderStacks();

    expect(await screen.findByRole("link", { name: "Open stack" })).toHaveAttribute("href", "/stacks/stack-1");
  });
});
