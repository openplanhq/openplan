import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Route, Routes } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { GrantView, UserProfile } from "../../api/types";
import RequireCapability from "../../auth/RequireCapability";
import SessionProvider from "../../auth/SessionProvider";
import type { Me } from "../../auth/types";
import { buildMe } from "../../test/builders";
import { inTurn, json, noContent, problem, stubRoutes } from "../../test/fetch";
import type { RecordedRequest } from "../../test/fetch";
import { renderPage } from "../../test/render";
import PlatformAccessScreen from "./PlatformAccessScreen";

// The platform's Access screen, with the list it shares with a stack's Access
// page (AccessList) and its parts: a GrantRow per person, the PersonPicker
// and RoleSelect that add someone.

const ME = "/v1/me";
const GRANTS = "/v1/tenants/tenant-1/platform/grants";
const SEARCH = "/v1/tenants/tenant-1/users/search";

type Answer = Response | (() => Response | Promise<Response>);

function grant(user_sub: string, display_name: string, role: string, email = ""): GrantView {
  return { user_sub, display_name, role, email };
}

function person(sub: string, display_name: string, email = ""): UserProfile {
  return { sub, display_name, email };
}

/** Someone who may manage platform access; user-1, Ada, unless overridden. */
function admin(overrides: Partial<Me> = {}): Me {
  return buildMe({ global_capabilities: { can_create_stack: true, can_manage_templates: true, can_read_templates: true, can_manage_platform_access: true }, ...overrides });
}

// The person signed in is user-1, Ada.
const adaAdmin = grant("user-1", "Ada", "admin");
const zoeAdmin = grant("user-5", "Zoe", "admin");
const graceEditor = grant("user-2", "Grace", "editor", "grace@example.com");
const linusViewer = grant("user-3", "Linus", "viewer", "linus@example.com");
const linus = person("user-3", "Linus", "linus@example.com");

const page = <T,>(items: T[]) => json({ items, next_cursor: null });
const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500);
const refusal = (detail: string) => problem({ type: "about:blank", title: "Conflict", status: 409, detail }, 409);
// The server's refusal to leave openplan without an admin.
const lastAdmin = () =>
  problem(
    {
      type: "https://openplan.run/problems/last-admin",
      title: "openplan needs an admin",
      status: 409,
      detail: "This is the last admin. Make someone else an admin first."
    },
    409
  );
const never = () => new Promise<Response>(() => {});

/** first to the first request, then later to every one after it: a list the
    server is still re-reading after a change. */
function thenAnswer(first: Response, later: Answer): () => Response | Promise<Response> {
  let asked = false;
  return () => {
    if (asked) return typeof later === "function" ? later() : later.clone();
    asked = true;
    return first.clone();
  };
}

/** count viewers named Person 01, Person 02, ...: a list long enough to filter. */
function viewers(count: number): GrantView[] {
  return Array.from({ length: count }, (_, i) => grant(`user-p${i + 1}`, `Person ${String(i + 1).padStart(2, "0")}`, "viewer"));
}

function routesWith(grants: Answer, more: Record<string, Answer> = {}) {
  return stubRoutes({ [GRANTS]: grants, ...more });
}

function renderAccess(me: Me = admin()) {
  return renderPage(<PlatformAccessScreen />, { url: "/access", me });
}

function grantList() {
  return screen.findByRole("list", { name: "People with platform access" });
}

/** Each row's text, top to bottom. */
async function rowTexts() {
  return within(await grantList()).getAllByRole("listitem").map((row) => row.textContent);
}

/** The row that names name. */
async function rowOf(name: string) {
  const list = await grantList();
  return within(list).getByText(name).closest("li") as HTMLElement;
}

function searchBox() {
  return screen.getByRole("combobox", { name: "Search people" });
}

async function search(query: string) {
  await grantList();
  fireEvent.focus(searchBox());
  fireEvent.change(searchBox(), { target: { value: query } });
}

async function pick(query: string, name: string) {
  await search(query);
  fireEvent.click(await screen.findByRole("option", { name: new RegExp(`^${name}`) }));
}

/** Opens the role select named label and chooses role in it. */
async function chooseRole(label: string, role: string) {
  const user = userEvent.setup();
  await user.click(await screen.findByRole("combobox", { name: label }));
  await user.click(await screen.findByRole("option", { name: new RegExp(`^${role}`) }));
}

function sent(requests: RecordedRequest[], method: string) {
  return waitFor(() => {
    const request = requests.find((r) => r.method === method);
    expect(request).toBeDefined();
    return request as RecordedRequest;
  });
}

// The one test that fakes the clock hands it back, pass or fail.
afterEach(() => {
  vi.useRealTimers();
});

describe("PlatformAccessScreen", () => {
  describe("the list", () => {
    // @openspec ui/every-page#still-loading
    it("says it is loading who has access, rather than that no one has, until the grants arrive", () => {
      routesWith(never);

      renderAccess();

      expect(screen.getByText("Loading who has access…")).toBeInTheDocument();
      expect(screen.queryByText(/^No one has/)).not.toBeInTheDocument();
    });

    // @openspec ui/every-page#a-list-that-cant-be-loaded
    it("says when who has platform access fails to load, rather than that no one has it", async () => {
      routesWith(serverError());

      renderAccess();

      expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong while loading who has platform access.");
      expect(screen.queryByText(/^No one has/)).not.toBeInTheDocument();
    });

    // @openspec ui/every-page#a-list-that-cant-be-loaded
    it("loads who has access again on Retry", async () => {
      routesWith(inTurn(serverError(), page([adaAdmin])));
      renderAccess();

      fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

      expect(await grantList()).toBeInTheDocument();
    });

    it("says the person is not permitted when the server refuses the grants", async () => {
      routesWith(problem({ type: "about:blank", title: "Forbidden", status: 403 }, 403));

      renderAccess();

      expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
    });

    // @openspec ui/access#on-the-platform
    // @openspec ui/access#the-order-of-the-list
    it("lists exactly the people the server names, by role, highest first, then by name", async () => {
      routesWith(page([linusViewer, zoeAdmin, graceEditor, adaAdmin]));

      renderAccess();

      expect(await rowTexts()).toEqual([
        expect.stringMatching(/^Ada \(you\)/),
        expect.stringMatching(/^Zoe/),
        expect.stringMatching(/^Grace/),
        expect.stringMatching(/^Linus/)
      ]);
    });

    // @openspec ui/access#someone-whose-email-is-known
    it("shows a person's email under their name", async () => {
      routesWith(page([adaAdmin, graceEditor]));

      renderAccess();

      expect(await rowOf("Grace")).toHaveTextContent("Gracegrace@example.com");
    });

    // @openspec ui/access#someone-openplan-has-no-record-of
    it("names someone openplan has no record of as an unknown person, with their subject", async () => {
      routesWith(page([adaAdmin, grant("user-9", "user-9", "viewer")]));

      renderAccess();

      expect(await rowOf("Unknown person")).toHaveTextContent("Unknown personuser-9");
    });

    // @openspec ui/access#someone-openplan-has-no-record-of
    it("lists an unknown person after the named people in their role", async () => {
      // The unknown person's "name" is their subject, 00u1 (an Okta subject),
      // and digits sort before letters, so by name they would come before Linus.
      routesWith(page([adaAdmin, linusViewer, grant("00u1", "00u1", "viewer")]));

      renderAccess();

      expect((await rowTexts()).slice(1)).toEqual([expect.stringMatching(/^Linus/), expect.stringMatching(/^Unknown person/)]);
    });

    // @openspec ui/access#on-the-platform
    it("shows each person's role on their row", async () => {
      routesWith(page([adaAdmin, graceEditor]));
      renderAccess();

      await grantList();

      expect(screen.getByRole("combobox", { name: "Grace’s role: editor" })).toBeInTheDocument();
    });

    it("names your own role as yours", async () => {
      routesWith(page([adaAdmin]));
      renderAccess();

      await grantList();

      expect(screen.getByRole("combobox", { name: "Your role: admin" })).toBeInTheDocument();
    });
  });

  describe("the filter", () => {
    // @openspec ui/access#more-than-ten-people
    it("is offered once more than ten people hold a role", async () => {
      // Ada and ten viewers: eleven people.
      routesWith(page([adaAdmin, ...viewers(10)]));

      renderAccess();

      expect(await screen.findByRole("searchbox", { name: "Filter people" })).toBeInTheDocument();
    });

    // @openspec ui/access#more-than-ten-people
    it("is not offered to ten people or fewer", async () => {
      // Ada and nine viewers: ten people.
      routesWith(page([adaAdmin, ...viewers(9)]));
      renderAccess();

      await grantList();

      expect(screen.queryByRole("searchbox", { name: "Filter people" })).not.toBeInTheDocument();
    });

    // @openspec ui/access#more-than-ten-people
    it("narrows the list to the people whose name matches, ignoring case", async () => {
      routesWith(page([adaAdmin, ...viewers(10)]));
      renderAccess();

      fireEvent.change(await screen.findByRole("searchbox", { name: "Filter people" }), { target: { value: "PERSON 1" } });

      // Person 10 is the only one of the ten whose name contains "person 1".
      expect(await rowTexts()).toEqual([expect.stringMatching(/^Person 10/)]);
    });

    // @openspec ui/access#more-than-ten-people
    it("narrows the list to the people whose email matches", async () => {
      routesWith(page([adaAdmin, graceEditor, ...viewers(9)]));
      renderAccess();

      fireEvent.change(await screen.findByRole("searchbox", { name: "Filter people" }), { target: { value: "grace@" } });

      expect(await rowTexts()).toEqual([expect.stringMatching(/^Grace/)]);
    });

    // @openspec ui/access#nobody-the-filter-matches
    it("says when no one matches the filter", async () => {
      routesWith(page([adaAdmin, ...viewers(10)]));
      renderAccess();

      fireEvent.change(await screen.findByRole("searchbox", { name: "Filter people" }), { target: { value: "nobody" } });

      expect(await screen.findByText("No one matches this filter.")).toBeInTheDocument();
    });
  });

  describe("adding a person", () => {
    it("searches everyone who has signed in, with no stack", async () => {
      const requests = routesWith(page([adaAdmin]), { [SEARCH]: page([]) });
      renderAccess();

      await search("li");

      await waitFor(() => expect(requests.map((request) => request.url)).toContain(`${SEARCH}?q=li&limit=20`));
    });

    // @openspec ui/access#one-letter
    it("does not search on one character", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      const requests = routesWith(page([adaAdmin]), { [SEARCH]: page([]) });
      renderAccess();
      await search("l");

      // Well past the 300ms the search waits for typing to pause.
      await act(() => vi.advanceTimersByTimeAsync(1000));

      expect(requests.filter((request) => request.url.startsWith(SEARCH))).toEqual([]);
    });

    // @openspec ui/access#one-letter
    it("opens no list of people on one character", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      routesWith(page([adaAdmin]), { [SEARCH]: page([]) });
      renderAccess();
      await search("l");

      await act(() => vi.advanceTimersByTimeAsync(1000));

      expect(screen.queryByText("Searching…")).not.toBeInTheDocument();
    });

    // @openspec ui/access#someone-whose-email-is-known
    it("shows the email of each person found under their name", async () => {
      routesWith(page([adaAdmin]), { [SEARCH]: page([linus]) });
      renderAccess();

      await search("li");

      expect(await screen.findByRole("option", { name: /^Linus/ })).toHaveTextContent("Linuslinus@example.com");
    });

    // @openspec ui/access#finding-someone
    it("lists the people the search finds", async () => {
      routesWith(page([adaAdmin]), { [SEARCH]: page([linus, person("user-4", "Lisa")]) });
      renderAccess();

      await search("li");

      await waitFor(() => expect(screen.getAllByRole("option").map((option) => option.textContent)).toEqual([expect.stringMatching(/^Linus/), expect.stringMatching(/^Lisa/)]));
    });

    // @openspec ui/access#finding-someone
    it("shows at most six of the people found, and says how many there were", async () => {
      const found = ["Lia", "Lib", "Lic", "Lid", "Lie", "Lif", "Lig"].map((name, i) => person(`user-l${i}`, name));
      routesWith(page([adaAdmin]), { [SEARCH]: page(found) });
      renderAccess();

      await search("li");

      expect(await screen.findByText("6 of 7 matches · keep typing to narrow")).toBeInTheDocument();
    });

    // @openspec ui/access#nobody-found
    it("says no one matches, and that people appear once they have signed in", async () => {
      routesWith(page([adaAdmin]), { [SEARCH]: page([]) });
      renderAccess();

      await search("zz");

      expect(await screen.findByText("No one matches “zz”.")).toBeInTheDocument();
      expect(screen.getByText("People appear here once they have signed in to openplan. Ask them to sign in, then search again.")).toBeInTheDocument();
    });

    // @openspec ui/access#someone-who-has-a-role-already
    it("lists someone who already holds a role as not to be picked, with their role", async () => {
      routesWith(page([adaAdmin, graceEditor]), { [SEARCH]: page([person("user-2", "Grace")]) });
      renderAccess();

      await search("gr");

      expect(await screen.findByRole("option", { name: /^Grace/ })).toHaveAttribute("aria-disabled", "true");
    });

    // @openspec ui/access#someone-who-has-a-role-already
    it("says which role someone found already holds", async () => {
      routesWith(page([adaAdmin, graceEditor]), { [SEARCH]: page([person("user-2", "Grace")]) });
      renderAccess();

      await search("gr");

      expect(await screen.findByRole("option", { name: /^Grace/ })).toHaveTextContent("already editor");
    });

    // @openspec ui/access#which-one-is-you
    it("marks you among the people found", async () => {
      routesWith(page([adaAdmin]), { [SEARCH]: page([person("user-1", "Ada")]) });
      renderAccess();

      await search("ad");

      expect(await screen.findByRole("option", { name: /^Ada/ })).toHaveTextContent("Ada (you)");
    });

    // @openspec ui/access#nobody-is-picked
    it("cannot grant access before someone is picked", async () => {
      routesWith(page([adaAdmin]));
      renderAccess();

      await grantList();

      expect(screen.getByRole("button", { name: "Grant access" })).toBeDisabled();
    });

    it("shows the picked person in place of the search", async () => {
      routesWith(page([adaAdmin]), { [SEARCH]: page([linus]) });
      renderAccess();

      await pick("li", "Linus");

      expect(screen.getByRole("button", { name: "Clear Linus" })).toBeInTheDocument();
    });

    it("searches again once the pick is cleared", async () => {
      routesWith(page([adaAdmin]), { [SEARCH]: page([linus]) });
      renderAccess();
      await pick("li", "Linus");

      fireEvent.click(screen.getByRole("button", { name: "Clear Linus" }));

      expect(searchBox()).toHaveFocus();
    });

    // @openspec ui/access#giving-someone-a-role
    it("grants the picked person the lowest platform role unless another is chosen", async () => {
      const requests = routesWith(page([adaAdmin]), { [SEARCH]: page([linus]), [`${GRANTS}/user-3`]: json(linusViewer) });
      renderAccess();
      await pick("li", "Linus");

      fireEvent.click(screen.getByRole("button", { name: "Grant access" }));

      // viewer is the lowest of admin, editor and viewer.
      expect(await sent(requests, "PUT")).toMatchObject({ url: `${GRANTS}/user-3`, body: { role: "viewer" } });
    });

    // @openspec ui/access#giving-someone-a-role
    it("grants the role chosen for the new person", async () => {
      const requests = routesWith(page([adaAdmin]), { [SEARCH]: page([linus]), [`${GRANTS}/user-3`]: json(linusViewer) });
      renderAccess();
      await pick("li", "Linus");
      await chooseRole("Role for the new person: viewer", "editor");

      fireEvent.click(screen.getByRole("button", { name: "Grant access" }));

      expect((await sent(requests, "PUT")).body).toEqual({ role: "editor" });
    });

    // @openspec ui/access#giving-someone-a-role
    it("lists the person once they are granted", async () => {
      routesWith(inTurn(page([adaAdmin]), page([adaAdmin, linusViewer])), { [SEARCH]: page([linus]), [`${GRANTS}/user-3`]: json(linusViewer) });
      renderAccess();
      await pick("li", "Linus");

      fireEvent.click(screen.getByRole("button", { name: "Grant access" }));

      expect(await screen.findByRole("combobox", { name: "Linus’s role: viewer" })).toBeInTheDocument();
    });

    // @openspec ui/access#the-next-person
    it("goes back to the lowest role for the next person once someone is granted another", async () => {
      routesWith(page([adaAdmin]), { [SEARCH]: page([linus]), [`${GRANTS}/user-3`]: json(linusViewer) });
      renderAccess();
      await pick("li", "Linus");
      await chooseRole("Role for the new person: viewer", "admin");

      fireEvent.click(screen.getByRole("button", { name: "Grant access" }));

      expect(await screen.findByRole("combobox", { name: "Role for the new person: viewer" })).toBeInTheDocument();
    });

    // @openspec ui/access#the-next-person
    it("goes back to the lowest role when the person picked is cleared", async () => {
      routesWith(page([adaAdmin]), { [SEARCH]: page([linus]) });
      renderAccess();
      await pick("li", "Linus");
      await chooseRole("Role for the new person: viewer", "admin");

      fireEvent.click(screen.getByRole("button", { name: "Clear Linus" }));

      expect(await screen.findByRole("combobox", { name: "Role for the new person: viewer" })).toBeInTheDocument();
    });

    it("announces the grant, naming the role", async () => {
      routesWith(page([adaAdmin]), { [SEARCH]: page([linus]), [`${GRANTS}/user-3`]: json(linusViewer) });
      renderAccess();
      await pick("li", "Linus");
      await chooseRole("Role for the new person: viewer", "editor");

      fireEvent.click(screen.getByRole("button", { name: "Grant access" }));

      expect(await screen.findByText("Granted Linus the editor role on the platform.")).toHaveAttribute("role", "status");
    });

    it("returns to the search, ready for the next person, once granted", async () => {
      routesWith(page([adaAdmin]), { [SEARCH]: page([linus]), [`${GRANTS}/user-3`]: json(linusViewer) });
      renderAccess();
      await pick("li", "Linus");

      fireEvent.click(screen.getByRole("button", { name: "Grant access" }));

      await waitFor(() => expect(searchBox()).toHaveFocus());
    });

    // @openspec ui/every-page#pressing-it-again
    it("cannot grant twice while a grant is out", async () => {
      routesWith(page([adaAdmin]), { [SEARCH]: page([linus]), [`${GRANTS}/user-3`]: never });
      renderAccess();
      await pick("li", "Linus");

      fireEvent.click(screen.getByRole("button", { name: "Grant access" }));

      await waitFor(() => expect(screen.getByRole("button", { name: "Grant access" })).toBeDisabled());
    });

    // @openspec ui/access#giving-someone-a-role-is-refused
    it("says why the server refused the grant", async () => {
      routesWith(page([adaAdmin]), { [SEARCH]: page([linus]), [`${GRANTS}/user-3`]: refusal("Linus is not in this tenant.") });
      renderAccess();
      await pick("li", "Linus");

      fireEvent.click(screen.getByRole("button", { name: "Grant access" }));

      expect(await screen.findByRole("alert")).toHaveTextContent("Linus is not in this tenant.");
    });

    // @openspec ui/every-page#a-form-that-is-refused
    // @openspec ui/access#giving-someone-a-role-is-refused
    it("keeps the person and the role picked when the grant is refused, to try again", async () => {
      routesWith(page([adaAdmin]), { [SEARCH]: page([linus]), [`${GRANTS}/user-3`]: refusal("Linus is not in this tenant.") });
      renderAccess();
      await pick("li", "Linus");
      await chooseRole("Role for the new person: viewer", "editor");

      fireEvent.click(screen.getByRole("button", { name: "Grant access" }));

      await screen.findByRole("alert");
      expect(screen.getByRole("button", { name: "Grant access" })).toBeEnabled();
      expect(screen.getByRole("combobox", { name: "Role for the new person: editor" })).toBeInTheDocument();
    });
  });

  describe("the roles to choose from", () => {
    // @openspec ui/access#a-role-on-the-platform
    it("are the platform's, highest first, each with what it adds to the one below", async () => {
      const user = userEvent.setup();
      routesWith(page([adaAdmin, linusViewer]));
      renderAccess();

      await user.click(await screen.findByRole("combobox", { name: "Linus’s role: viewer" }));

      expect((await screen.findAllByRole("option")).map((option) => option.textContent)).toEqual([
        "adminManages platform access and every stack’s access, and does what an editor does.",
        "editorCreates stacks and publishes templates, and sees what a viewer sees.",
        "viewerSees every stack and template."
      ]);
    });
  });

  describe("changing a role", () => {
    // @openspec ui/every-page#changing-or-removing-access
    // @openspec ui/access#changing-someones-role
    it("sends the role chosen on a person's row", async () => {
      const requests = routesWith(page([adaAdmin, linusViewer]), { [`${GRANTS}/user-3`]: json({ ...linusViewer, role: "editor" }) });
      renderAccess();

      await chooseRole("Linus’s role: viewer", "editor");

      expect(await sent(requests, "PUT")).toMatchObject({ url: `${GRANTS}/user-3`, body: { role: "editor" } });
    });

    // @openspec ui/access#changing-someones-role
    it("shows the new role while the list is read again", async () => {
      routesWith(thenAnswer(page([adaAdmin, linusViewer]), never), { [`${GRANTS}/user-3`]: json({ ...linusViewer, role: "editor" }) });
      renderAccess();

      await chooseRole("Linus’s role: viewer", "editor");

      expect(await screen.findByRole("combobox", { name: "Linus’s role: editor" })).toBeInTheDocument();
    });

    // @openspec ui/access#someone-whose-role-you-just-changed
    it("keeps a person's place in the list when their role goes up", async () => {
      // Read afresh, Linus as an admin would sort above Zoe.
      routesWith(inTurn(page([adaAdmin, zoeAdmin, linusViewer]), page([adaAdmin, zoeAdmin, { ...linusViewer, role: "admin" }])), {
        [`${GRANTS}/user-3`]: json({ ...linusViewer, role: "admin" })
      });
      renderAccess();
      await chooseRole("Linus’s role: viewer", "admin");

      await screen.findByRole("combobox", { name: "Linus’s role: admin" });

      expect((await rowTexts()).slice(1)).toEqual([expect.stringMatching(/^Zoe/), expect.stringMatching(/^Linus/)]);
    });

    it("announces the new role", async () => {
      routesWith(page([adaAdmin, linusViewer]), { [`${GRANTS}/user-3`]: json({ ...linusViewer, role: "editor" }) });
      renderAccess();

      await chooseRole("Linus’s role: viewer", "editor");

      expect(await screen.findByText("Linus is now editor.")).toHaveAttribute("role", "status");
    });

    // @openspec ui/access#a-change-that-is-refused
    it("says on the person's row why the server refused the change", async () => {
      routesWith(page([adaAdmin, graceEditor, linusViewer]), { [`${GRANTS}/user-3`]: refusal("Linus cannot hold that role.") });
      renderAccess();

      await chooseRole("Linus’s role: viewer", "editor");

      expect(await within(await rowOf("Linus")).findByRole("alert")).toHaveTextContent("Linus cannot hold that role.");
    });

    // @openspec ui/access#a-change-that-is-refused
    it("puts the old role back when the change is refused", async () => {
      routesWith(page([adaAdmin, linusViewer]), { [`${GRANTS}/user-3`]: refusal("Linus cannot hold that role.") });
      renderAccess();
      await chooseRole("Linus’s role: viewer", "editor");

      await screen.findByRole("alert");

      expect(screen.getByRole("combobox", { name: "Linus’s role: viewer" })).toBeInTheDocument();
    });

    it("clears a row's error when its next change is sent", async () => {
      routesWith(page([adaAdmin, linusViewer]), { [`${GRANTS}/user-3`]: inTurn(refusal("Linus cannot hold that role."), json({ ...linusViewer, role: "admin" })) });
      renderAccess();
      await chooseRole("Linus’s role: viewer", "editor");
      await screen.findByRole("alert");

      await chooseRole("Linus’s role: viewer", "admin");

      await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
    });
  });

  describe("removing access", () => {
    // @openspec ui/every-page#changing-or-removing-access
    it("removes a person's platform role at once, with nothing to confirm", async () => {
      const requests = routesWith(page([adaAdmin, linusViewer]), { [`${GRANTS}/user-3`]: noContent() });
      renderAccess();

      fireEvent.click(await screen.findByRole("button", { name: "Remove Linus’s access" }));

      expect(await sent(requests, "DELETE")).toMatchObject({ url: `${GRANTS}/user-3` });
    });

    // @openspec ui/access#taking-someones-role-away
    it("takes the person off the list without waiting for it to be read again", async () => {
      routesWith(thenAnswer(page([adaAdmin, linusViewer]), never), { [`${GRANTS}/user-3`]: noContent() });
      renderAccess();

      fireEvent.click(await screen.findByRole("button", { name: "Remove Linus’s access" }));

      await waitFor(() => expect(screen.queryByText("Linus")).not.toBeInTheDocument());
    });

    it("announces the removal", async () => {
      routesWith(page([adaAdmin, linusViewer]), { [`${GRANTS}/user-3`]: noContent() });
      renderAccess();

      fireEvent.click(await screen.findByRole("button", { name: "Remove Linus’s access" }));

      expect(await screen.findByText("Removed Linus’s platform access.")).toHaveAttribute("role", "status");
    });

    it("hands focus to the next person's Remove", async () => {
      routesWith(page([adaAdmin, graceEditor, linusViewer]), { [`${GRANTS}/user-2`]: noContent() });
      renderAccess();

      fireEvent.click(await screen.findByRole("button", { name: "Remove Grace’s access" }));

      await waitFor(() => expect(screen.getByRole("button", { name: "Remove Linus’s access" })).toHaveFocus());
    });

    it("hands focus to the person above when the last row is removed", async () => {
      routesWith(page([adaAdmin, graceEditor, linusViewer]), { [`${GRANTS}/user-3`]: noContent() });
      renderAccess();

      fireEvent.click(await screen.findByRole("button", { name: "Remove Linus’s access" }));

      await waitFor(() => expect(screen.getByRole("button", { name: "Remove Grace’s access" })).toHaveFocus());
    });

    // @openspec ui/every-page#pressing-it-again
    it("sends one removal however often Remove is pressed while it runs", async () => {
      const requests = routesWith(page([adaAdmin, graceEditor, linusViewer]), { [`${GRANTS}/user-3`]: never, [`${GRANTS}/user-2`]: never });
      renderAccess();
      const remove = await screen.findByRole("button", { name: "Remove Linus’s access" });
      fireEvent.click(remove);
      await waitFor(() => expect(remove).toHaveAttribute("aria-disabled", "true"));

      fireEvent.click(remove);
      // Grace's removal, pressed after, is sent after any second one for Linus would be.
      fireEvent.click(screen.getByRole("button", { name: "Remove Grace’s access" }));

      await waitFor(() => expect(requests.filter((request) => request.method === "DELETE").map((request) => request.url)).toEqual([`${GRANTS}/user-3`, `${GRANTS}/user-2`]));
    });

    // @openspec ui/access#a-change-that-is-refused
    it("says on the person's row why the server refused the removal", async () => {
      routesWith(page([adaAdmin, graceEditor, linusViewer]), { [`${GRANTS}/user-3`]: refusal("Linus cannot be removed now.") });
      renderAccess();

      fireEvent.click(await screen.findByRole("button", { name: "Remove Linus’s access" }));

      expect(await within(await rowOf("Linus")).findByRole("alert")).toHaveTextContent("Linus cannot be removed now.");
    });

    // @openspec ui/access#a-change-that-is-refused
    it("keeps the person listed when the removal is refused", async () => {
      routesWith(page([adaAdmin, linusViewer]), { [`${GRANTS}/user-3`]: refusal("Linus cannot be removed now.") });
      renderAccess();

      fireEvent.click(await screen.findByRole("button", { name: "Remove Linus’s access" }));

      await screen.findByRole("alert");
      expect(screen.getByRole("button", { name: "Remove Linus’s access" })).toBeEnabled();
    });
  });

  // openplan always keeps an admin: the server refuses to take the last one's
  // role, so the page doesn't offer to.
  describe("the last admin", () => {
    // @openspec ui/access#the-only-owner-or-the-only-admin
    it("does not offer to remove the only admin", async () => {
      routesWith(page([adaAdmin, linusViewer]));
      renderAccess();

      await grantList();

      expect(screen.getByRole("button", { name: "Remove your access" })).toBeDisabled();
    });

    // @openspec ui/access#the-only-owner-or-the-only-admin
    it("does not offer to change the only admin's role", async () => {
      routesWith(page([adaAdmin, linusViewer]));
      renderAccess();

      await grantList();

      expect(screen.getByRole("combobox", { name: "Your role: admin" })).toBeDisabled();
    });

    it("does not offer to remove the only admin when nobody has signed in as them", async () => {
      routesWith(page([grant("ghost", "ghost", "admin"), linusViewer]));
      renderAccess();

      await grantList();

      expect(screen.getByRole("button", { name: "Remove Unknown person’s access" })).toBeDisabled();
    });

    // @openspec ui/access#more-than-one-owner-or-admin
    it("offers to remove an admin when there is another", async () => {
      routesWith(page([adaAdmin, zoeAdmin]));
      renderAccess();

      await grantList();

      expect(screen.getByRole("button", { name: "Remove your access" })).toBeEnabled();
      expect(screen.getByRole("button", { name: "Remove Zoe’s access" })).toBeEnabled();
    });

    // @openspec ui/access#down-to-the-last-one
    it("stops offering to remove the remaining admin once the other is removed", async () => {
      routesWith(inTurn(page([adaAdmin, zoeAdmin]), page([adaAdmin])), { [`${GRANTS}/user-5`]: noContent() });
      renderAccess();

      fireEvent.click(await screen.findByRole("button", { name: "Remove Zoe’s access" }));

      await waitFor(() => expect(screen.getByRole("button", { name: "Remove your access" })).toBeDisabled());
    });

    // @openspec ui/access#someone-else-was-quicker
    it("says on the admin's row why the server would not remove the last one", async () => {
      // Two admins on screen, but the server knows of only one: someone removed the other meanwhile.
      routesWith(page([adaAdmin, zoeAdmin]), { [`${GRANTS}/user-1`]: lastAdmin() });
      renderAccess();

      fireEvent.click(await screen.findByRole("button", { name: "Remove your access" }));

      expect(await within(await rowOf("Ada")).findByRole("alert")).toHaveTextContent("This is the last admin. Make someone else an admin first.");
    });

    // @openspec ui/access#someone-else-was-quicker
    it("reads the list again after that refusal, so it no longer shows the other admin", async () => {
      routesWith(inTurn(page([adaAdmin, zoeAdmin]), page([adaAdmin])), { [`${GRANTS}/user-1`]: lastAdmin() });
      renderAccess();

      fireEvent.click(await screen.findByRole("button", { name: "Remove your access" }));

      await waitFor(() => expect(screen.queryByText("Zoe")).not.toBeInTheDocument());
      expect(screen.getByRole("button", { name: "Remove your access" })).toBeDisabled();
    });

    // A race before role changes took turns can have left a person with two.
    // The API lists each, by the role's name.
    it("does not offer to remove the only admin when they also hold a lower role", async () => {
      routesWith(page([adaAdmin, grant("user-1", "Ada", "viewer"), linusViewer]));
      renderAccess();

      await grantList();

      expect(screen.getByRole("button", { name: "Remove your access" })).toBeDisabled();
    });

    it("counts an admin who also holds a lower role as another admin", async () => {
      routesWith(page([adaAdmin, zoeAdmin, grant("user-5", "Zoe", "viewer")]));
      renderAccess();

      await grantList();

      expect(screen.getByRole("button", { name: "Remove your access" })).toBeEnabled();
    });
  });

  describe("your own access", () => {
    // /access as the router mounts it: in the session, behind the capability.
    function renderAccessRoute() {
      return renderPage(
        <Routes>
          <Route element={<SessionProvider />}>
            <Route element={<RequireCapability capability="can_manage_platform_access" mode="route" />}>
              <Route path="/access" element={<PlatformAccessScreen />} />
            </Route>
          </Route>
        </Routes>,
        { url: "/access", me: null }
      );
    }

    // Ada, no longer an admin: she may no longer manage platform access.
    const adaEditor = buildMe();

    it("shows someone who may not manage platform access that they are not permitted", async () => {
      routesWith(page([adaAdmin]), { [ME]: json(adaEditor) });

      renderAccessRoute();

      expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
    });

    // @openspec ui/access#giving-up-managing-access
    it("turns into its refusal once you give up your own admin role", async () => {
      routesWith(page([adaAdmin, zoeAdmin]), { [ME]: inTurn(json(admin()), json(adaEditor)), [`${GRANTS}/user-1`]: json({ ...adaAdmin, role: "editor" }) });
      renderAccessRoute();

      await chooseRole("Your role: admin", "editor");

      expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
    });

    // @openspec ui/access#giving-up-managing-access
    it("turns into its refusal once you remove your own access", async () => {
      routesWith(page([adaAdmin, zoeAdmin]), { [ME]: inTurn(json(admin()), json(adaEditor)), [`${GRANTS}/user-1`]: noContent() });
      renderAccessRoute();

      fireEvent.click(await screen.findByRole("button", { name: "Remove your access" }));

      expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
    });

    it("does not read your capabilities again when someone else's role changes", async () => {
      const requests = routesWith(page([adaAdmin, linusViewer]), { [ME]: json(admin()), [`${GRANTS}/user-3`]: json({ ...linusViewer, role: "editor" }) });
      renderAccessRoute();
      await chooseRole("Linus’s role: viewer", "editor");

      await screen.findByText("Linus is now editor.");

      expect(requests.filter((request) => request.url === ME)).toHaveLength(1);
    });
  });
});
