import { QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import { RouterProvider, createMemoryRouter } from "react-router-dom";
import { AuthContext } from "../../auth/AuthContext";
import RequireCapability from "../../auth/RequireCapability";
import type { Me } from "../../auth/types";
import { buildMe } from "../../test/builders";
import { json, problem } from "../../test/fetch";
import { testQueryClient } from "../../test/render";
import RegisterTemplatePanel from "./RegisterTemplatePanel";
import RevisionsTab from "./RevisionsTab";
import TemplatePanel from "./TemplatePanel";
import TemplatesIndexPanel from "./TemplatesIndexPanel";
import TemplatesPage from "./TemplatesPage";
import VariablesTab from "./VariablesTab";

// The templates screens' tests share this: the API paths they read, and the
// page mounted as the router mounts it (app/router.tsx), less the shell and
// the old-link redirect, which router.test.tsx covers.

export const TEMPLATES = "/v1/tenants/tenant-1/templates";
export const templateAt = (templateID: string) => `${TEMPLATES}/${templateID}`;
export const revisionsOf = (templateID: string) => `${TEMPLATES}/${templateID}/revisions`;
export const syncsOf = (templateID: string) => `${TEMPLATES}/${templateID}/syncs`;
export const variablesOf = (revisionID: string) => `/v1/tenants/tenant-1/template-revisions/${revisionID}/variables`;

export const page = <T,>(items: T[]) => json({ items, next_cursor: null });
export const never = () => new Promise<Response>(() => {});
export const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500, request_id: "req-7" }, 500);

/** Someone who can register, sync, change and delete templates. */
export const publisher = buildMe({ global_capabilities: { can_create_stack: false, can_manage_templates: true, can_manage_platform_access: false } });
/** Someone who can only look. */
export const viewer = buildMe();

/** /templates at url, signed in as me; returns the router, for where it went. */
export function renderTemplatesPage(url: string, me: Me = viewer) {
  const router = createMemoryRouter(
    [
      {
        path: "/templates",
        element: <TemplatesPage />,
        children: [
          { index: true, element: <TemplatesIndexPanel /> },
          {
            path: "new",
            element: <RequireCapability capability="can_manage_templates" mode="route" />,
            children: [{ index: true, element: <RegisterTemplatePanel /> }]
          },
          {
            path: ":templateId",
            element: <TemplatePanel />,
            children: [
              { path: "variables", element: <VariablesTab /> },
              { path: "revisions", element: <RevisionsTab /> }
            ]
          }
        ]
      }
    ],
    { initialEntries: [url], future: { v7_relativeSplatPath: true, v7_fetcherPersist: true, v7_normalizeFormMethod: true, v7_partialHydration: true, v7_skipActionErrorRevalidation: true } }
  );
  render(
    <QueryClientProvider client={testQueryClient()}>
      <AuthContext.Provider value={{ me, status: "authenticated", login: () => {}, logout: () => {} }}>
        <RouterProvider router={router} future={{ v7_startTransition: true }} />
      </AuthContext.Provider>
    </QueryClientProvider>
  );
  return router;
}
