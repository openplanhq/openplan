import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { PlanResourceChange, TemplateRun } from "../../api/types";
import { buildPlanChange, buildRun } from "../../test/builders";
import { inTurn, json, page, problem } from "../../test/fetch";
import { renderRunPage, runPath, serveRun } from "../../test/runPage";

// A run's Changes view, on the run's page: every resource its plan changes,
// filtered by action, each row opening on what changes in it; or, with no
// list, a line saying why.

const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500);

// A plan waiting for approval, its changes listed: it opens on Changes.
function waitingWith(total: number): TemplateRun {
  return buildRun({ operation: "apply", status: "waiting_approval", plan_summary: { add: total, change: 0, destroy: 0 }, plan_changes: { state: "complete", total } });
}

// The same plan once applied.
function appliedWith(total: number): TemplateRun {
  return buildRun({ ...waitingWith(total), status: "completed" });
}

const oldBucket = buildPlanChange({ address: "aws_s3_bucket.old", action: "destroy", action_reason: "delete_because_no_resource_config", before: { bucket: "old" }, after: null });
const web = buildPlanChange({ address: "aws_instance.web", action: "create", before: null, after: { ami: "ami-1" } });
const db = buildPlanChange({ address: "aws_instance.db", action: "create", before: null, after: { ami: "ami-2" } });
// One attribute changes, two stay as they are.
const resized = buildPlanChange({
  address: "aws_instance.app",
  action: "update",
  before: { size: "small", ami: "ami-1", zone: "a" },
  after: { size: "large", ami: "ami-1", zone: "a" }
});

/** count creates, aws_instance.n1 to aws_instance.n<count>. */
function creates(count: number): PlanResourceChange[] {
  return Array.from({ length: count }, (_, index) => buildPlanChange({ address: `aws_instance.n${index + 1}`, action: "create" }));
}

/** Opens run #1 with changes listed, waiting for approval unless run says otherwise. */
function renderChanges(changes: PlanResourceChange[], run: TemplateRun = waitingWith(changes.length)) {
  const requests = serveRun(run, { changes: page(changes) });
  renderRunPage();
  return requests;
}

/** The button on a change's row: its address. */
function resource(address: string) {
  return screen.findByRole("button", { name: address });
}

function addresses() {
  return within(screen.getByRole("table")).getAllByRole("button", { expanded: false }).map((button) => button.textContent);
}

function filter() {
  return screen.findByRole("group", { name: "Show changes by action" });
}

async function openChanges() {
  fireEvent.click(within(await screen.findByRole("group", { name: "Run views" })).getByRole("button", { name: "Changes" }));
}

describe("RunChanges: the list", () => {
  // @openspec ui/run#the-list-of-changes
  it("lists each resource the plan changes", async () => {
    renderChanges([web]);

    expect(await resource("aws_instance.web")).toBeInTheDocument();
  });

  // @openspec ui/run#the-list-of-changes
  // @openspec ui/run#the-order-of-the-changes
  it("lists every resource of a plan whose changes come in several answers", async () => {
    serveRun(waitingWith(2), { changes: inTurn(json({ items: [web], next_cursor: "more" }), page([db])) });

    renderRunPage();

    await resource("aws_instance.db");
    expect(addresses()).toEqual(["aws_instance.web", "aws_instance.db"]);
  });

  // @openspec ui/run#what-happens-to-one-resource
  it("says what a plan waiting for approval would do to each resource", async () => {
    renderChanges([oldBucket]);

    expect(await screen.findByRole("row", { name: /aws_s3_bucket\.old/ })).toHaveTextContent(/^−destroy(?!ed)/);
  });

  // @openspec ui/run#once-it-is-applied
  it("says what an applied plan did to each resource", async () => {
    renderChanges([oldBucket], appliedWith(1));

    expect(await screen.findByRole("row", { name: /aws_s3_bucket\.old/ })).toHaveTextContent(/^−destroyed/);
  });

  // @openspec ui/run#once-it-is-applied
  it("says what an auto-approved apply did to each resource", async () => {
    renderChanges([web], buildRun({ ...appliedWith(1), auto_approve: true }));

    expect(await screen.findByRole("row", { name: /aws_instance\.web/ })).toHaveTextContent(/^\+created/);
  });

  // @openspec ui/run#an-apply-that-didnt-finish
  it("still says what the plan would do to each resource once the run fails", async () => {
    serveRun(buildRun({ operation: "destroy", status: "failed", plan_summary: { add: 0, change: 0, destroy: 1 }, plan_changes: { state: "complete", total: 1 } }), {
      changes: page([oldBucket])
    });
    renderRunPage();

    await openChanges();

    expect(await screen.findByRole("row", { name: /aws_s3_bucket\.old/ })).toHaveTextContent(/^−destroy(?!ed)/);
  });

  // @openspec ui/run#what-happens-to-one-resource
  it("says why a resource changes", async () => {
    renderChanges([oldBucket]);

    expect(await screen.findByRole("row", { name: /aws_s3_bucket\.old/ })).toHaveTextContent("no longer in the configuration");
  });

  // @openspec ui/run#a-plan-that-changes-only-outputs
  it("says when the plan changes no resource, only its outputs", async () => {
    renderChanges([], waitingWith(0));

    expect(await screen.findByText("This plan changes no resources.")).toBeInTheDocument();
  });

  // @openspec ui/run#more-changes-than-openplan-lists
  it("says the list is the first part of a longer plan", async () => {
    serveRun(buildRun({ ...waitingWith(1200), plan_changes: { state: "truncated", total: 1200 } }), { changes: page([web, db]) });

    renderRunPage();

    expect(await screen.findByText("Showing the first 2 of 1200 changes; the plan log has them all.")).toBeInTheDocument();
  });

  // @openspec ui/run#more-than-50-changes
  it("shows the first 50 changes", async () => {
    renderChanges(creates(51));

    await resource("aws_instance.n50");

    expect(screen.queryByRole("button", { name: "aws_instance.n51" })).not.toBeInTheDocument();
  });

  it("offers the rest past the first 50", async () => {
    renderChanges(creates(51));

    expect(await screen.findByRole("button", { name: "Show 1 more" })).toBeInTheDocument();
  });

  // @openspec ui/run#more-than-50-changes
  it("shows the rest on Show more", async () => {
    renderChanges(creates(51));

    fireEvent.click(await screen.findByRole("button", { name: "Show 1 more" }));

    expect(await resource("aws_instance.n51")).toBeInTheDocument();
  });
});

describe("RunChanges: no list", () => {
  // @openspec ui/run#still-loading
  it("says it is loading the changes until they arrive", async () => {
    serveRun(waitingWith(1), { changes: () => new Promise<Response>(() => {}) });

    renderRunPage();

    expect(await screen.findByText("Loading changes…")).toBeInTheDocument();
  });

  // @openspec ui/run#the-changes-cant-be-loaded
  it("says when the changes fail to load", async () => {
    serveRun(waitingWith(1), { changes: serverError() });

    renderRunPage();

    expect(await screen.findByText("Something went wrong while loading this plan's changes.")).toBeInTheDocument();
  });

  // @openspec ui/run#the-changes-cant-be-loaded
  it("loads the changes again on Retry", async () => {
    serveRun(waitingWith(1), { changes: inTurn(serverError(), page([web])) });
    renderRunPage();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await resource("aws_instance.web")).toBeInTheDocument();
  });

  // @openspec ui/run#changes-openplan-cant-list
  it("points to the plan log when openplan can't list the changes", async () => {
    serveRun(buildRun({ ...waitingWith(3), plan_changes: { state: "unavailable", total: null } }));
    renderRunPage();

    await openChanges();

    expect(await screen.findByText("openplan can't list this plan's changes; the plan log has them all.")).toBeInTheDocument();
  });

  it("asks for no list the server could not make", async () => {
    const requests = serveRun(buildRun({ ...waitingWith(3), plan_changes: { state: "unavailable", total: null } }));
    renderRunPage();

    await openChanges();

    await screen.findByText("openplan can't list this plan's changes; the plan log has them all.");
    expect(requests.map((request) => request.url.split("?")[0])).not.toContain(runPath("changes"));
  });

  it("points an auto-approved apply from before the list to its log", async () => {
    serveRun(buildRun({ operation: "apply", auto_approve: true, status: "completed", plan_summary: { add: 1, change: 0, destroy: 0 } }));
    renderRunPage();

    await openChanges();

    expect(await screen.findByText("This run applied before openplan listed an auto-approved apply's changes; its log says what it changed.")).toBeInTheDocument();
  });

  // @openspec ui/run#a-plan-that-isnt-finished
  it("says the changes come once a plan in flight finishes", async () => {
    serveRun(buildRun({ status: "running", step: "planning" }));
    renderRunPage();

    await openChanges();

    expect(await screen.findByText("Changes appear here when the plan finishes.")).toBeInTheDocument();
  });

  // @openspec ui/run#a-plan-that-failed
  it("says a failed plan changes nothing", async () => {
    serveRun(buildRun({ status: "failed" }));
    renderRunPage();

    await openChanges();

    expect(await screen.findByText("The plan failed, so this run changes nothing.")).toBeInTheDocument();
  });
});

describe("RunChanges: filter", () => {
  // @openspec ui/run#one-kind-of-change-at-a-time
  it("offers each kind of action, removals first, named with its count", async () => {
    renderChanges([oldBucket, web, db]);

    const group = await filter();

    expect(within(group).getAllByRole("button")).toEqual([
      within(group).getByRole("button", { name: "All, 3" }),
      within(group).getByRole("button", { name: "Destroy, 1" }),
      within(group).getByRole("button", { name: "Create, 2" })
    ]);
  });

  it("starts on All", async () => {
    renderChanges([oldBucket, web, db]);

    const group = await filter();

    expect(within(group).getByRole("button", { name: "All, 3" })).toHaveAttribute("aria-pressed", "true");
  });

  // @openspec ui/run#one-kind-of-change-at-a-time
  it("shows only the changes of the action chosen", async () => {
    renderChanges([oldBucket, web, db]);

    fireEvent.click(within(await filter()).getByRole("button", { name: "Create, 2" }));

    expect(addresses()).toEqual(["aws_instance.web", "aws_instance.db"]);
  });

  it("marks the action chosen", async () => {
    renderChanges([oldBucket, web, db]);

    fireEvent.click(within(await filter()).getByRole("button", { name: "Create, 2" }));

    expect(within(await filter()).getByRole("button", { name: "Create, 2" })).toHaveAttribute("aria-pressed", "true");
  });

  it("shows every change again on All", async () => {
    renderChanges([oldBucket, web, db]);
    fireEvent.click(within(await filter()).getByRole("button", { name: "Create, 2" }));

    fireEvent.click(within(await filter()).getByRole("button", { name: "All, 3" }));

    expect(addresses()).toEqual(["aws_s3_bucket.old", "aws_instance.web", "aws_instance.db"]);
  });

  // @openspec ui/run#once-it-is-applied
  it("names an applied plan's actions in the past", async () => {
    renderChanges([oldBucket, web, db], appliedWith(3));

    expect(within(await filter()).getByRole("button", { name: "Created, 2" })).toBeInTheDocument();
  });

  it("starts a chosen action on its first 50 changes, whatever was shown before", async () => {
    // 52 changes: All shows them all after Show more; Create's 51 start at 50 again.
    renderChanges([oldBucket, ...creates(51)]);
    fireEvent.click(await screen.findByRole("button", { name: "Show 2 more" }));

    fireEvent.click(within(await filter()).getByRole("button", { name: "Create, 51" }));

    expect(await screen.findByRole("button", { name: "Show 1 more" })).toBeInTheDocument();
  });

  // @openspec ui/run#only-one-kind-of-change
  it("offers no filter when every change is one kind", async () => {
    renderChanges([web, db]);

    await resource("aws_instance.web");

    expect(screen.queryByRole("group", { name: "Show changes by action" })).not.toBeInTheDocument();
  });
});

describe("RunChanges: a change opened", () => {
  // @openspec ui/run#opening-a-resource
  it("opens a row onto what changes in it", async () => {
    renderChanges([resized]);

    fireEvent.click(await resource("aws_instance.app"));

    expect(screen.getByText('size = "small" -> "large"')).toBeInTheDocument();
  });

  it("marks an opened row expanded", async () => {
    renderChanges([resized]);

    fireEvent.click(await resource("aws_instance.app"));

    expect(await resource("aws_instance.app")).toHaveAttribute("aria-expanded", "true");
  });

  it("opens a row clicked anywhere along it", async () => {
    renderChanges([resized]);

    fireEvent.click(await screen.findByRole("row", { name: /aws_instance\.app/ }));

    expect(screen.getByText('size = "small" -> "large"')).toBeInTheDocument();
  });

  it("closes an opened row on a second press", async () => {
    renderChanges([resized]);
    fireEvent.click(await resource("aws_instance.app"));

    fireEvent.click(await resource("aws_instance.app"));

    expect(screen.queryByText('size = "small" -> "large"')).not.toBeInTheDocument();
  });

  // @openspec ui/run#opening-a-resource
  it("counts the attributes that do not change", async () => {
    // ami and zone are the same on both sides.
    renderChanges([resized]);

    fireEvent.click(await resource("aws_instance.app"));

    expect(screen.getByText("# (2 unchanged attributes hidden)")).toBeInTheDocument();
  });

  // @openspec ui/run#opening-a-resource
  it("marks the attribute that forces a replacement", async () => {
    const replaced = buildPlanChange({ address: "aws_instance.web", action: "replace", before: { ami: "ami-1" }, after: { ami: "ami-2" }, replace_paths: [["ami"]] });
    renderChanges([replaced]);

    fireEvent.click(await resource("aws_instance.web"));

    expect(screen.getByText("# forces replacement")).toBeInTheDocument();
  });

  // @openspec ui/run#a-sensitive-value
  it("says (sensitive) where a sensitive value would be", async () => {
    // The list carries "(sensitive)" itself: the value never leaves the executor.
    renderChanges([buildPlanChange({ address: "aws_db_instance.main", action: "create", before: null, after: { password: "(sensitive)" } })]);

    fireEvent.click(await resource("aws_db_instance.main"));

    expect(screen.getByText("password = (sensitive)")).toBeInTheDocument();
  });

  // @openspec ui/run#a-sensitive-value-that-changes
  it("shows a sensitive value that changes beside the rest, and doesn't count it as unchanged", async () => {
    renderChanges([
      buildPlanChange({
        address: "aws_db_instance.main",
        action: "update",
        before: { size: "small", password: "(sensitive)", token: "(sensitive)" },
        after: { size: "large", password: "(sensitive, changed)", token: "(sensitive)" }
      })
    ]);

    fireEvent.click(await resource("aws_db_instance.main"));

    expect(screen.getByText("password = (sensitive, changed)")).toBeInTheDocument();
    expect(screen.getByText("# (1 unchanged attribute hidden)")).toBeInTheDocument();
  });

  // @openspec ui/run#values-too-large-to-show
  it("points to the log for a resource too large to show, rather than call its values removed", async () => {
    renderChanges([buildPlanChange({ address: "aws_instance.web", action: "update", before: { size: "small" }, after: "(too large to show)" })]);

    fireEvent.click(await resource("aws_instance.web"));

    expect(await screen.findByText("Too large to show. The plan's log has what changes.")).toBeInTheDocument();
    expect(screen.queryByText(/-> null/)).not.toBeInTheDocument();
  });

  it("says when a resource has no attributes to show", async () => {
    renderChanges([buildPlanChange({ address: "aws_instance.web", action: "update", before: {}, after: {} })]);

    fireEvent.click(await resource("aws_instance.web"));

    await waitFor(() => expect(screen.getByText("No attributes to show.")).toBeInTheDocument());
  });
});
