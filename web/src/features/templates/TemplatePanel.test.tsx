import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { problemTypes } from "../../api/types";
import type { Template } from "../../api/types";
import { buildRevision, buildTemplate, viewer } from "../../test/builders";
import { inTurn, json, noContent, page, problem, stubRoutes } from "../../test/fetch";
import type { RecordedRequest } from "../../test/fetch";
import { never, publisher, renderTemplatesPage, revisionsOf, serverError, templateAt, templatePageLinks, TEMPLATES, variablesOf } from "./templatesPageTesting";

// A template's page (TemplatePanel): its header (the name, the source line,
// Delete, Change ref and Sync), its tabs, and Delete and Change ref
// (TemplateRefStep). Sync has its own tests.

const vpc = buildTemplate({
  id: "tpl-1",
  name: "vpc",
  repo_owner: "acme",
  repo_name: "network",
  source_ref: "main",
  root_path: "modules/vpc",
  latest_template_revision_id: "rev-1",
  description: "A VPC with public and private subnets",
  tags: ["aws", "shared"]
});
const dns = buildTemplate({ id: "tpl-2", name: "dns", repo_owner: "acme", repo_name: "edge", latest_template_revision_id: "rev-2" });
const vpcRevision = buildRevision({ id: "rev-1", template_id: "tpl-1", resolved_commit_sha: "4f2a9c1e0000000000000000000000000000000b" });

const inUse = () => problem({ type: problemTypes.templateInUse, title: "Template in use", status: 409 }, 409);
// The server refuses the ref. No other template can follow it any more (#747),
// so the refusal is a plain invalid field.
const refRefused = () =>
  problem({ type: "about:blank", title: "Unprocessable Entity", status: 422, errors: [{ pointer: "#/source_ref", issue: "invalid", detail: "source_ref is not a ref" }] }, 422);

type Answer = Response | (() => Response | Promise<Response>);

interface Server {
  templates?: Answer;
  revisions?: Answer;
  remove?: Answer;
  change?: Answer;
}

/** By default: vpc and dns, each with one revision taking no variables. */
function routesWith({ templates = page<Template>([vpc, dns]), revisions = page([vpcRevision]), remove = noContent(), change = never }: Server = {}) {
  return stubRoutes({
    [TEMPLATES]: templates,
    [revisionsOf("tpl-1")]: revisions,
    [revisionsOf("tpl-2")]: page([buildRevision({ id: "rev-2", template_id: "tpl-2" })]),
    [variablesOf("rev-1")]: page([]),
    [variablesOf("rev-2")]: page([]),
    [`DELETE ${templateAt("tpl-1")}`]: remove,
    [`PATCH ${templateAt("tpl-1")}`]: change,
    // The sync a changed ref queues, followed until it settles: here it never does.
    [templateAt("tpl-1")]: never
  });
}

function openVpc(me = publisher) {
  return renderTemplatesPage("/templates/tpl-1/variables", me);
}

function heading() {
  return screen.findByRole("heading", { level: 1, name: "vpc" });
}

function sourceLink(term: string) {
  return within(screen.getByRole("list", { name: "Source on GitHub" })).getByRole("link", { name: new RegExp(`^${term}:`) });
}

function sent(requests: RecordedRequest[], method: string) {
  return waitFor(() => {
    const request = requests.find((candidate) => candidate.method === method);
    expect(request).toBeDefined();
    return request as RecordedRequest;
  });
}

async function askToDelete() {
  fireEvent.click(await screen.findByRole("button", { name: "Delete" }));
}

async function confirmDelete() {
  await askToDelete();
  fireEvent.click(screen.getByRole("button", { name: "Delete template" }));
}

function refBox() {
  return within(screen.getByRole("form", { name: "Change ref" })).getByRole("textbox", { name: "Ref" });
}

async function openChangeRef() {
  fireEvent.click(await screen.findByRole("button", { name: "Change ref" }));
}

/** Opens Change ref, types ref and presses Enter. */
async function changeRefTo(ref: string) {
  await openChangeRef();
  fireEvent.change(refBox(), { target: { value: ref } });
  fireEvent.submit(screen.getByRole("form", { name: "Change ref" }));
}

describe("TemplatePanel", () => {
  describe("as a page of its own", () => {
    it("names the template's page in a trail back to Templates", async () => {
      routesWith();
      openVpc();

      await heading();
      const trail = screen.getByRole("navigation", { name: "Breadcrumb" });

      expect(within(trail).getByRole("link", { name: "Templates" })).toHaveAttribute("href", "/templates");
      expect(within(trail).getByText("vpc")).toBeInTheDocument();
    });

    it("says it is loading the template while the templates load, not that it is missing", () => {
      routesWith({ templates: never });

      openVpc();

      expect(screen.getByRole("status")).toHaveTextContent("Loading template…");
      expect(screen.queryByText("That template is not registered.")).not.toBeInTheDocument();
    });

    it("says the template could not load when the templates fail to", async () => {
      routesWith({ templates: serverError() });

      openVpc();

      expect(await screen.findByText("Something went wrong while loading this template.")).toBeInTheDocument();
    });

    // @openspec ui/registered-template#a-template-that-isnt-there
    it("shows a template that doesn't exist as not registered, with the way back to Templates", async () => {
      routesWith();

      renderTemplatesPage("/templates/tpl-9/variables");

      expect(await screen.findByText("That template is not registered.")).toBeInTheDocument();
      expect(screen.getByRole("link", { name: "Templates" })).toHaveAttribute("href", "/templates");
    });

    it("reads the templates again when another template's page opens, so a change made elsewhere shows", async () => {
      let dnsDescription = "";
      routesWith({ templates: () => page([vpc, { ...dns, description: dnsDescription }]) });
      const router = openVpc();
      // Once vpc's page has loaded, someone describes dns elsewhere.
      await heading();
      dnsDescription = "Zones and records";

      await act(() => router.navigate("/templates/tpl-2/variables"));

      expect(await screen.findByText("Zones and records")).toBeInTheDocument();
    });
  });

  it("says it is loading the template until its revisions arrive", async () => {
    routesWith({ revisions: never });

    openVpc();

    expect(await screen.findByText("Loading template…")).toBeInTheDocument();
  });

  it("says the template could not load when its revisions fail to", async () => {
    routesWith({ revisions: serverError() });

    openVpc();

    expect(await screen.findByText("Something went wrong while loading this template.")).toBeInTheDocument();
  });

  it("loads the templates again on Retry", async () => {
    routesWith({ templates: inTurn(serverError(), page<Template>([vpc, dns])) });
    openVpc();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await heading()).toBeInTheDocument();
  });

  it("loads the revisions again on Retry", async () => {
    routesWith({ revisions: inTurn(serverError(), page([vpcRevision])) });
    openVpc();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await heading()).toBeInTheDocument();
  });

  // @openspec ui/registered-template#what-it-is-called
  it("heads the page with the template's name", async () => {
    routesWith();

    openVpc();

    expect(await heading()).toBeInTheDocument();
  });

  it("names a template with no name after its root path", async () => {
    routesWith({ templates: page([{ ...vpc, name: "" }]) });

    openVpc();

    expect(await screen.findByRole("heading", { level: 1, name: "modules/vpc" })).toBeInTheDocument();
  });

  // @openspec ui/registered-template#what-it-is-for
  it("says what the template is for", async () => {
    routesWith();

    openVpc();

    expect(await screen.findByText("A VPC with public and private subnets")).toBeInTheDocument();
  });

  // @openspec ui/registered-template#what-it-is-for
  it("shows the template's tags", async () => {
    routesWith();
    openVpc();

    await heading();

    expect(screen.getByText("aws")).toBeInTheDocument();
    expect(screen.getByText("shared")).toBeInTheDocument();
  });

  // @openspec ui/registered-template#no-description-and-you-may-change-it
  it("tells someone who can publish that a template has no description", async () => {
    routesWith({ templates: page([{ ...vpc, description: "" }]) });

    openVpc(publisher);

    expect(await screen.findByText("No description")).toBeInTheDocument();
  });

  // @openspec ui/registered-template#no-description-and-you-may-only-look
  it("says nothing about a missing description to someone who cannot publish", async () => {
    routesWith({ templates: page([{ ...vpc, description: "" }]) });
    openVpc(viewer);

    await heading();

    expect(screen.queryByText("No description")).not.toBeInTheDocument();
  });

  describe("source line", () => {
    // @openspec ui/registered-template#where-its-code-is
    it("names the repository, the path and the ref", async () => {
      routesWith();
      openVpc();

      await heading();

      expect(sourceLink("Repository")).toHaveTextContent("acme/network");
      expect(sourceLink("Path")).toHaveTextContent("modules/vpc");
      expect(sourceLink("Ref")).toHaveTextContent("main");
    });

    // @openspec ui/registered-template#where-its-code-is
    it("links the repository to GitHub", async () => {
      routesWith();
      openVpc();

      await heading();

      expect(sourceLink("Repository")).toHaveAttribute("href", "https://github.com/acme/network");
    });

    // @openspec ui/registered-template#where-its-code-is
    it("links the path to its folder at the ref", async () => {
      routesWith();
      openVpc();

      await heading();

      expect(sourceLink("Path")).toHaveAttribute("href", "https://github.com/acme/network/tree/main/modules/vpc");
    });

    // @openspec ui/registered-template#code-at-the-top-of-its-repository
    it("says a module at the root of its repository is at the repository root", async () => {
      routesWith({ templates: page([{ ...vpc, root_path: "." }]) });
      openVpc();

      await heading();

      expect(sourceLink("Path")).toHaveTextContent("repository root");
    });

    // @openspec ui/registered-template#where-its-code-is
    it("links the ref to GitHub", async () => {
      routesWith();
      openVpc();

      await heading();

      expect(sourceLink("Ref")).toHaveAttribute("href", "https://github.com/acme/network/tree/main");
    });

    it("leaves the commit to the sync line and the Revisions tab", async () => {
      routesWith();
      openVpc();

      await heading();

      expect(within(screen.getByRole("list", { name: "Source on GitHub" })).queryByText("4f2a9c1")).not.toBeInTheDocument();
    });
  });

  it("offers the Variables and Revisions tabs", async () => {
    routesWith();
    openVpc();

    await heading();

    expect(within(screen.getByRole("navigation", { name: "Template sections" })).getAllByRole("link").map((link) => link.getAttribute("href"))).toEqual([
      "/templates/tpl-1/variables",
      "/templates/tpl-1/revisions"
    ]);
  });

  it("marks the tab the page is on", async () => {
    routesWith();
    renderTemplatesPage("/templates/tpl-1/revisions");

    await heading();

    expect(screen.getByRole("link", { name: "Revisions" })).toHaveAttribute("aria-current", "page");
  });

  describe("for a template with no revision yet", () => {
    const unsynced = { ...vpc, latest_template_revision_id: "" };

    // @openspec ui/registered-template#nothing-synced-yet
    it("offers no tabs", async () => {
      routesWith({ templates: page([unsynced]), revisions: page([]) });
      openVpc();

      await heading();

      expect(screen.queryByRole("navigation", { name: "Template sections" })).not.toBeInTheDocument();
    });

  });

  // @openspec ui/registered-template#someone-who-may-change-it
  it("offers Delete, Change ref and Sync to someone who can publish", async () => {
    routesWith();
    openVpc(publisher);

    await heading();

    expect(screen.getAllByRole("button").map((button) => button.textContent)).toEqual(["Delete", "Change ref", "Sync"]);
  });

  // @openspec ui/registered-template#someone-who-may-not-change-it
  it("offers neither Delete, Change ref nor Sync to someone who cannot publish", async () => {
    routesWith();
    openVpc(viewer);

    await heading();

    expect(screen.queryAllByRole("button")).toEqual([]);
  });

  describe("Delete", () => {
    // @openspec ui/every-page#before-it-does-it
    it("asks first, naming the template", async () => {
      routesWith();
      openVpc();

      await askToDelete();

      expect(screen.getByRole("group", { name: "Confirm" })).toHaveTextContent("Delete vpc?");
    });

    // @openspec ui/registered-template#before-you-delete-it
    it("says the revisions go with the template", async () => {
      routesWith();
      openVpc();

      await askToDelete();

      expect(screen.getByRole("group", { name: "Confirm" })).toHaveTextContent("Stacks can no longer add it, and its revisions go with it.");
    });

    // @openspec ui/registered-template#every-stack-destroyed-it
    it("deletes the template once confirmed", async () => {
      const requests = routesWith();
      openVpc();

      await confirmDelete();

      expect((await sent(requests, "DELETE")).url).toBe(templateAt("tpl-1"));
    });

    it("puts the question away on Cancel", async () => {
      routesWith();
      openVpc();
      await askToDelete();

      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));

      expect(screen.queryByRole("group", { name: "Confirm" })).not.toBeInTheDocument();
    });

    it("returns focus to Delete on Cancel", async () => {
      routesWith();
      openVpc();
      await askToDelete();

      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));

      expect(screen.getByRole("button", { name: "Delete" })).toHaveFocus();
    });

    // @openspec ui/every-page#after-a-delete
    it("goes back to /templates once the template is deleted", async () => {
      const router = openVpcAfterDelete();

      await confirmDelete();

      await waitFor(() => expect(router.state.location.pathname).toBe("/templates"));
    });

    // @openspec ui/every-page#after-a-delete
    it("says which template was deleted", async () => {
      openVpcAfterDelete();

      await confirmDelete();

      expect(await screen.findByText("Deleted vpc.")).toBeInTheDocument();
    });

    it("moves focus to the line saying the template was deleted", async () => {
      openVpcAfterDelete();

      await confirmDelete();

      await waitFor(() => expect(screen.getByText("Deleted vpc.").closest("p")).toHaveFocus());
    });

    it("lands on the list without the deleted template", async () => {
      openVpcAfterDelete();

      await confirmDelete();

      await screen.findByText("Deleted vpc.");
      expect(templatePageLinks().map((link) => link.getAttribute("href"))).toEqual(["/templates/tpl-2/variables"]);
    });

    it("ends where a delete does when someone else deleted the template first", async () => {
      openVpcAfterDelete(problem({ type: "about:blank", title: "Not Found", status: 404 }, 404));

      await confirmDelete();

      expect(await screen.findByText("Deleted vpc.")).toBeInTheDocument();
    });

    it("leaves the person on the template they moved to when the delete lands after", async () => {
      let land: (answer: Response) => void = () => {};
      routesWith({ remove: () => new Promise<Response>((resolve) => (land = resolve)) });
      const router = openVpc();
      await confirmDelete();
      await act(() => router.navigate("/templates/tpl-2/variables"));
      await screen.findByRole("heading", { level: 1, name: "dns" });

      await act(async () => land(noContent()));

      expect(router.state.location.pathname).toBe("/templates/tpl-2/variables");
    });

    it("says a template a stack still has installed can't be deleted", async () => {
      routesWith({ remove: inUse() });
      openVpc();

      await confirmDelete();

      expect(await screen.findByRole("alert")).toHaveTextContent("Can't delete this template");
    });

    // @openspec ui/registered-template#a-stack-still-has-it
    it("says what to do about a template a stack still has installed", async () => {
      routesWith({ remove: inUse() });
      openVpc();

      await confirmDelete();

      expect(await screen.findByRole("alert")).toHaveTextContent("A stack still has it installed. Destroy it on that stack, then delete the template.");
    });

    // @openspec ui/registered-template#a-stack-still-has-it
    it("stays on the template a stack still has installed", async () => {
      routesWith({ remove: inUse() });
      openVpc();

      await confirmDelete();

      await screen.findByRole("alert");
      expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("vpc");
    });

    it("returns focus to Delete when the delete is refused", async () => {
      routesWith({ remove: inUse() });
      openVpc();

      await confirmDelete();

      await screen.findByRole("alert");
      expect(screen.getByRole("button", { name: "Delete" })).toHaveFocus();
    });

    it("gives the server's reason when a delete fails otherwise", async () => {
      routesWith({ remove: serverError() });
      openVpc();

      await confirmDelete();

      expect(await screen.findByRole("alert")).toHaveTextContent("Internal Server Error Request ID: req-7.");
    });
  });

  describe("Change ref", () => {
    // @openspec ui/registered-template#before-you-change-the-ref
    it("opens on the ref the template follows", async () => {
      routesWith();
      openVpc();

      await openChangeRef();

      expect(refBox()).toHaveValue("main");
    });

    // @openspec ui/registered-template#before-you-change-the-ref
    it("says stacks stay on their revision", async () => {
      routesWith();
      openVpc();

      await openChangeRef();

      expect(refBox()).toHaveAccessibleDescription("Stacks stay on their revision until someone changes it.");
    });

    it("holds Change ref back until the ref differs", async () => {
      routesWith();
      openVpc();

      await openChangeRef();

      expect(within(screen.getByRole("form", { name: "Change ref" })).getByRole("button", { name: "Change ref" })).toHaveAttribute("aria-disabled", "true");
    });

    it("sends nothing for the ref the template already follows", async () => {
      const requests = routesWith();
      openVpc();

      await changeRefTo(" main ");

      expect(requests.filter((request) => request.method === "PATCH")).toEqual([]);
    });

    // @openspec ui/registered-template#changing-its-ref
    it("sends the new ref, trimmed", async () => {
      const requests = routesWith();
      openVpc();

      await changeRefTo(" release/2 ");

      expect((await sent(requests, "PATCH")).body).toEqual({ source_ref: "release/2" });
    });

    it("closes once the ref is changed", async () => {
      routesWith({ change: json({ ...vpc, source_ref: "release/2", latest_sync: { status: "syncing", error_summary: "", resolved_commit_sha: "", requested_at: "2026-03-14T09:13:00Z" } }) });
      openVpc();

      await changeRefTo("release/2");

      await waitFor(() => expect(screen.queryByRole("form", { name: "Change ref" })).not.toBeInTheDocument());
    });

    // @openspec ui/registered-template#changing-its-ref
    it("shows the new ref on the source line once it is changed", async () => {
      routesWith({ change: json({ ...vpc, source_ref: "release/2", latest_sync: { status: "syncing", error_summary: "", resolved_commit_sha: "", requested_at: "2026-03-14T09:13:00Z" } }) });
      openVpc();

      await changeRefTo("release/2");

      await waitFor(() => expect(sourceLink("Ref")).toHaveTextContent("release/2"));
    });

    // @openspec ui/registered-template#changing-its-ref
    it("follows the sync the new ref queued", async () => {
      routesWith({ change: json({ ...vpc, source_ref: "release/2", latest_sync: { status: "syncing", error_summary: "", resolved_commit_sha: "", requested_at: "2026-03-14T09:13:00Z" } }) });
      openVpc();

      await changeRefTo("release/2");

      expect(await screen.findByText("syncing")).toBeInTheDocument();
    });

    it("marks the field invalid when the server refuses the ref", async () => {
      routesWith({ change: refRefused() });
      openVpc();

      await changeRefTo("release/2");

      await waitFor(() => expect(refBox()).toBeInvalid());
    });

    // @openspec ui/every-page#a-form-that-is-refused
    it("keeps the ref as typed when the change is refused", async () => {
      routesWith({ change: refRefused() });
      openVpc();

      await changeRefTo("release/2");

      await screen.findByRole("alert");
      expect(refBox()).toHaveValue("release/2");
    });

    it("gives the server's reason on the field when a change fails otherwise", async () => {
      routesWith({ change: serverError() });
      openVpc();

      await changeRefTo("release/2");

      expect(await screen.findByRole("alert")).toHaveTextContent("Internal Server Error Request ID: req-7.");
    });

    it("puts the step away on Escape", async () => {
      routesWith();
      openVpc();
      await openChangeRef();

      fireEvent.keyDown(refBox(), { key: "Escape" });

      expect(screen.queryByRole("form", { name: "Change ref" })).not.toBeInTheDocument();
    });

    it("puts Delete's question away when it opens", async () => {
      routesWith();
      openVpc();
      await askToDelete();

      await openChangeRef();

      expect(screen.queryByRole("group", { name: "Confirm" })).not.toBeInTheDocument();
    });

    it("is closed on another template", async () => {
      routesWith();
      const router = openVpc();
      await openChangeRef();

      // Back and forward can move the page from one template to another.
      await act(() => router.navigate("/templates/tpl-2/variables"));

      await screen.findByRole("heading", { level: 1, name: "dns" });
      expect(screen.queryByRole("form", { name: "Change ref" })).not.toBeInTheDocument();
    });
  });
});

/** vpc's panel, against a server that deletes vpc when asked (answering
    remove): every list read after it holds only dns. */
function openVpcAfterDelete(remove: Response = noContent()) {
  let deleted = false;
  routesWith({
    templates: () => page(deleted ? [dns] : [vpc, dns]),
    remove: () => {
      deleted = true;
      return remove;
    }
  });
  return openVpc();
}
