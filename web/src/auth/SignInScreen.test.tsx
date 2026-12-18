import { fireEvent, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { renderPage } from "../test/render";
import { clearLoginAttempts } from "./loginAttempts";
import SignInScreen from "./SignInScreen";

const ATTEMPTS_KEY = "openplan.auth.loginAttempts";

function stubLocation() {
  const location = { pathname: "/signin", search: "", assign: vi.fn(), reload: vi.fn() };
  vi.stubGlobal("location", location);
  return location;
}

// Signs in from /signin with the given return_to, and gives where the browser
// was sent to sign in.
function signInReturningTo(returnTo: string | null): string {
  const location = stubLocation();
  const url = returnTo === null ? "/signin" : `/signin?return_to=${encodeURIComponent(returnTo)}`;
  renderPage(<SignInScreen />, { url, me: null });
  fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
  return location.assign.mock.calls[0][0] as string;
}

// Each test is a fresh page load: no attempts stored, none counted yet.
beforeEach(() => {
  clearLoginAttempts();
});

describe("SignInScreen", () => {
  it("sends the browser to the identity provider, returning to the page asked for", () => {
    expect(signInReturningTo("/stacks/payments?tab=runs")).toBe("/v1/auth/login?return_to=%2Fstacks%2Fpayments%3Ftab%3Druns");
  });

  // encodeURIComponent of /stacks/a%20b: "/" is %2F and "%" is %25.
  it("returns to a percent-encoded page outside the API as written", () => {
    expect(signInReturningTo("/stacks/a%20b")).toBe("/v1/auth/login?return_to=%2Fstacks%2Fa%2520b");
  });

  it("returns to the app's root when no page was asked for", () => {
    expect(signInReturningTo(null)).toBe("/v1/auth/login?return_to=%2F");
  });

  it("counts the trip to the identity provider as a sign-in attempt", () => {
    signInReturningTo("/stacks");

    expect(sessionStorage.getItem(ATTEMPTS_KEY)).toBe("1");
  });

  it("does not count landing on the screen as an attempt", () => {
    stubLocation();

    renderPage(<SignInScreen />, { url: "/signin", me: null });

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
  ])("refuses %s as return_to", (_, returnTo) => {
    expect(signInReturningTo(returnTo)).toBe("/v1/auth/login?return_to=%2F");
  });

  it("explains blocked cookies once sign-in has looped", () => {
    stubLocation();
    sessionStorage.setItem(ATTEMPTS_KEY, "3");

    renderPage(<SignInScreen />, { url: "/signin", me: null });

    expect(screen.getByText("We could not keep you signed in")).toBeInTheDocument();
  });

  it("starts over from the blocked-cookies card, with the count cleared", () => {
    const location = stubLocation();
    sessionStorage.setItem(ATTEMPTS_KEY, "3");
    renderPage(<SignInScreen />, { url: "/signin", me: null });

    fireEvent.click(screen.getByRole("button", { name: "Try again" }));

    expect([sessionStorage.getItem(ATTEMPTS_KEY), location.reload.mock.calls.length]).toEqual([null, 1]);
  });
});
