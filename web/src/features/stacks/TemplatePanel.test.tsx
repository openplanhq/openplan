import { act, fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { queryKeys } from "../../api/queryKeys";
import type { StackTemplate } from "../../api/types";
import { buildStackTemplate, buildStackView } from "../../test/builders";
import { inTurn, json, problem, stubRoutes } from "../../test/fetch";
import { renderTemplateSection } from "../../test/render";

// The template's panel at /stacks/stack-1/templates/st-1, over its Runs tab,
// as it finds st-1 in the stack: there, there only once the stack is read
// again (just added, or added from another tab), never there, or gone.

const STACK = "/v1/tenants/tenant-1/stacks/stack-1";

const network = buildStackTemplate({ id: "st-1", workspace_name: "network" });

const page = <T,>(items: T[]) => json({ items, next_cursor: null });
const stackWith = (...templates: StackTemplate[]) => json(buildStackView({}, templates));
const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500);

/** The stack's reads, in turn, with no runs and nothing needing attention. */
function routesWith(stack: () => Response | Promise<Response>) {
  return stubRoutes({
    [STACK]: stack,
    "/v1/tenants/tenant-1/attention": page([]),
    "/v1/tenants/tenant-1/stack-templates/st-1/runs": page([])
  });
}

function renderPanel() {
  return renderTemplateSection("runs", <p>the template's runs</p>);
}

const notInstalled = "That template is not installed on this stack.";

describe("TemplatePanel", () => {
  it("shows the template once the stack, read again, has it", async () => {
    routesWith(inTurn(stackWith(), stackWith(network)));

    renderPanel();

    expect(await screen.findByRole("heading", { level: 2, name: "network" })).toBeInTheDocument();
  });

  it("says it is loading while the stack is read again for a template it lacks", async () => {
    let reads = 0;
    // The first read lacks the template; the next never answers.
    routesWith(() => (reads++ === 0 ? stackWith() : new Promise<Response>(() => {})));

    renderPanel();

    expect(await screen.findByText("Loading template…")).toBeInTheDocument();
  });

  it("says the template is not installed when the stack, read again, still lacks it", async () => {
    routesWith(() => stackWith());

    renderPanel();

    expect(await screen.findByText(notInstalled)).toBeInTheDocument();
  });

  it("reads the stack again only once for a template it lacks", async () => {
    const requests = routesWith(() => stackWith());
    renderPanel();

    await screen.findByText(notInstalled);

    expect(requests.filter((request) => request.url === STACK)).toHaveLength(2);
  });

  it("says the stack failed to load, rather than that the template is not installed, when the read again fails", async () => {
    routesWith(inTurn(stackWith(), serverError()));

    renderPanel();

    expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong while loading this stack.");
  });

  it("reads the stack again on Retry", async () => {
    routesWith(inTurn(stackWith(), serverError(), stackWith(network)));
    renderPanel();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("heading", { level: 2, name: "network" })).toBeInTheDocument();
  });

  // A finished destroy takes the template out of the stack while someone may
  // still be reading its run.
  it("keeps a template it has shown and the stack then lost, as destroyed", async () => {
    routesWith(inTurn(stackWith(network), stackWith()));
    const { queryClient } = renderPanel();
    await screen.findByRole("heading", { level: 2, name: "network" });

    await act(() => queryClient.invalidateQueries({ queryKey: queryKeys.stack("tenant-1", "stack-1") }));

    expect(await screen.findByText("destroyed")).toBeInTheDocument();
  });
});
