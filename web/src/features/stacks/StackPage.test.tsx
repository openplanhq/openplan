import { act, fireEvent, screen, within } from "@testing-library/react";
import { Route, Routes, useNavigate } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { queryKeys } from "../../api/queryKeys";
import type { AttentionItem, StackTemplate, TemplateRun } from "../../api/types";
import type { StackCapabilities } from "../../auth/types";
import { buildAttention, buildRun, buildStackTemplate, buildStackView, buildVariable } from "../../test/builders";
import { inTurn, json, problem, stubRoutes } from "../../test/fetch";
import { renderPage } from "../../test/render";
import StackIndexPanel from "./StackIndexPanel";
import StackPage from "./StackPage";
import TemplatePanel from "./TemplatePanel";
import TemplateRunsTab from "./TemplateRunsTab";
import TemplateVariablesTab from "./TemplateVariablesTab";

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";
const ATTENTION = "/v1/tenants/tenant-1/attention";

const page = <T,>(items: T[]) => json({ items, next_cursor: null });

const network = buildStackTemplate({ id: "st-1", workspace_name: "network" });
const dns = buildStackTemplate({ id: "st-2", workspace_name: "dns" });
const cache = buildStackTemplate({ id: "st-3", workspace_name: "cache" });
// dns with a plan waiting for approval.
const euWest = buildStackTemplate({ id: "st-1", key: "eu-west", display_name: "whoami" });
const usEast = buildStackTemplate({ id: "st-2", key: "us-east", display_name: "whoami" });
const dnsWaiting = buildStackTemplate({
  id: "st-2",
  workspace_name: "dns",
  pending_plan_run_id: "run-4",
  pending_plan_at: "2026-03-14T05:21:00Z",
  active_run: buildRun({ id: "run-4", stack_template_id: "st-2", operation: "apply", status: "waiting_approval" })
});
// dns as an attention item names it.
const dnsNamed = { id: "st-2", key: "dns", workspace_name: "dns", display_name: "", shares_name: false };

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

  // @openspec ui/stack-page#on-a-page-under-the-stack
  it("keeps the stack's name over a template's tab", async () => {
    routesWith(stackRead([network]));
    renderStackPage("/stacks/stack-1/templates/st-1/runs");

    await screen.findByText("a template's tab");

    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Payments");
  });

  // @openspec ui/stack-page#on-a-page-under-the-stack
  it("keeps the stack's name over one of its own sections", async () => {
    routesWith(stackRead([network]));
    renderStackPage("/stacks/stack-1/cloud-credentials");

    await screen.findByText("the stack's Cloud credentials");

    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Payments");
  });

  // @openspec ui/stack-page#back-to-stacks
  it("leads back to the stacks", async () => {
    routesWith(stackRead([network]));

    renderStackPage();

    expect(await screen.findByRole("link", { name: "Back to stacks" })).toHaveAttribute("href", "/stacks");
  });

  it("has no breadcrumb", async () => {
    routesWith(stackRead([network]));

    renderStackPage();
    await templateList();

    expect(screen.queryByRole("navigation", { name: "Breadcrumb" })).not.toBeInTheDocument();
  });

  // @openspec ui/stack-page#a-stack-with-tags
  // @openspec ui/create-stack#tags
  it("shows the stack's tags under its name", async () => {
    routesWith(json({ ...buildStackView({}, [network]), stack: { ...buildStackView().stack, tags: { env: "prod" } } }));

    renderStackPage();

    expect(await screen.findByText("env: prod")).toBeInTheDocument();
  });

  // The line has room for about 28 characters of one at 1280, and nothing limits a tag.
  it("gives a tag whole on hover, for one the line cuts", async () => {
    routesWith(json({ ...buildStackView({}, [network]), stack: { ...buildStackView().stack, tags: { owner: "platform-team@example.com" } } }));

    renderStackPage();

    expect(await screen.findByTitle("owner: platform-team@example.com")).toBeInTheDocument();
  });

  // @openspec ui/stack-page#a-stack-with-a-slug-of-its-own
  it("shows a slug someone chose under the stack's name", async () => {
    routesWith(json({ ...buildStackView({}, [network]), stack: { ...buildStackView().stack, slug: "pay-eu", slug_is_derived: false } }));

    renderStackPage();

    expect(await screen.findByText("pay-eu")).toBeInTheDocument();
  });

  // @openspec ui/stack-page#a-slug-the-name-gives
  it("leaves out a slug the stack's name already gives", async () => {
    // Payments' own slug is payments; its tag draws the line the slug would be on.
    routesWith(json({ ...buildStackView({}, [network]), stack: { ...buildStackView().stack, tags: { env: "prod" } } }));
    renderStackPage();

    await screen.findByText("env: prod");

    expect(screen.queryByText("payments")).not.toBeInTheDocument();
  });

  // @openspec ui/stack-page#someone-who-manages-the-stacks-access
  it("links to the stack's Environment and Access for someone who manages its access", async () => {
    routesWith(stackRead([network], { can_manage_access: true }));

    renderStackPage();

    expect(await screen.findByRole("link", { name: "Access" })).toHaveAttribute("href", "/stacks/stack-1/access");
    // The selected template's tab of the same name links to its own.
    expect(screen.getAllByRole("link", { name: "Environment" }).map((link) => link.getAttribute("href"))).toContain("/stacks/stack-1/environment");
  });

  // @openspec ui/stack-page#someone-who-only-views-the-stack
  it("does not link to Environment or Access for someone who cannot manage its access", async () => {
    routesWith(stackRead([network]));
    renderStackPage();

    await templateList();

    expect(screen.queryByRole("link", { name: "Environment" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Access" })).not.toBeInTheDocument();
  });

  // @openspec ui/stack-page#someone-who-manages-the-stacks-access
  // @openspec ui/stack-settings#on-the-stacks-own-page
  it("links to the stack's Settings for someone who manages its access", async () => {
    routesWith(stackRead([], { can_manage_access: true }));

    renderStackPage();

    expect(await screen.findByRole("link", { name: "Settings" })).toHaveAttribute("href", "/stacks/stack-1/settings");
  });

  // @openspec ui/stack-page#someone-who-only-views-the-stack
  it("does not link to the stack's Settings for someone who cannot manage its access", async () => {
    routesWith(stackRead([]));
    renderStackPage();

    await screen.findByRole("link", { name: "Cloud credentials" });

    expect(screen.queryByRole("link", { name: "Settings" })).not.toBeInTheDocument();
  });

  // @openspec ui/stack-settings#on-the-stacks-own-page
  it("has no Delete of its own for someone who may delete the stack", async () => {
    routesWith(stackRead([network], { can_operate: true, can_approve: true, can_manage_access: true }));
    renderStackPage();

    await screen.findByRole("link", { name: "Add template" });

    expect(screen.queryByRole("button", { name: /delete/i })).not.toBeInTheDocument();
  });

  it("marks Settings while the page is on it", async () => {
    routesWith(stackRead([], { can_manage_access: true }));

    renderStackPage("/stacks/stack-1/settings");

    expect(await screen.findByRole("link", { name: "Settings", current: "page" })).toBeInTheDocument();
  });

  // @openspec ui/stack-page#someone-who-manages-the-stacks-access
  // @openspec ui/stack-page#someone-who-only-views-the-stack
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

  // @openspec ui/stack-page#which-branch-a-template-is-on
  it("says which branch each template's revision came from", async () => {
    routesWith(stackRead([network, buildStackTemplate({ id: "st-2", workspace_name: "dns", source_ref: "feat/dns" })]));
    renderStackPage();

    await templateList();

    expect(templateRow("network")).toHaveTextContent("main");
    expect(templateRow("dns")).toHaveTextContent("feat/dns");
  });

  // Two installs of one template share its catalogue name, whoami; their keys tell them apart.
  // @openspec ui/every-page#the-same-name-twice-on-a-stack
  it("tags two installs that share a name with their keys", async () => {
    routesWith(stackRead([euWest, usEast]));
    renderStackPage();

    const list = await templateList();

    expect(within(list).getAllByRole("link").map((link) => link.textContent)).toEqual([
      expect.stringMatching(/^whoami · eu-west/),
      expect.stringMatching(/^whoami · us-east/)
    ]);
  });

  // @openspec ui/every-page#the-same-name-twice-on-a-stack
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

  // @openspec ui/stack-page#nothing-needs-a-person
  it("opens on the first template when nothing needs a person", async () => {
    routesWith(stackRead([network, dns]));

    renderStackPage();

    expect(await panelHeading()).toHaveTextContent("network");
  });

  // @openspec ui/stack-page#the-template-that-is-open
  it("marks the template it opens on in the list", async () => {
    routesWith(stackRead([network, dns]));
    renderStackPage();

    await panelHeading();

    expect(templateRow("network")).toHaveAttribute("aria-current", "true");
  });

  // @openspec ui/stack-page#a-plan-to-approve
  it("opens on a template with a plan waiting rather than the first", async () => {
    routesWith(stackRead([network, dnsWaiting]));

    renderStackPage();

    expect(await panelHeading()).toHaveTextContent("dns");
  });

  // @openspec ui/stack-page#a-destroy-that-failed
  it("opens on a template whose destroy failed rather than the first", async () => {
    routesWith(stackRead([network, buildStackTemplate({ id: "st-2", workspace_name: "dns", lifecycle: "failed" })]));

    renderStackPage();

    expect(await panelHeading()).toHaveTextContent("dns");
  });

  // @openspec ui/stack-page#the-plan-it-opened-on-is-approved
  it("stays on the template it opened on after its plan is approved", async () => {
    // The re-read after approval: dns has no plan waiting, and cache has been added.
    routesWith(inTurn(stackRead([network, dnsWaiting]), stackRead([network, dns, cache])));
    const { queryClient } = renderStackPage();
    await panelHeading();

    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.stack("tenant-1", "stack-1") }));

    await screen.findByRole("link", { name: /^cache/ });
    expect(templateRow("dns")).toHaveAttribute("aria-current", "true");
  });

  // @openspec ui/stack-page#the-template-it-opened-on-is-gone
  it("moves to the default template once the one it opened on is gone", async () => {
    routesWith(inTurn(stackRead([network, dnsWaiting]), stackRead([network, cache])));
    const { queryClient } = renderStackPage();
    await panelHeading();

    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.stack("tenant-1", "stack-1") }));

    await screen.findByRole("link", { name: /^cache/ });
    expect(templateRow("network")).toHaveAttribute("aria-current", "true");
  });

  // @openspec ui/stack-page#the-template-that-is-open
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

  // @openspec ui/stack-page#choosing-another-template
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

  // @openspec ui/stack-page#on-one-of-the-stacks-sections
  it("keeps the stack's templates in the rail on one of its own sections", async () => {
    routesWith(stackRead([network, dns]));
    renderStackPage("/stacks/stack-1/cloud-credentials");

    const list = await templateList();

    expect(within(list).getAllByRole("link").map((link) => link.textContent)).toEqual([expect.stringMatching(/^network/), expect.stringMatching(/^dns/)]);
  });

  // @openspec ui/stack-page#on-one-of-the-stacks-sections
  it("marks no template on one of the stack's own sections", async () => {
    routesWith(stackRead([network, dns], { can_manage_access: true }));
    renderStackPage("/stacks/stack-1/access");

    const list = await templateList();

    expect(within(list).queryByRole("link", { current: true })).not.toBeInTheDocument();
  });

  // @openspec ui/stack-page#the-section-that-is-open
  it("marks the section it is on in the stack's header", async () => {
    routesWith(stackRead([network], { can_manage_access: true }));

    renderStackPage("/stacks/stack-1/environment");

    expect(await screen.findByRole("link", { name: "Environment", current: "page" })).toHaveAttribute("href", "/stacks/stack-1/environment");
  });

  // @openspec ui/stack-page#the-section-that-is-open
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
  // @openspec ui/stack-page#choosing-a-template-from-one-of-the-stacks-sections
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

  // @openspec ui/create-stack#what-you-may-do-there
  // @openspec ui/stack-page#someone-who-may-operate-the-stack
  it("offers Add template to someone who may operate the stack", async () => {
    routesWith(stackRead([network], { can_operate: true }));

    renderStackPage();

    expect(await screen.findByRole("link", { name: "Add template" })).toHaveAttribute("href", "/stacks/stack-1/templates/new");
  });

  // @openspec ui/stack-page#someone-who-may-only-look
  it("does not offer Add template to someone who may only view the stack", async () => {
    routesWith(stackRead([network]));
    renderStackPage();

    await panelHeading();

    expect(screen.queryByRole("link", { name: "Add template" })).not.toBeInTheDocument();
  });

  // @openspec ui/stack-page#a-template-that-needs-a-person
  it("chips a template with a plan waiting for approval", async () => {
    routesWith(stackRead([network, dnsWaiting]));
    renderStackPage();

    await templateList();

    expect(within(templateRow("dns")).getByText("plan to approve")).toBeInTheDocument();
  });

  // @openspec ui/stack-page#a-template-that-needs-a-person
  it("chips a template whose destroy failed", async () => {
    routesWith(stackRead([network, buildStackTemplate({ id: "st-2", workspace_name: "dns", lifecycle: "failed" })]));
    renderStackPage();

    await templateList();

    expect(within(templateRow("dns")).getByText("destroy failed")).toBeInTheDocument();
  });

  // @openspec ui/stack-page#a-template-that-needs-a-person
  it("chips a template whose last run was a plan that failed", async () => {
    routesWith(stackRead([network, dns]), [buildAttention("run_failed", { stack_template: dnsNamed, run: buildRun({ operation: "plan", status: "failed" }) })]);
    renderStackPage();

    await templateList();

    expect(await within(templateRow("dns")).findByText("plan failed")).toBeInTheDocument();
  });

  // @openspec ui/stack-page#a-template-that-needs-a-person
  it("chips a template whose last run was an apply that failed", async () => {
    const run = buildRun({ operation: "apply", status: "failed", plan_summary: { add: 1, change: 0, destroy: 0 } });
    routesWith(stackRead([network, dns]), [buildAttention("run_failed", { stack_template: dnsNamed, run })]);
    renderStackPage();

    await templateList();

    expect(await within(templateRow("dns")).findByText("apply failed")).toBeInTheDocument();
  });

  // @openspec ui/stack-page#a-failed-destroy-about-to-be-tried-again
  it("chips a failed destroy first while its next destroy's plan waits", async () => {
    routesWith(stackRead([network, { ...dnsWaiting, lifecycle: "failed" }]));
    renderStackPage();

    await templateList();

    expect(within(templateRow("dns")).getByText("+1")).toBeInTheDocument();
    expect(within(templateRow("dns")).getByText("destroy failed")).toBeInTheDocument();
    expect(within(templateRow("dns")).queryByText("plan to approve")).not.toBeInTheDocument();
  });

  it("ignores what needs attention on other stacks", async () => {
    routesWith(stackRead([network, dns]), [
      // On this stack, so the list has the attention list once dns is chipped.
      buildAttention("run_failed", { stack_template: dnsNamed }),
      // On another stack, under a template id the same as network's.
      buildAttention("run_failed", { stack: { id: "stack-2", name: "Staging", slug: "staging" }, stack_template: { id: "st-1", key: "network", workspace_name: "network", display_name: "", shares_name: false } })
    ]);
    renderStackPage();
    await templateList();

    await within(templateRow("dns")).findByText("plan failed");

    expect(within(templateRow("network")).queryByText("plan failed")).not.toBeInTheDocument();
  });

  // @openspec ui/stack-page#filter-by-name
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

  // @openspec ui/stack-page#no-match
  it("says when no template matches the filter", async () => {
    routesWith(stackRead([network, dns]));
    renderStackPage();
    await templateList();

    fireEvent.change(screen.getByRole("searchbox", { name: "Filter templates" }), { target: { value: "zzz" } });

    expect(screen.getByText("No templates match this filter.")).toBeInTheDocument();
  });

  // @openspec ui/stack-page#a-stack-with-no-templates
  it("says a stack with no templates has none, in the list", async () => {
    routesWith(stackRead([]));

    renderStackPage();

    expect(await screen.findByText("No templates in this stack yet.")).toBeInTheDocument();
  });

  // @openspec ui/stack-page#a-stack-with-no-templates
  it("says a stack with no templates has none, in the panel", async () => {
    routesWith(stackRead([]));

    renderStackPage();

    expect(await screen.findByRole("heading", { level: 2, name: "No templates in this stack yet" })).toBeInTheDocument();
  });

  // @openspec ui/stack-page#an-empty-stack
  it("offers Add template in an empty stack's panel to someone who may operate it", async () => {
    routesWith(stackRead([], { can_operate: true }));
    renderStackPage();

    await screen.findByRole("heading", { level: 2, name: "No templates in this stack yet" });

    // One under the list, one in the panel.
    expect(await screen.findAllByRole("link", { name: "Add template" })).toHaveLength(2);
  });

  // @openspec ui/stack-page#someone-who-may-only-look
  it("does not offer Add template in an empty stack to someone who may only view it", async () => {
    routesWith(stackRead([]));
    renderStackPage();

    await screen.findByRole("heading", { level: 2, name: "No templates in this stack yet" });

    expect(screen.queryByRole("link", { name: "Add template" })).not.toBeInTheDocument();
  });
});

// Going from one template to another, under their real panel and tabs: what
// comes along, and the way back.
describe("StackPage: choosing another template", () => {
  function Back() {
    const navigate = useNavigate();
    return <button onClick={() => navigate(-1)}>Back</button>;
  }

  /** network in eu-west-1 and dns in us-east-1, for someone who may operate and approve. */
  function renderTwoTemplates(url: string) {
    stubRoutes({
      [STACK]: stackRead([{ ...network, config: { region: "eu-west-1" } }, { ...dns, config: { region: "us-east-1" } }], { can_operate: true, can_approve: true }),
      [ATTENTION]: page([]),
      "/v1/tenants/tenant-1/stack-templates/st-1/runs": page([]),
      "/v1/tenants/tenant-1/stack-templates/st-2/runs": page([]),
      "/v1/tenants/tenant-1/template-revisions/rev-1/variables": page([buildVariable("region")])
    });
    return renderPage(
      <>
        <Back />
        <Routes>
          <Route path="/stacks/:stackId" element={<StackPage />}>
            <Route path="settings" element={<p>the stack's Settings</p>} />
            <Route path="templates/:stackTemplateId" element={<TemplatePanel />}>
              <Route path="runs" element={<TemplateRunsTab />} />
              <Route path="variables" element={<TemplateVariablesTab />} />
            </Route>
          </Route>
        </Routes>
      </>,
      { url }
    );
  }

  // @openspec ui/stack-page#something-you-typed-and-didnt-send
  it("shows that template's own values, not one typed for the template before", async () => {
    renderTwoTemplates("/stacks/stack-1/templates/st-1/variables");
    fireEvent.change(await screen.findByRole("textbox", { name: "region" }), { target: { value: "ap-south-1" } });

    fireEvent.click(templateRow("dns"));

    await screen.findByRole("heading", { level: 2, name: "dns" });
    expect(await screen.findByRole("textbox", { name: "region" })).toHaveValue("us-east-1");
  });

  // @openspec ui/stack-page#something-you-typed-and-didnt-send
  it("leaves Auto apply unticked there, ticked on the template before", async () => {
    renderTwoTemplates("/stacks/stack-1/templates/st-1/runs");
    fireEvent.click(await screen.findByRole("checkbox", { name: "Auto apply" }));

    fireEvent.click(templateRow("dns"));

    await screen.findByRole("heading", { level: 2, name: "dns" });
    expect(await screen.findByRole("checkbox", { name: "Auto apply" })).not.toBeChecked();
  });

  // @openspec ui/stack-page#going-back
  it("comes back to the template before on Back", async () => {
    renderTwoTemplates("/stacks/stack-1/settings");
    await templateList();
    fireEvent.click(templateRow("network"));
    fireEvent.click(templateRow("dns"));

    fireEvent.click(screen.getByRole("button", { name: "Back" }));

    expect(await screen.findByRole("heading", { level: 2, name: "network" })).toBeInTheDocument();
  });
});

// What last happened to each template, in its rail row, as time since: the
// clock is four days after AT. Only Date is fake, so the fetch stubs and the
// tooltip keep real timers.
describe("StackPage: what last happened", () => {
  // Saturday 14 March 2026, 05:21 UTC; the tests run in UTC.
  const AT = "2026-03-14T05:21:00Z";
  const applied = buildStackTemplate({ id: "st-1", workspace_name: "network", live_state: "matches", last_applied_at: AT });

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T05:21:00Z"));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  // @openspec ui/stack-page#a-template-that-was-applied
  // @openspec ui/stack-page#a-run-that-found-nothing-to-change
  it("dates a template's last apply in its row", async () => {
    routesWith(stackRead([applied]));
    renderStackPage();

    await templateList();

    expect(templateRow("network")).toHaveTextContent("Applied 4 days ago");
  });

  // @openspec ui/stack-page#a-plan-that-waits
  it("dates a waiting plan in its row", async () => {
    routesWith(stackRead([network, { ...dnsWaiting, pending_plan_at: AT }]));
    renderStackPage();

    await templateList();

    expect(templateRow("dns")).toHaveTextContent("Planned 4 days ago");
  });

  it("says Planned alone when the waiting plan's time is unknown", async () => {
    routesWith(stackRead([network, { ...dnsWaiting, pending_plan_at: undefined }]));
    renderStackPage();

    await templateList();

    expect(within(templateRow("dns")).getByText("Planned")).toBeInTheDocument();
  });

  // @openspec ui/stack-page#a-plan-an-apply-or-a-destroy-that-failed
  it("dates a failed run in its row, over the last apply", async () => {
    const dnsApplied = buildStackTemplate({ id: "st-2", workspace_name: "dns", live_state: "matches", last_applied_at: "2026-01-02T00:00:00Z" });
    routesWith(stackRead([network, dnsApplied]), [buildAttention("run_failed", { stack_template: dnsNamed, at: AT })]);
    renderStackPage();

    await templateList();

    // The attention list arrives after the stack: wait for its time.
    await within(templateRow("dns")).findByText("4 days ago");
    expect(templateRow("dns")).toHaveTextContent("Failed 4 days ago");
  });

  // @openspec ui/stack-page#a-plan-an-apply-or-a-destroy-that-failed
  it("dates a destroy that failed in its row, over the last apply", async () => {
    const dnsFailed = buildStackTemplate({ id: "st-2", workspace_name: "dns", lifecycle: "failed", live_state: "matches", last_applied_at: "2026-01-02T00:00:00Z" });
    routesWith(stackRead([network, dnsFailed]), [buildAttention("destroy_failed", { stack_template: dnsNamed, at: AT })]);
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

  // @openspec ui/stack-page#a-template-being-destroyed
  it("says destroying while a destroy runs, rather than when the apply it is undoing was", async () => {
    routesWith(stackRead([{ ...applied, lifecycle: "destroying", active_run: buildRun({ operation: "destroy", status: "running" }) }]));
    renderStackPage();

    await templateList();

    expect(templateRow("network")).toHaveTextContent("destroying");
    expect(templateRow("network")).not.toHaveTextContent(/Applied|Planned|Failed/);
  });

  // @openspec ui/stack-page#a-run-that-is-going
  it("says planning while a run plans, rather than when it was applied", async () => {
    routesWith(stackRead([{ ...applied, active_run: buildRun({ operation: "plan", status: "running" }) }]));
    renderStackPage();

    await templateList();

    expect(templateRow("network")).toHaveTextContent("planning");
    expect(templateRow("network")).not.toHaveTextContent("Applied");
  });

  // @openspec ui/stack-page#the-first-apply-is-going
  it("says applying while the first apply runs, rather than Never applied", async () => {
    routesWith(stackRead([{ ...network, active_run: buildRun({ operation: "apply", status: "running", auto_approve: true }) }]));
    renderStackPage();

    await templateList();

    expect(templateRow("network")).toHaveAccessibleName(/applying/);
    expect(templateRow("network")).not.toHaveTextContent("Never applied");
  });

  // @openspec ui/stack-page#a-run-that-hasnt-begun
  it.each(["queued", "approved"] as const)("says %s for a run that is", async (status) => {
    routesWith(stackRead([{ ...applied, active_run: buildRun({ operation: "apply", status }) }]));
    renderStackPage();

    await templateList();

    expect(templateRow("network")).toHaveTextContent(status);
  });

  it("keeps the mark of a failed destroy while a new one is planned", async () => {
    routesWith(stackRead([{ ...applied, lifecycle: "failed", active_run: buildRun({ operation: "destroy", status: "running" }) }]));
    renderStackPage();

    await templateList();

    expect(templateRow("network")).toHaveTextContent("planning");
    expect(within(templateRow("network")).getByText("destroy failed")).toBeInTheDocument();
  });

  // @openspec ui/stack-page#a-template-nobody-has-applied
  it("says Never applied for a template nobody has applied", async () => {
    routesWith(stackRead([network]));
    renderStackPage();

    await templateList();

    expect(templateRow("network")).toHaveTextContent("Never applied");
  });

  // The runs are read again on their own while one moves (queries.test.tsx);
  // here the read is asked for, and the stack is as that run left it.
  // @openspec ui/stack-page#the-open-template-is-applied
  it("dates the open template's apply once its run ends, without a reload", async () => {
    let ended = false;
    stubRoutes({
      [STACK]: () => stackRead([ended ? applied : { ...network, active_run: buildRun({ operation: "apply", status: "running" }) }]),
      [ATTENTION]: page([]),
      "/v1/tenants/tenant-1/stack-templates/st-1/runs": () => page([buildRun({ operation: "apply", status: ended ? "completed" : "running" })])
    });
    const { queryClient } = renderStackPage();
    await screen.findAllByText("planning");

    ended = true;
    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.templateRuns("tenant-1", "st-1") }));

    await within(templateRow("network")).findByText("4 days ago");
    expect(templateRow("network")).toHaveTextContent("Applied 4 days ago");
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

describe("StackPage: as runs start, move and end", () => {
  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  const dnsApplying = { ...dns, active_run: buildRun({ stack_template_id: "st-2", operation: "apply", auto_approve: true, status: "running" }) };

  /** The page with network open, as the server's answers change under it. */
  async function pageOver(stack: Response, runs: TemplateRun[] = [], attention: AttentionItem[] = []) {
    const answers = { stack: async () => stack.clone(), attention: async () => page(attention), runs };
    stubRoutes({
      [STACK]: () => answers.stack(),
      [ATTENTION]: () => answers.attention(),
      "/v1/tenants/tenant-1/stack-templates/st-1/runs": () => page(answers.runs)
    });
    const { queryClient } = renderStackPage();
    await templateList();
    return { answers, queryClient };
  }

  /** What the open template's header says of its state. */
  function header() {
    return screen.getByRole("heading", { level: 2 }).parentElement;
  }

  const planned = { add: 1, change: 0, destroy: 0 };
  const waiting = buildRun({ operation: "apply", status: "waiting_approval", plan_summary: planned });

  // While another template runs, the stack is read far more often than the
  // open template's runs, which were all settled.
  it.each<[string, TemplateRun | null, TemplateRun, string]>([
    ["starts a run on", null, buildRun({ operation: "plan", status: "running" }), "planning"],
    ["approves the plan of", waiting, { ...waiting, status: "running" }, "applying"],
    ["discards the plan of", waiting, { ...waiting, status: "canceled" }, "discarded"]
  ])("keeps the runs in step with the header when someone else %s the open template", async (_, before, after, word) => {
    const { answers } = await pageOver(stackRead([{ ...network, active_run: before }, dnsApplying]), before ? [before] : []);
    const unfinished = after.status === "canceled" ? null : after;
    answers.stack = async () => stackRead([{ ...network, active_run: unfinished }, dnsApplying]);
    answers.runs = [after];

    await act(() => vi.advanceTimersByTimeAsync(1600));

    expect(within(screen.getByRole("table")).getByText(word)).toBeInTheDocument();
    expect(header()).toHaveTextContent(unfinished ? word : "not applied");
  });

  // What needs attention drops the failure as soon as a new run starts.
  it("goes from a failed first apply to the run that tries it again, with no not applied between", async () => {
    const failed = buildRun({ id: "run-1", operation: "apply", status: "failed", plan_summary: planned });
    const again = buildRun({ id: "run-2", run_number: 2, operation: "apply", status: "queued" });
    const { answers, queryClient } = await pageOver(stackRead([network]), [failed], [buildAttention("run_failed", { run: failed })]);
    await within(header()!).findByText("apply failed");
    let stackSaysSo = () => {};
    answers.stack = () => new Promise((resolve) => (stackSaysSo = () => resolve(stackRead([{ ...network, active_run: again }]))));
    answers.attention = async () => page<AttentionItem>([]);
    answers.runs = [again, failed];

    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.templateRuns("tenant-1", "st-1") }));
    await act(() => vi.advanceTimersByTimeAsync(100));
    const between = header()?.textContent;
    stackSaysSo();
    await within(header()!).findByText("queued");

    expect(between).toContain("apply failed");
  });

  /** dns as it is once, and then, ms later, as it is after. */
  async function onceThen(once: StackTemplate, after: StackTemplate, ms: number) {
    const { answers } = await pageOver(stackRead([network, once]));
    answers.stack = async () => stackRead([network, after]);
    await act(() => vi.advanceTimersByTimeAsync(ms));
  }

  // @openspec ui/stack-page#a-plan-starts-to-wait-on-another-template
  it("marks a plan that starts waiting on it within 30 seconds, without a reload", async () => {
    await onceThen(dns, dnsWaiting, 30_000);

    expect(within(templateRow("dns")).getByText("plan to approve")).toBeInTheDocument();
  });

  // @openspec ui/stack-page#a-run-someone-else-starts
  it("says planning within 30 seconds of someone else starting a run on it", async () => {
    await onceThen(dns, { ...dns, active_run: buildRun({ stack_template_id: "st-2", operation: "plan", status: "running" }) }, 30_000);

    expect(templateRow("dns")).toHaveTextContent("planning");
  });

  // @openspec ui/stack-page#an-apply-ends-on-another-template
  it("says it was applied once an apply of it ends, without a reload", async () => {
    await onceThen(dnsApplying, { ...dns, active_run: null, live_state: "matches", last_applied_at: "2026-03-14T05:21:00Z" }, 1500);

    expect(templateRow("dns")).toHaveTextContent("Applied");
  });

  // The stack says that the run is over one request before the attention list
  // says that it failed.
  // @openspec ui/stack-page#a-run-on-another-template-fails
  it("goes from applying to failed when its first apply fails, with no Never applied between", async () => {
    const { answers } = await pageOver(stackRead([network, dnsApplying]));
    let attentionSaysSo = () => {};
    answers.stack = async () => stackRead([network, { ...dns, active_run: null }]);
    answers.attention = () =>
      new Promise((resolve) => {
        const failed = buildRun({ operation: "apply", auto_approve: true, status: "failed" });
        attentionSaysSo = () => resolve(page([buildAttention("run_failed", { stack_template: dnsNamed, run: failed, at: "2026-03-14T05:21:00Z" })]));
      });

    await act(() => vi.advanceTimersByTimeAsync(1500));
    const between = templateRow("dns").textContent;
    attentionSaysSo();
    await within(templateRow("dns")).findByText("apply failed");

    expect(between).toContain("applying");
    expect(templateRow("dns")).toHaveTextContent("Failed");
  });

  it("stays as it was when the stack can't be read again", async () => {
    const { answers } = await pageOver(stackRead([network, dnsApplying]));
    answers.stack = async () => problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500);
    await act(() => vi.advanceTimersByTimeAsync(1500));

    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Payments");
    expect(templateRow("dns")).toHaveTextContent("applying");
  });
});
