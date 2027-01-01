import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { Template, TemplateLatestSync } from "../../api/types";
import { buildRevision, buildTemplate, viewer } from "../../test/builders";
import { invalidFields, json, noContent, page, problem, stubRoutes } from "../../test/fetch";
import type { RecordedRequest } from "../../test/fetch";
import { TEMPLATES, never, publisher, renderTemplatesPage, revisionsOf, serverError, templateAt, variablesOf } from "./templatesPageTesting";

// /templates/new (RegisterTemplatePanel): the request it sends, the
// registration it follows while the template's first sync runs, and every
// way that ends.

const dns = buildTemplate({ id: "tpl-1", name: "dns", repo_owner: "acme", repo_name: "edge", latest_template_revision_id: "rev-1" });

// Requested at 09:13 UTC on 14 March.
function sync(status: TemplateLatestSync["status"], overrides: Partial<TemplateLatestSync> = {}): TemplateLatestSync {
  return { status, source_ref: "main", error_code: "", error_summary: "", resolved_commit_sha: "", requested_at: "2026-03-14T09:13:00Z", ...overrides };
}

// The template registering creates: no revision until its first sync records one.
const registered = buildTemplate({
  id: "tpl-9",
  name: "vpc",
  repo_owner: "acme",
  repo_name: "network",
  root_path: "modules/vpc",
  latest_template_revision_id: "",
  latest_sync: sync("syncing")
});
const recorded: Template = { ...registered, latest_template_revision_id: "rev-9", latest_sync: sync("synced", { completed_at: "2026-03-14T09:14:00Z" }) };

type Answer = Response | (() => Response | Promise<Response>);

interface Server {
  /** The answer to Register. */
  register?: Answer;
  /** The new template as the panel follows it. */
  follow?: Answer;
  /** Whether the list holds the revision a sync recorded once it has succeeded. */
  listsRevision?: boolean;
  /** The answer to deleting the new template. */
  remove?: Answer;
  /** The answer to reading the list once following it answers synced, in place of the list. */
  listOnceSynced?: Answer;
}

async function answerWith(answer: Answer): Promise<Response> {
  return typeof answer === "function" ? answer() : answer.clone();
}

/** By default: dns registered already; Register creates vpc, whose sync is
    followed without an answer. The list holds vpc once it is registered, with
    its revision once following it answers synced, and no longer once it is
    deleted, when reading it answers 404. */
function routesWith({ register = json(registered), follow = never, listsRevision = true, remove = noContent(), listOnceSynced }: Server = {}) {
  let state: "none" | "registered" | "synced" | "deleted" = "none";
  const listed = { none: [dns], registered: [dns, registered], synced: [dns, listsRevision ? recorded : registered], deleted: [dns] };
  return stubRoutes({
    [TEMPLATES]: () => (state === "synced" && listOnceSynced ? answerWith(listOnceSynced) : page(listed[state])),
    [`POST ${TEMPLATES}`]: async () => {
      const answer = await answerWith(register);
      state = answer.ok ? "registered" : state;
      return answer;
    },
    [templateAt("tpl-9")]: async () => {
      if (state === "deleted") {
        return problem({ type: "about:blank", title: "Not Found", status: 404 }, 404);
      }
      const answer = await answerWith(follow);
      const body: Template | null = answer.ok ? await answer.clone().json() : null;
      state = ["synced", "up_to_date"].includes(body?.latest_sync?.status ?? "") ? "synced" : state;
      return answer;
    },
    [`DELETE ${templateAt("tpl-9")}`]: async () => {
      const answer = await answerWith(remove);
      state = answer.ok ? "deleted" : state;
      return answer;
    },
    [revisionsOf("tpl-1")]: page([buildRevision({ id: "rev-1", template_id: "tpl-1" })]),
    [revisionsOf("tpl-9")]: page([buildRevision({ id: "rev-9", template_id: "tpl-9", name: "vpc" })]),
    [variablesOf("rev-9")]: page([])
  });
}

function openRegister(me = publisher) {
  return renderTemplatesPage("/templates/new", me);
}

function field(name: string) {
  return screen.findByRole("textbox", { name });
}

async function fill(values: Record<string, string>) {
  for (const [name, value] of Object.entries(values)) {
    fireEvent.change(await field(name), { target: { value } });
  }
}

function registerButton() {
  return screen.findByRole("button", { name: "Register template" });
}

/** Fills in acme/network's modules/vpc at main, and presses Register template. */
async function registerVpc() {
  await fill({ Owner: "acme", Repository: "network", "Root path": "modules/vpc" });
  fireEvent.click(await registerButton());
}

function sent(requests: RecordedRequest[]) {
  return waitFor(() => {
    const request = requests.find((candidate) => candidate.method === "POST");
    expect(request).toBeDefined();
    return request as RecordedRequest;
  });
}

/** The line saying a registration is under way. */
function progress() {
  return screen.findByText(/^Registering/);
}

describe("RegisterTemplatePanel", () => {
  it("names its page in a trail back to Templates", async () => {
    routesWith();
    openRegister();

    const trail = await screen.findByRole("navigation", { name: "Breadcrumb" });

    expect(within(trail).getByRole("link", { name: "Templates" })).toHaveAttribute("href", "/templates");
    expect(within(trail).getByText("Register template")).toBeInTheDocument();
  });

  it("heads its page with its name", async () => {
    routesWith();
    openRegister();

    expect(await screen.findByRole("heading", { level: 1, name: "Register template" })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 2, name: "Register template" })).not.toBeInTheDocument();
  });

  // It can't say how soon: the interval is the operator's, and 0 turns it off.
  // @openspec ui/register-template#what-happens-to-new-commits
  it("says a branch's new commits sync on their own unless that's off, and at once with Sync", async () => {
    routesWith();
    openRegister();

    expect(await field("Ref")).toHaveAccessibleDescription("A branch or a tag. A branch's new commits sync on their own, unless automatic sync is off; Sync picks them up at once.");
  });

  // @openspec ui/register-template#what-it-starts-from
  it("starts from hashicorp's repositories at main, at the repository root", async () => {
    routesWith();
    openRegister();

    await field("Owner");

    expect([screen.getByRole("textbox", { name: "Owner" }), screen.getByRole("textbox", { name: "Repository" }), screen.getByRole("textbox", { name: "Ref" }), screen.getByRole("textbox", { name: "Root path" })].map((box) => (box as HTMLInputElement).value)).toEqual([
      "hashicorp",
      "",
      "main",
      "."
    ]);
  });

  // @openspec ui/register-template#before-you-register
  it("says what openplan does with the module", async () => {
    routesWith();
    openRegister();

    expect(await screen.findByText(/^openplan clones the repository/)).toHaveTextContent(
      "openplan clones the repository, reads the module's variables and its template.yaml, and registers the commit the ref points at."
    );
  });

  // @openspec ui/register-template#choosing-cancel
  it("goes back to the templates on Cancel, registering nothing", async () => {
    const requests = routesWith();
    const router = openRegister();
    await fill({ Repository: "network" });

    fireEvent.click(screen.getByRole("link", { name: "Cancel" }));

    expect(router.state.location.pathname).toBe("/templates");
    expect(requests.filter((request) => request.method === "POST")).toEqual([]);
  });

  it("is not open to someone who cannot publish", async () => {
    routesWith();

    openRegister(viewer);

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  // @openspec ui/register-template#what-you-typed
  it("registers the repository, ref and root path as typed", async () => {
    const requests = routesWith();
    openRegister();

    await registerVpc();

    expect((await sent(requests)).body).toEqual({ repo_owner: "acme", repo_name: "network", source_ref: "main", root_path: "modules/vpc" });
  });

  it("registers at the templates' address", async () => {
    const requests = routesWith();
    openRegister();

    await registerVpc();

    expect((await sent(requests)).url).toBe(TEMPLATES);
  });

  describe("while the first sync runs", () => {
    // @openspec ui/register-template#while-it-registers
    it("says what it is registering", async () => {
      routesWith();
      openRegister();

      await registerVpc();

      expect(await progress()).toHaveTextContent("Registering acme/network · modules/vpc at main");
    });

    // @openspec ui/register-template#while-it-registers
    it("leaves the root path out of what it is registering for a module at the repository root", async () => {
      routesWith();
      openRegister();

      await fill({ Owner: "acme", Repository: "network" });
      fireEvent.click(await registerButton());

      expect(await progress()).toHaveTextContent("Registering acme/network at main");
    });

    // @openspec ui/register-template#what-it-is-doing
    it("says what openplan is doing, and that the template opens once it is registered", async () => {
      routesWith();
      openRegister();

      await registerVpc();

      expect(await screen.findByText("Cloning the repository and reading the module. The template opens here when it is registered.")).toBeInTheDocument();
    });

    // @openspec ui/register-template#while-it-registers
    it("locks the fields", async () => {
      routesWith();
      openRegister();

      await registerVpc();

      await progress();
      // Owner, Repository, Ref and Root path.
      expect(screen.getAllByRole("textbox").map((box) => (box as HTMLInputElement).disabled)).toEqual([true, true, true, true]);
    });

    // @openspec ui/register-template#while-it-registers
    it("locks Register template", async () => {
      routesWith();
      openRegister();

      await registerVpc();

      await progress();
      expect(screen.getByRole("button", { name: "Register template" })).toBeDisabled();
    });

    // @openspec ui/register-template#you-left-before-it-was-registered
    it("leaves the person on the page they moved to when the sync lands after, with the template listed", async () => {
      let land: (answer: Response) => void = () => {};
      routesWith({ follow: () => new Promise<Response>((resolve) => (land = resolve)) });
      const router = openRegister();
      await registerVpc();
      await progress();
      await act(() => router.navigate("/templates"));

      await act(async () => land(json(recorded)));

      expect(await screen.findByRole("link", { name: "vpc" })).toBeInTheDocument();
      expect(router.state.location.pathname).toBe("/templates");
    });

    it("stays on the form while the list does not yet hold the revision the sync recorded", async () => {
      routesWith({ follow: json(recorded), listsRevision: false });
      openRegister();

      await registerVpc();

      expect(await progress()).toBeInTheDocument();
    });
  });

  describe("once the first sync records a revision", () => {
    // @openspec ui/register-template#once-it-is-registered
    it("opens the new template", async () => {
      routesWith({ follow: json(recorded) });
      openRegister();

      await registerVpc();

      expect(await screen.findByRole("heading", { level: 1, name: "vpc" })).toBeInTheDocument();
    });

    // Registering a source again finds its template, whose commit may be
    // known already.
    // @openspec ui/register-template#the-same-module-again
    it("opens a template registered before when its sync finds nothing new", async () => {
      routesWith({
        register: json({ ...recorded, latest_sync: sync("syncing") }),
        follow: json({ ...recorded, latest_sync: sync("up_to_date", { completed_at: "2026-03-14T09:14:00Z" }) })
      });
      openRegister();

      await registerVpc();

      expect(await screen.findByRole("heading", { level: 1, name: "vpc" })).toBeInTheDocument();
    });

    it("opens it on its Variables tab, in place of the form", async () => {
      const router = routesWithAndOpen();

      await registerVpc();

      await waitFor(() => expect(router.state.location.pathname).toBe("/templates/tpl-9/variables"));
    });

    // @openspec ui/register-template#once-it-is-registered
    it("replaces the form in history, so Back does not return to it", async () => {
      const router = routesWithAndOpen();

      await registerVpc();

      await waitFor(() => expect(router.state.historyAction).toBe("REPLACE"));
    });

    it("says the templates could not load when reading the list fails, rather than registering on", async () => {
      routesWith({ follow: json(recorded), listOnceSynced: serverError() });
      openRegister();

      await registerVpc();

      expect(await screen.findByText("Something went wrong while loading templates.")).toBeInTheDocument();
    });
  });

  describe("when the server refuses the registration", () => {
    const refused = () =>
      invalidFields({ pointer: "#/repo_name", detail: "repo_name is required" }, { pointer: "#/source_ref", detail: "source_ref must not be empty" });

    it("says it could not register the template", async () => {
      routesWith({ register: refused });
      openRegister();

      await registerVpc();

      expect(await screen.findByRole("alert")).toHaveTextContent("Could not register this template");
    });

    // @openspec ui/register-template#any-other-reason
    it("gives every reason the server gave", async () => {
      routesWith({ register: refused });
      openRegister();

      await registerVpc();

      expect(await screen.findByRole("alert")).toHaveTextContent("repo_name is required; source_ref must not be empty");
    });

    // @openspec ui/every-page#a-form-that-is-refused
    it("keeps the fields as typed", async () => {
      routesWith({ register: refused });
      openRegister();

      await registerVpc();

      await screen.findByRole("alert");
      expect(screen.getByRole("textbox", { name: "Root path" })).toHaveValue("modules/vpc");
    });

    it("lets the fields be changed again", async () => {
      routesWith({ register: refused });
      openRegister();

      await registerVpc();

      await screen.findByRole("alert");
      expect(screen.getByRole("textbox", { name: "Repository" })).toBeEnabled();
    });

    it("gives the request ID of a server fault", async () => {
      routesWith({ register: serverError });
      openRegister();

      await registerVpc();

      expect(await screen.findByRole("alert")).toHaveTextContent("Internal Server Error Request ID: req-7.");
    });
  });

  describe("when the first sync fails", () => {
    // @openspec ui/register-template#any-other-reason
    it("gives the reason the sync failed", async () => {
      routesWith({ follow: json({ ...registered, latest_sync: sync("failed", { error_summary: "ref not found: mian" }) }) });
      openRegister();

      await registerVpc();

      expect(await screen.findByRole("alert")).toHaveTextContent("ref not found: mian");
    });

    // @openspec ui/register-template#any-other-reason
    it("tells the person to check the fields and register again", async () => {
      routesWith({ follow: json({ ...registered, latest_sync: sync("failed", { error_summary: "ref not found: mian" }) }) });
      openRegister();

      await registerVpc();

      expect(await screen.findByRole("alert")).toHaveTextContent("Check the fields and register it again.");
    });

    // @openspec ui/register-template#a-registration-that-stalled
    it("says the registration failed when a stalled sync gives no reason", async () => {
      routesWith({ follow: json({ ...registered, latest_sync: sync("stalled") }) });
      openRegister();

      await registerVpc();

      // Its last words stand where a reason would.
      expect(await screen.findByRole("alert")).toHaveTextContent(/Check the fields and register it again\.Registration failed$/);
    });

    it("stays on the form", async () => {
      routesWith({ follow: json({ ...registered, latest_sync: sync("failed", { error_summary: "ref not found: mian" }) }) });
      openRegister();

      await registerVpc();

      await screen.findByRole("alert");
      expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Register template");
    });

    // @openspec ui/register-template#a-new-module-that-failed
    it("keeps the fields as typed once the sync has failed", async () => {
      routesWith({ follow: json({ ...registered, latest_sync: sync("failed", { error_summary: "ref not found: mian" }) }) });
      openRegister();

      await registerVpc();

      await screen.findByRole("alert");
      expect(screen.getAllByRole("textbox").map((box) => (box as HTMLInputElement).value)).toEqual(["acme", "network", "main", "modules/vpc"]);
    });

    // The panel says nothing was registered, so nothing may be left behind:
    // registering again with a root path fixed would add a second template
    // beside it (#820).
    // @openspec ui/register-template#a-new-module-that-failed
    it("deletes the template its sync left without a revision", async () => {
      const requests = routesWith({ follow: json({ ...registered, latest_sync: sync("invalid", { error_summary: "no Terraform module at modules/vcp" }) }) });
      openRegister();

      await registerVpc();

      await waitFor(() => expect(requests.find((request) => request.method === "DELETE")?.url).toBe(templateAt("tpl-9")));
    });

    // @openspec ui/register-template#a-template-that-stacks-can-add-already
    it("leaves a template that has a revision in place", async () => {
      const requests = routesWith({
        register: json({ ...recorded, latest_sync: sync("syncing") }),
        follow: json({ ...recorded, latest_sync: sync("failed", { error_summary: "ref not found: mian" }) })
      });
      openRegister();

      await registerVpc();

      await screen.findByRole("alert");
      expect(requests.filter((request) => request.method === "DELETE")).toEqual([]);
    });

    it("locks Register template until the template is deleted", async () => {
      routesWith({ follow: json({ ...registered, latest_sync: sync("failed", { error_summary: "ref not found: mian" }) }), remove: never });
      openRegister();

      await registerVpc();

      await screen.findByRole("alert");
      expect(screen.getByRole("button", { name: "Register template" })).toBeDisabled();
    });

    // @openspec ui/register-template#a-template-that-cant-be-removed
    it("still gives the reason the sync failed when the template cannot be deleted", async () => {
      routesWith({ follow: json({ ...registered, latest_sync: sync("failed", { error_summary: "ref not found: mian" }) }), remove: serverError });
      openRegister();

      await registerVpc();

      await waitFor(() => expect(screen.getByRole("button", { name: "Register template" })).toBeEnabled());
      expect(screen.getByRole("alert")).toHaveTextContent("ref not found: mian");
    });
  });

  // A first sync that failed for a common cause names it (#455), as Sync
  // does on a template's page: the cause heads the panel, the next step is
  // about the fields, and the server's words wait behind Show details.
  describe("when the first sync names its cause", () => {
    const causes = [
      {
        code: "ref_not_found",
        ref: "mian",
        cause: "acme/network has no branch or tag mian",
        next: "Check the ref, or push it to GitHub first."
      },
      {
        code: "repo_not_found",
        ref: "main",
        cause: "openplan can't find acme/network on GitHub",
        next: "Check the owner and repository. If it's private, ask a GitHub organization admin to install the openplan GitHub App on it."
      },
      {
        code: "root_path_not_found",
        ref: "main",
        cause: "acme/network has no directory modules/vpc at main",
        next: "Check the root path: the module's directory, or . for the repository's root."
      },
      {
        code: "module_invalid",
        ref: "main",
        cause: "The module in modules/vpc has an error",
        next: "Show details says what's wrong. Fix it on main and register it again."
      }
    ];
    const failedFor = (code: string, ref = "main") =>
      json({ ...registered, latest_sync: sync("invalid", { source_ref: ref, error_code: code, error_summary: "clone repository acme/network: exit status 128" }) });

    // Show details is described by the headline, so it reads it whole.
    // @openspec ui/register-template#no-such-branch-or-tag
    // @openspec ui/register-template#a-repository-github-wont-show
    // @openspec ui/register-template#no-such-folder
    // @openspec ui/register-template#an-error-in-the-module
    it.each(causes)("heads a registration whose sync failed with $code with its cause", async ({ code, ref, cause }) => {
      routesWith({ follow: failedFor(code, ref) });
      openRegister();

      await registerVpc();

      expect(await screen.findByRole("button", { name: "Show details" })).toHaveAccessibleDescription(cause);
    });

    // @openspec ui/register-template#no-such-branch-or-tag
    // @openspec ui/register-template#a-repository-github-wont-show
    // @openspec ui/register-template#no-such-folder
    // @openspec ui/register-template#an-error-in-the-module
    it.each(causes)("says what to do next about a registration whose sync failed with $code", async ({ code, ref, next }) => {
      routesWith({ follow: failedFor(code, ref) });
      openRegister();

      await registerVpc();

      expect(await screen.findByRole("alert")).toHaveTextContent(next);
    });

    it("keeps the server's reason behind Show details", async () => {
      routesWith({ follow: failedFor("ref_not_found", "mian") });
      openRegister();

      await registerVpc();

      expect(await screen.findByRole("alert")).not.toHaveTextContent("exit status 128");
    });

    // @openspec ui/register-template#an-error-in-the-module
    it("gives the server's reason once Show details is pressed", async () => {
      routesWith({ follow: failedFor("ref_not_found", "mian") });
      openRegister();

      await registerVpc();
      fireEvent.click(await screen.findByRole("button", { name: "Show details" }));

      expect(screen.getByRole("alert")).toHaveTextContent("clone repository acme/network: exit status 128");
    });

    // The template its sync left without a revision is deleted at once; the
    // cause outlives it.
    // @openspec ui/register-template#a-new-module-that-failed
    it("still names the cause once the template is deleted", async () => {
      const requests = routesWith({ follow: failedFor("ref_not_found", "mian") });
      openRegister();

      await registerVpc();
      await waitFor(() => expect(screen.getByRole("button", { name: "Register template" })).toBeEnabled());

      expect(requests.some((request) => request.method === "DELETE")).toBe(true);
      expect(screen.getByRole("button", { name: "Show details" })).toHaveAccessibleDescription("acme/network has no branch or tag mian");
    });

    // The headline is about what was registered, not the fields as they are
    // being fixed.
    it("names the ref it registered while the Ref field is changed", async () => {
      routesWith({ follow: failedFor("ref_not_found", "mian") });
      openRegister();

      await registerVpc();
      await screen.findByRole("alert");
      await fill({ Ref: "main" });

      expect(screen.getByRole("button", { name: "Show details" })).toHaveAccessibleDescription("acme/network has no branch or tag mian");
    });
  });

  describe("when following the first sync fails", () => {
    it("says it could not check on the registration", async () => {
      routesWith({ follow: serverError });
      openRegister();

      await registerVpc();

      expect(await screen.findByRole("alert")).toHaveTextContent("Could not check on this registration");
    });

    // @openspec ui/register-template#openplan-loses-track-of-it
    it("warns that the registration may still finish", async () => {
      routesWith({ follow: serverError });
      openRegister();

      await registerVpc();

      expect(await screen.findByRole("alert")).toHaveTextContent("It may still finish. Reload the page before registering it again.");
    });
  });
});

/** The form, against a server whose first sync of vpc records its revision. */
function routesWithAndOpen() {
  routesWith({ follow: json(recorded) });
  return openRegister();
}
