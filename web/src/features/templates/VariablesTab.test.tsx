import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { TemplateVariable } from "../../api/types";
import { buildRevision, buildTemplate, buildVariable } from "../../test/builders";
import { inTurn, problem, stubRoutes } from "../../test/fetch";
import { TEMPLATES, never, page, renderTemplatesPage, revisionsOf, serverError, variablesOf } from "./templatesPageTesting";

// A template's Variables tab (VariablesTab): what the template's latest
// revision asks for.

const vpc = buildTemplate({ id: "tpl-1", name: "vpc", latest_template_revision_id: "rev-1" });

const region = buildVariable("region", { type_expression: "string", required: true, description: "Where the VPC lives" });
const cidrs = buildVariable("subnet_cidrs", { type_expression: "list(string)", has_default: true });
const token = buildVariable("api_token", { sensitive: true });
// Declared without a type.
const extra = buildVariable("extra", { type_expression: "" });

type Answer = Response | (() => Response | Promise<Response>);

/** vpc, whose latest revision rev-1 declares variables; rev-0, newer, declares only "stale". */
function routesWith(variables: Answer = page<TemplateVariable>([region, cidrs, token, extra])) {
  return stubRoutes({
    [TEMPLATES]: page([vpc]),
    [revisionsOf("tpl-1")]: page([buildRevision({ id: "rev-0" }), buildRevision({ id: "rev-1" })]),
    [variablesOf("rev-1")]: variables,
    [variablesOf("rev-0")]: page([buildVariable("stale")])
  });
}

/** One variable's row, by its name, once the tab has loaded. */
async function variableRow(name: string) {
  const table = await screen.findByRole("table");
  return within(table).getByRole("row", { name: new RegExp(`^${name}`) });
}

describe("VariablesTab", () => {
  it("says it is loading the variables until they arrive", async () => {
    routesWith(never);

    renderTemplatesPage("/templates/tpl-1/variables");

    expect(await screen.findByText("Loading variables…")).toBeInTheDocument();
  });

  it("says the variables could not load when the request fails", async () => {
    routesWith(serverError());

    renderTemplatesPage("/templates/tpl-1/variables");

    expect(await screen.findByText("Something went wrong while loading the template's variables.")).toBeInTheDocument();
  });

  it("loads the variables again on Retry", async () => {
    routesWith(inTurn(serverError(), page([region])));
    renderTemplatesPage("/templates/tpl-1/variables");

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await variableRow("region")).toBeInTheDocument();
  });

  it("says the page is not found when the revision's variables are gone", async () => {
    routesWith(problem({ type: "about:blank", title: "Not Found", status: 404 }, 404));

    renderTemplatesPage("/templates/tpl-1/variables");

    expect(await screen.findByRole("heading", { name: "Page not found" })).toBeInTheDocument();
  });

  it("says a template that takes no variables takes none", async () => {
    routesWith(page([]));

    renderTemplatesPage("/templates/tpl-1/variables");

    expect(await screen.findByText("This template takes no variables.")).toBeInTheDocument();
  });

  it("lists the variables of the template's latest revision, not the newest listed", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/variables");

    const table = await screen.findByRole("table");

    expect(within(table).getAllByRole("row").slice(1).map((row) => row.textContent)).toEqual([
      expect.stringMatching(/^region/),
      expect.stringMatching(/^subnet_cidrs/),
      expect.stringMatching(/^api_token/),
      expect.stringMatching(/^extra/)
    ]);
  });

  it("shows a variable's type", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/variables");

    const row = await variableRow("subnet_cidrs");

    expect(row).toHaveTextContent("list(string)");
  });

  it("gives a variable declared without a type as any", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/variables");

    const row = await variableRow("extra");

    expect(row).toHaveTextContent("extraanyoptional");
  });

  it("says a variable without a default is required", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/variables");

    const row = await variableRow("region");

    expect(row).toHaveTextContent("required");
  });

  it("says a variable with a default is optional", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/variables");

    const row = await variableRow("subnet_cidrs");

    expect(row).toHaveTextContent("optional");
  });

  it("marks a sensitive variable", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/variables");

    const row = await variableRow("api_token");

    expect(within(row).getByText("sensitive")).toBeInTheDocument();
  });

  it("does not mark a variable that is not sensitive", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/variables");

    const row = await variableRow("region");

    expect(within(row).queryByText("sensitive")).not.toBeInTheDocument();
  });

  it("shows a variable's description", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/variables");

    const row = await variableRow("region");

    expect(row).toHaveTextContent("Where the VPC lives");
  });

  it("shows the first template's variables on /templates itself", async () => {
    routesWith();

    renderTemplatesPage("/templates");

    expect(await variableRow("region")).toBeInTheDocument();
  });
});
