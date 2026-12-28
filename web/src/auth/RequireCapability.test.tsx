import { screen } from "@testing-library/react";
import { Outlet, Route, Routes, useOutletContext } from "react-router";
import { describe, expect, it } from "vitest";
import { queryKeys } from "../api/queryKeys";
import { createQueryClient } from "../app/queryClient";
import { buildMe, buildStackView } from "../test/builders";
import { json, problem, stubFetch, stubRoutes } from "../test/fetch";
import { renderPage, testQueryClient } from "../test/render";
import RequireCapability from "./RequireCapability";

const platformEditor = buildMe({ global_capabilities: { can_create_stack: true, can_manage_templates: false, can_read_templates: true, can_manage_platform_access: false } });

// A guarded route, as the router mounts one: the guard, then the page.
function GuardedRoute({ capability }: { capability: "can_view" | "can_operate" }) {
  return (
    <Routes>
      <Route element={<RequireCapability capability={capability} mode="route" />}>
        <Route path="/stacks/:stackId" element={<p>the stack page</p>} />
      </Route>
    </Routes>
  );
}

describe("RequireCapability as a gate", () => {
  it("shows its children to someone with the global capability", () => {
    renderPage(
      <RequireCapability capability="can_create_stack" fallback={<p>no</p>}>
        <button>New stack</button>
      </RequireCapability>,
      { me: platformEditor }
    );

    expect(screen.getByRole("button", { name: "New stack" })).toBeInTheDocument();
  });

  it("shows the fallback instead to someone without it", () => {
    renderPage(
      <RequireCapability capability="can_manage_templates" fallback={<p>Read only</p>}>
        <button>Register</button>
      </RequireCapability>,
      { me: platformEditor }
    );

    expect(screen.getByText("Read only")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Register" })).not.toBeInTheDocument();
  });

  it("shows neither while the stack's capabilities load", () => {
    stubFetch(() => new Promise<Response>(() => {}));

    const { container } = renderPage(
      <RequireCapability capability="can_operate" stackId="stack-1" fallback={<p>Read only</p>}>
        <button>Plan</button>
      </RequireCapability>
    );

    expect(container).toBeEmptyDOMElement();
  });

  it("shows its children once the stack says the person may operate", async () => {
    stubFetch(json(buildStackView({ can_operate: true })));

    renderPage(
      <RequireCapability capability="can_operate" stackId="stack-1" fallback={<p>Read only</p>}>
        <button>Plan</button>
      </RequireCapability>
    );

    expect(await screen.findByRole("button", { name: "Plan" })).toBeInTheDocument();
  });

  it("reads the stack from the route when no stack is named", async () => {
    const requests = stubFetch(json(buildStackView({ can_operate: false })));

    renderPage(
      <RequireCapability capability="can_operate" fallback={<p>Read only</p>}>
        <button>Plan</button>
      </RequireCapability>,
      { url: "/stacks/stack-9", path: "/stacks/:stackId" }
    );

    expect(await screen.findByText("Read only")).toBeInTheDocument();
    expect(requests[0].url).toBe("/v1/tenants/tenant-1/stacks/stack-9");
  });
});

describe("RequireCapability as a route guard", () => {
  it("renders the page for someone allowed", async () => {
    stubFetch(json(buildStackView({ can_view: true })));

    renderPage(<GuardedRoute capability="can_view" />, { url: "/stacks/stack-1" });

    expect(await screen.findByText("the stack page")).toBeInTheDocument();
  });

  it("hands the layout's outlet context through to the page", async () => {
    stubFetch(json(buildStackView({ can_view: true })));
    function Page() {
      return <p>{String(useOutletContext())}</p>;
    }

    renderPage(
      <Routes>
        <Route element={<Outlet context="from the layout" />}>
          <Route element={<RequireCapability capability="can_view" mode="route" />}>
            <Route path="/stacks/:stackId" element={<Page />} />
          </Route>
        </Route>
      </Routes>,
      { url: "/stacks/stack-1" }
    );

    expect(await screen.findByText("from the layout")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-stack-you-cant-see
  it("says not found to someone who may not view the stack, so it never says the stack exists", async () => {
    stubFetch(json(buildStackView({ can_view: false })));

    renderPage(<GuardedRoute capability="can_view" />, { url: "/stacks/stack-1" });

    expect(await screen.findByText("Page not found")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-page-your-role-doesnt-open
  it("says not permitted to a viewer on an operator's page", async () => {
    stubFetch(json(buildStackView({ can_view: true, can_operate: false })));

    renderPage(<GuardedRoute capability="can_operate" />, { url: "/stacks/stack-1" });

    expect(await screen.findByText("Not permitted")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-stack-you-cant-see
  it.each([403, 404])("says not found when the stack answers %i", async (status) => {
    stubFetch(problem({ type: "about:blank", title: "No", status }, status));

    renderPage(<GuardedRoute capability="can_view" />, { url: "/stacks/stack-1" });

    expect(await screen.findByText("Page not found")).toBeInTheDocument();
  });

  it("says not found once a stack read before answers 404, as one deleted since does", async () => {
    stubRoutes({ "/v1/tenants/tenant-1/stacks/stack-1": problem({ type: "about:blank", title: "Not Found", status: 404 }, 404) });
    const queryClient = testQueryClient();
    queryClient.setQueryData(queryKeys.stack("tenant-1", "stack-1"), buildStackView());

    renderPage(<GuardedRoute capability="can_view" />, { url: "/stacks/stack-1", queryClient });

    expect(await screen.findByText("Page not found")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-stack-you-cant-see
  it("says not found on the first 404, without waiting out the retries", async () => {
    stubRoutes({ "/v1/tenants/tenant-1/stacks/stack-1": problem({ type: "about:blank", title: "Not Found", status: 404 }, 404) });
    const queryClient = createQueryClient();
    queryClient.setQueryData(queryKeys.stack("tenant-1", "stack-1"), buildStackView());

    renderPage(<GuardedRoute capability="can_view" />, { url: "/stacks/stack-1", queryClient });

    expect(await screen.findByText("Page not found")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-stack-that-hasnt-loaded
  it("shows nothing until the stack has loaded, rather than a refusal", () => {
    stubFetch(() => new Promise<Response>(() => {}));

    const { container } = renderPage(<GuardedRoute capability="can_operate" />, { url: "/stacks/stack-1" });

    expect(container).toBeEmptyDOMElement();
  });

  it("offers Retry when the stack fails to load", async () => {
    stubFetch(problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500));

    renderPage(<GuardedRoute capability="can_view" />, { url: "/stacks/stack-1" });

    expect(await screen.findByText("Something went wrong while loading this stack.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
  });

  // @openspec ui/every-page#openplan-cant-answer-for-now
  it("says the service is unavailable when the stack answers 503", async () => {
    stubFetch(problem({ type: "about:blank", title: "Service Unavailable", status: 503 }, 503));

    renderPage(<GuardedRoute capability="can_view" />, { url: "/stacks/stack-1" });

    expect(await screen.findByText("Service unavailable")).toBeInTheDocument();
  });
});
