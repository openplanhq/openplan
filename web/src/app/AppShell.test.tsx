import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { RouterProvider, createMemoryRouter } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { queryKeys } from "../api/queryKeys";
import { AuthContext } from "../auth/AuthContext";
import type { Me } from "../auth/types";
import { admin, buildMe, viewer } from "../test/builders";
import { json, problem, stubRoutes } from "../test/fetch";
import { testQueryClient } from "../test/render";
import AppShell from "./AppShell";

const platformAdmin = { ...admin, display_name: "Ada Lovelace" };

// The shell at url, with a page under it; /templates is on the canvas.
function renderShell(url: string, me: Me = buildMe(), queryClient = testQueryClient()) {
  const router = createMemoryRouter(
    [
      {
        element: <AppShell />,
        children: [
          { path: "/stacks", element: <p>the stacks page</p> },
          { path: "/stacks/stack-1/access", element: <p>who has access to a stack</p> },
          { path: "/templates", element: <p>the templates page</p>, handle: { canvas: true } }
        ]
      }
    ],
    { initialEntries: [url] }
  );
  return render(
    <QueryClientProvider client={queryClient}>
      <AuthContext.Provider value={{ me, status: "authenticated", login: () => {}, logout: () => {} }}>
        <RouterProvider router={router} />
      </AuthContext.Provider>
    </QueryClientProvider>
  );
}

function navLinks() {
  return screen.getAllByRole("link").filter((link) => link.closest("nav")).map((link) => link.textContent);
}

// What the api says it is running.
function running(version: string) {
  return stubRoutes({ "/v1/version": json({ version }) });
}

describe("AppShell", () => {
  beforeEach(() => {
    running("v0.6.0");
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders the page under it", () => {
    renderShell("/stacks");

    expect(screen.getByText("the stacks page")).toBeInTheDocument();
  });

  // @openspec ui/every-page#someone-with-no-role
  it("offers only Stacks to someone with no role", () => {
    renderShell("/stacks");

    expect(navLinks()).toEqual(["Stacks"]);
  });

  // @openspec ui/every-page#someone-with-a-role
  it("offers Templates to someone who may read them", () => {
    renderShell("/stacks", viewer);

    expect(navLinks()).toEqual(["Stacks", "Templates"]);
  });

  // @openspec ui/every-page#a-platform-admin
  it("offers Access only to someone who manages platform access", () => {
    renderShell("/stacks", platformAdmin);

    expect(navLinks()).toEqual(["Stacks", "Templates", "Access"]);
  });

  // @openspec ui/every-page#the-section-you-are-in
  it("marks the section the page is in", () => {
    renderShell("/templates", viewer);

    expect(screen.getByRole("link", { name: "Templates" })).toHaveAttribute("aria-current", "page");
  });

  // A stack's Access is a page of Stacks, not of the platform's Access.
  // @openspec ui/every-page#the-section-you-are-in
  it("marks only the section a page sits under, however deep the page is", () => {
    renderShell("/stacks/stack-1/access", platformAdmin);

    expect(screen.getAllByRole("link", { current: "page" }).map((link) => link.textContent)).toEqual(["Stacks"]);
  });

  // @openspec ui/every-page#who-is-signed-in
  it("names who is signed in", () => {
    renderShell("/stacks", platformAdmin);

    expect(within(screen.getByRole("banner")).getByText("Ada Lovelace")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-release
  it("says which release is running", async () => {
    running("v0.6.0");
    renderShell("/stacks");

    expect(await within(screen.getByRole("banner")).findByText("v0.6.0")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-published-build-that-isnt-a-release
  it("names a build that isn't a release by the start of its commit", async () => {
    running("6aea832e41d07bb29c5f3e8a1d6047f29b3ce581");
    renderShell("/stacks");

    expect(await within(screen.getByRole("banner")).findByText("6aea832e")).toBeInTheDocument();
  });

  it("gives a commit whole on hover, and says it is the API's", async () => {
    running("6aea832e41d07bb29c5f3e8a1d6047f29b3ce581");
    renderShell("/stacks");

    expect(await screen.findByText("6aea832e")).toHaveAttribute("title", "The API is running commit 6aea832e41d07bb29c5f3e8a1d6047f29b3ce581");
  });

  it("says a local build is one", async () => {
    running("dev");
    renderShell("/stacks");

    expect(await within(screen.getByRole("banner")).findByText("dev")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-version-that-isnt-known
  it("names no version while the api hasn't answered", () => {
    stubRoutes({ "/v1/version": () => new Promise<Response>(() => {}) });
    renderShell("/stacks");

    expect(screen.getByRole("banner")).toHaveTextContent(/^openplan StacksAdaLog out$/);
  });

  // Mid-upgrade, a new page can be answered by the api it is replacing.
  // @openspec ui/every-page#a-version-that-isnt-known
  it("names no version, and no error, when the api is too old to say", async () => {
    const queryClient = testQueryClient();
    stubRoutes({ "/v1/version": problem({ type: "about:blank", title: "Not Found", status: 404 }, 404) });
    renderShell("/stacks", buildMe(), queryClient);

    await waitFor(() => expect(queryClient.getQueryState(queryKeys.version)?.status).toBe("error"));

    expect(screen.getByRole("banner")).toHaveTextContent(/^openplan StacksAdaLog out$/);
  });

  it("sends someone whose session has ended to sign in, as any request does", async () => {
    const assign = vi.fn();
    vi.stubGlobal("location", { pathname: "/stacks", search: "", assign });
    stubRoutes({ "/v1/version": problem({ type: "about:blank", title: "Unauthorized", status: 401 }, 401) });
    renderShell("/stacks");

    await waitFor(() => expect(assign).toHaveBeenCalledWith("/signin?return_to=%2Fstacks"));
  });

  it("puts a page its route marks for the canvas on the canvas", () => {
    const { container } = renderShell("/templates");

    expect(container.querySelector("[data-canvas]")).not.toBeNull();
  });

  it("leaves other pages off the canvas", () => {
    const { container } = renderShell("/stacks");

    expect(container.querySelector("[data-canvas]")).toBeNull();
  });

  // @openspec ui/every-page#the-first-tab
  it("offers Skip to content on the first Tab", async () => {
    renderShell("/stacks");

    await userEvent.tab();

    expect(screen.getByRole("link", { name: "Skip to content" })).toHaveFocus();
  });
});
