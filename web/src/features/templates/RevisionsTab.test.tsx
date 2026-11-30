import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { TemplateRevision } from "../../api/types";
import { buildRevision, buildTemplate } from "../../test/builders";
import { stubRoutes } from "../../test/fetch";
import { TEMPLATES, page, renderTemplatesPage, revisionsOf, variablesOf } from "./templatesPageTesting";

// A template's Revisions tab (RevisionsTab, with RevisionSubject): every
// commit registered from its ref, newest first, and each one's validation.

const vpc = buildTemplate({ id: "tpl-1", name: "vpc", repo_owner: "acme", repo_name: "network", source_ref: "release/2", latest_template_revision_id: "rev-2" });

const newest = buildRevision({
  id: "rev-3",
  repo_name: "network",
  commit_subject: "Add NAT gateways",
  resolved_commit_sha: "3333333000000000000000000000000000000000",
  status: "validating",
  created_at: "2026-03-16T08:00:00Z"
});
const latest = buildRevision({
  id: "rev-2",
  repo_name: "network",
  commit_subject: "Tag every subnet",
  resolved_commit_sha: "2222222000000000000000000000000000000000",
  created_at: "2026-03-15T08:00:00Z"
});
const oldest = buildRevision({
  id: "rev-1",
  repo_name: "network",
  commit_subject: "First cut",
  resolved_commit_sha: "1111111000000000000000000000000000000000",
  status: "invalid",
  created_at: "2026-03-14T08:00:00Z"
});

function routesWith(revisions: TemplateRevision[] = [newest, latest, oldest]) {
  return stubRoutes({
    [TEMPLATES]: page([vpc]),
    [revisionsOf("tpl-1")]: page(revisions),
    [variablesOf("rev-2")]: page([])
  });
}

/** The table's rows below its header, once the tab has loaded. */
async function revisionRows() {
  const table = await screen.findByRole("table");
  return within(table).getAllByRole("row").slice(1);
}

describe("RevisionsTab", () => {
  it("says which ref the revisions were registered from", async () => {
    routesWith();

    renderTemplatesPage("/templates/tpl-1/revisions");

    expect(await screen.findByText(/^Every commit registered from/)).toHaveTextContent("Every commit registered from release/2, newest first.");
  });

  it("lists the revisions in the order the API gives them, by their commit subjects", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/revisions");

    const rows = await revisionRows();

    expect(rows.map((row) => row.textContent)).toEqual([
      expect.stringMatching(/^Add NAT gateways/),
      expect.stringMatching(/^Tag every subnet/),
      expect.stringMatching(/^First cut/)
    ]);
  });

  it("links each revision's commit, short, to GitHub", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/revisions");

    const [, row] = await revisionRows();

    expect(within(row).getByRole("link", { name: /^2222222/ })).toHaveAttribute("href", "https://github.com/acme/network/commit/2222222000000000000000000000000000000000");
  });

  it("marks the template's latest revision, not the newest listed", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/revisions");

    const rows = await revisionRows();

    expect(rows.map((row) => within(row).queryByText("latest") !== null)).toEqual([false, true, false]);
  });

  it("says when each revision was registered", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/revisions");

    const [, , row] = await revisionRows();

    expect(row).toHaveTextContent("14 Mar 2026");
  });

  it("says nothing of the validation of an active revision", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/revisions");

    const [, row] = await revisionRows();

    // The subject, the short commit, latest, and the date, with nothing between.
    expect(row).toHaveTextContent(/^Tag every subnet2222222, on GitHub \(opens in a new tab\)latest15 Mar 2026$/);
  });

  it("says a revision is validating", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/revisions");

    const [row] = await revisionRows();

    expect(row).toHaveTextContent("validating");
  });

  it("says a revision is waiting for validation", async () => {
    routesWith([{ ...newest, status: "pending_validation" }, latest]);
    renderTemplatesPage("/templates/tpl-1/revisions");

    const [row] = await revisionRows();

    expect(row).toHaveTextContent("waiting for validation");
  });

  it("says a revision failed validation", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/revisions");

    const [, , row] = await revisionRows();

    expect(row).toHaveTextContent("failed validation");
  });

  it("shows a revision whose commit has no subject by its commit alone", async () => {
    routesWith([newest, { ...latest, commit_subject: "" }]);
    renderTemplatesPage("/templates/tpl-1/revisions");

    const [, row] = await revisionRows();

    expect(row).toHaveTextContent(/^2222222, on GitHub/);
  });
});
