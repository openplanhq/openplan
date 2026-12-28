import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { CredentialMetadata } from "../../api/types";
import { buildCredential, buildStackView } from "../../test/builders";
import { inTurn, invalidFields, json, noContent, problem, stubRoutes } from "../../test/fetch";
import { renderPage } from "../../test/render";
import EnvironmentScreen from "./EnvironmentScreen";

// The stack's Environment page, and through it the Secrets and Variables
// tabs (EnvironmentTabs) and the panel each tab draws (CredentialsPanel).

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";
const CREDENTIALS = `${STACK}/credentials`;

const page = (items: CredentialMetadata[]) => json({ items, next_cursor: null });
const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500, request_id: "req-7" }, 500);

const awsKey = buildCredential("AWS_SECRET_ACCESS_KEY", { sensitive: true, value: undefined });
const awsRegion = buildCredential("AWS_REGION", { value: "us-east-1" });
const caBundle = buildCredential("CA_BUNDLE", { value: "one\ntwo\nthree\nfour\nfive\n" });

/**
 * jsdom lays nothing out, so a test that cares whether a value is cut sets
 * the heights every element reports; only a listed value reads them. The
 * returned object can be changed to change what they report.
 */
function valueHeights(heights: { scrollHeight: number; clientHeight: number }) {
  for (const key of ["scrollHeight", "clientHeight"] as const) {
    vi.spyOn(Element.prototype, key, "get").mockImplementation(() => heights[key]);
  }
  return heights;
}

/** The list, then no answer to what comes next on its path: an add left in flight. */
function listThenNoAnswer(items: CredentialMetadata[]) {
  let listed = false;
  return () => {
    if (listed) return new Promise<Response>(() => {});
    listed = true;
    return page(items);
  };
}

type Answer = Response | (() => Response | Promise<Response>);

/** The stack Payments, its credentials, and whatever else a test answers. */
function routesWith(credentials: Answer, more: Record<string, Answer> = {}) {
  return stubRoutes({ [STACK]: json(buildStackView({ can_manage_access: true })), [CREDENTIALS]: credentials, ...more });
}

function renderEnvironment() {
  return renderPage(<EnvironmentScreen />, { url: "/stacks/stack-1/environment", path: "/stacks/:stackId/environment" });
}

/** The tab buttons, once the list has loaded and the tabs are drawn. */
function findTab(name: "Secrets" | "Variables") {
  return screen.findByRole("button", { name });
}

async function openVariables() {
  fireEvent.click(await findTab("Variables"));
}

/** The entries the open tab lists, by the name each one's Delete carries. */
function entryNames() {
  return screen.getAllByRole("button", { name: /^Delete / }).map((button) => button.getAttribute("aria-label")?.replace("Delete ", ""));
}

function nameBox() {
  return screen.getByRole("textbox", { name: "Name" });
}

function valueBox() {
  return screen.getByRole("textbox", { name: "Value" });
}

function type(box: HTMLElement, value: string) {
  fireEvent.change(box, { target: { value } });
}

/** "disc" while the box draws discs over what is typed, as a password's does.
    A textarea can't be a password field, so a style does it, one jsdom keeps on
    the element but leaves out of its computed styles. */
function maskOf(box: HTMLElement) {
  return (box.style as CSSStyleDeclaration & { WebkitTextSecurity?: string }).WebkitTextSecurity;
}

function posts(requests: { method: string }[]) {
  return requests.filter((request) => request.method === "POST");
}

describe("EnvironmentScreen", () => {
  // The stack's page draws it in its panel, under the stack's own h1.
  it("titles its panel Environment", async () => {
    routesWith(page([]));

    renderEnvironment();

    expect(await screen.findByRole("heading", { level: 2 })).toHaveTextContent("Environment");
  });

  // A template's panel has an Environment tab too: this one says it is the stack's.
  // @openspec ui/environment#a-stacks-environment
  it("says every template in the stack runs with it", async () => {
    routesWith(page([]));

    renderEnvironment();

    expect(await screen.findByText("Every template in Payments runs with these. A template's own Environment overrides any of the same name.")).toBeInTheDocument();
  });

  // @openspec ui/every-page#still-loading
  it("says it is loading the environment until the list arrives", () => {
    routesWith(() => new Promise<Response>(() => {}));

    renderEnvironment();

    expect(screen.getByText("Loading environment…")).toBeInTheDocument();
  });

  it("offers no form until the list has arrived", () => {
    routesWith(() => new Promise<Response>(() => {}));

    renderEnvironment();

    expect(screen.queryByRole("textbox", { name: "Name" })).not.toBeInTheDocument();
  });

  // @openspec ui/every-page#a-list-that-cant-be-loaded
  it("says when the environment fails to load", async () => {
    routesWith(serverError());

    renderEnvironment();

    expect(await screen.findByText("Something went wrong while loading the environment.")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-list-that-cant-be-loaded
  it("loads the environment again on Retry", async () => {
    routesWith(inTurn(serverError(), page([awsKey])));
    renderEnvironment();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("AWS_SECRET_ACCESS_KEY")).toBeInTheDocument();
  });

  it("says the person is not permitted when the server refuses the list", async () => {
    routesWith(problem({ type: "about:blank", title: "Forbidden", status: 403 }, 403));

    renderEnvironment();

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  // @openspec ui/environment#opening-the-page
  it("opens on the Secrets tab", async () => {
    routesWith(page([]));

    renderEnvironment();

    expect(await findTab("Secrets")).toHaveAttribute("aria-pressed", "true");
  });

  // @openspec ui/environment#a-saved-secret
  it("dates each entry by how long ago it was added", async () => {
    // Added 2026-03-14T05:21Z, seen four days on. Only Date is fake.
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T05:21:00Z"));
    try {
      routesWith(page([buildCredential("AWS_SECRET_ACCESS_KEY", { sensitive: true, value: undefined, created_at: "2026-03-14T05:21:00Z" })]));
      renderEnvironment();

      const time = await screen.findByText("4 days ago");

      expect(time.parentElement).toHaveTextContent("Added 4 days ago");
      expect(time).toHaveAccessibleDescription(/^Added /);
    } finally {
      vi.useRealTimers();
    }
  });

  // @openspec ui/environment#a-saved-secret
  // @openspec ui/environment#opening-the-page
  it("lists only the secrets on the Secrets tab", async () => {
    routesWith(page([awsKey, awsRegion]));
    renderEnvironment();

    await findTab("Secrets");

    expect(entryNames()).toEqual(["AWS_SECRET_ACCESS_KEY"]);
  });

  // @openspec ui/environment#the-order-of-the-list
  it("lists the entries in the order the server gives them", async () => {
    // Not by name, so an order of the page's own would show.
    routesWith(page([buildCredential("ZONE", { sensitive: true, value: undefined }), awsKey]));
    renderEnvironment();

    await findTab("Secrets");

    expect(entryNames()).toEqual(["ZONE", "AWS_SECRET_ACCESS_KEY"]);
  });

  it("keeps an entry the server does not mark plain on the Secrets tab", async () => {
    // The server treats a missing sensitive flag as true; JSON drops undefined.
    routesWith(page([buildCredential("DB_PASSWORD", { sensitive: undefined })]));
    renderEnvironment();

    await findTab("Secrets");

    expect(entryNames()).toEqual(["DB_PASSWORD"]);
  });

  it("shows no value for an entry the server does not mark plain", async () => {
    // The server never sends one; if it did, it still wouldn't be shown.
    routesWith(page([buildCredential("DB_PASSWORD", { sensitive: undefined, value: "hunter2" })]));
    renderEnvironment();

    await screen.findByText("DB_PASSWORD");

    expect(screen.queryByText("hunter2")).not.toBeInTheDocument();
  });

  // @openspec ui/environment#a-variable
  it("lists only the variables on the Variables tab", async () => {
    routesWith(page([awsKey, awsRegion]));
    renderEnvironment();

    await openVariables();

    expect(entryNames()).toEqual(["AWS_REGION"]);
  });

  // @openspec ui/environment#a-variable
  it("shows each variable's value on the Variables tab", async () => {
    routesWith(page([awsKey, awsRegion]));
    renderEnvironment();

    await openVariables();

    expect(screen.getByText("us-east-1")).toBeVisible();
  });

  // @openspec ui/environment#a-long-value
  it("offers Show all when three lines cut a variable's value", async () => {
    // Five lines of 18px in a box held to three: 90px of value, 54px shown.
    valueHeights({ scrollHeight: 90, clientHeight: 54 });
    routesWith(page([caBundle]));
    renderEnvironment();

    await openVariables();

    expect(screen.getByRole("button", { name: "Show all of CA_BUNDLE" })).toHaveAttribute("aria-expanded", "false");
  });

  // @openspec ui/environment#a-value-that-fits
  it("offers no Show all when a variable's value fits in three lines", async () => {
    valueHeights({ scrollHeight: 36, clientHeight: 36 });
    routesWith(page([caBundle]));
    renderEnvironment();

    await openVariables();

    expect(screen.queryByRole("button", { name: /^Show all/ })).not.toBeInTheDocument();
  });

  it("offers no Show all when three lines miss the value by a pixel", async () => {
    // Zoom leaves the heights a fraction apart, which rounds to a pixel.
    valueHeights({ scrollHeight: 55, clientHeight: 54 });
    routesWith(page([caBundle]));
    renderEnvironment();

    await openVariables();

    expect(screen.queryByRole("button", { name: /^Show all/ })).not.toBeInTheDocument();
  });

  // @openspec ui/environment#a-long-value
  it("opens a cut value in full with Show all", async () => {
    valueHeights({ scrollHeight: 90, clientHeight: 54 });
    routesWith(page([caBundle]));
    renderEnvironment();
    await openVariables();

    fireEvent.click(screen.getByRole("button", { name: "Show all of CA_BUNDLE" }));

    expect(screen.getByRole("button", { name: "Show less of CA_BUNDLE" })).toHaveAttribute("aria-expanded", "true");
  });

  // @openspec ui/environment#a-long-value
  it("closes an opened value with Show less", async () => {
    valueHeights({ scrollHeight: 90, clientHeight: 54 });
    routesWith(page([caBundle]));
    renderEnvironment();
    await openVariables();
    fireEvent.click(screen.getByRole("button", { name: "Show all of CA_BUNDLE" }));

    fireEvent.click(screen.getByRole("button", { name: "Show less of CA_BUNDLE" }));

    expect(screen.getByRole("button", { name: "Show all of CA_BUNDLE" })).toHaveAttribute("aria-expanded", "false");
  });

  it("measures a value again when its box resizes", async () => {
    // The Variables tab starts hidden, and a hidden box measures 0; its
    // values are measured again when it shows, as on a narrower window.
    let resized = () => {};
    vi.stubGlobal(
      "ResizeObserver",
      class {
        callback: () => void;
        constructor(callback: () => void) {
          this.callback = callback;
        }
        observe() {
          resized = this.callback;
        }
        unobserve() {}
        disconnect() {}
      }
    );
    const heights = valueHeights({ scrollHeight: 0, clientHeight: 0 });
    routesWith(page([caBundle]));
    renderEnvironment();
    await openVariables();
    expect(screen.queryByRole("button", { name: /^Show all/ })).not.toBeInTheDocument();

    Object.assign(heights, { scrollHeight: 90, clientHeight: 54 });
    act(() => resized());

    expect(screen.getByRole("button", { name: "Show all of CA_BUNDLE" })).toBeInTheDocument();
  });

  // @openspec ui/environment#a-stack-with-nothing-added
  it("says the stack has no secrets yet, and where they apply", async () => {
    routesWith(page([]));
    renderEnvironment();

    await findTab("Secrets");

    expect(screen.getByText("No secrets in this environment")).toBeVisible();
    expect(screen.getByText("Secrets added here are available to every template in this stack.")).toBeVisible();
  });

  // @openspec ui/environment#a-stack-with-nothing-added
  it("says the stack has no variables yet, and where they apply, on the Variables tab", async () => {
    routesWith(page([awsKey]));
    renderEnvironment();

    await openVariables();

    expect(screen.getByText("No variables in this environment")).toBeVisible();
    expect(screen.getByText("Variables added here are available to every template in this stack.")).toBeVisible();
  });

  // @openspec ui/environment#typing-a-secret
  it("hides a secret's value as it is typed", async () => {
    routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");

    type(valueBox(), "s3cr3t");

    expect(maskOf(valueBox())).toBe("disc");
  });

  // @openspec ui/environment#checking-what-you-typed
  it("shows a secret's value being typed on Show value", async () => {
    routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");
    type(valueBox(), "s3cr3t");

    fireEvent.click(screen.getByRole("button", { name: "Show value" }));

    expect(maskOf(valueBox())).not.toBe("disc");
  });

  // @openspec ui/environment#checking-what-you-typed
  it("hides the next secret's value once one shown is added", async () => {
    routesWith(inTurn(page([]), json(awsKey), page([awsKey])));
    renderEnvironment();
    await findTab("Secrets");
    type(nameBox(), "AWS_SECRET_ACCESS_KEY");
    type(valueBox(), "s3cr3t");
    fireEvent.click(screen.getByRole("button", { name: "Show value" }));

    fireEvent.click(screen.getByRole("button", { name: "Add secret" }));

    await waitFor(() => expect(maskOf(valueBox())).toBe("disc"));
  });

  // @openspec ui/environment#which-of-the-two-you-add
  // @openspec ui/environment#spaces-around-the-name
  it("adds a secret under its trimmed name, marked sensitive", async () => {
    const requests = routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");

    type(nameBox(), "  AWS_SECRET_ACCESS_KEY  ");
    type(valueBox(), "s3cr3t");
    fireEvent.click(screen.getByRole("button", { name: "Add secret" }));

    await waitFor(() =>
      expect(posts(requests)).toEqual([expect.objectContaining({ url: CREDENTIALS, body: { name: "AWS_SECRET_ACCESS_KEY", value: "s3cr3t", sensitive: true } })])
    );
  });

  // @openspec ui/environment#which-of-the-two-you-add
  it("adds a variable from the Variables tab, marked not sensitive", async () => {
    const requests = routesWith(page([]));
    renderEnvironment();
    await openVariables();

    type(nameBox(), "AWS_REGION");
    type(valueBox(), "eu-west-1");
    fireEvent.click(screen.getByRole("button", { name: "Add variable" }));

    await waitFor(() => expect(posts(requests)).toEqual([expect.objectContaining({ body: { name: "AWS_REGION", value: "eu-west-1", sensitive: false } })]));
  });

  // @openspec ui/environment#spaces-and-line-breaks-in-a-value
  it("sends the value exactly as typed, spaces and all", async () => {
    const requests = routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");

    type(nameBox(), "PASSPHRASE");
    type(valueBox(), "  two words  ");
    fireEvent.click(screen.getByRole("button", { name: "Add secret" }));

    await waitFor(() => expect(posts(requests)).toEqual([expect.objectContaining({ body: expect.objectContaining({ value: "  two words  " }) })]));
  });

  // @openspec ui/environment#spaces-and-line-breaks-in-a-value
  it("sends a value of several lines with every line break, the last one too", async () => {
    const requests = routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");

    type(nameBox(), "DEPLOY_KEY");
    type(valueBox(), "-----BEGIN KEY-----\nabc\n");
    fireEvent.click(screen.getByRole("button", { name: "Add secret" }));

    await waitFor(() => expect(posts(requests)).toEqual([expect.objectContaining({ body: expect.objectContaining({ value: "-----BEGIN KEY-----\nabc\n" }) })]));
  });

  // @openspec ui/environment#something-left-out
  it("asks for a value before sending anything", async () => {
    const requests = routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");

    type(nameBox(), "AWS_SECRET_ACCESS_KEY");
    fireEvent.click(screen.getByRole("button", { name: "Add secret" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Name and value are required");
    expect(posts(requests)).toEqual([]);
  });

  // @openspec ui/environment#something-left-out
  it("asks for a name and a value before sending anything", async () => {
    const requests = routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");

    type(nameBox(), "   ");
    type(valueBox(), "s3cr3t");
    fireEvent.click(screen.getByRole("button", { name: "Add secret" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Name and value are required");
    expect(posts(requests)).toEqual([]);
  });

  // @openspec ui/environment#adding-an-entry
  it("empties the form once the entry is added", async () => {
    // Read, created, read again: the create answers on the list's path.
    routesWith(inTurn(page([]), json(awsKey), page([awsKey])));
    renderEnvironment();
    await findTab("Secrets");

    type(nameBox(), "AWS_SECRET_ACCESS_KEY");
    type(valueBox(), "s3cr3t");
    fireEvent.click(screen.getByRole("button", { name: "Add secret" }));

    await waitFor(() => expect(nameBox()).toHaveValue(""));
    expect(valueBox()).toHaveValue("");
  });

  // @openspec ui/environment#adding-an-entry
  it("lists the new entry once it is added", async () => {
    // Read, created, read again: the create answers on the list's path.
    routesWith(inTurn(page([]), json(awsKey), page([awsKey])));
    renderEnvironment();
    await screen.findByText("No secrets in this environment");

    type(nameBox(), "AWS_SECRET_ACCESS_KEY");
    type(valueBox(), "s3cr3t");
    fireEvent.click(screen.getByRole("button", { name: "Add secret" }));

    expect(await screen.findByRole("button", { name: "Delete AWS_SECRET_ACCESS_KEY" })).toBeInTheDocument();
  });

  // @openspec ui/every-page#pressing-it-again
  it("cannot add a second entry while one is being added", async () => {
    routesWith(listThenNoAnswer([]));
    renderEnvironment();
    await findTab("Secrets");

    type(nameBox(), "AWS_SECRET_ACCESS_KEY");
    type(valueBox(), "s3cr3t");
    fireEvent.click(screen.getByRole("button", { name: "Add secret" }));

    await waitFor(() => expect(screen.getByRole("button", { name: "Add secret" })).toBeDisabled());
  });

  // @openspec ui/environment#enter-in-a-value-of-one-line
  it("adds a one-line value on Enter in the Value box", async () => {
    const requests = routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");
    type(nameBox(), "TOKEN");
    type(valueBox(), "abc");

    fireEvent.keyDown(valueBox(), { key: "Enter" });

    await waitFor(() => expect(posts(requests)).toEqual([expect.objectContaining({ body: { name: "TOKEN", value: "abc", sensitive: true } })]));
  });

  // @openspec ui/environment#enter-in-a-value-of-several-lines
  it("leaves Enter as a line break in a value that already spans lines", async () => {
    routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");
    type(nameBox(), "KEY");
    type(valueBox(), "-----BEGIN KEY-----\nabc");

    const notCancelled = fireEvent.keyDown(valueBox(), { key: "Enter" });

    expect(notCancelled).toBe(true);
  });

  // @openspec ui/environment#shift-and-enter
  it("leaves Shift+Enter as a line break in a one-line value", async () => {
    routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");
    type(nameBox(), "KEY");
    type(valueBox(), "abc");

    const notCancelled = fireEvent.keyDown(valueBox(), { key: "Enter", shiftKey: true });

    expect(notCancelled).toBe(true);
  });

  // @openspec ui/environment#a-line-break-at-the-end-of-one-line
  it("notes a one-line value that ends with a line break", async () => {
    routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");

    type(valueBox(), "token\n");

    expect(screen.getByRole("textbox", { name: "Value", description: "Ends with a line break, which is saved as part of the value." })).toBeInTheDocument();
  });

  it("does not note the final line break of a value that spans lines", async () => {
    routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");

    type(valueBox(), "-----BEGIN KEY-----\nabc\n");

    expect(screen.queryByText("Ends with a line break, which is saved as part of the value.")).not.toBeInTheDocument();
  });

  // @openspec ui/every-page#deleting-an-environment-entry
  it("deletes an entry", async () => {
    const requests = routesWith(page([awsKey]), { [`${CREDENTIALS}/cred-AWS_SECRET_ACCESS_KEY`]: noContent() });
    renderEnvironment();

    fireEvent.click(await screen.findByRole("button", { name: "Delete AWS_SECRET_ACCESS_KEY" }));

    await waitFor(() =>
      expect(requests.map((request) => `${request.method} ${request.url}`)).toContain(`DELETE ${CREDENTIALS}/cred-AWS_SECRET_ACCESS_KEY`)
    );
  });

  // @openspec ui/environment#deleting-an-entry
  it("takes a deleted entry off the list", async () => {
    routesWith(inTurn(page([awsKey]), page([])), { [`${CREDENTIALS}/cred-AWS_SECRET_ACCESS_KEY`]: noContent() });
    renderEnvironment();

    fireEvent.click(await screen.findByRole("button", { name: "Delete AWS_SECRET_ACCESS_KEY" }));

    await waitFor(() => expect(screen.queryByText("AWS_SECRET_ACCESS_KEY")).not.toBeInTheDocument());
  });

  // @openspec ui/environment#a-delete-that-fails
  it("keeps an entry listed when its delete fails", async () => {
    routesWith(page([awsKey]), { [`${CREDENTIALS}/cred-AWS_SECRET_ACCESS_KEY`]: serverError() });
    renderEnvironment();
    fireEvent.click(await screen.findByRole("button", { name: "Delete AWS_SECRET_ACCESS_KEY" }));

    await screen.findByRole("alert");

    expect(entryNames()).toEqual(["AWS_SECRET_ACCESS_KEY"]);
  });

  // @openspec ui/every-page#a-request-to-quote
  // @openspec ui/environment#a-delete-that-fails
  it("says why a delete failed, with the request ID", async () => {
    routesWith(page([awsKey]), { [`${CREDENTIALS}/cred-AWS_SECRET_ACCESS_KEY`]: serverError() });
    renderEnvironment();

    fireEvent.click(await screen.findByRole("button", { name: "Delete AWS_SECRET_ACCESS_KEY" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("Internal Server Error Request ID: req-7.");
  });

  // @openspec ui/environment#a-name-openplan-doesnt-take
  it("marks a refused name invalid and says why", async () => {
    routesWith(inTurn(page([]), invalidFields({ pointer: "#/name", detail: "name must be a valid environment variable name" })));
    renderEnvironment();
    await findTab("Secrets");

    type(nameBox(), "1BAD");
    type(valueBox(), "x");
    fireEvent.click(screen.getByRole("button", { name: "Add secret" }));

    expect(await screen.findByRole("textbox", { name: "Name", description: "name must be a valid environment variable name" })).toBeInvalid();
  });

  // @openspec ui/environment#a-name-that-is-taken
  it("says a name the environment already has is taken, on the Name box", async () => {
    const taken = problem(
      {
        type: "https://openplan.run/problems/duplicate-credential-name",
        title: "The credential name is taken",
        status: 409,
        detail: "A credential with this name already exists here.",
        errors: [{ pointer: "#/name", issue: "duplicate", detail: "A credential with this name already exists here." }]
      },
      409
    );
    routesWith(page([awsKey]), { [`POST ${CREDENTIALS}`]: taken });
    renderEnvironment();
    await findTab("Secrets");

    type(nameBox(), "AWS_SECRET_ACCESS_KEY");
    type(valueBox(), "an0th3r");
    fireEvent.click(screen.getByRole("button", { name: "Add secret" }));

    expect(await screen.findByRole("textbox", { name: "Name", description: "A credential with this name already exists here." })).toBeInvalid();
  });

  // @openspec ui/environment#leaving-a-secret-half-typed
  it("keeps a half-typed entry on its tab when someone switches away and back", async () => {
    routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");
    type(nameBox(), "AWS_SECRET_ACCESS_KEY");
    type(valueBox(), "s3cr3t");
    await openVariables();

    fireEvent.click(await findTab("Secrets"));

    expect(nameBox()).toHaveValue("AWS_SECRET_ACCESS_KEY");
    expect(valueBox()).toHaveValue("s3cr3t");
  });

  // @openspec ui/environment#leaving-a-secret-half-typed
  it("does not carry a secret being typed over to the Variables tab", async () => {
    routesWith(page([]));
    renderEnvironment();
    await findTab("Secrets");
    type(valueBox(), "s3cr3t");

    await openVariables();

    // The Secrets tab is hidden now, so this is the Variables tab's box.
    expect(valueBox()).toHaveValue("");
  });
});
