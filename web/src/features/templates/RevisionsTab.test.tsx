import { screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TemplateRevision } from "../../api/types";
import { buildRevision, buildTemplate } from "../../test/builders";
import { inTurn, json, page, stubRoutes } from "../../test/fetch";
import { TEMPLATES, renderTemplatesPage, revisionsOf, variablesOf } from "./templatesPageTesting";

// A template's Revisions tab (RevisionsTab, with RevisionSubject): every
// commit registered, from every branch synced into the template (#747),
// newest first, one line each, and each one's validation.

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
// A feature branch synced into vpc, newer than its latest.
const feature = buildRevision({
  id: "rev-f",
  repo_name: "network",
  source_ref: "feat/nat",
  commit_subject: "Try a NAT instance",
  resolved_commit_sha: "fffffff000000000000000000000000000000000",
  created_at: "2026-03-17T08:00:00Z"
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

/** The table's rows, once the tab has loaded: it has no header row. */
async function revisionRows() {
  const table = await screen.findByRole("table");
  return within(table).getAllByRole("row");
}

afterEach(() => {
  vi.useRealTimers();
});

describe("RevisionsTab", () => {
  // @openspec ui/registered-template#what-stacks-stay-on
  it("says the list holds every commit registered, naming no one ref", async () => {
    routesWith();

    renderTemplatesPage("/templates/tpl-1/revisions");

    expect(await screen.findByText(/^Every commit registered/)).toHaveTextContent(
      "Every commit registered, newest first. A stack keeps the revision it was added with until someone changes it."
    );
  });

  it("has no header row: the column icons say what each is", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/revisions");

    await revisionRows();

    expect(screen.queryAllByRole("columnheader")).toHaveLength(0);
  });

  // @openspec ui/registered-template#where-a-revision-came-from
  it("names the branch each revision was synced from", async () => {
    routesWith([feature, latest]);
    renderTemplatesPage("/templates/tpl-1/revisions");

    const [featureRow, latestRow] = await revisionRows();

    expect(within(featureRow).getByTitle("feat/nat")).toHaveTextContent("feat/nat");
    expect(within(latestRow).getByTitle("main")).toHaveTextContent("main");
  });

  // @openspec ui/registered-template#which-is-the-latest
  it("marks the template's latest, not a newer commit from another branch", async () => {
    routesWith([feature, latest]);
    renderTemplatesPage("/templates/tpl-1/revisions");

    const rows = await revisionRows();

    expect(rows.map((row) => within(row).queryByText("latest") !== null)).toEqual([false, true]);
  });

  // @openspec ui/registered-template#the-order-of-the-list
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

  // The API gives at most 100 at a time, and says where the next ones start.
  // @openspec ui/registered-template#hundreds-of-revisions
  it("lists the revisions past the API's first page", async () => {
    stubRoutes({
      [TEMPLATES]: page([vpc]),
      [revisionsOf("tpl-1")]: inTurn(json({ items: [newest, latest], next_cursor: "after-rev-2" }), page([oldest])),
      [variablesOf("rev-2")]: page([])
    });
    renderTemplatesPage("/templates/tpl-1/revisions");

    const rows = await revisionRows();

    expect(rows).toHaveLength(3);
    expect(rows[2]).toHaveTextContent(/^First cut/);
  });

  // @openspec ui/registered-template#where-a-revision-came-from
  it("links each revision's commit, short, to GitHub", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/revisions");

    const [, row] = await revisionRows();

    expect(within(row).getByRole("link", { name: /2222222/ })).toHaveAttribute("href", "https://github.com/acme/network/commit/2222222000000000000000000000000000000000");
  });

  it("marks the template's latest revision, not the newest listed", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/revisions");

    const rows = await revisionRows();

    expect(rows.map((row) => within(row).queryByText("latest") !== null)).toEqual([false, true, false]);
  });

  // @openspec ui/registered-template#where-a-revision-came-from
  it("says how long ago each revision was registered", async () => {
    // Registered 2026-03-14T05:21Z, seen four days on. Only Date is fake.
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T05:21:00Z"));
    routesWith();
    renderTemplatesPage("/templates/tpl-1/revisions");

    const [, , row] = await revisionRows();

    expect(within(row).getByText("4 days ago")).toHaveAccessibleDescription(/^Registered /);
  });

  it("says nothing of the validation of an active revision", async () => {
    // Registered 2026-03-15, seen three days on.
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T05:21:00Z"));
    routesWith();
    renderTemplatesPage("/templates/tpl-1/revisions");

    const [, row] = await revisionRows();

    // The subject and latest, then the commit, its branch and the time, with
    // nothing between. The time's hidden description follows it in the text;
    // the commit's link says what it is and where it goes in its name.
    expect(row).toHaveTextContent(/^Tag every subnetlatest2222222main3 days ago/);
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

  // @openspec ui/registered-template#a-commit-with-no-subject-line
  it("shows a revision whose commit has no subject by its commit alone", async () => {
    routesWith([newest, { ...latest, commit_subject: "" }]);
    renderTemplatesPage("/templates/tpl-1/revisions");

    const [, row] = await revisionRows();

    // No subject leads the row: only latest, then the commit.
    expect(row).toHaveTextContent(/^latest2222222/);
  });
});
