import { createBrowserRouter, Navigate, redirect } from "react-router";
import type { RouteObject } from "react-router";
import AppShell from "./AppShell";
import type { RouteHandle } from "./AppShell";
import NotFound from "./NotFound";
import RequireCapability from "../auth/RequireCapability";
import SessionProvider from "../auth/SessionProvider";
import SignInScreen from "../auth/SignInScreen";
import StacksLayout from "../features/stacks/StacksLayout";
import StacksListScreen from "../features/stacks/StacksListScreen";
import StackAttentionScreen from "../features/stacks/StackAttentionScreen";
import StackPage from "../features/stacks/StackPage";
import StackIndexPanel from "../features/stacks/StackIndexPanel";
import AddStackTemplateScreen from "../features/stacks/AddStackTemplateScreen";
import TemplatePanel from "../features/stacks/TemplatePanel";
import TemplateRunsTab from "../features/stacks/TemplateRunsTab";
import TemplateVariablesTab from "../features/stacks/TemplateVariablesTab";
import TemplateEnvironmentTab from "../features/stacks/TemplateEnvironmentTab";
import TemplateSettingsTab from "../features/stacks/TemplateSettingsTab";
import ChangeRevisionScreen from "../features/stacks/ChangeRevisionScreen";
import EnvironmentScreen from "../features/stacks/EnvironmentScreen";
import CloudCredentialsScreen from "../features/stacks/CloudCredentialsScreen";
import TemplateCloudCredentialsTab from "../features/stacks/TemplateCloudCredentialsTab";
import RevisionsTab from "../features/templates/RevisionsTab";
import TemplatesPage, { TemplatesLayout } from "../features/templates/TemplatesPage";
import TemplateScreen, { RegisterTemplateScreen } from "../features/templates/TemplateScreen";
import { templatePath } from "../features/templates/templateRoutes";
import RegistryVariablesTab from "../features/templates/VariablesTab";
import RunDetailScreen from "../features/runs/RunDetailScreen";
import StackAccessScreen from "../features/stacks/StackAccessScreen";
import StackSettingsScreen from "../features/stacks/StackSettingsScreen";
import PlatformAccessScreen from "../features/access/PlatformAccessScreen";
import CreateStackScreen from "../features/stacks/CreateStackScreen";
// The design system gallery is a development-only route, and deliberately a
// sibling of "/" rather than a child: everything under "/" renders inside
// SessionProvider, which cannot resolve without a signed-in session, so a
// nested styleguide would never mount locally.
//
// It is imported dynamically inside the DEV branch rather than statically at
// the top of this file. A static import would tree-shake its JavaScript out
// of production but NOT its stylesheet — CSS imports are side effects and
// survive tree-shaking, which shipped ~3KB of gallery layout to every user.
// With the import inside a statically-false branch, Rollup drops the chunk
// entirely and no CSS is emitted.
const devRoutes: RouteObject[] = import.meta.env.DEV
  ? [
      {
        path: "/styleguide",
        lazy: async () => ({ Component: (await import("../dev/StyleGuide")).default })
      }
    ]
  : [];

// "/" is not a screen — the design spec's route map has no row for it — but
// it is where a bare sign-in and a manually typed origin both land, so it has
// to send the visitor somewhere. This is a loader redirect rather than a
// <Navigate> element so react-router resolves it before rendering anything:
// the shell never flashes an empty index.
//
// Routes that need a capability are wrapped in a <RequireCapability mode="route"> layout route.
// The pages redesigned on openplan UI, which the shell puts on the grey canvas.
const canvas: RouteHandle = { canvas: true };

const routeConfig: RouteObject[] = [
  ...devRoutes,
  // A sibling of "/", not a child, for the same reason /styleguide is one:
  // everything under "/" renders inside SessionProvider, which resolves only
  // with a session — and this is the screen you are shown because you have
  // none. Nested, it could never mount.
  { path: "/signin", element: <SignInScreen /> },
  {
    path: "/",
    element: <SessionProvider />,
    children: [
      {
        element: <AppShell />,
        children: [
          { index: true, loader: () => redirect("/stacks") },
          {
            element: <StacksLayout />,
            children: [
              { path: "stacks", element: <StacksListScreen />, handle: canvas },
              // A static segment, so it outranks stacks/:stackId below.
              { path: "stacks/attention", element: <StackAttentionScreen />, handle: canvas },
              {
                path: "stacks/new",
                element: <RequireCapability capability="can_create_stack" mode="route" />,
                handle: canvas,
                children: [{ index: true, element: <CreateStackScreen /> }]
              },
              {
                path: "stacks/:stackId",
                element: <RequireCapability capability="can_view" mode="route" />,
                children: [
                  // The stack's one page: its templates in the rail, and beside
                  // them the panel every route below draws into, a template's or
                  // one of the stack's own sections.
                  {
                    element: <StackPage />,
                    handle: canvas,
                    children: [
                      { index: true, element: <StackIndexPanel /> },
                      // The old template list is the stack's page now.
                      { path: "templates", loader: ({ params }) => redirect(`/stacks/${params.stackId}`) },
                      {
                        path: "templates/new",
                        element: <RequireCapability capability="can_operate" mode="route" />,
                        children: [{ index: true, element: <AddStackTemplateScreen /> }]
                      },
                      // A run nests under runs/ so Runs stays lit while reading
                      // one, and Change revision under the template so Settings
                      // does; the index sends you to Runs.
                      {
                        path: "templates/:stackTemplateId",
                        element: <TemplatePanel />,
                        children: [
                          { index: true, element: <Navigate to="runs" replace /> },
                          { path: "runs", element: <TemplateRunsTab /> },
                          { path: "runs/:runNumber", element: <RunDetailScreen /> },
                          { path: "variables", element: <TemplateVariablesTab /> },
                          {
                            path: "environment",
                            element: <RequireCapability capability="can_manage_access" mode="route" />,
                            children: [{ index: true, element: <TemplateEnvironmentTab /> }]
                          },
                          { path: "cloud-credentials", element: <TemplateCloudCredentialsTab /> },
                          { path: "settings", element: <TemplateSettingsTab /> },
                          {
                            path: "change-revision",
                            element: <RequireCapability capability="can_operate" mode="route" />,
                            children: [{ index: true, element: <ChangeRevisionScreen /> }]
                          }
                        ]
                      },
                      // The stack's own sections, in the same panel, so the rail
                      // and the stack's header stay where they were. Cloud
                      // credentials is everyone's who can view the stack: a
                      // viewer reads it, and only its writes need more.
                      {
                        path: "environment",
                        element: <RequireCapability capability="can_manage_access" mode="route" />,
                        children: [{ index: true, element: <EnvironmentScreen /> }]
                      },
                      { path: "cloud-credentials", element: <CloudCredentialsScreen /> },
                      {
                        path: "access",
                        element: <RequireCapability capability="can_manage_access" mode="route" />,
                        children: [{ index: true, element: <StackAccessScreen /> }]
                      },
                      {
                        path: "settings",
                        element: <RequireCapability capability="can_manage_access" mode="route" />,
                        children: [{ index: true, element: <StackSettingsScreen /> }]
                      }
                    ]
                  }
                ]
              }
            ]
          },
          // Every registered template in a list, and a page for each and for
          // registering one. "new" is a static segment, so it is matched
          // before a template id.
          {
            path: "templates",
            element: <RequireCapability capability="can_read_templates" mode="route" />,
            handle: canvas,
            children: [
              {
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
                      // A loader redirect, so the old /templates/:id links land
                      // on Variables before anything renders.
                      { index: true, loader: ({ params }) => redirect(templatePath(params.templateId ?? "")) },
                      { path: "variables", element: <RegistryVariablesTab /> },
                      { path: "revisions", element: <RevisionsTab /> }
                    ]
                  }
                ]
              }
            ]
          },
          // Platform roles, for people who manage platform access.
          {
            path: "access",
            element: <RequireCapability capability="can_manage_platform_access" mode="route" />,
            handle: canvas,
            children: [{ index: true, element: <PlatformAccessScreen /> }]
          },
          { path: "*", element: <NotFound /> }
        ]
      }
    ]
  }
];

export const router = createBrowserRouter(routeConfig);
