import { QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { RouterProvider, createMemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { AuthContext } from "../auth/AuthContext";
import type { Me } from "../auth/types";
import { buildMe } from "../test/builders";
import { testQueryClient } from "../test/render";
import AppShell from "./AppShell";

const platformAdmin = buildMe({ display_name: "Ada Lovelace", global_capabilities: { can_create_stack: true, can_manage_templates: true, can_manage_platform_access: true } });

// The shell at url, with a page under it; /templates is on the canvas.
function renderShell(url: string, me: Me = buildMe(), logout = () => {}) {
  const router = createMemoryRouter(
    [
      {
        element: <AppShell />,
        children: [
          { path: "/stacks", element: <p>the stacks page</p> },
          { path: "/templates", element: <p>the templates page</p>, handle: { canvas: true } }
        ]
      }
    ],
    { initialEntries: [url], future: { v7_relativeSplatPath: true, v7_fetcherPersist: true, v7_normalizeFormMethod: true, v7_partialHydration: true, v7_skipActionErrorRevalidation: true } }
  );
  return render(
    <QueryClientProvider client={testQueryClient()}>
      <AuthContext.Provider value={{ me, status: "authenticated", login: () => {}, logout }}>
        <RouterProvider router={router} future={{ v7_startTransition: true }} />
      </AuthContext.Provider>
    </QueryClientProvider>
  );
}

function navLinks() {
  return screen.getAllByRole("link").filter((link) => link.closest("nav")).map((link) => link.textContent);
}

describe("AppShell", () => {
  it("renders the page under it", () => {
    renderShell("/stacks");

    expect(screen.getByText("the stacks page")).toBeInTheDocument();
  });

  it("offers Stacks and Templates to everyone", () => {
    renderShell("/stacks");

    expect(navLinks()).toEqual(["Stacks", "Templates"]);
  });

  it("offers Access only to someone who manages platform access", () => {
    renderShell("/stacks", platformAdmin);

    expect(navLinks()).toEqual(["Stacks", "Templates", "Access"]);
  });

  it("marks the section the page is in", () => {
    renderShell("/templates");

    expect(screen.getByRole("link", { name: "Templates" })).toHaveAttribute("aria-current", "page");
  });

  it("names who is signed in", () => {
    renderShell("/stacks", platformAdmin);

    expect(within(screen.getByRole("banner")).getByText("Ada Lovelace")).toBeInTheDocument();
  });

  it("logs out from the header", () => {
    const logout = vi.fn();
    renderShell("/stacks", buildMe(), logout);

    fireEvent.click(screen.getByRole("button", { name: "Log out" }));

    expect(logout).toHaveBeenCalledTimes(1);
  });

  it("puts a page its route marks for the canvas on the canvas", () => {
    const { container } = renderShell("/templates");

    expect(container.querySelector("[data-canvas]")).not.toBeNull();
  });

  it("leaves other pages off the canvas", () => {
    const { container } = renderShell("/stacks");

    expect(container.querySelector("[data-canvas]")).toBeNull();
  });

  it("lets the keyboard skip to the page's content", () => {
    renderShell("/stacks");

    expect(screen.getByRole("link", { name: "Skip to content" })).toHaveAttribute("href", "#main-content");
  });
});
