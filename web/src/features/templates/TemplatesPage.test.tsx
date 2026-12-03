import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { Template } from "../../api/types";
import { buildRevision, buildTemplate } from "../../test/builders";
import { inTurn, problem, stubRoutes } from "../../test/fetch";
import { TEMPLATES, never, page, publisher, renderTemplatesPage, revisionsOf, serverError, variablesOf, viewer } from "./templatesPageTesting";

// /templates: the list on the left (TemplateList), and on the right the
// selected template's panel, or with none in the URL the first one's
// (TemplatesIndexPanel).

const vpc = buildTemplate({ id: "tpl-1", name: "vpc", repo_owner: "acme", repo_name: "network", source_ref: "main", latest_template_revision_id: "rev-1" });
const dns = buildTemplate({ id: "tpl-2", name: "dns", repo_owner: "acme", repo_name: "edge", source_ref: "v2", latest_template_revision_id: "rev-2", tags: ["route53"] });
const cache = buildTemplate({ id: "tpl-3", name: "cache", repo_owner: "acme", repo_name: "data", latest_template_revision_id: "rev-3", description: "Redis for a service" });

type Answer = Response | (() => Response | Promise<Response>);

/** The templates as the API lists them, each with one revision taking no variables. */
function routesWith(templates: Answer = page<Template>([vpc, dns, cache])) {
  return stubRoutes({
    [TEMPLATES]: templates,
    [revisionsOf("tpl-1")]: page([buildRevision({ id: "rev-1", template_id: "tpl-1" })]),
    [revisionsOf("tpl-2")]: page([buildRevision({ id: "rev-2", template_id: "tpl-2" })]),
    [revisionsOf("tpl-3")]: page([buildRevision({ id: "rev-3", template_id: "tpl-3" })]),
    [revisionsOf("tpl-9")]: page([]),
    [variablesOf("rev-1")]: page([]),
    [variablesOf("rev-2")]: page([]),
    [variablesOf("rev-3")]: page([])
  });
}

function templateList() {
  return screen.findByRole("list", { name: "Templates" });
}

function row(name: string) {
  return within(screen.getByRole("list", { name: "Templates" })).getByRole("link", { name: new RegExp(`^${name}`) });
}

function filter(query: string) {
  fireEvent.change(screen.getByRole("searchbox", { name: "Filter templates" }), { target: { value: query } });
}

/** The panel's heading: the template it shows. */
function panelHeading() {
  return screen.findByRole("heading", { level: 2 });
}

describe("TemplatesPage", () => {
  it("says it is loading the templates until they arrive", () => {
    routesWith(never);

    renderTemplatesPage("/templates");

    expect(screen.getByRole("status")).toHaveTextContent("Loading templates…");
  });

  it("says the templates could not load when the request fails", async () => {
    routesWith(serverError());

    renderTemplatesPage("/templates");

    expect(await screen.findByText("Something went wrong while loading templates.")).toBeInTheDocument();
  });

  it("keeps Register template in the header while the templates load", () => {
    routesWith(never);

    renderTemplatesPage("/templates", publisher);

    expect(screen.getByRole("link", { name: "Register template" })).toBeInTheDocument();
  });

  it("keeps Register template in the header when the templates fail to load", async () => {
    routesWith(serverError());
    renderTemplatesPage("/templates", publisher);

    await screen.findByText("Something went wrong while loading templates.");

    expect(screen.getByRole("link", { name: "Register template" })).toBeInTheDocument();
  });

  it("loads the templates again on Retry", async () => {
    routesWith(inTurn(serverError(), page([vpc])));
    renderTemplatesPage("/templates");

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await templateList()).toHaveTextContent("vpc");
  });

  it("says the person is not permitted when the API refuses them the templates", async () => {
    routesWith(problem({ type: "about:blank", title: "Forbidden", status: 403 }, 403));

    renderTemplatesPage("/templates");

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  it("lists the templates by name", async () => {
    routesWith();
    renderTemplatesPage("/templates");

    const list = await templateList();

    // vpc, dns, cache as the API gives them; cache, dns, vpc by name.
    expect(within(list).getAllByRole("link").map((link) => link.getAttribute("href"))).toEqual([
      "/templates/tpl-3/variables",
      "/templates/tpl-2/variables",
      "/templates/tpl-1/variables"
    ]);
  });

  it("shows each template's repository and the ref it follows", async () => {
    routesWith();
    renderTemplatesPage("/templates");

    await templateList();

    expect(row("dns")).toHaveTextContent("acme/edge·v2");
  });

  it("draws the first template by name on /templates itself", async () => {
    routesWith();

    renderTemplatesPage("/templates");

    expect(await panelHeading()).toHaveTextContent("cache");
  });

  it("marks the first template as selected on /templates itself", async () => {
    routesWith();
    renderTemplatesPage("/templates");

    await templateList();

    expect(row("cache")).toHaveAttribute("aria-current", "true");
  });

  it("opens the template a row names", async () => {
    routesWith();
    renderTemplatesPage("/templates");
    await templateList();

    fireEvent.click(row("vpc"));

    expect(await screen.findByRole("heading", { level: 2, name: "vpc" })).toBeInTheDocument();
  });

  it("marks the template in the URL as selected", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-2/variables");

    await templateList();

    expect(row("dns")).toHaveAttribute("aria-current", "true");
  });

  it("links each row to the tab the page is on", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-2/revisions");

    await templateList();

    expect(row("vpc")).toHaveAttribute("href", "/templates/tpl-1/revisions");
  });

  it("narrows the list to the templates whose name matches the filter", async () => {
    routesWith();
    renderTemplatesPage("/templates");
    const list = await templateList();

    filter("VP");

    expect(within(list).getAllByRole("link").map((link) => link.textContent)).toEqual([expect.stringMatching(/^vpc/)]);
  });

  it("matches the filter against a template's repository", async () => {
    routesWith();
    renderTemplatesPage("/templates");
    const list = await templateList();

    filter("acme/edge");

    expect(within(list).getAllByRole("link").map((link) => link.textContent)).toEqual([expect.stringMatching(/^dns/)]);
  });

  it("matches the filter against a template's tags", async () => {
    routesWith();
    renderTemplatesPage("/templates");
    const list = await templateList();

    filter("route53");

    expect(within(list).getAllByRole("link").map((link) => link.textContent)).toEqual([expect.stringMatching(/^dns/)]);
  });

  it("matches the filter against a template's description", async () => {
    routesWith();
    renderTemplatesPage("/templates");
    const list = await templateList();

    filter("redis");

    expect(within(list).getAllByRole("link").map((link) => link.textContent)).toEqual([expect.stringMatching(/^cache/)]);
  });

  it("says no template matches a filter that matches none", async () => {
    routesWith();
    renderTemplatesPage("/templates");
    await templateList();

    filter("kafka");

    expect(screen.getByText("No templates match this filter.")).toBeInTheDocument();
  });

  it("marks a template whose latest sync failed", async () => {
    routesWith(page([{ ...vpc, latest_sync: { status: "failed", error_summary: "", resolved_commit_sha: "", requested_at: "2026-03-14T09:13:00Z" } }]));
    renderTemplatesPage("/templates");

    await templateList();

    expect(row("vpc")).toHaveTextContent("sync failed");
  });

  it("marks a template whose latest sync produced an invalid module as a failed sync", async () => {
    routesWith(page([{ ...vpc, latest_sync: { status: "invalid", error_summary: "", resolved_commit_sha: "", requested_at: "2026-03-14T09:13:00Z" } }]));
    renderTemplatesPage("/templates");

    await templateList();

    expect(row("vpc")).toHaveTextContent("sync failed");
  });

  it("marks a template whose latest sync stalled", async () => {
    routesWith(page([{ ...vpc, latest_sync: { status: "stalled", error_summary: "", resolved_commit_sha: "", requested_at: "2026-03-14T09:13:00Z" } }]));
    renderTemplatesPage("/templates");

    await templateList();

    expect(row("vpc")).toHaveTextContent("sync stalled");
  });

  it("says a template no sync has produced a revision for has no revision", async () => {
    routesWith(page([{ ...vpc, latest_template_revision_id: "" }]));
    renderTemplatesPage("/templates");

    await templateList();

    expect(row("vpc")).toHaveTextContent("no revision");
  });

  it("says only that the sync failed for a template without a revision whose first sync failed", async () => {
    routesWith(
      page([{ ...vpc, latest_template_revision_id: "", latest_sync: { status: "failed", error_summary: "", resolved_commit_sha: "", requested_at: "2026-03-14T09:13:00Z" } }])
    );
    renderTemplatesPage("/templates");

    await templateList();

    expect(row("vpc")).not.toHaveTextContent("no revision");
  });

  it("offers Register template to someone who can publish", async () => {
    routesWith();

    renderTemplatesPage("/templates", publisher);

    expect(await screen.findByRole("link", { name: "Register template" })).toHaveAttribute("href", "/templates/new");
  });

  it("does not offer Register template to someone who cannot publish", async () => {
    routesWith();
    renderTemplatesPage("/templates", viewer);

    await templateList();

    expect(screen.queryByRole("link", { name: "Register template" })).not.toBeInTheDocument();
  });

  describe("with no templates", () => {
    it("says there are none in the list", async () => {
      routesWith(page([]));

      renderTemplatesPage("/templates");

      expect(await screen.findByText("No templates yet.")).toBeInTheDocument();
    });

    it("tells someone who can publish to register one", async () => {
      routesWith(page([]));

      renderTemplatesPage("/templates", publisher);

      expect(await screen.findByText("Register a Terraform module from a Git repository to make it available to your stacks.")).toBeInTheDocument();
    });

    it("offers someone who can publish Register template in the panel too", async () => {
      routesWith(page([]));
      renderTemplatesPage("/templates", publisher);

      await screen.findByRole("heading", { name: "No templates yet" });

      // The header's and the empty panel's.
      expect(screen.getAllByRole("link", { name: "Register template" })).toHaveLength(2);
    });

    it("tells someone who cannot publish that templates come from someone who can", async () => {
      routesWith(page([]));

      renderTemplatesPage("/templates", viewer);

      expect(await screen.findByText("Templates appear here once someone who can publish registers one.")).toBeInTheDocument();
    });
  });

  it("says a template in the URL that is not in the list is not registered", async () => {
    routesWith();

    renderTemplatesPage("/templates/tpl-9/variables");

    expect(await screen.findByText("That template is not registered.")).toBeInTheDocument();
  });

  it("reads the list again when the panel moves to another template, so a change made elsewhere shows", async () => {
    let dnsDescription = "";
    routesWith(() => page([vpc, { ...dns, description: dnsDescription }]));
    renderTemplatesPage("/templates/tpl-1/variables");
    // Once vpc's panel has loaded, someone describes dns elsewhere.
    await screen.findByText("This template takes no variables.");
    dnsDescription = "Zones and records";

    fireEvent.click(row("dns"));

    expect(await screen.findByText("Zones and records")).toBeInTheDocument();
  });
});
