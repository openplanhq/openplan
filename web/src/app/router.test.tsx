import { QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { RouterProvider } from "react-router";
import { describe, expect, it } from "vitest";
import { buildMe, buildStackTemplate, buildStackView } from "../test/builders";
import { inTurn, json, noContent, stubRoutes } from "../test/fetch";
import { testQueryClient } from "../test/render";
import { router } from "./router";

const emptyPage = () => json({ items: [], next_cursor: null });

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";
const TEMPLATES = "/v1/tenants/tenant-1/templates";

/** Holds a role on some stack, which is all it takes to read templates. */
const stackViewer = buildMe({ global_capabilities: { can_create_stack: false, can_manage_templates: false, can_read_templates: true, can_manage_platform_access: false } });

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

  it("shows sign-in without asking for a session", async () => {
    const requests = await openApp("/signin");

    expect(await screen.findByRole("button", { name: "Sign in" })).toBeInTheDocument();
    expect(requests).toEqual([]);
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
    await openApp("/stacks/stack-1/settings", buildMe(), {
      [STACK]: json(buildStackView({ can_manage_access: true })),
      [`DELETE ${STACK}`]: noContent()
    });
    fireEvent.click(await screen.findByRole("button", { name: "Delete" }));

    fireEvent.click(within(screen.getByRole("group", { name: "Confirm" })).getByRole("button", { name: "Delete stack" }));

    expect(await screen.findByText("Deleted Payments.")).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "No stacks yet" })).toBeInTheDocument();
  });

  it("drops the Templates link once someone deletes the only stack that gave it", async () => {
    await openApp("/stacks/stack-1/settings", stackViewer, {
      "/v1/me": inTurn(json(stackViewer), json(buildMe())),
      [STACK]: json(buildStackView({ can_manage_access: true })),
      [`DELETE ${STACK}`]: noContent()
    });
    await screen.findByRole("link", { name: "Templates" });
    fireEvent.click(await screen.findByRole("button", { name: "Delete" }));

    fireEvent.click(within(screen.getByRole("group", { name: "Confirm" })).getByRole("button", { name: "Delete stack" }));

    await screen.findByText("Deleted Payments.");
    await waitFor(() => expect(screen.queryByRole("link", { name: "Templates" })).not.toBeInTheDocument());
  });

  it("shows the templates to someone who may read them", async () => {
    await openApp("/templates", stackViewer);

    expect(await screen.findByRole("heading", { name: "No templates yet" })).toBeInTheDocument();
  });

  it.each(["/templates", "/templates/new", "/templates/tpl-1/variables"])("refuses %s to someone who may not read templates, without asking for them", async (url) => {
    const requests = await openApp(url);

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
    expect(requests.map((request) => request.url).filter((asked) => asked.startsWith(TEMPLATES))).toEqual([]);
  });

  it("refuses Register template to someone who may only read templates", async () => {
    await openApp("/templates/new", stackViewer);

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  it("sends an old template link to its Variables tab", async () => {
    await openApp("/templates/tpl-1", stackViewer);

    await screen.findByRole("link", { name: "Templates", current: "page" });
    expect(router.state.location.pathname).toBe("/templates/tpl-1/variables");
  });
});
