import { QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { RouterProvider } from "react-router";
import { describe, expect, it } from "vitest";
import { buildMe, buildStackTemplate, buildStackView, viewer } from "../test/builders";
import { inTurn, json, noContent, problem, stubRoutes } from "../test/fetch";
import { testQueryClient } from "../test/render";
import { router } from "./router";

const emptyPage = () => json({ items: [], next_cursor: null });

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";
const TEMPLATES = "/v1/tenants/tenant-1/templates";

// The app at url, signed in as me, against a server with no stacks but what
// more answers.
async function openApp(url: string, me = buildMe(), more: Record<string, Response | (() => Response)> = {}) {
  const requests = stubRoutes({
    "/v1/me": json(me),
    "/v1/version": json({ version: "v0.6.0" }),
    "/v1/tenants/tenant-1/stacks": emptyPage(),
    "/v1/tenants/tenant-1/attention": emptyPage(),
    "/v1/tenants/tenant-1/templates": emptyPage(),
    ...more
  });
  await act(() => router.navigate(url));
  render(
    <QueryClientProvider client={testQueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  );
  return requests;
}

describe("router", () => {
  it("sends the root to the stacks", async () => {
    await openApp("/");

    expect(await screen.findByRole("link", { name: "Stacks", current: "page" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/stacks");
  });

  it("says not found for a path it doesn't know", async () => {
    await openApp("/nowhere");

    expect(await screen.findByRole("heading", { name: "Page not found" })).toBeInTheDocument();
  });

  it("shows sign-in to someone without a session", async () => {
    await openApp("/signin", undefined, { "/v1/me": problem({ type: "about:blank", title: "Unauthorized", status: 401 }, 401) });

    expect(await screen.findByRole("button", { name: "Sign in" })).toBeInTheDocument();
  });

  it("takes someone already signed in from sign-in to the stacks", async () => {
    await openApp("/signin");

    expect(await screen.findByRole("link", { name: "Stacks", current: "page" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Sign in" })).not.toBeInTheDocument();
  });

  it("takes someone already signed in from sign-in to the page they were headed for", async () => {
    await openApp("/signin?return_to=%2Ftemplates", viewer);

    expect(await screen.findByRole("link", { name: "Templates", current: "page" })).toBeInTheDocument();
  });

  it("leaves no sign-in page to go back to", async () => {
    await openApp("/nowhere");
    await act(() => router.navigate("/signin"));
    await screen.findByRole("link", { name: "Stacks", current: "page" });

    await act(() => router.navigate(-1));

    expect(await screen.findByRole("heading", { name: "Page not found" })).toBeInTheDocument();
  });

  it("refuses New stack to someone who may not create stacks", async () => {
    await openApp("/stacks/new");

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  it("refuses platform access to someone who doesn't manage it", async () => {
    await openApp("/access");

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  // A stack's own sections are drawn in its page, beside its templates.
  it("draws a stack's Environment beside its templates", async () => {
    await openApp("/stacks/stack-1/environment", buildMe(), {
      [STACK]: json(buildStackView({ can_manage_access: true }, [buildStackTemplate({ id: "st-1", workspace_name: "network" })])),
      [`${STACK}/credentials`]: emptyPage()
    });

    await screen.findByRole("heading", { level: 2, name: "Environment" });

    expect(screen.getByRole("list", { name: "Templates" })).toBeInTheDocument();
  });

  it("refuses a stack's Environment to someone who doesn't manage its access", async () => {
    await openApp("/stacks/stack-1/environment", buildMe(), { [STACK]: json(buildStackView()) });

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  it("refuses a stack's Settings to someone who doesn't manage its access", async () => {
    await openApp("/stacks/stack-1/settings", buildMe(), { [STACK]: json(buildStackView()) });

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  it("refuses a stack's Access to someone who doesn't manage it", async () => {
    await openApp("/stacks/stack-1/access", buildMe(), { [STACK]: json(buildStackView()) });

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  it("lands on the stacks, saying which is gone, once a stack is deleted from its Settings", async () => {
    await openApp("/stacks/stack-1/settings", viewer, {
      [STACK]: json(buildStackView({ can_manage_access: true })),
      [`DELETE ${STACK}`]: noContent()
    });
    fireEvent.click(await screen.findByRole("button", { name: "Delete" }));

    fireEvent.click(within(screen.getByRole("group", { name: "Confirm" })).getByRole("button", { name: "Delete stack" }));

    expect(await screen.findByText("Deleted Payments.")).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "No stacks yet" })).toBeInTheDocument();
  });

  it("drops the Templates link once someone deletes the only stack that gave it", async () => {
    await openApp("/stacks/stack-1/settings", viewer, {
      "/v1/me": inTurn(json(viewer), json(buildMe())),
      [STACK]: json(buildStackView({ can_manage_access: true })),
      [`DELETE ${STACK}`]: noContent()
    });
    await screen.findByRole("link", { name: "Templates" });
    fireEvent.click(await screen.findByRole("button", { name: "Delete" }));

    fireEvent.click(within(screen.getByRole("group", { name: "Confirm" })).getByRole("button", { name: "Delete stack" }));

    await screen.findByText("Deleted Payments.");
    await waitFor(() => expect(screen.queryByRole("link", { name: "Templates" })).not.toBeInTheDocument());
  });

  it("says what is gone above the page for no access, once someone deletes the only stack they had a role on", async () => {
    await openApp("/stacks/stack-1/settings", viewer, {
      "/v1/me": inTurn(json(viewer), json(buildMe())),
      [STACK]: json(buildStackView({ can_manage_access: true })),
      [`DELETE ${STACK}`]: noContent()
    });
    fireEvent.click(await screen.findByRole("button", { name: "Delete" }));

    fireEvent.click(within(screen.getByRole("group", { name: "Confirm" })).getByRole("button", { name: "Delete stack" }));

    expect(await screen.findByRole("heading", { name: "You don't have access to any stacks" })).toBeInTheDocument();
    expect(screen.getByText("Deleted Payments.")).toBeInTheDocument();
  });

  // What someone may do is read once per tab, and these lose it after.
  it.each([
    ["a platform viewer", viewer],
    ["a platform admin", buildMe({ global_capabilities: { can_create_stack: true, can_manage_templates: true, can_read_templates: true, can_manage_platform_access: true } })]
  ])("tells %s whose role is gone that they have no access, without a reload", async (_, me) => {
    await openApp("/templates", me, { "/v1/me": inTurn(json(me), json(buildMe())) });

    fireEvent.click(await screen.findByRole("link", { name: "Stacks" }));

    expect(await screen.findByRole("heading", { name: "You don't have access to any stacks" })).toBeInTheDocument();
  });

  it("drops the page for no access once someone has a role, when they come back to the stacks", async () => {
    await openApp("/stacks", buildMe(), { "/v1/me": inTurn(json(buildMe()), json(buildMe()), json(viewer)) });
    await screen.findByRole("heading", { name: "You don't have access to any stacks" });
    await act(() => router.navigate("/nowhere"));

    await act(() => router.navigate("/stacks"));

    expect(await screen.findByRole("heading", { name: "No stacks yet" })).toBeInTheDocument();
  });

  it("shows the templates to someone who may read them", async () => {
    await openApp("/templates", viewer);

    expect(await screen.findByRole("heading", { name: "No templates yet" })).toBeInTheDocument();
  });

  it.each(["/templates", "/templates/new", "/templates/tpl-1/variables"])("refuses %s to someone who may not read templates, without asking for them", async (url) => {
    const requests = await openApp(url);

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
    expect(requests.map((request) => request.url).filter((asked) => asked.startsWith(TEMPLATES))).toEqual([]);
  });

  it("refuses Register template to someone who may only read templates", async () => {
    await openApp("/templates/new", viewer);

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  it("sends an old template link to its Variables tab", async () => {
    await openApp("/templates/tpl-1", viewer);

    await screen.findByRole("link", { name: "Templates", current: "page" });
    expect(router.state.location.pathname).toBe("/templates/tpl-1/variables");
  });
});
