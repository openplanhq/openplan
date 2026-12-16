import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { DeviceAuthorization } from "../api/types";
import { buildMe } from "../test/builders";
import { json, noContent, problem, stubRoutes } from "../test/fetch";
import { renderPage } from "../test/render";
import CliSignInScreen from "./CliSignInScreen";

const CODE = "/v1/auth/device/codes/WDJBMJHT";

// The sign-in priya-macbook is waiting on, with the default session bounds:
// 30 days (2592000 s) at most, 7 days (604800 s) unused.
const waiting: DeviceAuthorization = {
  user_code: "WDJB-MJHT",
  client_name: "priya-macbook",
  created_at: "2026-12-16T09:00:00Z",
  expires_at: "2026-12-16T09:10:00Z",
  session_absolute_seconds: 2_592_000,
  session_idle_seconds: 604_800
};

const notWaiting = () => problem({ type: "about:blank", title: "Not Found", status: 404, detail: "That code isn't waiting. It may have expired or been used already." }, 404);

function open(url: string) {
  return renderPage(<CliSignInScreen />, { url, me: buildMe({ display_name: "Priya", email: "priya@example.com" }) });
}

describe("CliSignInScreen", () => {
  // Only the date is faked, so the page's requests and the typing still run.
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-12-16T09:01:00Z"));
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("asks for the code when the link carries none", () => {
    stubRoutes({});

    open("/cli");

    expect(screen.getByRole("textbox", { name: "Code" })).toBeInTheDocument();
  });

  it("looks a typed code up however it was typed", async () => {
    const requests = stubRoutes({ [CODE]: json(waiting) });
    open("/cli");

    await userEvent.type(screen.getByRole("textbox", { name: "Code" }), "wdjb mjht");
    await userEvent.click(screen.getByRole("button", { name: "Continue" }));

    expect(await screen.findByRole("button", { name: "Approve sign-in" })).toBeInTheDocument();
    expect(requests[0].url).toBe(CODE);
  });

  it("says what a code looks like, without asking the server, when what was typed can't be one", async () => {
    const requests = stubRoutes({});
    open("/cli");

    await userEvent.type(screen.getByRole("textbox", { name: "Code" }), "1234");
    await userEvent.click(screen.getByRole("button", { name: "Continue" }));

    expect(screen.getByRole("alert")).toHaveTextContent("A code is eight letters, like WDJB-MJHT. Check what your terminal printed.");
    expect(requests).toHaveLength(0);
  });

  it("shows the code from the link for checking against the terminal", async () => {
    stubRoutes({ [CODE]: json(waiting) });

    open("/cli?code=WDJB-MJHT");

    expect(await screen.findByLabelText("Code WDJB-MJHT")).toBeInTheDocument();
  });

  it("says who the command line would be signed in as", async () => {
    stubRoutes({ [CODE]: json(waiting) });

    open("/cli?code=WDJB-MJHT");

    expect(await screen.findByRole("definition", { name: "Signing in as" })).toHaveTextContent("Priya (priya@example.com)");
  });

  it("says which machine asked", async () => {
    stubRoutes({ [CODE]: json(waiting) });

    open("/cli?code=WDJB-MJHT");

    expect(await screen.findByRole("definition", { name: "Asked from" })).toHaveTextContent("priya-macbook");
  });

  it("says how long the command line stays signed in", async () => {
    stubRoutes({ [CODE]: json(waiting) });

    open("/cli?code=WDJB-MJHT");

    // 30 days after 16 Dec 2026 is 15 Jan 2027.
    expect(await screen.findByRole("definition", { name: "The CLI stays signed in" })).toHaveTextContent(
      "Until 15 Jan 2027, or 7 days after its last use"
    );
  });

  it("signs the command line in when approved", async () => {
    const requests = stubRoutes({ [CODE]: json(waiting), [`POST ${CODE}/approve`]: noContent() });
    open("/cli?code=WDJB-MJHT");

    await userEvent.click(await screen.findByRole("button", { name: "Approve sign-in" }));

    expect(await screen.findByRole("heading", { name: "The CLI is signed in" })).toBeInTheDocument();
    expect(requests[requests.length - 1]).toMatchObject({ method: "POST", url: `${CODE}/approve` });
  });

  it("tells the command line no when denied", async () => {
    const requests = stubRoutes({ [CODE]: json(waiting), [`POST ${CODE}/deny`]: noContent() });
    open("/cli?code=WDJB-MJHT");

    await userEvent.click(await screen.findByRole("button", { name: "Deny" }));

    expect(await screen.findByRole("heading", { name: "Sign-in denied" })).toBeInTheDocument();
    expect(requests[requests.length - 1]).toMatchObject({ method: "POST", url: `${CODE}/deny` });
  });

  it("says a code isn't waiting when the server doesn't know it", async () => {
    stubRoutes({ [CODE]: notWaiting() });

    open("/cli?code=WDJB-MJHT");

    expect(await screen.findByRole("heading", { name: "That code isn't waiting" })).toBeInTheDocument();
    expect(screen.getByText(/has expired, was already used, or was never given out/)).toHaveTextContent(
      "WDJB-MJHT has expired, was already used, or was never given out."
    );
  });

  it("says a code isn't waiting when it expires before Approve is pressed", async () => {
    stubRoutes({ [CODE]: json(waiting), [`POST ${CODE}/approve`]: notWaiting() });
    open("/cli?code=WDJB-MJHT");

    await userEvent.click(await screen.findByRole("button", { name: "Approve sign-in" }));

    expect(await screen.findByRole("heading", { name: "That code isn't waiting" })).toBeInTheDocument();
  });

  it("says a link's code isn't waiting, without asking the server, when it can't be one", () => {
    const requests = stubRoutes({});

    open("/cli?code=12345678");

    expect(screen.getByRole("heading", { name: "That code isn't waiting" })).toBeInTheDocument();
    expect(requests).toHaveLength(0);
  });

  it("goes back to asking for a code from a code that isn't waiting", async () => {
    stubRoutes({ [CODE]: notWaiting() });
    open("/cli?code=WDJB-MJHT");

    await userEvent.click(await screen.findByRole("button", { name: "Enter another code" }));

    expect(screen.getByRole("textbox", { name: "Code" })).toBeInTheDocument();
  });

  it("keeps the choice on screen and says why when approving fails", async () => {
    stubRoutes({
      [CODE]: json(waiting),
      [`POST ${CODE}/approve`]: problem({ type: "about:blank", title: "Forbidden", status: 403, detail: "A command line's session can't approve a sign-in. Open this in a browser." }, 403)
    });
    open("/cli?code=WDJB-MJHT");

    await userEvent.click(await screen.findByRole("button", { name: "Approve sign-in" }));

    expect(await screen.findByRole("alert")).toHaveTextContent("A command line's session can't approve a sign-in. Open this in a browser.");
    await waitFor(() => expect(screen.getByRole("button", { name: "Approve sign-in" })).toBeEnabled());
  });

  it("offers to retry when the code can't be looked up", async () => {
    stubRoutes({ [CODE]: problem({ type: "about:blank", title: "Internal Server Error", status: 500, request_id: "req-1" }, 500) });

    open("/cli?code=WDJB-MJHT");

    expect(await screen.findByRole("button", { name: "Retry" })).toBeInTheDocument();
  });
});
