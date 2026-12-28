import { act, fireEvent, screen, within } from "@testing-library/react";
import { Route, Routes } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { queryKeys } from "../../api/queryKeys";
import type { AttentionItem, StackTemplate } from "../../api/types";
import type { StackCapabilities } from "../../auth/types";
import { buildAttention, buildStackTemplate, buildStackView } from "../../test/builders";
import { inTurn, json, stubRoutes } from "../../test/fetch";
import { renderPage } from "../../test/render";
import StackIndexPanel from "./StackIndexPanel";
import StackPage from "./StackPage";

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";
const ATTENTION = "/v1/tenants/tenant-1/attention";

const page = <T,>(items: T[]) => json({ items, next_cursor: null });

const network = buildStackTemplate({ id: "st-1", workspace_name: "network" });
const dns = buildStackTemplate({ id: "st-2", workspace_name: "dns" });
const cache = buildStackTemplate({ id: "st-3", workspace_name: "cache" });
// dns with a plan waiting for approval.
const euWest = buildStackTemplate({ id: "st-1", key: "eu-west", display_name: "whoami" });
const usEast = buildStackTemplate({ id: "st-2", key: "us-east", display_name: "whoami" });
const dnsWaiting = buildStackTemplate({ id: "st-2", workspace_name: "dns", pending_plan_run_id: "run-4" });

function stackRead(templates: StackTemplate[], capabilities: Partial<StackCapabilities> = {}) {
  return json(buildStackView(capabilities, templates));
}

type Answer = Response | (() => Response);

/** The stack, nothing needing attention, and each template's runs (none), as the index panel reads them. */
function routesWith(stack: Answer, attention: AttentionItem[] = []) {
  return stubRoutes({
    [STACK]: stack,
    [ATTENTION]: page(attention),
    "/v1/tenants/tenant-1/stack-templates/st-1/runs": page([]),
    "/v1/tenants/tenant-1/stack-templates/st-2/runs": page([]),
    "/v1/tenants/tenant-1/stack-templates/st-3/runs": page([])
  });
}

// The stack's page as the router mounts it: its index draws the default
// template's panel; the routes below a template stand in for its tabs, and
// the stack's own sections for theirs.
function renderStackPage(url = "/stacks/stack-1") {
  return renderPage(
    <Routes>
      <Route path="/stacks/:stackId" element={<StackPage />}>
        <Route index element={<StackIndexPanel />} />
        <Route path="templates/new" element={<p>the add template form</p>} />
        <Route path="templates/:stackTemplateId/*" element={<p>a template's tab</p>} />
        <Route path="environment" element={<p>the stack's Environment</p>} />
        <Route path="cloud-credentials" element={<p>the stack's Cloud credentials</p>} />
        <Route path="access" element={<p>the stack's Access</p>} />
        <Route path="settings" element={<p>the stack's Settings</p>} />
      </Route>
    </Routes>,
    { url }
  );
}

function templateList() {
  return screen.findByRole("list", { name: "Templates" });
}

function templateRow(name: string) {
  return within(screen.getByRole("list", { name: "Templates" })).getByRole("link", { name: new RegExp(`^${name}`) });
}

/** The template the index panel shows: its heading. */
function panelHeading() {
  return screen.findByRole("heading", { level: 2 });
}

describe("StackPage", () => {
  it("titles the page with the stack's name", async () => {
    routesWith(stackRead([network]));

    renderStackPage();

    expect(await screen.findByRole("heading", { level: 1 })).toHaveTextContent("Payments");
  });

  it("leads back to the stacks with this stack selected", async () => {
    routesWith(stackRead([network]));

    renderStackPage();

    expect(await screen.findByRole("link", { name: "Back to stacks" })).toHaveAttribute("href", "/stacks?stack=stack-1");
  });

  it("has no breadcrumb", async () => {
    routesWith(stackRead([network]));

    renderStackPage();
    await templateList();

    expect(screen.queryByRole("navigation", { name: "Breadcrumb" })).not.toBeInTheDocument();
  });

  it("shows the stack's tags under its name", async () => {
    routesWith(json({ ...buildStackView({}, [network]), stack: { ...buildStackView().stack, tags: { env: "prod" } } }));

    renderStackPage();

    expect(await screen.findByText("env: prod")).toBeInTheDocument();
  });

  it("links to the stack's Environment and Access for someone who manages its access", async () => {
    routesWith(stackRead([network], { can_manage_access: true }));

    renderStackPage();

    expect(await screen.findByRole("link", { name: "Access" })).toHaveAttribute("href", "/stacks/stack-1/access");
  });

  it("does not link to Environment or Access for someone who cannot manage its access", async () => {
    routesWith(stackRead([network]));
    renderStackPage();

    await templateList();

    expect(screen.queryByRole("link", { name: "Environment" })).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#settings
  it("links to the stack's Settings for someone who manages its access", async () => {
    routesWith(stackRead([], { can_manage_access: true }));

    renderStackPage();

    expect(await screen.findByRole("link", { name: "Settings" })).toHaveAttribute("href", "/stacks/stack-1/settings");
  });

  it("does not link to the stack's Settings for someone who cannot manage its access", async () => {
    routesWith(stackRead([]));
    renderStackPage();

    await screen.findByRole("link", { name: "Cloud credentials" });

    expect(screen.queryByRole("link", { name: "Settings" })).not.toBeInTheDocument();
  });

  it("marks Settings while the page is on it", async () => {
    routesWith(stackRead([], { can_manage_access: true }));

    renderStackPage("/stacks/stack-1/settings");

    expect(await screen.findByRole("link", { name: "Settings", current: "page" })).toBeInTheDocument();
  });

  it("links to the stack's Cloud credentials for anyone who can view it", async () => {
    routesWith(stackRead([network]));

    renderStackPage();

    // The selected template's tab of the same name links to its own.
    const links = await screen.findAllByRole("link", { name: "Cloud credentials" });
    expect(links.map((link) => link.getAttribute("href"))).toContain("/stacks/stack-1/cloud-credentials");
  });

  it("lists the stack's templates in the order the API gives them", async () => {
    routesWith(stackRead([network, dns]));
    renderStackPage();

    const list = await templateList();

    expect(within(list).getAllByRole("link").map((link) => link.getAttribute("href"))).toEqual([
      "/stacks/stack-1/templates/st-1/runs",
      "/stacks/stack-1/templates/st-2/runs"
    ]);
  });

  it("names a template by its display name when it has one", async () => {
    routesWith(stackRead([buildStackTemplate({ id: "st-1", workspace_name: "network", display_name: "Core network" })]));
    renderStackPage();

    await templateList();

    expect(templateRow("Core network")).toBeInTheDocument();
  });

  // Two installs of one template share its catalogue name, whoami; their keys tell them apart.
  it("tags two installs that share a name with their keys", async () => {
    routesWith(stackRead([euWest, usEast]));
    renderStackPage();

    const list = await templateList();

    expect(within(list).getAllByRole("link").map((link) => link.textContent)).toEqual([
      expect.stringMatching(/^whoami · eu-west/),
      expect.stringMatching(/^whoami · us-east/)
    ]);
  });

  it("tags the panel's heading as the list does", async () => {
    routesWith(stackRead([euWest, usEast]));
    renderStackPage();

    expect(await panelHeading()).toHaveTextContent("whoami · eu-west");
  });

  it("finds an install by its tag", async () => {
    routesWith(stackRead([euWest, usEast]));
    renderStackPage();
    await templateList();

    fireEvent.change(screen.getByRole("searchbox", { name: "Filter templates" }), { target: { value: "us-east" } });

    expect(within(screen.getByRole("list", { name: "Templates" })).getAllByRole("link").map((link) => link.textContent)).toEqual([
      expect.stringMatching(/^whoami · us-east/)
    ]);
  });

  it("opens on the first template when nothing needs a person", async () => {
    routesWith(stackRead([network, dns]));

    renderStackPage();

    expect(await panelHeading()).toHaveTextContent("network");
  });

  it("marks the template it opens on in the list", async () => {
    routesWith(stackRead([network, dns]));
    renderStackPage();

    await panelHeading();

    expect(templateRow("network")).toHaveAttribute("aria-current", "true");
  });

  it("opens on a template with a plan waiting rather than the first", async () => {
    routesWith(stackRead([network, dnsWaiting]));

    renderStackPage();

    expect(await panelHeading()).toHaveTextContent("dns");
  });

  it("opens on a template whose destroy failed rather than the first", async () => {
    routesWith(stackRead([network, buildStackTemplate({ id: "st-2", workspace_name: "dns", lifecycle: "failed" })]));

    renderStackPage();

    expect(await panelHeading()).toHaveTextContent("dns");
  });

  it("stays on the template it opened on after its plan is approved", async () => {
    // The re-read after approval: dns has no plan waiting, and cache has been added.
    routesWith(inTurn(stackRead([network, dnsWaiting]), stackRead([network, dns, cache])));
    const { queryClient } = renderStackPage();
    await panelHeading();

    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.stack("tenant-1", "stack-1") }));

    await screen.findByRole("link", { name: /^cache/ });
    expect(templateRow("dns")).toHaveAttribute("aria-current", "true");
  });

  it("moves to the default template once the one it opened on is gone", async () => {
    routesWith(inTurn(stackRead([network, dnsWaiting]), stackRead([network, cache])));
    const { queryClient } = renderStackPage();
    await panelHeading();

    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.stack("tenant-1", "stack-1") }));

    await screen.findByRole("link", { name: /^cache/ });
    expect(templateRow("network")).toHaveAttribute("aria-current", "true");
  });

  it("marks the template the URL names", async () => {
    routesWith(stackRead([network, dns]));
    renderStackPage("/stacks/stack-1/templates/st-2/runs");

    await templateList();

    expect(templateRow("dns")).toHaveAttribute("aria-current", "true");
  });

  it("draws the template's tab from the URL in the panel", async () => {
    routesWith(stackRead([network, dns]));

    renderStackPage("/stacks/stack-1/templates/st-2/runs");

    expect(await screen.findByText("a template's tab")).toBeInTheDocument();
  });

  it("links each template to the tab that is open", async () => {
    routesWith(stackRead([network, dns]));
    renderStackPage("/stacks/stack-1/templates/st-1/variables");

    await templateList();

    expect(templateRow("dns")).toHaveAttribute("href", "/stacks/stack-1/templates/st-2/variables");
  });

  it("draws one of the stack's own sections in the panel beside its templates", async () => {
    routesWith(stackRead([network, dns], { can_manage_access: true }));
    renderStackPage("/stacks/stack-1/environment");

    await templateList();

    expect(screen.getByText("the stack's Environment")).toBeInTheDocument();
  });

  it("keeps the stack's templates in the rail on one of its own sections", async () => {
    routesWith(stackRead([network, dns]));
    renderStackPage("/stacks/stack-1/cloud-credentials");

    const list = await templateList();

    expect(within(list).getAllByRole("link").map((link) => link.textContent)).toEqual([expect.stringMatching(/^network/), expect.stringMatching(/^dns/)]);
  });

  it("marks no template on one of the stack's own sections", async () => {
    routesWith(stackRead([network, dns], { can_manage_access: true }));
    renderStackPage("/stacks/stack-1/access");

    const list = await templateList();

    expect(within(list).queryByRole("link", { current: true })).not.toBeInTheDocument();
  });

  it("marks the section it is on in the stack's header", async () => {
    routesWith(stackRead([network], { can_manage_access: true }));

    renderStackPage("/stacks/stack-1/environment");

    expect(await screen.findByRole("link", { name: "Environment", current: "page" })).toHaveAttribute("href", "/stacks/stack-1/environment");
  });

  it("marks no section in the stack's header on a template", async () => {
    routesWith(stackRead([network], { can_manage_access: true }));
    renderStackPage("/stacks/stack-1/templates/st-1/runs");

    await templateList();

    expect(screen.getByRole("link", { name: "Environment" })).not.toHaveAttribute("aria-current");
    expect(screen.getByRole("link", { name: "Cloud credentials" })).not.toHaveAttribute("aria-current");
    expect(screen.getByRole("link", { name: "Access" })).not.toHaveAttribute("aria-current");
  });

  // The stack's Cloud credentials and a template's share a name; a row leads
  // to the template's own page, not to the tab named like the section.
  it("links each template to its Runs from one of the stack's own sections", async () => {
    routesWith(stackRead([network, dns]));
    renderStackPage("/stacks/stack-1/cloud-credentials");

    await templateList();

    expect(templateRow("dns")).toHaveAttribute("href", "/stacks/stack-1/templates/st-2/runs");
  });

  it("marks New template, and no template, while one is being added", async () => {
    routesWith(stackRead([network], { can_operate: true }));
    renderStackPage("/stacks/stack-1/templates/new");

    await templateList();

    expect(screen.getByRole("link", { current: true })).toHaveTextContent("New template");
  });

  it("offers Add template to someone who may operate the stack", async () => {
    routesWith(stackRead([network], { can_operate: true }));

    renderStackPage();

    expect(await screen.findByRole("link", { name: "Add template" })).toHaveAttribute("href", "/stacks/stack-1/templates/new");
  });

  it("does not offer Add template to someone who may only view the stack", async () => {
    routesWith(stackRead([network]));
    renderStackPage();

    await panelHeading();

    expect(screen.queryByRole("link", { name: "Add template" })).not.toBeInTheDocument();
  });

  it("chips a template with a plan waiting for approval", async () => {
    routesWith(stackRead([network, dnsWaiting]), [buildAttention("waiting_approval", { stack_template: { id: "st-2", key: "dns", workspace_name: "dns", display_name: "", shares_name: false } })]);
    renderStackPage();

    await templateList();

    expect(await within(templateRow("dns")).findByText("plan to approve")).toBeInTheDocument();
  });

  it("chips a template whose destroy failed", async () => {
    routesWith(stackRead([network, buildStackTemplate({ id: "st-2", workspace_name: "dns", lifecycle: "failed" })]));
    renderStackPage();

    await templateList();

    expect(within(templateRow("dns")).getByText("destroy failed")).toBeInTheDocument();
  });

  it("chips a failed destroy first while its next destroy's plan waits", async () => {
    routesWith(stackRead([network, buildStackTemplate({ id: "st-2", workspace_name: "dns", lifecycle: "failed" })]), [
      buildAttention("waiting_approval", { stack_template: { id: "st-2", key: "dns", workspace_name: "dns", display_name: "", shares_name: false } })
    ]);
    renderStackPage();

    await templateList();

    expect(await within(templateRow("dns")).findByText("+1")).toBeInTheDocument();
    expect(within(templateRow("dns")).getByText("destroy failed")).toBeInTheDocument();
    expect(within(templateRow("dns")).queryByText("plan to approve")).not.toBeInTheDocument();
  });

  it("ignores what needs attention on other stacks", async () => {
    routesWith(stackRead([network, dnsWaiting]), [
      // On this stack, so the list has the attention list once dns is chipped.
      buildAttention("waiting_approval", { stack_template: { id: "st-2", key: "dns", workspace_name: "dns", display_name: "", shares_name: false } }),
      // On another stack, under a template id the same as network's.
      buildAttention("waiting_approval", { stack: { id: "stack-2", name: "Staging", slug: "staging" }, stack_template: { id: "st-1", key: "network", workspace_name: "network", display_name: "", shares_name: false } })
    ]);
    renderStackPage();
    await templateList();

    await within(templateRow("dns")).findByText("plan to approve");

    expect(within(templateRow("network")).queryByText("plan to approve")).not.toBeInTheDocument();
  });

  it("narrows the templates to those whose name holds the filter, in any case", async () => {
    routesWith(stackRead([network, buildStackTemplate({ id: "st-2", workspace_name: "dns", display_name: "Core DNS" })]));
    renderStackPage();
    await templateList();

    fireEvent.change(screen.getByRole("searchbox", { name: "Filter templates" }), { target: { value: " dns " } });

    // " dns ", trimmed, is in "Core DNS" without regard to case, and not in "network".
    expect(within(screen.getByRole("list", { name: "Templates" })).getAllByRole("link").map((link) => link.textContent)).toEqual([
      expect.stringMatching(/^Core DNS/)
    ]);
  });

  it("says when no template matches the filter", async () => {
    routesWith(stackRead([network, dns]));
    renderStackPage();
    await templateList();

    fireEvent.change(screen.getByRole("searchbox", { name: "Filter templates" }), { target: { value: "zzz" } });

    expect(screen.getByText("No templates match this filter.")).toBeInTheDocument();
  });

  it("says a stack with no templates has none, in the list", async () => {
    routesWith(stackRead([]));

    renderStackPage();

    expect(await screen.findByText("No templates in this stack yet.")).toBeInTheDocument();
  });

  it("says a stack with no templates has none, in the panel", async () => {
    routesWith(stackRead([]));

    renderStackPage();

    expect(await screen.findByRole("heading", { level: 2, name: "No templates in this stack yet" })).toBeInTheDocument();
  });

  it("offers Add template in an empty stack's panel to someone who may operate it", async () => {
    routesWith(stackRead([], { can_operate: true }));
    renderStackPage();

    await screen.findByRole("heading", { level: 2, name: "No templates in this stack yet" });

    // One under the list, one in the panel.
    expect(await screen.findAllByRole("link", { name: "Add template" })).toHaveLength(2);
  });
});

// What last happened to each template, in its rail row, as time since: the
// clock is four days after AT. Only Date is fake, so the fetch stubs and the
// tooltip keep real timers.
describe("StackPage: what last happened", () => {
  // Saturday 14 March 2026, 05:21 UTC; the tests run in UTC.
  const AT = "2026-03-14T05:21:00Z";
  const applied = buildStackTemplate({ id: "st-1", workspace_name: "network", live_state: "matches", last_applied_at: AT });
  const dnsTemplate = { id: "st-2", key: "dns", workspace_name: "dns", display_name: "", shares_name: false };

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T05:21:00Z"));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("dates a template's last apply in its row", async () => {
    routesWith(stackRead([applied]));
    renderStackPage();

    await templateList();

    expect(templateRow("network")).toHaveTextContent("Applied 4 days ago");
  });

  it("dates a waiting plan in its row", async () => {
    routesWith(stackRead([network, dnsWaiting]), [buildAttention("waiting_approval", { stack_template: dnsTemplate, at: AT })]);
    renderStackPage();

    await templateList();

    // The attention list arrives after the stack: wait for its time.
    await within(templateRow("dns")).findByText("4 days ago");
    expect(templateRow("dns")).toHaveTextContent("Planned 4 days ago");
  });

  it("says Planned alone when the waiting plan's time is unknown", async () => {
    routesWith(stackRead([network, dnsWaiting]), [buildAttention("waiting_approval", { stack_template: dnsTemplate })]);
    renderStackPage();

    await templateList();

    expect(await within(templateRow("dns")).findByText("Planned")).toBeInTheDocument();
  });

  it("dates a failed run in its row, over the last apply", async () => {
    const dnsApplied = buildStackTemplate({ id: "st-2", workspace_name: "dns", live_state: "matches", last_applied_at: "2026-01-02T00:00:00Z" });
    routesWith(stackRead([network, dnsApplied]), [buildAttention("run_failed", { stack_template: dnsTemplate, at: AT })]);
    renderStackPage();

    await templateList();

    // The attention list arrives after the stack: wait for its time.
    await within(templateRow("dns")).findByText("4 days ago");
    expect(templateRow("dns")).toHaveTextContent("Failed 4 days ago");
  });

  it("dates nothing for a failed destroy whose time is unknown", async () => {
    routesWith(stackRead([buildStackTemplate({ id: "st-1", workspace_name: "network", lifecycle: "failed", last_applied_at: AT })]));
    renderStackPage();

    await templateList();

    expect(templateRow("network")).not.toHaveTextContent(/Applied|Planned|Failed/);
  });

  it("dates nothing while a destroy runs, rather than the apply it is undoing", async () => {
    routesWith(stackRead([buildStackTemplate({ id: "st-1", workspace_name: "network", lifecycle: "destroying", last_applied_at: AT })]));
    renderStackPage();

    await templateList();

    expect(templateRow("network")).not.toHaveTextContent(/Applied|Planned|Failed/);
  });

  it("says Never applied for a template nobody has applied", async () => {
    routesWith(stackRead([network]));
    renderStackPage();

    await templateList();

    expect(templateRow("network")).toHaveTextContent("Never applied");
  });

  it("names a row's time in the link, which stays the row's one tab stop", async () => {
    routesWith(stackRead([applied]));
    renderStackPage();

    await templateList();

    expect(templateRow("network")).toHaveAccessibleName(/Applied 4 days ago/);
    expect(within(templateRow("network")).getByText("4 days ago")).not.toHaveAttribute("tabindex");
  });

  it("opens a template from its row's time", async () => {
    const dnsApplied = buildStackTemplate({ id: "st-2", workspace_name: "dns", live_state: "matches", last_applied_at: AT });
    routesWith(stackRead([network, dnsApplied]));
    renderStackPage();
    await templateList();

    fireEvent.click(within(templateRow("dns")).getByText("4 days ago"));

    expect(templateRow("dns")).toHaveAttribute("aria-current", "true");
  });

  it("says only the status and ref in the panel header", async () => {
    routesWith(stackRead([applied]));
    renderStackPage();

    const header = (await panelHeading()).parentElement;

    expect(header).toHaveTextContent("main");
    expect(header).not.toHaveTextContent(/Applied|Planned|Failed|Never applied/);
  });
});
