import { QueryClientProvider } from "@tanstack/react-query";
import { render, screen, within } from "@testing-library/react";
import { RouterProvider, createMemoryRouter } from "react-router";
import { AuthContext } from "../../auth/AuthContext";
import RequireCapability from "../../auth/RequireCapability";
import type { Me } from "../../auth/types";
import { buildMe } from "../../test/builders";
import { json, problem } from "../../test/fetch";
import { testQueryClient } from "../../test/render";
import RevisionsTab from "./RevisionsTab";
import TemplateScreen, { RegisterTemplateScreen } from "./TemplateScreen";
import TemplatesPage, { TemplatesLayout } from "./TemplatesPage";
import VariablesTab from "./VariablesTab";

// The templates screens' tests share this: the API paths they read, and the
// page mounted as the router mounts it (app/router.tsx), less the shell, the
// guard on reading templates and the old-link redirect, which router.test.tsx
// covers.

export const TEMPLATES = "/v1/tenants/tenant-1/templates";
export const templateAt = (templateID: string) => `${TEMPLATES}/${templateID}`;
export const revisionsOf = (templateID: string) => `${TEMPLATES}/${templateID}/revisions`;
export const syncsOf = (templateID: string) => `${TEMPLATES}/${templateID}/syncs`;
export const variablesOf = (revisionID: string) => `/v1/tenants/tenant-1/template-revisions/${revisionID}/variables`;

export const page = <T,>(items: T[]) => json({ items, next_cursor: null });
export const never = () => new Promise<Response>(() => {});
export const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500, request_id: "req-7" }, 500);

/** Someone who can register, sync, change and delete templates. */
export const publisher = buildMe({ global_capabilities: { can_create_stack: false, can_manage_templates: true, can_read_templates: true, can_manage_platform_access: false } });
/** Someone who can only look. */
export const viewer = buildMe({ global_capabilities: { can_create_stack: false, can_manage_templates: false, can_read_templates: true, can_manage_platform_access: false } });

/** The list's links to template pages, leaving out its rows' links out to GitHub. */
export function templatePageLinks() {
  return within(screen.getByRole("table"))
    .getAllByRole("link")
    .filter((link) => link.getAttribute("href")?.startsWith("/templates/"));
}

/** /templates at url, signed in as me; returns the router, for where it went. */
export function renderTemplatesPage(url: string, me: Me = viewer) {
  const router = createMemoryRouter(
    [
      {
        path: "/templates",
        element: <TemplatesLayout />,
        children: [
          { index: true, element: <TemplatesPage /> },
          {
            path: "new",
            element: <RequireCapability capability="can_manage_templates" mode="route" />,
            children: [{ index: true, element: <RegisterTemplateScreen /> }]
          },
          {
            path: ":templateId",
            element: <TemplateScreen />,
            children: [
              { path: "variables", element: <VariablesTab /> },
              { path: "revisions", element: <RevisionsTab /> }
            ]
          }
        ]
      }
    ],
    { initialEntries: [url] }
  );
  render(
    <QueryClientProvider client={testQueryClient()}>
      <AuthContext.Provider value={{ me, status: "authenticated", login: () => {}, logout: () => {} }}>
        <RouterProvider router={router} />
      </AuthContext.Provider>
    </QueryClientProvider>
  );
  return router;
}
