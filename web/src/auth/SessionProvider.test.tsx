import { QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { getMe } from "../api/client";
import { queryKeys } from "../api/queryKeys";
import { buildMe } from "../test/builders";
import { json, problem, stubFetch } from "../test/fetch";
import { testQueryClient } from "../test/render";
import SessionProvider from "./SessionProvider";

const ATTEMPTS_KEY = "openplan.auth.loginAttempts";
const unauthorized = () => problem({ type: "about:blank", title: "Unauthorized", status: 401 }, 401);
const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500);

function stubLocation() {
  const assign = vi.fn();
  vi.stubGlobal("location", { pathname: "/stacks", search: "", assign });
  return assign;
}

function renderSession(queryClient = testQueryClient()) {
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/stacks"]}>
        <Routes>
          <Route element={<SessionProvider />}>
            <Route path="*" element={<p>the app</p>} />
          </Route>
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>
  );
}

beforeEach(() => {
  sessionStorage.clear();
});

describe("SessionProvider", () => {
  it("renders the app once /v1/me answers", async () => {
    stubFetch(json(buildMe()));

    renderSession();

    expect(await screen.findByText("the app")).toBeInTheDocument();
  });

  it("renders nothing while /v1/me loads", () => {
    stubFetch(() => new Promise<Response>(() => {}));

    const { container } = renderSession();

    expect(container).toBeEmptyDOMElement();
  });

  // @openspec ui/sign-in#a-page-opened-without-a-session
  it("sends a signed-out visitor to sign in", async () => {
    const assign = stubLocation();
    stubFetch(unauthorized());

    renderSession();

    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith("/signin?return_to=%2Fstacks"));
  });

  // @openspec ui/sign-in#three-sign-ins-that-didnt-last
  it("explains blocked cookies once sign-in has looped, instead of going round again", async () => {
    const assign = stubLocation();
    sessionStorage.setItem(ATTEMPTS_KEY, "3");
    stubFetch(unauthorized());

    renderSession();

    expect(await screen.findByText("We could not keep you signed in")).toBeInTheDocument();
    expect(assign).not.toHaveBeenCalled();
  });

  // @openspec ui/sign-in#trying-again-after-that
  it("starts sign-in afresh from the blocked-cookies card", async () => {
    const assign = stubLocation();
    sessionStorage.setItem(ATTEMPTS_KEY, "3");
    stubFetch(unauthorized());
    renderSession();

    fireEvent.click(await screen.findByRole("button", { name: "Try again" }));

    expect([assign.mock.calls.length, sessionStorage.getItem(ATTEMPTS_KEY)]).toEqual([1, null]);
  });

  // @openspec ui/sign-in#any-other-page-when-openplan-cant-say-who-you-are
  it("says authentication failed when /v1/me fails other than 401", async () => {
    stubFetch(serverError());

    renderSession();

    expect(await screen.findByText("Authentication failed. The identity service may be unavailable.")).toBeInTheDocument();
  });

  // @openspec ui/sign-in#any-other-page-when-openplan-cant-say-who-you-are
  it("retries /v1/me from the error, rather than spending a sign-in", async () => {
    const assign = stubLocation();
    stubFetch(serverError(), json(buildMe()));
    renderSession();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("the app")).toBeInTheDocument();
    expect(assign).not.toHaveBeenCalled();
  });

  it("keeps the page when reading /v1/me again fails", async () => {
    // Screens ask again after a role may have changed. The api being down for a
    // moment is no reason to take the page away.
    const queryClient = testQueryClient();
    stubFetch(json(buildMe()), serverError());
    renderSession(queryClient);
    await screen.findByText("the app");

    await act(async () => {
      await queryClient.refetchQueries({ queryKey: queryKeys.me });
      // The query client tells React in a task of its own.
      await new Promise((told) => setTimeout(told));
    });

    expect(screen.getByText("the app")).toBeInTheDocument();
  });

  it("forgets the sign-in attempts once the session holds", async () => {
    sessionStorage.setItem(ATTEMPTS_KEY, "2");
    stubFetch(json(buildMe()));

    renderSession();
    await screen.findByText("the app");

    expect(sessionStorage.getItem(ATTEMPTS_KEY)).toBeNull();
  });
});

// The session's idle bound slides on every request, so the provider
// re-reads /v1/me a minute before the bound it knows, and only when this tab
// has made a request since: asking otherwise would itself renew the session.
describe("SessionProvider re-authentication", () => {
  const T0 = new Date("2026-03-14T05:00:00Z").getTime();
  const at = (minutes: number) => new Date(T0 + minutes * 60_000).toISOString();

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date"] });
    vi.setSystemTime(T0);
  });

  afterEach(() => {
    vi.useRealTimers();
    document.querySelectorAll("[data-unsaved]").forEach((element) => element.remove());
  });

  async function advance(ms: number) {
    await act(() => vi.advanceTimersByTimeAsync(ms));
  }

  // Loads the session, then makes one request of the app's own, as an
  // active tab does.
  async function loadActiveSession(fetchAnswers: Response[]) {
    const requests = stubFetch(...fetchAnswers);
    renderSession();
    await advance(0);
    await act(() => getMe());
    return requests;
  }

  it("sends to sign in at once when the session it loaded has already ended", async () => {
    const assign = stubLocation();
    stubFetch(json(buildMe({ session_expires_at: at(-1) })));

    renderSession();
    await advance(0);

    expect(assign).toHaveBeenCalledWith("/signin?return_to=%2Fstacks");
  });

  it("leaves a quiet tab alone, so its session can end", async () => {
    const assign = stubLocation();
    const requests = stubFetch(json(buildMe({ session_expires_at: at(10) })));
    renderSession();
    await advance(0);

    await advance(11 * 60_000);

    expect([requests.length, assign.mock.calls.length]).toEqual([1, 0]);
  });

  it("re-reads /v1/me a minute before the end for an active tab", async () => {
    stubLocation();
    // The initial read, the app's request, then the re-read.
    const requests = await loadActiveSession([json(buildMe({ session_expires_at: at(10) })), json(buildMe()), json(buildMe({ session_expires_at: at(30) }))]);

    await advance(9 * 60_000);

    expect(requests.length).toBe(3);
  });

  it("stays when the re-read session has moved on", async () => {
    const assign = stubLocation();
    await loadActiveSession([json(buildMe({ session_expires_at: at(10) })), json(buildMe()), json(buildMe({ session_expires_at: at(30) }))]);

    await advance(9 * 60_000);

    expect(assign).not.toHaveBeenCalled();
  });

  // @openspec ui/sign-in#a-session-about-to-end
  it("sends to sign in when the re-read session still ends", async () => {
    const assign = stubLocation();
    await loadActiveSession([json(buildMe({ session_expires_at: at(10) })), json(buildMe()), json(buildMe({ session_expires_at: at(10) }))]);

    await advance(9 * 60_000);

    expect(assign).toHaveBeenCalledWith("/signin?return_to=%2Fstacks");
  });

  // @openspec ui/every-page#a-session-about-to-end
  it("holds off while a form has unsaved changes", async () => {
    stubLocation();
    const requests = await loadActiveSession([json(buildMe({ session_expires_at: at(10) })), json(buildMe()), json(buildMe({ session_expires_at: at(30) }))]);
    document.body.appendChild(document.createElement("form")).dataset.unsaved = "true";

    await advance(9 * 60_000 + 60_000);

    expect(requests.length).toBe(2);
  });

  // @openspec ui/every-page#a-session-about-to-end
  it("stops holding off after two minutes, so the session cannot end unannounced", async () => {
    stubLocation();
    const requests = await loadActiveSession([json(buildMe({ session_expires_at: at(10) })), json(buildMe()), json(buildMe({ session_expires_at: at(30) }))]);
    document.body.appendChild(document.createElement("form")).dataset.unsaved = "true";

    // The 2-minute limit, plus one 5-second retry to notice it.
    await advance(9 * 60_000 + 125_000);

    expect(requests.length).toBe(3);
  });
});
