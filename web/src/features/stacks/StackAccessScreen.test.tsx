import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { describe, expect, it } from "vitest";
import type { GrantView } from "../../api/types";
import RequireCapability from "../../auth/RequireCapability";
import SessionProvider from "../../auth/SessionProvider";
import { buildMe, buildStackView } from "../../test/builders";
import { inTurn, json, noContent, problem, stubRoutes } from "../../test/fetch";
import { renderPage } from "../../test/render";
import StackAccessScreen from "./StackAccessScreen";

const ME = "/v1/me";
const STACK = "/v1/tenants/tenant-1/stacks/stack-1";
const GRANTS = `${STACK}/grants`;
const SEARCH = "/v1/tenants/tenant-1/users/search";

function grant(user_sub: string, display_name: string, role: string): GrantView {
  return { user_sub, display_name, role, email: "" };
}

// The person signed in is user-1, Ada (buildMe).
const adaOwner = grant("user-1", "Ada", "owner");
const graceOwner = grant("user-2", "Grace", "owner");
const linusViewer = grant("user-3", "Linus", "viewer");

const page = <T,>(items: T[]) => json({ items, next_cursor: null });
const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500);

type Answer = Response | (() => Response | Promise<Response>);

/** The stack Payments, its grants, and whatever else a test answers. */
function routesWith(grants: Answer, more: Record<string, Answer> = {}) {
  return stubRoutes({ [STACK]: json(buildStackView({ can_manage_access: true })), [GRANTS]: grants, ...more });
}

function renderAccess() {
  return renderPage(<StackAccessScreen />, { url: "/stacks/stack-1/access", path: "/stacks/:stackId/access" });
}

function grantList() {
  return screen.findByRole("list", { name: "People with access to Payments" });
}

/** Opens the role select named label and chooses role in it. */
async function chooseRole(label: string, role: string) {
  const user = userEvent.setup();
  await user.click(await screen.findByRole("combobox", { name: label }));
  await user.click(await screen.findByRole("option", { name: new RegExp(`^${role}`) }));
}

// The server's refusal to leave the stack without an owner.
const lastOwner = () =>
  problem(
    {
      type: "https://openplan.run/problems/last-owner",
      title: "The stack needs an owner",
      status: 409,
      detail: "This is the stack's last owner. Make someone else owner first."
    },
    409
  );

describe("StackAccessScreen", () => {
  // The stack's page draws it in its panel, under the stack's own h1.
  it("titles its panel Access", async () => {
    routesWith(page([adaOwner]));

    renderAccess();

    expect(await screen.findByRole("heading", { level: 2 })).toHaveTextContent("Access");
  });

  // @openspec ui/every-page#still-loading
  it("says it is loading who has access, rather than that no one has, until the grants arrive", () => {
    routesWith(() => new Promise<Response>(() => {}));

    renderAccess();

    expect(screen.getByText("Loading who has access…")).toBeInTheDocument();
    expect(screen.queryByText(/^No one has/)).not.toBeInTheDocument();
  });

  // @openspec ui/access#on-a-stack
  // @openspec ui/access#the-order-of-the-list
  // @openspec ui/access#which-one-is-you
  it("lists the people with access to the stack, by role, highest first", async () => {
    // By name, Barbara would come before Grace.
    routesWith(page([linusViewer, grant("user-4", "Barbara", "operator"), grant("user-2", "Grace", "approver"), adaOwner]));
    renderAccess();

    const list = await grantList();

    expect(within(list).getAllByRole("listitem").map((row) => row.textContent)).toEqual([
      expect.stringMatching(/^Ada \(you\).*owner$/),
      expect.stringMatching(/^Grace.*approver$/),
      expect.stringMatching(/^Barbara.*operator$/),
      expect.stringMatching(/^Linus.*viewer$/)
    ]);
  });

  // @openspec ui/access#a-stack-nobody-has-a-role-on
  it("says when no one has access to the stack", async () => {
    routesWith(page([]));

    renderAccess();

    expect(await screen.findByText("No one has access to Payments yet")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-list-that-cant-be-loaded
  it("says, naming the stack, when who has access fails to load, rather than that no one has it", async () => {
    routesWith(serverError());

    renderAccess();

    expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong while loading who has access to Payments.");
    expect(screen.queryByText(/^No one has/)).not.toBeInTheDocument();
  });

  // @openspec ui/every-page#a-list-that-cant-be-loaded
  it("loads who has access again on Retry", async () => {
    routesWith(inTurn(serverError(), page([linusViewer])));
    renderAccess();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await grantList()).toBeInTheDocument();
  });

  it("says the person is not permitted when the server refuses the grants", async () => {
    routesWith(problem({ type: "about:blank", title: "Forbidden", status: 403 }, 403));

    renderAccess();

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  // @openspec ui/access#the-only-owner-or-the-only-admin
  it("does not offer to remove the stack's only owner", async () => {
    routesWith(page([adaOwner, linusViewer]));
    renderAccess();

    await grantList();

    expect(screen.getByRole("button", { name: "Remove your access" })).toBeDisabled();
  });

  // @openspec ui/access#more-than-one-owner-or-admin
  it("offers to remove an owner when the stack has another", async () => {
    routesWith(page([adaOwner, graceOwner]));
    renderAccess();

    await grantList();

    expect(screen.getByRole("button", { name: "Remove Grace’s access" })).toBeEnabled();
  });

  // @openspec ui/every-page#changing-or-removing-access
  // @openspec ui/access#taking-someones-role-away
  it("removes a person's grant on the stack", async () => {
    const requests = routesWith(page([adaOwner, linusViewer]), { [`${GRANTS}/user-3`]: noContent() });
    renderAccess();

    fireEvent.click(await screen.findByRole("button", { name: "Remove Linus’s access" }));

    await waitFor(() => expect(requests.map((request) => `${request.method} ${request.url}`)).toContain(`DELETE ${GRANTS}/user-3`));
  });

  // @openspec ui/every-page#changing-or-removing-access
  it("reads the stack again after you remove your own access", async () => {
    const requests = routesWith(page([adaOwner, graceOwner]), { [`${GRANTS}/user-1`]: noContent() });
    renderAccess();

    fireEvent.click(await screen.findByRole("button", { name: "Remove your access" }));

    // Once on load, once more so a page you may no longer see turns into its refusal.
    await waitFor(() => expect(requests.filter((request) => request.url === STACK)).toHaveLength(2));
  });

  // A role on a stack is what lets someone without a platform role read
  // templates, so the header may owe them one link fewer.
  it("reads what you may do platform-wide again after you remove your own access", async () => {
    const requests = routesWith(page([adaOwner, graceOwner]), { [ME]: json(buildMe()), [`${GRANTS}/user-1`]: noContent() });
    renderPage(
      <Routes>
        <Route element={<SessionProvider />}>
          <Route path="/stacks/:stackId/access" element={<StackAccessScreen />} />
        </Route>
      </Routes>,
      { url: "/stacks/stack-1/access", me: null }
    );

    fireEvent.click(await screen.findByRole("button", { name: "Remove your access" }));

    await waitFor(() => expect(requests.filter((request) => request.url === ME)).toHaveLength(2));
  });

  it("searches for people who can be granted a role on this stack", async () => {
    const requests = routesWith(page([adaOwner]), { [SEARCH]: page([]) });
    renderAccess();
    await grantList();

    fireEvent.change(screen.getByRole("combobox", { name: "Search people" }), { target: { value: "li" } });

    await waitFor(() => expect(requests.map((request) => request.url)).toContain(`${SEARCH}?q=li&limit=20&stack_id=stack-1`));
  });

  // @openspec ui/access#giving-someone-a-role
  it("grants a person found by the search the lowest role on the stack", async () => {
    const requests = routesWith(page([adaOwner]), {
      [SEARCH]: page([{ sub: "user-3", display_name: "Linus", email: "linus@example.com" }]),
      [`${GRANTS}/user-3`]: json(linusViewer)
    });
    renderAccess();
    await grantList();
    const search = screen.getByRole("combobox", { name: "Search people" });
    fireEvent.focus(search);
    fireEvent.change(search, { target: { value: "li" } });
    fireEvent.click(await screen.findByRole("option", { name: /Linus/ }));

    fireEvent.click(screen.getByRole("button", { name: "Grant access" }));

    // viewer is the lowest of the stack's roles, and the one a new person starts on.
    await waitFor(() => expect(requests.find((request) => request.method === "PUT")).toMatchObject({ url: `${GRANTS}/user-3`, body: { role: "viewer" } }));
  });

  // @openspec ui/access#the-only-owner-or-the-only-admin
  it("does not offer to change the role of the stack's only owner", async () => {
    routesWith(page([adaOwner, linusViewer]));
    renderAccess();

    await grantList();

    expect(screen.getByRole("combobox", { name: "Your role: owner" })).toBeDisabled();
  });

  // @openspec ui/access#down-to-the-last-one
  it("stops offering to remove the remaining owner once the other is removed", async () => {
    routesWith(inTurn(page([adaOwner, graceOwner]), page([adaOwner])), { [`${GRANTS}/user-2`]: noContent() });
    renderAccess();

    fireEvent.click(await screen.findByRole("button", { name: "Remove Grace’s access" }));

    await waitFor(() => expect(screen.getByRole("button", { name: "Remove your access" })).toBeDisabled());
  });

  // @openspec ui/access#someone-else-was-quicker
  it("says on the owner's row why the server would not demote the stack's last owner", async () => {
    // Two owners on screen, but the server knows of only one: someone removed the other meanwhile.
    routesWith(page([adaOwner, graceOwner, linusViewer]), { [`${GRANTS}/user-2`]: lastOwner() });
    renderAccess();

    await chooseRole("Grace’s role: owner", "approver");

    const graceRow = within(await grantList()).getByText("Grace").closest("li") as HTMLElement;
    expect(await within(graceRow).findByRole("alert")).toHaveTextContent("This is the stack's last owner. Make someone else owner first.");
  });

  // @openspec ui/access#someone-else-was-quicker
  it("reads the list again after that refusal, so it no longer shows the other owner", async () => {
    routesWith(inTurn(page([adaOwner, graceOwner]), page([graceOwner])), { [`${GRANTS}/user-2`]: lastOwner() });
    renderAccess();

    await chooseRole("Grace’s role: owner", "approver");

    await waitFor(() => expect(screen.queryByText("Ada")).not.toBeInTheDocument());
  });

  // @openspec ui/every-page#changing-or-removing-access
  it("reads the stack again after you change your own role", async () => {
    const requests = routesWith(page([adaOwner, graceOwner]), { [`${GRANTS}/user-1`]: json({ ...adaOwner, role: "approver" }) });
    renderAccess();

    await chooseRole("Your role: owner", "approver");

    // Once on load, once more so a page you may no longer see turns into its refusal.
    await waitFor(() => expect(requests.filter((request) => request.url === STACK)).toHaveLength(2));
  });

  // @openspec ui/access#giving-up-managing-access
  it("turns into its refusal once you lower your own role", async () => {
    // Once Ada is an approver, the stack says she may no longer manage its access.
    let stack = buildStackView({ can_manage_access: true });
    routesWith(page([adaOwner, graceOwner]), {
      [STACK]: () => json(stack),
      [`${GRANTS}/user-1`]: () => {
        stack = buildStackView({ can_approve: true });
        return json({ ...adaOwner, role: "approver" });
      }
    });
    // As the router mounts it, behind the capability.
    renderPage(
      <Routes>
        <Route element={<RequireCapability capability="can_manage_access" stackId="stack-1" mode="route" />}>
          <Route path="/stacks/:stackId/access" element={<StackAccessScreen />} />
        </Route>
      </Routes>,
      { url: "/stacks/stack-1/access" }
    );

    await chooseRole("Your role: owner", "approver");

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  // @openspec ui/access#taking-away-your-only-way-in
  it("says the page is not found once you remove the only role that let you see the stack", async () => {
    // Once Ada's role is gone, the server answers as for a stack that isn't there.
    let gone = false;
    const orNotFound = (answer: Response) => () => (gone ? problem({ type: "about:blank", title: "Not Found", status: 404 }, 404) : answer.clone());
    routesWith(orNotFound(page([adaOwner, graceOwner])), {
      [STACK]: orNotFound(json(buildStackView({ can_manage_access: true }))),
      [`${GRANTS}/user-1`]: () => {
        gone = true;
        return noContent();
      }
    });
    renderAccess();

    fireEvent.click(await screen.findByRole("button", { name: "Remove your access" }));

    expect(await screen.findByRole("heading", { name: "Page not found" })).toBeInTheDocument();
  });

  // The operator's line isn't pinned: it says that an operator applies, which
  // takes an approver (issue #1000).
  // @openspec ui/access#a-role-on-a-stack
  it("offers the stack's roles, highest first, and says what an owner, an approver and a viewer may do", async () => {
    const user = userEvent.setup();
    routesWith(page([adaOwner, linusViewer]));
    renderAccess();

    await user.click(await screen.findByRole("combobox", { name: "Linus’s role: viewer" }));

    expect((await screen.findAllByRole("option")).map((option) => option.textContent)).toEqual([
      "ownerManages who has access, and does what an approver does.",
      "approverApproves plans, and does what an operator does.",
      expect.stringMatching(/^operator/),
      "viewerSees the stack, its runs and their logs, and every template."
    ]);
  });

  it("announces a removal, naming the stack", async () => {
    routesWith(page([adaOwner, linusViewer]), { [`${GRANTS}/user-3`]: noContent() });
    renderAccess();

    fireEvent.click(await screen.findByRole("button", { name: "Remove Linus’s access" }));

    expect(await screen.findByText("Removed Linus’s access to Payments.")).toHaveAttribute("role", "status");
  });
});
