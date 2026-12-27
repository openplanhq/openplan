import { focusManager } from "@tanstack/react-query";
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { buildMe } from "../test/builders";
import { json, problem, stubFetch } from "../test/fetch";
import { renderPage } from "../test/render";
import { clearLoginAttempts } from "./loginAttempts";
import SignInScreen from "./SignInScreen";

const ATTEMPTS_KEY = "openplan.auth.loginAttempts";
const signedOut = () => problem({ type: "about:blank", title: "Unauthorized", status: 401 }, 401);
const signInButton = () => screen.findByRole("button", { name: "Sign in" });

// A session that ends this many seconds from now.
const sessionFor = (seconds: number) => json(buildMe({ session_expires_at: new Date(Date.now() + seconds * 1000).toISOString() }));

function stubLocation() {
  const location = { pathname: "/signin", search: "", assign: vi.fn(), reload: vi.fn() };
  vi.stubGlobal("location", location);
  return location;
}

// Signs in from /signin with the given return_to, and gives where the browser
// was sent to sign in.
async function signInReturningTo(returnTo: string | null): Promise<string> {
  const location = stubLocation();
  stubFetch(signedOut());
  const url = returnTo === null ? "/signin" : `/signin?return_to=${encodeURIComponent(returnTo)}`;
  renderPage(<SignInScreen />, { url, me: null });
  fireEvent.click(await signInButton());
  return location.assign.mock.calls[0][0] as string;
}

// Each test is a fresh page load: no attempts stored, none counted yet.
beforeEach(() => {
  clearLoginAttempts();
});

describe("SignInScreen", () => {
  it("sends the browser to the identity provider, returning to the page asked for", async () => {
    expect(await signInReturningTo("/stacks/payments?tab=runs")).toBe("/v1/auth/login?return_to=%2Fstacks%2Fpayments%3Ftab%3Druns");
  });

  // encodeURIComponent of /stacks/a%20b: "/" is %2F and "%" is %25.
  it("returns to a percent-encoded page outside the API as written", async () => {
    expect(await signInReturningTo("/stacks/a%20b")).toBe("/v1/auth/login?return_to=%2Fstacks%2Fa%2520b");
  });

  it("returns to the app's root when no page was asked for", async () => {
    expect(await signInReturningTo(null)).toBe("/v1/auth/login?return_to=%2F");
  });

  it("counts the trip to the identity provider as a sign-in attempt", async () => {
    await signInReturningTo("/stacks");

    expect(sessionStorage.getItem(ATTEMPTS_KEY)).toBe("1");
  });

  it("does not count landing on the screen as an attempt", async () => {
    stubLocation();
    stubFetch(signedOut());

    renderPage(<SignInScreen />, { url: "/signin", me: null });
    await signInButton();

    expect(sessionStorage.getItem(ATTEMPTS_KEY)).toBeNull();
  });

  // return_to decides where a fresh session lands, so anything that would
  // leave the app, or restart sign-in, returns to the root instead.
  it.each([
    ["another site", "https://evil.example/"],
    ["a protocol-relative host", "//evil.example/"],
    ["a backslash the parser reads as a host", "/\\evil.example/"],
    ["a relative path", "stacks"],
    ["a javascript: URL", "javascript:alert(1)"],
    ["a control character", "/stacks\t/x"],
    ["the API itself", "/v1"],
    ["an API path, which would restart sign-in", "/v1/auth/login"],
    ["a traversal into the API", "/stacks/../v1/auth/login"],
    ["an encoded traversal into the API", "/stacks/%2e%2e/v1/auth/login"],
    // The server matches the decoded path: %76 is "v", %31 is "1", %2f is "/".
    ["an API path with v percent-encoded", "/%761/auth/login"],
    ["an API path with 1 percent-encoded", "/v%31/stacks"],
    ["a traversal whose slash is encoded", "/stacks/..%2fv1/auth/login"],
    ["an escape that doesn't decode", "/stacks/%zz"],
    ["a dot segment", "/./stacks"]
  ])("refuses %s as return_to", async (_, returnTo) => {
    expect(await signInReturningTo(returnTo)).toBe("/v1/auth/login?return_to=%2F");
  });

  it("explains blocked cookies once sign-in has looped", async () => {
    stubLocation();
    stubFetch(signedOut());
    sessionStorage.setItem(ATTEMPTS_KEY, "3");

    renderPage(<SignInScreen />, { url: "/signin", me: null });

    expect(await screen.findByText("We could not keep you signed in")).toBeInTheDocument();
  });

  it("starts over from the blocked-cookies card, with the count cleared", async () => {
    const location = stubLocation();
    stubFetch(signedOut());
    sessionStorage.setItem(ATTEMPTS_KEY, "3");
    renderPage(<SignInScreen />, { url: "/signin", me: null });

    fireEvent.click(await screen.findByRole("button", { name: "Try again" }));

    expect([sessionStorage.getItem(ATTEMPTS_KEY), location.reload.mock.calls.length]).toEqual([null, 1]);
  });

  it("shows nothing until the server says whether there is a session", () => {
    stubLocation();
    stubFetch(() => new Promise<Response>(() => {}));

    const { container } = renderPage(<SignInScreen />, { url: "/signin", me: null });

    expect(container).toBeEmptyDOMElement();
  });

  it("offers to sign in when the server can't say", async () => {
    stubLocation();
    stubFetch(problem({ type: "about:blank", title: "Service Unavailable", status: 503 }, 503));

    renderPage(<SignInScreen />, { url: "/signin", me: null });

    expect(await signInButton()).toBeInTheDocument();
  });

  // The app sends people here a minute before their session ends. Sending
  // them back would only have it send them here again.
  it("offers to sign in during a session's last minute", async () => {
    stubLocation();
    stubFetch(sessionFor(59));

    renderPage(<SignInScreen />, { url: "/signin", me: null });

    expect(await signInButton()).toBeInTheDocument();
  });

  describe("coming back to its tab", () => {
    afterEach(() => {
      focusManager.setFocused(undefined);
    });
    // Ends once the page is drawn again: the query client tells it on a timer.
    const comeBack = () =>
      act(async () => {
        focusManager.setFocused(false);
        focusManager.setFocused(true);
        await new Promise((drawn) => setTimeout(drawn, 0));
      });

    it("goes in when a session was started in another", async () => {
      stubLocation();
      stubFetch(signedOut(), sessionFor(3600));
      renderPage(<SignInScreen />, { url: "/signin", path: "/signin", me: null });
      await signInButton();

      await comeBack();

      await waitFor(() => expect(screen.queryByRole("button", { name: "Sign in" })).not.toBeInTheDocument());
    });

    it("keeps the button while it asks again", async () => {
      stubLocation();
      stubFetch(signedOut(), () => new Promise<Response>(() => {}));
      renderPage(<SignInScreen />, { url: "/signin", me: null });
      await signInButton();

      await comeBack();

      expect(screen.getByRole("button", { name: "Sign in" })).toBeInTheDocument();
    });
  });
});
