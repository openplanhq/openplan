import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { CredentialMetadata } from "../../api/types";
import { buildCredential, buildStackTemplate, buildStackView } from "../../test/builders";
import { inTurn, json, problem, stubRoutes } from "../../test/fetch";
import { renderTemplateSection } from "../../test/render";
import TemplateEnvironmentTab from "./TemplateEnvironmentTab";

// The template's own Environment: the same tabs and panels as the stack's
// (EnvironmentScreen.test.tsx covers them), over the template's credentials.

const CREDENTIALS = "/v1/tenants/tenant-1/stack-templates/st-1/credentials";

const page = <T,>(items: T[]) => json({ items, next_cursor: null });
const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500);

type Answer = Response | (() => Response | Promise<Response>);

/** The stack with network (st-1) installed, nothing waiting, no runs, and the template's credentials. */
function routesWith(credentials: Answer) {
  return stubRoutes({
    "/v1/tenants/tenant-1/stacks/stack-1": json(buildStackView({ can_manage_access: true }, [buildStackTemplate()])),
    "/v1/tenants/tenant-1/attention": page([]),
    "/v1/tenants/tenant-1/stack-templates/st-1/runs": page([]),
    [CREDENTIALS]: credentials
  });
}

function renderEnvironmentTab() {
  return renderTemplateSection("environment", <TemplateEnvironmentTab />);
}

describe("TemplateEnvironmentTab", () => {
  it("lists the template's own secrets", async () => {
    routesWith(page<CredentialMetadata>([buildCredential("DB_PASSWORD", { sensitive: true, scope: "stack_template" })]));

    renderEnvironmentTab();

    expect(await screen.findByRole("button", { name: "Delete DB_PASSWORD" })).toBeInTheDocument();
  });

  it("says the template's runs use the stack's secrets when it has none of its own", async () => {
    routesWith(page([]));

    renderEnvironmentTab();

    expect(await screen.findByText("Its runs use the stack's secrets.")).toBeVisible();
  });

  it("adds a secret to the template rather than the stack", async () => {
    const requests = routesWith(page([]));
    renderEnvironmentTab();
    await screen.findByText("No secret overrides for this template");

    fireEvent.change(screen.getByRole("textbox", { name: "Name" }), { target: { value: "DB_PASSWORD" } });
    fireEvent.change(screen.getByRole("textbox", { name: "Value" }), { target: { value: "s3cr3t" } });
    fireEvent.click(screen.getByRole("button", { name: "Add secret" }));

    await waitFor(() =>
      expect(requests.filter((request) => request.method === "POST")).toEqual([
        expect.objectContaining({ url: CREDENTIALS, body: { name: "DB_PASSWORD", value: "s3cr3t", sensitive: true } })
      ])
    );
  });

  it("says when the template's environment fails to load, rather than that it has none", async () => {
    routesWith(serverError());

    renderEnvironmentTab();

    expect(await screen.findByText("Something went wrong while loading this template's environment.")).toBeInTheDocument();
  });

  it("offers no form when the template's environment fails to load", async () => {
    routesWith(serverError());
    renderEnvironmentTab();

    await screen.findByRole("button", { name: "Retry" });

    expect(screen.queryByRole("textbox", { name: "Name" })).not.toBeInTheDocument();
  });

  it("loads the template's environment again on Retry", async () => {
    routesWith(inTurn(serverError(), page([])));
    renderEnvironmentTab();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByText("No secret overrides for this template")).toBeInTheDocument();
  });

  it("says the page is not found when the server does not know the template", async () => {
    routesWith(problem({ type: "about:blank", title: "Not Found", status: 404 }, 404));

    renderEnvironmentTab();

    expect(await screen.findByRole("heading", { name: "Page not found" })).toBeInTheDocument();
  });
});
