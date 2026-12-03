import { act, fireEvent, screen, within } from "@testing-library/react";
import { Route, Routes } from "react-router-dom";
import { describe, expect, it } from "vitest";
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
// template's panel; the routes below a template stand in for its tabs.
function renderStackPage(url = "/stacks/stack-1") {
  return renderPage(
    <Routes>
      <Route path="/stacks/:stackId" element={<StackPage />}>
        <Route index element={<StackIndexPanel />} />
        <Route path="templates/new" element={<p>the add template form</p>} />
        <Route path="templates/:stackTemplateId/*" element={<p>a template's tab</p>} />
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
    routesWith(stackRead([network, dnsWaiting]), [buildAttention("waiting_approval", { stack_template: { id: "st-2", workspace_name: "dns", display_name: "" } })]);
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

  it("ignores what needs attention on other stacks", async () => {
    routesWith(stackRead([network, dnsWaiting]), [
      // On this stack, so the list has the attention list once dns is chipped.
      buildAttention("waiting_approval", { stack_template: { id: "st-2", workspace_name: "dns", display_name: "" } }),
      // On another stack, under a template id the same as network's.
      buildAttention("waiting_approval", { stack: { id: "stack-2", name: "Staging", slug: "staging" }, stack_template: { id: "st-1", workspace_name: "network", display_name: "" } })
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
