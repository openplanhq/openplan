import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Template, TemplateLatestSync } from "../../api/types";
import { buildRevision, buildTemplate, viewer } from "../../test/builders";
import { inTurn, json, page, stubRoutes } from "../../test/fetch";
import type { RecordedRequest } from "../../test/fetch";
import { TEMPLATES, never, publisher, renderTemplatesPage, revisionsOf, serverError, syncsOf, templateAt, variablesOf } from "./templatesPageTesting";

// Sync, on a template's panel (TemplateSync): pressing it, following the sync
// it queues, and every way that sync ends; and, before anyone presses it, the
// latest sync the list reports.

const vpc = buildTemplate({
  id: "tpl-1",
  name: "vpc",
  repo_owner: "acme",
  repo_name: "network",
  latest_template_revision_id: "rev-1",
  latest_commit_sha: "1111111000000000000000000000000000000000"
});
const vpcRevision = buildRevision({ id: "rev-1", template_id: "tpl-1", resolved_commit_sha: "1111111000000000000000000000000000000000" });

// Requested at 09:13 UTC on 14 March; any outcome ends at 09:14.
function sync(status: TemplateLatestSync["status"], overrides: Partial<TemplateLatestSync> = {}): TemplateLatestSync {
  const ended = status === "syncing" || status === "stalled" ? {} : { completed_at: "2026-03-14T09:14:00Z" };
  // A sync that completes records the commit it read, as the server does:
  // vpc's, unless an override names another.
  const found = status === "synced" || status === "up_to_date" ? "1111111000000000000000000000000000000000" : "";
  // Of vpc's own ref unless an override names another branch.
  return { status, source_ref: "main", error_code: "", error_summary: "", resolved_commit_sha: found, requested_at: "2026-03-14T09:13:00Z", ...ended, ...overrides };
}

// The clock at 09:20 that day, seven minutes after the request and six after
// any outcome. Only Date is fake, so the panel's polling keeps real timers;
// the file's afterEach puts the real clock back.
function atTwentyPast() {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(Date.parse("2026-03-14T09:20:00Z"));
}

afterEach(() => {
  vi.useRealTimers();
});

const withSync = (template: Template, latest: TemplateLatestSync): Template => ({ ...template, latest_sync: latest });

type Answer = Response | (() => Response | Promise<Response>);

interface Server {
  templates?: Answer;
  revisions?: Answer;
  /** The answer to Sync. */
  press?: Answer;
  /** The template as the panel follows it. */
  follow?: Answer;
}

/** By default: vpc, with one revision taking no variables; Sync queues a sync, and following it gets no answer. */
function routesWith({
  templates = page<Template>([vpc]),
  revisions = page([vpcRevision]),
  press = json(withSync(vpc, sync("syncing"))),
  follow = never
}: Server = {}) {
  return stubRoutes({
    [TEMPLATES]: templates,
    [revisionsOf("tpl-1")]: revisions,
    [variablesOf("rev-1")]: page([]),
    [variablesOf("rev-2")]: page([]),
    [`POST ${syncsOf("tpl-1")}`]: press,
    [templateAt("tpl-1")]: follow
  });
}

function openVpc(me = publisher) {
  return renderTemplatesPage("/templates/tpl-1/variables", me);
}

async function pressSync() {
  fireEvent.click(await screen.findByRole("button", { name: "Sync" }));
}

function sent(requests: RecordedRequest[]) {
  return waitFor(() => {
    const request = requests.find((candidate) => candidate.method === "POST");
    expect(request).toBeDefined();
    return request as RecordedRequest;
  });
}

describe("TemplateSync", () => {
  // @openspec ui/registered-template#syncing-it
  it("asks the server to sync the template", async () => {
    const requests = routesWith();
    openVpc();

    await pressSync();

    expect((await sent(requests)).url).toBe(syncsOf("tpl-1"));
  });

  // @openspec ui/registered-template#a-sync-that-is-going
  it("says the sync is running, and since when, while it runs", async () => {
    atTwentyPast();
    routesWith();
    openVpc();

    await pressSync();

    expect(await screen.findByText("syncing")).toHaveTextContent("syncing · started 7 minutes ago");
  });

  it("marks Sync unavailable while the sync runs", async () => {
    routesWith();
    openVpc();

    await pressSync();

    await waitFor(() => expect(screen.getByRole("button", { name: "Sync" })).toHaveAttribute("aria-disabled", "true"));
  });

  // @openspec ui/every-page#pressing-it-again
  it("sends one sync however often Sync is pressed while it runs", async () => {
    const requests = routesWith();
    openVpc();
    await pressSync();
    await screen.findByText("syncing");

    // The press, then a turn of the event loop for a request it sends to go out.
    fireEvent.click(screen.getByRole("button", { name: "Sync" }));
    await act(() => new Promise((resolve) => setTimeout(resolve, 0)));

    expect(requests.filter((request) => request.method === "POST")).toHaveLength(1);
  });

  // @openspec ui/registered-template#a-sync-that-brought-in-a-new-commit
  // @openspec ui/registered-template#syncing-it
  it("says which commit a sync that found a new one synced, and when", async () => {
    atTwentyPast();
    routesWith({ follow: json(withSync(vpc, sync("synced", { resolved_commit_sha: "2222222000000000000000000000000000000000" }))) });
    openVpc();

    await pressSync();

    expect(await screen.findByText(/^synced commit/)).toHaveTextContent("synced commit 2222222 · 6 minutes ago");
  });

  it("names the subject of the commit a pressed sync found as soon as it lands", async () => {
    atTwentyPast();
    // The template as followed already holds the revision the sync recorded;
    // the list, read before, does not.
    routesWith({
      follow: json({
        ...vpc,
        latest_commit_sha: "2222222000000000000000000000000000000000",
        latest_commit_subject: "Add the private subnets",
        latest_sync: sync("synced", { resolved_commit_sha: "2222222000000000000000000000000000000000" })
      })
    });
    openVpc();

    await pressSync();

    expect(await screen.findByText(/^synced commit/)).toHaveTextContent("synced commit 2222222 · Add the private subnets · 6 minutes ago");
  });

  // @openspec ui/registered-template#syncing-it
  it("marks the commit a pressed sync brought in as the template's latest", async () => {
    const moved = {
      ...vpc,
      latest_template_revision_id: "rev-2",
      latest_commit_sha: "2222222000000000000000000000000000000000",
      latest_sync: sync("synced", { resolved_commit_sha: "2222222000000000000000000000000000000000" })
    };
    const newRevision = buildRevision({ id: "rev-2", template_id: "tpl-1", resolved_commit_sha: "2222222000000000000000000000000000000000" });
    // As read before the sync, then after it.
    routesWith({
      templates: inTurn(page<Template>([vpc]), page<Template>([moved])),
      revisions: inTurn(page([vpcRevision]), page([newRevision, vpcRevision])),
      follow: json(moved)
    });
    renderTemplatesPage("/templates/tpl-1/revisions", publisher);

    await pressSync();

    // The outcome names the commit too; this is its row in the list.
    await waitFor(() => expect(within(screen.getByRole("table")).getByText("latest").closest("tr")).toHaveTextContent("2222222"));
  });

  it("links the commit a sync read to GitHub", async () => {
    routesWith({ templates: page([withSync(vpc, sync("synced", { resolved_commit_sha: "2222222000000000000000000000000000000000" }))]) });

    openVpc();

    expect(await screen.findByRole("link", { name: /^2222222, on GitHub/ })).toHaveAttribute(
      "href",
      "https://github.com/acme/network/commit/2222222000000000000000000000000000000000"
    );
  });

  // @openspec ui/registered-template#a-sync-that-found-nothing-new
  it("says a sync that found no new commit left the template up to date, at its commit", async () => {
    atTwentyPast();
    routesWith({ follow: json(withSync(vpc, sync("up_to_date"))) });
    openVpc();

    await pressSync();

    expect(await screen.findByText(/^up to date/)).toHaveTextContent("up to date at commit 1111111 · 6 minutes ago");
  });

  // @openspec ui/registered-template#a-sync-that-brought-in-a-new-commit
  it("names the subject of the commit a sync found", async () => {
    atTwentyPast();
    // The list already holds the revision that sync recorded.
    const synced = {
      ...vpc,
      latest_commit_sha: "2222222000000000000000000000000000000000",
      latest_commit_subject: "Add the private subnets",
      latest_sync: sync("synced", { resolved_commit_sha: "2222222000000000000000000000000000000000" })
    };
    routesWith({ templates: page([synced]) });

    openVpc();

    expect(await screen.findByText(/^synced commit/)).toHaveTextContent("synced commit 2222222 · Add the private subnets · 6 minutes ago");
  });

  // The commit left the template alone, so the latest revision is of another
  // one, whose subject it must not get.
  // @openspec ui/registered-template#a-sync-that-found-nothing-new
  it("names the commit an up-to-date sync read, though the template's latest revision is of another", async () => {
    atTwentyPast();
    const movedOn = { ...vpc, latest_commit_sha: "2222222000000000000000000000000000000000", latest_commit_subject: "Add the private subnets" };
    routesWith({ templates: page([withSync(movedOn, sync("up_to_date"))]) });

    openVpc();

    expect(await screen.findByText(/^up to date/)).toHaveTextContent("up to date at commit 1111111 · 6 minutes ago");
  });

  // @openspec ui/registered-template#a-sync-that-found-nothing-new
  it("names the subject of the commit a template is up to date at", async () => {
    atTwentyPast();
    routesWith({ templates: page([{ ...vpc, latest_commit_subject: "Add the network", latest_sync: sync("up_to_date") }]) });

    openVpc();

    expect(await screen.findByText(/^up to date/)).toHaveTextContent("up to date at commit 1111111 · Add the network · 6 minutes ago");
  });

  it("names an invalid sync's time as a failure", async () => {
    atTwentyPast();
    routesWith({ follow: json(withSync(vpc, sync("invalid", { error_summary: "variables.tf: unexpected token" }))) });
    openVpc();

    await pressSync();

    expect(await screen.findByText("6 minutes ago")).toHaveAccessibleDescription(/^Failed /);
  });

  // The outcome line and a failure's panel are live regions: a time that
  // ticks inside one would be read out again every minute.
  it("keeps the ticking time out of what the outcome line announces", async () => {
    atTwentyPast();
    routesWith({ follow: json(withSync(vpc, sync("up_to_date"))) });
    openVpc();

    await pressSync();

    expect((await screen.findByText("6 minutes ago")).closest("[aria-live], [role=alert], [role=status]")).toHaveAttribute("aria-live", "off");
  });

  it("keeps the ticking time out of what a failed sync's alert announces", async () => {
    atTwentyPast();
    routesWith({ follow: json(withSync(vpc, sync("failed", { error_summary: "git clone: repository not found" }))) });
    openVpc();

    await pressSync();

    expect((await screen.findByText("6 minutes ago")).closest("[aria-live], [role=alert], [role=status]")).toHaveAttribute("aria-live", "off");
  });

  // @openspec ui/registered-template#any-other-reason
  it("says a sync failed, and when", async () => {
    atTwentyPast();
    routesWith({ follow: json(withSync(vpc, sync("failed", { error_summary: "git clone: repository not found" }))) });
    openVpc();

    await pressSync();

    expect(await screen.findByRole("alert")).toHaveTextContent("Sync failed · 6 minutes ago");
  });

  // @openspec ui/registered-template#any-other-reason
  it("gives the reason a sync failed", async () => {
    routesWith({ follow: json(withSync(vpc, sync("failed", { error_summary: "git clone: repository not found" }))) });
    openVpc();

    await pressSync();

    expect(await screen.findByRole("alert")).toHaveTextContent("git clone: repository not found");
  });

  it("counts a sync that read an invalid module as failed", async () => {
    routesWith({ follow: json(withSync(vpc, sync("invalid", { error_summary: "variables.tf: unexpected token" }))) });
    openVpc();

    await pressSync();

    expect(await screen.findByRole("alert")).toHaveTextContent("Sync failed");
  });

  // A sync that failed for a common cause names it (#455): the cause heads
  // the panel, the next step follows, and the server's words wait behind
  // Show details. vpc's module is at modules/vpc here.
  describe("when the sync names its cause", () => {
    const inModule = { ...vpc, root_path: "modules/vpc" };
    const causes = [
      {
        code: "ref_not_found",
        ref: "mian",
        cause: "acme/network has no branch or tag mian",
        next: "Push it to GitHub, or change the template's ref."
      },
      {
        code: "repo_not_found",
        ref: "main",
        cause: "openplan can't find acme/network on GitHub",
        next: "If it's private, ask a GitHub organization admin to install the openplan GitHub App on it. If it was renamed, register it under its new name."
      },
      {
        code: "root_path_not_found",
        ref: "main",
        cause: "acme/network has no directory modules/vpc at main",
        next: "Restore it on main, or register the module at its new path."
      },
      {
        code: "module_invalid",
        ref: "main",
        cause: "The module in modules/vpc has an error",
        next: "Show details says what's wrong. Fix it on main and sync again."
      }
    ];
    /** vpc at modules/vpc, whose sync fails with code at ref. */
    const failingWith = (code: string, ref: string) =>
      routesWith({
        templates: page([inModule]),
        press: json(withSync(inModule, sync("syncing"))),
        follow: json(withSync(inModule, sync("invalid", { source_ref: ref, error_code: code, error_summary: "clone repository acme/network: exit status 128" })))
      });

    // Only the headline carries the time.
    // @openspec ui/registered-template#no-such-branch-or-tag
    // @openspec ui/registered-template#a-repository-github-wont-show
    // @openspec ui/registered-template#no-such-folder
    // @openspec ui/registered-template#an-error-in-the-module
    it.each(causes)("heads a sync that failed with $code with its cause", async ({ code, ref, cause }) => {
      atTwentyPast();
      failingWith(code, ref);
      openVpc();

      await pressSync();

      expect(await screen.findByRole("alert")).toHaveTextContent(`${cause} · 6 minutes ago`);
    });

    // @openspec ui/registered-template#no-such-branch-or-tag
    // @openspec ui/registered-template#a-repository-github-wont-show
    // @openspec ui/registered-template#no-such-folder
    // @openspec ui/registered-template#an-error-in-the-module
    it.each(causes)("says what to do next about a sync that failed with $code", async ({ code, ref, next }) => {
      failingWith(code, ref);
      openVpc();

      await pressSync();

      expect(await screen.findByRole("alert")).toHaveTextContent(next);
    });

    it("keeps the server's reason behind Show details", async () => {
      failingWith("ref_not_found", "mian");
      openVpc();

      await pressSync();

      expect(await screen.findByRole("alert")).not.toHaveTextContent("exit status 128");
    });

    // The one cause whose next step is behind it: "Show details says what's wrong".
    // @openspec ui/registered-template#an-error-in-the-module
    it("gives the server's reason once Show details is pressed", async () => {
      failingWith("module_invalid", "main");
      openVpc();

      await pressSync();
      fireEvent.click(await screen.findByRole("button", { name: "Show details" }));

      expect(screen.getByRole("alert")).toHaveTextContent("clone repository acme/network: exit status 128");
    });

    // Codes are added over time: one this client doesn't know reads as no
    // code, the generic headline over the server's reason, open.
    it("heads a sync with a code it does not know as a sync that failed", async () => {
      failingWith("token_expired", "main");
      openVpc();

      await pressSync();

      expect(await screen.findByRole("alert")).toHaveTextContent("Sync failed");
    });

    it("gives the reason of a sync with a code it does not know at once", async () => {
      failingWith("token_expired", "main");
      openVpc();

      await pressSync();

      expect(await screen.findByRole("alert")).toHaveTextContent("clone repository acme/network: exit status 128");
    });
  });

  // @openspec ui/registered-template#a-sync-that-stalled
  it("says a sync stalled, and when it started", async () => {
    atTwentyPast();
    routesWith({ follow: json(withSync(vpc, sync("stalled"))) });
    openVpc();

    await pressSync();

    expect(await screen.findByRole("alert")).toHaveTextContent("Sync stalled · started 7 minutes ago");
  });

  // @openspec ui/registered-template#a-sync-that-stalled
  it("tells someone who can sync to sync again after a stall", async () => {
    routesWith({ follow: json(withSync(vpc, sync("stalled"))) });
    openVpc();

    await pressSync();

    expect(await screen.findByRole("alert")).toHaveTextContent("It didn't finish. Sync again.");
  });

  it("lets Sync be pressed again once a sync has ended", async () => {
    routesWith({ follow: json(withSync(vpc, sync("stalled"))) });
    openVpc();

    await pressSync();

    await screen.findByRole("alert");
    expect(screen.getByRole("button", { name: "Sync" })).not.toHaveAttribute("aria-disabled");
  });

  it("gives the server's reason when it refuses the sync", async () => {
    routesWith({ press: serverError() });
    openVpc();

    await pressSync();

    expect(await screen.findByRole("alert")).toHaveTextContent("Internal Server Error Request ID: req-7.");
  });

  it("says it could not check on a sync whose progress fails to load", async () => {
    routesWith({ follow: serverError() });
    openVpc();

    await pressSync();

    expect(await screen.findByRole("alert")).toHaveTextContent("Could not check on this sync");
  });

  // @openspec ui/registered-template#openplan-loses-track-of-it
  it("says a sync it lost track of may still finish", async () => {
    routesWith({ follow: serverError() });
    openVpc();

    await pressSync();

    expect(await screen.findByRole("alert")).toHaveTextContent("It may still finish. Reload the page to see what it registered.");
  });

  describe("following a sync", () => {
    afterEach(() => {
      vi.useRealTimers();
    });

    async function advance(ms: number) {
      await act(() => vi.advanceTimersByTimeAsync(ms));
    }

    // The panel loads on real timers; the clock is faked from the press on.
    async function pressSyncOnAFakeClock() {
      const button = await screen.findByRole("button", { name: "Sync" });
      vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date"] });
      fireEvent.click(button);
      await advance(0);
    }

    // The second read is due 1.5s after the first answered, which the clock
    // reaches a few ticks after the press: 1.6s is past it, 1.4s short of it.
    // @openspec ui/every-page#a-template-that-is-syncing
    it("reads the template again 1.5s after it last answered syncing", async () => {
      routesWith({ follow: inTurn(json(withSync(vpc, sync("syncing"))), json(withSync(vpc, sync("up_to_date")))) });
      openVpc();
      await pressSyncOnAFakeClock();

      await advance(1600);

      expect(screen.getByText(/^up to date/)).toBeInTheDocument();
    });

    it("still says syncing before the second read is due", async () => {
      routesWith({ follow: inTurn(json(withSync(vpc, sync("syncing"))), json(withSync(vpc, sync("up_to_date")))) });
      openVpc();
      await pressSyncOnAFakeClock();

      await advance(1400);

      expect(screen.getByText("syncing")).toBeInTheDocument();
    });
  });

  // A register of another branch syncs it into the template (#747), and that
  // sync is then the template's latest: it names the branch.
  describe("a sync of another branch", () => {
    // @openspec ui/registered-template#another-branch-or-tag-that-synced
    it("names the branch it synced a commit from", async () => {
    atTwentyPast();
      routesWith({ templates: page([withSync(vpc, sync("synced", { source_ref: "feat/karpenter", resolved_commit_sha: "c41f8a0000000000000000000000000000000000" }))]) });

      openVpc();

      expect(await screen.findByText(/^synced commit/)).toHaveTextContent("synced commit c41f8a0 from feat/karpenter · 6 minutes ago");
    });

    it("gives no subject for the other branch's commit", async () => {
      atTwentyPast();
      const withSubject = { ...vpc, latest_commit_subject: "Add the network" };
      routesWith({ templates: page([withSync(withSubject, sync("synced", { source_ref: "feat/karpenter", resolved_commit_sha: "c41f8a0000000000000000000000000000000000" }))]) });

      openVpc();

      expect(await screen.findByText(/^synced commit/)).toHaveTextContent("synced commit c41f8a0 from feat/karpenter · 6 minutes ago");
    });

    it("links the other branch's commit, not the branch", async () => {
      routesWith({ templates: page([withSync(vpc, sync("synced", { source_ref: "feat/karpenter", resolved_commit_sha: "c41f8a0000000000000000000000000000000000" }))]) });

      openVpc();

      expect(await screen.findByRole("link", { name: /^c41f8a0, on GitHub/ })).toBeInTheDocument();
      expect(screen.queryByRole("link", { name: /feat\/karpenter/ })).not.toBeInTheDocument();
    });

    // @openspec ui/registered-template#another-branch-or-tag-that-synced
    it("names the branch it found nothing new on", async () => {
    atTwentyPast();
      routesWith({ templates: page([withSync(vpc, sync("up_to_date", { source_ref: "feat/karpenter" }))]) });

      openVpc();

      expect(await screen.findByText(/up to date/)).toHaveTextContent("feat/karpenter up to date · 6 minutes ago");
    });

    // @openspec ui/registered-template#another-branch-or-tag-that-failed
    it("names the branch whose sync failed, so it never reads as the template's own", async () => {
    atTwentyPast();
      routesWith({ templates: page([withSync(vpc, sync("failed", { source_ref: "feat/typo", error_summary: "git clone: ref not found" }))]) });

      openVpc();

      expect(await screen.findByRole("alert")).toHaveTextContent("Sync of feat/typo failed · 6 minutes ago");
    });

    // @openspec ui/registered-template#another-branch-or-tag-that-stalled
    it("names the branch whose sync stalled, so it never reads as the template's own", async () => {
      atTwentyPast();
      routesWith({ templates: page([withSync(vpc, sync("stalled", { source_ref: "feat/karpenter" }))]) });

      openVpc();

      expect(await screen.findByRole("alert")).toHaveTextContent("Sync of feat/karpenter stalled · started 7 minutes ago");
    });

    // The cause takes the headline's place: it or the next step names the
    // branch. repo_not_found is about the repository, whatever the branch.
    // @openspec ui/registered-template#another-branch-or-tag-that-failed
    it.each(["ref_not_found", "root_path_not_found", "module_invalid"])("names the branch whose sync failed with %s", async (code) => {
      routesWith({ templates: page([withSync(vpc, sync("invalid", { source_ref: "feat/typo", error_code: code, error_summary: "exit status 128" }))]) });

      openVpc();

      expect(await screen.findByRole("alert")).toHaveTextContent("feat/typo");
    });
  });

  describe("before Sync is pressed", () => {
    it("shows a sync the list reports as ended", async () => {
      routesWith({ templates: page([withSync(vpc, sync("up_to_date"))]) });

      openVpc();

      expect(await screen.findByText(/^up to date/)).toBeInTheDocument();
    });

    // @openspec ui/every-page#a-template-that-is-syncing
    it("follows a sync the list reports as running to its end", async () => {
      routesWith({ templates: page([withSync(vpc, sync("syncing"))]), follow: json(withSync(vpc, sync("up_to_date"))) });

      openVpc();

      expect(await screen.findByText(/^up to date/)).toBeInTheDocument();
    });

    // @openspec ui/registered-template#someone-who-may-only-look
    it("shows a failed sync to someone who cannot sync", async () => {
      routesWith({ templates: page([withSync(vpc, sync("failed", { error_summary: "git clone: repository not found" }))]) });

      openVpc(viewer);

      expect(await screen.findByRole("alert")).toHaveTextContent("git clone: repository not found");
    });

    // @openspec ui/registered-template#a-sync-that-stalled
    it("does not tell someone who cannot sync to sync again after a stall", async () => {
      routesWith({ templates: page([withSync(vpc, sync("stalled"))]) });

      openVpc(viewer);

      expect(await screen.findByRole("alert")).not.toHaveTextContent("Sync again.");
    });

    it("hides Sync from someone who cannot sync", async () => {
      routesWith();
      openVpc(viewer);

      await screen.findByRole("heading", { level: 1, name: "vpc" });

      expect(screen.queryByRole("button", { name: "Sync" })).not.toBeInTheDocument();
    });
  });

  describe("for a template with no revision yet", () => {
    const unsynced = { ...vpc, latest_template_revision_id: "" };

    it("says it has no revision", async () => {
      routesWith({ templates: page([unsynced]), revisions: page([]) });

      openVpc();

      expect(await screen.findByText("no revision")).toBeInTheDocument();
    });

    // @openspec ui/registered-template#a-sync-that-is-going
    it("says its first sync is running", async () => {
      routesWith({ templates: page([withSync(unsynced, sync("syncing"))]), revisions: page([]) });

      openVpc();

      expect(await screen.findByText("syncing")).toBeInTheDocument();
    });

    // @openspec ui/registered-template#nothing-to-add-to-a-stack-yet
    it("says stacks can't add it when its first sync failed", async () => {
      routesWith({ templates: page([withSync(unsynced, sync("failed", { error_summary: "ref not found: mian" }))]), revisions: page([]) });

      openVpc();

      expect(await screen.findByRole("alert")).toHaveTextContent("No revision yet, so stacks can't add this template.");
    });

    // @openspec ui/registered-template#nothing-to-add-to-a-stack-yet
    it("says stacks can't add it when its first sync stalled", async () => {
      routesWith({ templates: page([withSync(unsynced, sync("stalled"))]), revisions: page([]) });

      openVpc();

      expect(await screen.findByRole("alert")).toHaveTextContent("No revision yet, so stacks can't add this template.");
    });

    it("keeps a first sync's outcome in view once it lands a revision", async () => {
      routesWith({
        templates: inTurn(page([withSync(unsynced, sync("syncing"))]), page([withSync(vpc, sync("synced", { resolved_commit_sha: "1111111000000000000000000000000000000000" }))])),
        revisions: inTurn(page([]), page([vpcRevision])),
        follow: json(withSync(vpc, sync("synced", { resolved_commit_sha: "1111111000000000000000000000000000000000" })))
      });

      openVpc();

      expect(await screen.findByText(/^synced commit/)).toHaveTextContent("synced commit 1111111");
    });

    it("offers the template's tabs once its first sync lands a revision", async () => {
      routesWith({
        templates: inTurn(page([withSync(unsynced, sync("syncing"))]), page([withSync(vpc, sync("synced"))])),
        revisions: inTurn(page([]), page([vpcRevision])),
        follow: json(withSync(vpc, sync("synced")))
      });

      openVpc();

      expect(await screen.findByRole("navigation", { name: "Template sections" })).toBeInTheDocument();
    });
  });
});
