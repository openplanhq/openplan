import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { CredentialMetadata, StackTemplate } from "../../api/types";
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

// What the api says a trust policy names for st-1 when it has an issuer.
const workloadIdentity = {
  issuer: "https://openplan.example.com/oidc",
  plan_subject: "stack:stack-1:install:st-1:phase:plan",
  apply_subject: "stack:stack-1:install:st-1:phase:apply"
};

/** Matches a text that is value and nothing more, so a value cut short or added to fails. */
const whole = (value: string) => new RegExp(`^${value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}$`);

/** The stack with network (st-1) installed, nothing waiting, no runs, and the template's credentials. */
function routesWith(credentials: Answer, stackTemplate: StackTemplate = buildStackTemplate()) {
  return stubRoutes({
    "/v1/tenants/tenant-1/stacks/stack-1": json(buildStackView({ can_manage_access: true }, [stackTemplate])),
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

  // @openspec ui/environment#a-template-with-no-secrets-or-no-variables
  it("says the template's runs use the stack's secrets when it has none of its own", async () => {
    routesWith(page([]));

    renderEnvironmentTab();

    expect(await screen.findByText("Its runs use the stack's secrets.")).toBeVisible();
  });

  // @openspec ui/environment#a-template-with-no-secrets-or-no-variables
  it("says the template's runs use the stack's variables when it has none of its own", async () => {
    routesWith(page<CredentialMetadata>([buildCredential("DB_PASSWORD", { sensitive: true, scope: "stack_template" })]));
    renderEnvironmentTab();

    fireEvent.click(await screen.findByRole("button", { name: "Variables" }));

    expect(screen.getByText("Its runs use the stack's variables.")).toBeVisible();
  });

  // @openspec ui/environment#adding-to-a-template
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

  // @openspec ui/every-page#a-list-that-cant-be-loaded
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

  // @openspec ui/every-page#a-list-that-cant-be-loaded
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

  // @openspec ui/environment#what-a-trust-policy-names
  it("shows the issuer a trust policy names", async () => {
    routesWith(page([]), buildStackTemplate({ workload_identity: workloadIdentity }));

    renderEnvironmentTab();

    expect(await screen.findByRole("definition", { name: "Issuer" })).toHaveTextContent(whole("https://openplan.example.com/oidc"));
  });

  // @openspec ui/environment#what-a-trust-policy-names
  it("shows AWS's audience and the variable that changes it", async () => {
    routesWith(page([]), buildStackTemplate({ workload_identity: workloadIdentity }));

    renderEnvironmentTab();

    // The api doesn't send the audience: the default, named with its override.
    const audience = await screen.findByRole("definition", { name: "Audience" });
    expect(within(audience).getByText("sts.amazonaws.com")).toBeVisible();
    expect(audience).toHaveTextContent("OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE, set here or on the stack, replaces it.");
  });

  // @openspec ui/environment#what-makes-runs-use-it
  it("names the variables that turn it on", async () => {
    routesWith(page([]), buildStackTemplate({ workload_identity: workloadIdentity }));

    renderEnvironmentTab();

    // The names are the ones internal/workloadidentity/aws.go reads, from the
    // stack's Environment and the install's, merged.
    expect(await screen.findByRole("region", { name: "Workload identity" })).toHaveAccessibleDescription(
      "Runs assume an AWS role with this identity when this install's or its stack's Environment sets OPENPLAN_AWS_PROVIDER_AUTH to true and names the role: OPENPLAN_AWS_PLAN_ROLE_ARN and OPENPLAN_AWS_APPLY_ROLE_ARN, or OPENPLAN_AWS_RUN_ROLE_ARN for both."
    );
  });

  // @openspec ui/environment#what-a-trust-policy-names
  it("shows the plan and apply subjects to trust", async () => {
    routesWith(page([]), buildStackTemplate({ workload_identity: workloadIdentity }));

    renderEnvironmentTab();

    expect(await screen.findByRole("definition", { name: "Plan subject" })).toHaveTextContent(whole("stack:stack-1:install:st-1:phase:plan"));
    expect(screen.getByRole("definition", { name: "Apply subject" })).toHaveTextContent(whole("stack:stack-1:install:st-1:phase:apply"));
  });

  // @openspec ui/environment#what-a-trust-policy-names
  it("copies the plan subject", async () => {
    // A browser on https has a clipboard; jsdom has none, as plain http.
    const writeText = vi.fn(() => Promise.resolve());
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    routesWith(page([]), buildStackTemplate({ workload_identity: workloadIdentity }));
    renderEnvironmentTab();

    fireEvent.click(await screen.findByRole("button", { name: "Copy plan subject" }));

    expect(writeText).toHaveBeenCalledWith("stack:stack-1:install:st-1:phase:plan");
  });

  // @openspec ui/environment#what-a-trust-policy-names
  it("offers to copy each value a trust policy names", async () => {
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText: vi.fn() } });
    routesWith(page([]), buildStackTemplate({ workload_identity: workloadIdentity }));
    renderEnvironmentTab();

    await screen.findByRole("region", { name: "Workload identity" });

    expect(screen.getAllByRole("button", { name: /^Copy / }).map((button) => button.getAttribute("aria-label"))).toEqual([
      "Copy issuer",
      "Copy audience",
      "Copy plan subject",
      "Copy apply subject"
    ]);
  });

  // @openspec ui/environment#an-openplan-with-no-issuer
  it("shows no workload identity section when the install has none", async () => {
    routesWith(page([]), buildStackTemplate());
    renderEnvironmentTab();

    await screen.findByText("No secret overrides for this template");

    expect(screen.queryByRole("heading", { name: "Workload identity" })).not.toBeInTheDocument();
  });
});
