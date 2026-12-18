import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import type { ReactElement, ReactNode } from "react";
import { MemoryRouter, Route, Routes, useParams } from "react-router-dom";
import { AuthContext } from "../auth/AuthContext";
import type { Me } from "../auth/types";
import TemplatePanel from "../features/stacks/TemplatePanel";
import { buildMe } from "./builders";

// A query client as the app makes one, but failing at once: a test names
// every answer the server gives, so a retry would only ask for one more.
export function testQueryClient(): QueryClient {
  return new QueryClient({ defaultOptions: { queries: { retry: false, refetchOnWindowFocus: false }, mutations: { retry: false } } });
}

interface RenderOptions {
  /** The URL the app is on. */
  url?: string;
  /** The route pattern the element is mounted at, for its params. */
  path?: string;
  /** The signed-in person; null renders outside any session. */
  me?: Me | null;
  queryClient?: QueryClient;
}

/** Renders ui as a page of the app: under a router at url, with a query
    client, and inside a loaded session unless me is null. */
export function renderPage(ui: ReactElement, { url = "/", path = "*", me = buildMe(), queryClient = testQueryClient() }: RenderOptions = {}) {
  const routed = (
    <MemoryRouter initialEntries={[url]} future={{ v7_startTransition: true, v7_relativeSplatPath: true }}>
      <Routes>
        <Route path={path} element={ui} />
      </Routes>
    </MemoryRouter>
  );
  const page =
    me === null ? routed : <AuthContext.Provider value={{ me, status: "authenticated", login: () => {}, logout: () => {} }}>{routed}</AuthContext.Provider>;
  return { queryClient, ...render(<QueryClientProvider client={queryClient}>{page}</QueryClientProvider>) };
}

/** A wrapper for renderHook: a query client and a loaded session. */
export function sessionWrapper(queryClient: QueryClient = testQueryClient(), me: Me = buildMe()) {
  return ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>
      <AuthContext.Provider value={{ me, status: "authenticated", login: () => {}, logout: () => {} }}>{children}</AuthContext.Provider>
    </QueryClientProvider>
  );
}

/** Renders ui as one section of a template's panel, the way the stack's page
    mounts it: under TemplatePanel, which reads the template from the stack,
    at /stacks/stack-1/templates/st-1/<section>. Every other section of the
    template is a line naming it, so a test can see a link or a redirect land.
    A section given as a pattern ("runs/:runNumber") is opened at at ("runs/2"). */
export function renderTemplateSection(section: string, ui: ReactElement, { at = section, ...options }: Omit<RenderOptions, "url" | "path"> & { at?: string } = {}) {
  return renderPage(
    <Routes>
      <Route path="/stacks/:stackId/templates/:stackTemplateId" element={<TemplatePanel />}>
        <Route path={section} element={ui} />
        <Route path=":section" element={<OtherSection />} />
      </Route>
    </Routes>,
    { ...options, url: `/stacks/stack-1/templates/st-1/${at}` }
  );
}

function OtherSection() {
  return <p>the template's {useParams().section} section</p>;
}
