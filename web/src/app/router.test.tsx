import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { admin, buildMe, buildStackTemplate, buildStackView, editor, viewer } from "../test/builders";
import { inTurn, json, noContent, page, problem } from "../test/fetch";
import { openApp, STACK, TEMPLATES } from "./appTesting";
import { router } from "./router";

describe("router", () => {
  // @openspec ui/every-page#the-bare-address
  // @openspec ui/sign-in#no-page-asked-for
  it("sends the root to the stacks", async () => {
    await openApp("/");

    expect(await screen.findByRole("link", { name: "Stacks", current: "page" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/stacks");
  });

  // @openspec ui/every-page#an-address-that-isnt-a-page
  it("says not found for a path it doesn't know", async () => {
    await openApp("/nowhere");

    expect(await screen.findByRole("heading", { name: "Page not found" })).toBeInTheDocument();
  });

  it("shows sign-in to someone without a session", async () => {
    await openApp("/signin", undefined, { "/v1/me": problem({ type: "about:blank", title: "Unauthorized", status: 401 }, 401) });

    expect(await screen.findByRole("button", { name: "Sign in" })).toBeInTheDocument();
  });

  // @openspec ui/sign-in#already-signed-in
  it("takes someone already signed in from sign-in to the stacks", async () => {
    await openApp("/signin");

    expect(await screen.findByRole("link", { name: "Stacks", current: "page" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Sign in" })).not.toBeInTheDocument();
  });

  // @openspec ui/sign-in#already-signed-in
  it("takes someone already signed in from sign-in to the page they were headed for", async () => {
    await openApp("/signin?return_to=%2Ftemplates", viewer);

    expect(await screen.findByRole("link", { name: "Templates", current: "page" })).toBeInTheDocument();
  });

  // @openspec ui/sign-in#already-signed-in
  it("leaves no sign-in page to go back to", async () => {
    await openApp("/nowhere");
    await act(() => router.navigate("/signin"));
    await screen.findByRole("link", { name: "Stacks", current: "page" });

    await act(() => router.navigate(-1));

    expect(await screen.findByRole("heading", { name: "Page not found" })).toBeInTheDocument();
  });

  // A stack's own sections are drawn in its page, beside its templates.
  it("draws a stack's Environment beside its templates", async () => {
    await openApp("/stacks/stack-1/environment", buildMe(), {
      [STACK]: json(buildStackView({ can_manage_access: true }, [buildStackTemplate({ id: "st-1", workspace_name: "network" })])),
      [`${STACK}/credentials`]: page([])
    });

    await screen.findByRole("heading", { level: 2, name: "Environment" });

    expect(screen.getByRole("list", { name: "Templates" })).toBeInTheDocument();
  });

  // @openspec ui/every-page#after-a-delete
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
  // @openspec ui/stacks#someone-who-loses-their-last-role
  it.each([
    ["a platform viewer", viewer],
    ["a platform admin", admin]
  ])("tells %s whose role is gone that they have no access, without a reload", async (_, me) => {
    await openApp("/templates", me, { "/v1/me": inTurn(json(me), json(buildMe())) });

    fireEvent.click(await screen.findByRole("link", { name: "Stacks" }));

    expect(await screen.findByRole("heading", { name: "You don't have access to any stacks" })).toBeInTheDocument();
  });

  // @openspec ui/stacks#someone-given-their-first-role
  it("drops the page for no access once someone has a role, when they come back to the stacks", async () => {
    await openApp("/stacks", buildMe(), { "/v1/me": inTurn(json(buildMe()), json(buildMe()), json(viewer)) });
    await screen.findByRole("heading", { name: "You don't have access to any stacks" });
    await act(() => router.navigate("/nowhere"));

    await act(() => router.navigate("/stacks"));

    expect(await screen.findByRole("heading", { name: "No stacks yet" })).toBeInTheDocument();
  });

  // What a viewer may not do on a stack, by the address of the page for it.
  // @openspec ui/every-page#a-page-your-role-doesnt-open
  it.each(["templates/new", "templates/st-1/change-revision"])("refuses a stack's %s to its viewer", async (section) => {
    await openApp(`/stacks/stack-1/${section}`, viewer, { [STACK]: json(buildStackView({}, [buildStackTemplate()])) });

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  // Tried by someone one role short of the page, so anyone with less is
  // refused too.
  const platformPages = [
    ["Create stack", "a platform viewer", "/stacks/new", viewer],
    ["Access", "a platform editor", "/access", editor]
  ] as const;

  // @openspec ui/every-page#a-page-your-role-doesnt-open
  it.each(platformPages)("refuses %s to %s", async (_, __, url, me) => {
    await openApp(url, me);

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-page-your-role-doesnt-open
  it.each(["environment", "access", "settings", "templates/st-1/environment"])("refuses a stack's %s to its approver", async (section) => {
    await openApp(`/stacks/stack-1/${section}`, viewer, { [STACK]: json(buildStackView({ can_operate: true, can_approve: true }, [buildStackTemplate()])) });

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  it("shows the templates to someone who may read them", async () => {
    await openApp("/templates", viewer);

    expect(await screen.findByRole("heading", { name: "No templates yet" })).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-page-your-role-doesnt-open
  it.each(["/templates", "/templates/new", "/templates/tpl-1/variables"])("refuses %s to someone who may not read templates, without asking for them", async (url) => {
    const requests = await openApp(url);

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
    expect(requests.map((request) => request.url).filter((asked) => asked.startsWith(TEMPLATES))).toEqual([]);
  });

  // @openspec ui/every-page#a-page-your-role-doesnt-open
  it("refuses Register template to someone who may only read templates", async () => {
    await openApp("/templates/new", viewer);

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  it("sends an old template link to its Variables tab", async () => {
    await openApp("/templates/tpl-1", viewer);

    await screen.findByRole("link", { name: "Templates", current: "page" });
    expect(router.state.location.pathname).toBe("/templates/tpl-1/variables");
  });

  // @openspec ui/every-page#logging-out
  it("logs out through the server from any page's top bar", async () => {
    const submit = vi.spyOn(HTMLFormElement.prototype, "submit").mockImplementation(() => {});
    await openApp("/templates", viewer);

    fireEvent.click(await screen.findByRole("button", { name: "Log out" }));

    expect(submit.mock.contexts).toEqual([expect.objectContaining({ method: "post", action: `${window.location.origin}/v1/auth/logout` })]);
  });
});
