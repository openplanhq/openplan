import { act, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Template, TemplateLatestSync } from "../../api/types";
import { buildRevision, buildTemplate, viewer } from "../../test/builders";
import { inTurn, page, problem, stubRoutes } from "../../test/fetch";
import { TEMPLATES, never, publisher, renderTemplatesPage, revisionsOf, serverError, templatePageLinks, variablesOf } from "./templatesPageTesting";

// /templates: every registered template in one table, by name. A row says
// which template it is (its name, a tag when another shares the name, and
// owner/repo/path), the branch it follows and the commit it is on, and when
// it last synced or what is wrong with its sync. The name links to the
// template's page.

const OP = { repo_owner: "openplanhq", repo_name: "openplan" };
// Each sync is of the ref its template follows, as nearly every one is.
const synced = (at: string, sourceRef: string): TemplateLatestSync => ({
  status: "up_to_date",
  source_ref: sourceRef,
  error_code: "",
  error_summary: "",
  resolved_commit_sha: "",
  requested_at: at,
  completed_at: at
});
/** A sync of dns's ref, or of sourceRef. One that failed ended, so it has a
    time to show, and must not; one that runs or stalled has none. */
const sync = (status: TemplateLatestSync["status"], sourceRef = "feat/example-openplan-lightsail"): TemplateLatestSync => ({
  status,
  source_ref: sourceRef,
  error_code: "",
  error_summary: "",
  resolved_commit_sha: "",
  requested_at: "2026-12-19T09:00:00Z",
  ...(status === "syncing" || status === "stalled" ? {} : { completed_at: "2026-12-19T09:01:00Z" })
});

const certManager = buildTemplate({
  id: "tpl-1",
  name: "cert-manager",
  ...OP,
  root_path: "examples/openplan-proxmox/cert-manager",
  source_ref: "feat/proxmox-instance-chart",
  latest_template_revision_id: "rev-1",
  latest_commit_sha: "97a093aedbc61e1c8ed7fd781f3d44c6bed220c9",
  latest_sync: synced("2026-12-19T09:00:00Z", "feat/proxmox-instance-chart"),
  tags: ["tls"],
  description: "Certificates from Let's Encrypt"
});
const dns = buildTemplate({
  id: "tpl-2",
  name: "dns",
  ...OP,
  root_path: "examples/openplan-lightsail/dns",
  source_ref: "feat/example-openplan-lightsail",
  latest_template_revision_id: "rev-2",
  latest_commit_sha: "7949c69df95529d704f0ae43e41710b9853b2240"
});
const lightsail = buildTemplate({
  id: "tpl-3",
  name: "openplan",
  ...OP,
  root_path: "examples/openplan-lightsail/openplan",
  source_ref: "feat/example-openplan-lightsail",
  latest_template_revision_id: "rev-3",
  latest_commit_sha: "7949c69df95529d704f0ae43e41710b9853b2240"
});
const proxmox = buildTemplate({
  id: "tpl-4",
  name: "openplan",
  ...OP,
  root_path: "examples/openplan-proxmox/openplan",
  source_ref: "develop",
  latest_template_revision_id: "rev-4",
  latest_commit_sha: "996131d83d3db3e19deb239c9fe3b50f7c49a571"
});
const vpc = buildTemplate({
  id: "tpl-5",
  name: "vpc",
  repo_owner: "vishu42",
  repo_name: "terraform-templates",
  root_path: ".",
  source_ref: "main",
  latest_template_revision_id: "rev-5",
  latest_commit_sha: "e5d8b71c0ffee00000000000000000000000000a"
});

type Answer = Response | (() => Response | Promise<Response>);

/** The templates as the API lists them, each with one revision taking no variables. */
function routesWith(templates: Answer = page<Template>([vpc, proxmox, lightsail, dns, certManager])) {
  return stubRoutes({
    [TEMPLATES]: templates,
    ...Object.fromEntries(
      ["1", "2", "3", "4", "5"].flatMap((n) => [
        [revisionsOf(`tpl-${n}`), page([buildRevision({ id: `rev-${n}`, template_id: `tpl-${n}` })])],
        [variablesOf(`rev-${n}`), page([])]
      ])
    )
  });
}

function templatesTable() {
  return screen.findByRole("table");
}

/** A row's link out to GitHub, by the term it names: Path, Ref or Commit. */
function gitHubLink(name: string, term: string) {
  return within(row(name)).getByRole("link", { name: new RegExp(`^${term}:`) });
}

/** The row of the template whose link's name starts with name. */
function row(name: string) {
  const links = templatePageLinks();
  const link = links.find((candidate) => candidate.textContent?.startsWith(name));
  if (!link) throw new Error(`no row for ${name}`);
  return link.closest("tr")!;
}

function filter(query: string) {
  fireEvent.change(screen.getByRole("searchbox", { name: "Filter templates" }), { target: { value: query } });
}

describe("TemplatesPage", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  // @openspec ui/every-page#still-loading
  it("says it is loading the templates until they arrive", () => {
    routesWith(never);

    renderTemplatesPage("/templates");

    expect(screen.getByRole("status")).toHaveTextContent("Loading templates…");
  });

  // @openspec ui/every-page#a-list-that-cant-be-loaded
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

  // @openspec ui/every-page#a-list-that-cant-be-loaded
  it("loads the templates again on Retry", async () => {
    routesWith(inTurn(serverError() as Response, page([dns]) as Response));
    renderTemplatesPage("/templates");
    await screen.findByText("Something went wrong while loading templates.");

    fireEvent.click(screen.getByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("link", { name: /^dns/ })).toBeInTheDocument();
  });

  it("says the person is not permitted when the API refuses them the templates", async () => {
    routesWith(problem({ type: "about:blank", title: "Forbidden", status: 403 }, 403));

    renderTemplatesPage("/templates");

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  // @openspec ui/templates#the-order-of-the-list
  it("lists the templates by name, each linking to its page", async () => {
    routesWith();
    renderTemplatesPage("/templates");

    await templatesTable();

    // As the API gives them: vpc, openplan (proxmox), openplan (lightsail),
    // dns, cert-manager. By name, ties in the API's order.
    expect(templatePageLinks().map((link) => link.getAttribute("href"))).toEqual([
      "/templates/tpl-1/variables",
      "/templates/tpl-2/variables",
      "/templates/tpl-4/variables",
      "/templates/tpl-3/variables",
      "/templates/tpl-5/variables"
    ]);
  });

  // @openspec ui/templates#where-its-code-is
  it("shows where a template's code lives as owner, repository and path", async () => {
    routesWith();
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(row("cert-manager")).toHaveTextContent("openplanhq/openplan/examples/openplan-proxmox/cert-manager");
  });

  // @openspec ui/templates#code-at-the-top-of-its-repository
  it("shows a template at its repository's root by the repository alone", async () => {
    routesWith();
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(within(row("vpc")).getByTitle("vishu42/terraform-templates")).toBeInTheDocument();
  });

  // @openspec ui/templates#what-it-follows
  it("shows the branch a template follows and the commit it is on", async () => {
    routesWith();
    renderTemplatesPage("/templates");

    await templatesTable();

    // The commit cut to its first seven characters.
    expect(row("cert-manager")).toHaveTextContent(/feat\/proxmox-instance-chart.*97a093a/);
  });

  // @openspec ui/templates#a-name-that-templates-share
  it("tells two templates of one name apart with a tag", async () => {
    routesWith();
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(screen.getByRole("link", { name: "openplan openplan-lightsail" })).toHaveAttribute("href", "/templates/tpl-3/variables");
    expect(screen.getByRole("link", { name: "openplan openplan-proxmox" })).toHaveAttribute("href", "/templates/tpl-4/variables");
  });

  // @openspec ui/templates#a-name-no-other-template-has
  it("gives a name no other template has no tag", async () => {
    routesWith();
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(screen.getByRole("link", { name: "dns" })).toBeInTheDocument();
  });

  // @openspec ui/templates#a-sync-that-succeeded
  it("says when each template last synced", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-12-19T12:00:00Z"));
    routesWith();
    renderTemplatesPage("/templates");

    await templatesTable();

    // Synced at 09:00, three hours before now.
    expect(row("cert-manager")).toHaveTextContent("3 hours ago");
  });

  // @openspec ui/templates#a-sync-that-failed
  it("shows a failed sync in place of the time", async () => {
    routesWith(page([{ ...dns, latest_sync: sync("failed") }]));
    renderTemplatesPage("/templates");

    await templatesTable();

    // The row ends there: no time follows.
    expect(row("dns")).toHaveTextContent(/sync failed$/);
  });

  // @openspec ui/templates#a-sync-that-failed
  it("shows a sync that produced an invalid module as a failed sync", async () => {
    routesWith(page([{ ...dns, latest_sync: sync("invalid") }]));
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(row("dns")).toHaveTextContent(/sync failed$/);
  });

  // @openspec ui/templates#a-sync-that-stalled
  it("shows a sync that stalled", async () => {
    routesWith(page([{ ...dns, latest_sync: sync("stalled") }]));
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(row("dns")).toHaveTextContent("sync stalled");
  });

  // @openspec ui/templates#a-sync-that-is-going
  it("shows a sync that is running", async () => {
    routesWith(page([{ ...dns, latest_sync: sync("syncing") }]));
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(row("dns")).toHaveTextContent("syncing");
  });

  // @openspec ui/templates#a-template-that-never-synced
  it("shows a template registered a moment ago, before any sync, as having no revision and no commit", async () => {
    routesWith(page([{ ...dns, latest_template_revision_id: "", latest_commit_sha: "", latest_sync: null }]));
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(row("dns")).toHaveTextContent("no revision");
    expect(row("dns")).not.toHaveTextContent("7949c69");
  });

  // @openspec ui/templates#a-first-sync-that-is-going
  it("shows a template whose first sync is running as having no revision, not as syncing", async () => {
    routesWith(page([{ ...dns, latest_template_revision_id: "", latest_commit_sha: "", latest_sync: sync("syncing") }]));
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(row("dns")).toHaveTextContent("no revision");
    expect(row("dns")).not.toHaveTextContent("syncing");
  });

  it("says only that the sync failed for a template without a revision whose first sync failed", async () => {
    routesWith(page([{ ...dns, latest_template_revision_id: "", latest_commit_sha: "", latest_sync: sync("failed") }]));
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(row("dns")).not.toHaveTextContent("no revision");
  });

  // @openspec ui/templates#another-branch-or-tag-to-follow
  it("shows a ref change's new branch with the commit the template is still on", async () => {
    // Changed to develop; the sync of develop is still running, so the
    // template is on the lightsail branch's commit until it lands.
    routesWith(page([{ ...dns, source_ref: "develop", latest_sync: sync("syncing", "develop") }]));
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(row("dns")).toHaveTextContent(/develop.*7949c69.*syncing/);
  });

  // @openspec ui/templates#the-commit-it-is-on
  it.each(["syncing", "failed"] as const)("gives the commit a template is on while a later sync is %s", async (status) => {
    routesWith(page([{ ...dns, latest_sync: sync(status) }]));
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(gitHubLink("dns", "Commit")).toHaveAttribute("href", "https://github.com/openplanhq/openplan/commit/7949c69df95529d704f0ae43e41710b9853b2240");
  });

  // @openspec ui/templates#where-its-code-is
  it("links where a template's code lives to its folder on GitHub", async () => {
    routesWith();
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(gitHubLink("cert-manager", "Path")).toHaveAttribute(
      "href",
      "https://github.com/openplanhq/openplan/tree/feat/proxmox-instance-chart/examples/openplan-proxmox/cert-manager"
    );
  });

  it("reads a row's path whole to a screen reader", async () => {
    routesWith();
    renderTemplatesPage("/templates");

    await templatesTable();

    // Named outright: the cut in the middle splits the text into boxes.
    expect(
      within(row("cert-manager")).getByRole("link", { name: "Path: openplanhq/openplan/examples/openplan-proxmox/cert-manager, on GitHub (opens in a new tab)" })
    ).toBeInTheDocument();
  });

  // @openspec ui/templates#what-it-follows
  it("links the branch a template follows to GitHub", async () => {
    routesWith();
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(gitHubLink("cert-manager", "Ref")).toHaveAttribute("href", "https://github.com/openplanhq/openplan/tree/feat/proxmox-instance-chart");
  });

  // @openspec ui/templates#the-commit-it-is-on
  it("links the commit a template is on to GitHub", async () => {
    routesWith();
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(gitHubLink("cert-manager", "Commit")).toHaveAttribute(
      "href",
      "https://github.com/openplanhq/openplan/commit/97a093aedbc61e1c8ed7fd781f3d44c6bed220c9"
    );
  });

  // @openspec ui/templates#a-template-that-never-synced
  it("gives a template with no revision no commit link", async () => {
    routesWith(page<Template>([{ ...dns, latest_template_revision_id: "", latest_commit_sha: "" }]));
    renderTemplatesPage("/templates");

    await templatesTable();

    expect(within(row("dns")).queryByRole("link", { name: /^Commit:/ })).not.toBeInTheDocument();
  });

  // @openspec ui/templates#opening-a-template
  it("opens a template's page from its row", async () => {
    routesWith();
    const router = renderTemplatesPage("/templates");
    await templatesTable();

    fireEvent.click(screen.getByRole("link", { name: "dns" }));

    expect(router.state.location.pathname).toBe("/templates/tpl-2/variables");
  });

  // @openspec ui/templates#what-you-type
  it("narrows the list to the templates whose name matches the filter", async () => {
    routesWith();
    renderTemplatesPage("/templates");
    await templatesTable();

    filter("cert");

    expect(templatePageLinks().map((link) => link.textContent)).toEqual(["cert-manager"]);
  });

  // @openspec ui/templates#what-you-type
  it("keeps the templates whose branch matches the filter", async () => {
    routesWith();
    renderTemplatesPage("/templates");
    await templatesTable();

    filter("feat/");

    // cert-manager's branch is feat/proxmox-…; dns's and the lightsail
    // openplan's feat/example-…
    expect(templatePageLinks().map((link) => link.getAttribute("href"))).toEqual([
      "/templates/tpl-1/variables",
      "/templates/tpl-2/variables",
      "/templates/tpl-3/variables"
    ]);
  });

  // @openspec ui/templates#where-it-matched
  it("marks where the filter matched a template's name", async () => {
    routesWith();
    renderTemplatesPage("/templates");
    await templatesTable();

    filter("manager");

    // The name's link holds only the name; the path beside it ends in it too.
    expect(within(screen.getByRole("link", { name: "cert-manager" })).getByText("manager", { selector: "mark" })).toBeInTheDocument();
  });

  // @openspec ui/templates#where-it-matched
  it("marks where the filter matched a template's path", async () => {
    routesWith();
    renderTemplatesPage("/templates");
    await templatesTable();

    filter("examples");

    // Once, in openplanhq/openplan/examples/…; its branch has no "examples".
    expect(within(row("cert-manager")).getAllByText("examples", { selector: "mark" })).toHaveLength(1);
  });

  // @openspec ui/templates#where-it-matched
  it("marks where the filter matched a template's branch", async () => {
    routesWith();
    renderTemplatesPage("/templates");
    await templatesTable();

    filter("instance");

    // Once, in feat/proxmox-instance-chart; its path has no "instance".
    expect(within(row("cert-manager")).getAllByText("instance", { selector: "mark" })).toHaveLength(1);
  });

  // @openspec ui/templates#coming-back-to-the-list
  it("keeps its filter when the person comes back to the list by the trail", async () => {
    routesWith();
    renderTemplatesPage("/templates");
    await templatesTable();
    filter("cert");
    fireEvent.click(screen.getByRole("link", { name: "cert-manager" }));

    fireEvent.click(await screen.findByRole("link", { name: "Templates" }));

    expect(await screen.findByRole("searchbox", { name: "Filter templates" })).toHaveValue("cert");
  });

  // @openspec ui/templates#coming-back-to-the-list
  it("keeps its filter when the person goes Back to the list", async () => {
    routesWith();
    const router = renderTemplatesPage("/templates");
    await templatesTable();
    filter("cert");
    fireEvent.click(screen.getByRole("link", { name: "cert-manager" }));
    await screen.findByRole("link", { name: "Templates" });

    await act(() => router.navigate(-1));

    expect(await screen.findByRole("searchbox", { name: "Filter templates" })).toHaveValue("cert");
  });

  // What was typed, and the one template it finds. Its name and its branch
  // have tests of their own.
  // @openspec ui/templates#what-you-type
  it.each([
    ["repository", "terraform-templates", "vpc"],
    ["source, from the repository into the path", "openplan/examples/openplan-proxmox/cert", "cert-manager"],
    ["tags", "tls", "cert-manager"],
    ["description", "let's encrypt", "cert-manager"]
  ])("matches the filter against a template's %s", async (_, query, name) => {
    routesWith();
    renderTemplatesPage("/templates");
    await templatesTable();

    filter(query);

    expect(templatePageLinks().map((link) => link.textContent)).toEqual([name]);
  });

  // @openspec ui/templates#no-match
  it("says no template matches a filter that matches none", async () => {
    routesWith();
    renderTemplatesPage("/templates");
    await templatesTable();

    filter("redis");

    expect(screen.getByText("No templates match this filter.")).toBeInTheDocument();
  });

  // @openspec ui/templates#someone-who-may-register-templates
  it("offers Register template to someone who can publish", async () => {
    routesWith();

    renderTemplatesPage("/templates", publisher);

    expect(await screen.findByRole("link", { name: "Register template" })).toHaveAttribute("href", "/templates/new");
  });

  // @openspec ui/templates#someone-who-may-only-look
  it("does not offer Register template to someone who cannot publish", async () => {
    routesWith();
    renderTemplatesPage("/templates", viewer);

    await templatesTable();

    expect(screen.queryByRole("link", { name: "Register template" })).not.toBeInTheDocument();
  });

  describe("with no templates", () => {
    it("says there are none yet", async () => {
      routesWith(page([]));

      renderTemplatesPage("/templates");

      expect(await screen.findByRole("heading", { name: "No templates yet" })).toBeInTheDocument();
    });

    // @openspec ui/templates#no-templates-and-you-may-register-one
    it("tells someone who can publish to register one, and offers it", async () => {
      routesWith(page([]));
      renderTemplatesPage("/templates", publisher);

      await screen.findByText("Register a Terraform module from a Git repository to make it available to your stacks.");

      // The header's and the empty state's.
      expect(screen.getAllByRole("link", { name: "Register template" })).toHaveLength(2);
    });

    // @openspec ui/templates#no-templates-and-you-may-not-register-one
    it("tells someone who cannot publish that templates come from someone who can", async () => {
      routesWith(page([]));

      renderTemplatesPage("/templates", viewer);

      expect(await screen.findByText("Templates appear here once someone who can publish registers one.")).toBeInTheDocument();
    });
  });
});
