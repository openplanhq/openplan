import { act, cleanup, fireEvent, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { TemplateRun } from "../api/types";
import { buildAttention, buildAWSConnection, buildRevision, buildRun, buildStackTemplate, buildStackView, buildTemplate, buildVariable, editor } from "../test/builders";
import { inTurn, invalidFields, json, page, problem } from "../test/fetch";
import type { Answer } from "../test/fetch";
import { openApp, STACK, TEMPLATES } from "./appTesting";
import { createQueryClient } from "./queryClient";

// What holds on every page, on real ones with the server behind them. The clock
// is fake, so a page can be left open. openAt opens the app and lets what it
// asks for arrive, which takes several rounds of requests.
describe("every page", () => {
  const STACKS = "/v1/tenants/tenant-1/stacks";
  const RUNS = "/v1/tenants/tenant-1/stack-templates/st-1/runs";
  const RUN = "/v1/tenants/tenant-1/template-runs/run-1";
  const RUN_PAGE = "/stacks/stack-1/templates/st-1/runs/1";
  const VARIABLES = "/v1/tenants/tenant-1/template-revisions/rev-1/variables";
  const stack = buildStackView({ can_operate: true, can_manage_access: true }, [buildStackTemplate({ template_id: "tpl-1" })]);
  // Its latest is rev-2, so Change revision has one to offer over the stack's rev-1.
  const vpc = buildTemplate({ name: "vpc", latest_template_revision_id: "rev-2" });

  // A stack that isn't connected to AWS, in an account openplan doesn't know.
  const awsAnswers: Record<string, Answer> = {
    [`${STACK}/aws-connection`]: problem({ type: "about:blank", title: "Not Found", status: 404 }, 404),
    [`${STACK}/aws-connection/identity-provider`]: json({ account_id: "123456789012", registered: false }),
    [`${STACK}/template-aws-connections`]: page([]),
    [`${STACK}/template-credentials`]: page([])
  };

  // st-1's one run, in front of someone who may operate the stack and approve.
  const onRun = (run: TemplateRun): Record<string, Answer> => ({
    [STACK]: json(buildStackView({ can_operate: true, can_approve: true }, [buildStackTemplate()])),
    [RUNS]: page([run]),
    [RUN]: json(run),
    [`${RUN}/logs`]: page([])
  });

  const fault = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500, request_id: "req-7" }, 500);
  const unavailable = () => problem({ type: "about:blank", title: "Service Unavailable", status: 503 }, 503);
  const unanswered = () => new Promise<Response>(() => {});

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date"] });
    vi.setSystemTime(Date.parse("2026-03-14T05:00:00Z"));
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  async function advance(ms: number) {
    await act(() => vi.advanceTimersByTimeAsync(ms));
  }

  async function openAt(url: string, more: Record<string, Answer> = {}, me = editor) {
    const requests = await openApp(url, me, {
      [STACK]: json(stack),
      [`${STACK}/credentials`]: page([]),
      [RUNS]: page([]),
      [TEMPLATES]: page([vpc]),
      [`${TEMPLATES}/tpl-1`]: json(vpc),
      [`${TEMPLATES}/tpl-1/revisions`]: page([buildRevision({ id: "rev-2" }), buildRevision({ id: "rev-1" })]),
      [VARIABLES]: page([buildVariable("region")]),
      "/v1/tenants/tenant-1/template-revisions/rev-2/variables": page([buildVariable("region")]),
      ...more
    });
    await advance(200);
    return requests;
  }

  /** Picks vpc in Add template, whose variables then show. */
  async function pickVpc() {
    const search = screen.getByRole("combobox", { name: "Search templates" });
    fireEvent.focus(search);
    fireEvent.change(search, { target: { value: "vpc" } });
    await advance(200);
    fireEvent.click(screen.getByRole("option", { name: /^vpc/ }));
    await advance(200);
  }

  function type(field: string, value: string) {
    fireEvent.change(screen.getByRole("textbox", { name: field }), { target: { value } });
  }

  async function press(button: string | RegExp, inside: HTMLElement = document.body) {
    fireEvent.click(within(inside).getByRole("button", { name: button }));
    await advance(200);
  }

  // @openspec ui/every-page#a-run-under-way
  it("follows a run on its page until it ends, without a reload", async () => {
    const running = buildRun({ status: "running", step: "planning" });
    await openAt(RUN_PAGE, { ...onRun(running), [RUN]: inTurn(json(running), json(buildRun({ status: "completed" }))) });
    expect(screen.getByText("planning")).toBeInTheDocument();

    // A run is read again every 1.5 seconds.
    await advance(1500);

    expect(screen.getByText("no changes")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-run-under-way
  it("follows a run in the list of runs until it ends, without a reload", async () => {
    await openAt("/stacks/stack-1/templates/st-1/runs", {
      [RUNS]: inTurn(page([buildRun({ status: "running", step: "planning" })]), page([buildRun({ status: "completed" })]))
    });
    expect(screen.getByText("planning")).toBeInTheDocument();

    await advance(1500);

    expect(screen.getByText("no changes")).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-run-someone-else-starts
  it("lists a run someone else started within 30 seconds, without a reload", async () => {
    await openAt("/stacks/stack-1/templates/st-1/runs", { [RUNS]: inTurn(page([]), page([buildRun({ run_number: 4 })])) });
    expect(screen.queryByRole("link", { name: "#4" })).not.toBeInTheDocument();

    await advance(30_000);

    expect(screen.getByRole("link", { name: "#4" })).toBeInTheDocument();
  });

  // @openspec ui/every-page#something-new-that-needs-a-person
  it("says on Stacks what has come to need a person within 30 seconds, without a reload", async () => {
    await openAt("/stacks", {
      [STACKS]: page([{ ...stack.stack, template_count: 1 }]),
      "/v1/tenants/tenant-1/attention": inTurn(page([]), page([buildAttention("waiting_approval")]))
    });
    expect(screen.queryByRole("link", { name: /needs attention/ })).not.toBeInTheDocument();

    await advance(30_000);

    expect(screen.getByRole("link", { name: /1 stack needs attention/ })).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-template-that-is-syncing
  it("follows a sync in the list of templates until it ends, without a reload", async () => {
    const synced = { source_ref: "main", error_code: "", error_summary: "", resolved_commit_sha: "", requested_at: "2026-03-14T04:59:00Z" } as const;
    await openAt("/templates", {
      [TEMPLATES]: inTurn(
        page([buildTemplate({ latest_sync: { ...synced, status: "syncing" } })]),
        page([buildTemplate({ latest_sync: { ...synced, status: "failed" } })])
      )
    });
    expect(screen.queryByText("sync failed")).not.toBeInTheDocument();

    await advance(1500);

    expect(screen.getByText("sync failed")).toBeInTheDocument();
  });

  // What a page loads, the page, and what it asks for.
  const lists: [string, string, string][] = [
    ["the stacks", "/stacks", STACKS],
    ["what needs attention", "/stacks/attention", "/v1/tenants/tenant-1/attention"],
    ["the templates", "/templates", TEMPLATES],
    ["a template's runs", "/stacks/stack-1/templates/st-1/runs", RUNS],
    ["an Environment", "/stacks/stack-1/environment", `${STACK}/credentials`],
    ["who has access", "/stacks/stack-1/access", `${STACK}/grants`]
  ];

  // @openspec ui/every-page#a-request-to-quote
  it.each(lists)("quotes the request ID when openplan fails to load %s", async (_, url, path) => {
    await openAt(url, { [path]: fault() });

    expect(screen.getByText("req-7").parentElement).toHaveTextContent("Request ID: req-7");
  });

  const reads: [string, string, string, Record<string, Answer>?][] = [
    ...lists,
    ["a run", RUN_PAGE, RUN, onRun(buildRun())],
    ["an installed template's variables", "/stacks/stack-1/templates/st-1/variables", VARIABLES],
    ["a registered template's variables", "/templates/tpl-1/variables", "/v1/tenants/tenant-1/template-revisions/rev-2/variables"],
    ["Cloud credentials", "/stacks/stack-1/cloud-credentials", `${STACK}/aws-connection`, awsAnswers],
    ["Change revision", "/stacks/stack-1/templates/st-1/change-revision", `${TEMPLATES}/tpl-1/revisions`],
    ["Add template", "/stacks/stack-1/templates/new", TEMPLATES]
  ];

  // @openspec ui/every-page#openplan-cant-answer-for-now
  it.each(reads)("says the service is unavailable when openplan can't load %s for now", async (_, url, path, more = {}) => {
    await openAt(url, { ...more, [path]: unavailable() });

    expect(screen.getByRole("heading", { name: "Service unavailable" })).toBeInTheDocument();
  });

  // The query client the app runs with tries again; the other tests' fails at once.
  // @openspec ui/every-page#a-page-that-fails-to-load
  it("says the stacks can't be loaded only after three more tries, about 6 seconds on", async () => {
    const requests = await openApp("/stacks", editor, { [STACKS]: fault() }, createQueryClient());

    await advance(5900);
    expect(screen.queryByText("Something went wrong while loading stacks.")).not.toBeInTheDocument();
    await advance(300);

    expect(screen.getByText("Something went wrong while loading stacks.")).toBeInTheDocument();
    expect(requests.filter((request) => request.url.startsWith(STACKS))).toHaveLength(4);
  });

  // @openspec ui/every-page#the-first-tab
  it("skips the top bar, to the page's content", async () => {
    await openAt("/stacks");

    const target = document.querySelector(screen.getByRole<HTMLAnchorElement>("link", { name: "Skip to content" }).hash);

    expect(target).toContainElement(screen.getByRole("heading", { name: "Stacks" }));
    expect(target).not.toContainElement(screen.getByRole("navigation", { name: "Primary" }));
  });

  // @openspec ui/every-page#the-same-name-twice-on-a-stack
  it("tags two installs that share a name on Stacks", async () => {
    const twins = buildStackView({}, [
      buildStackTemplate({ id: "st-1", key: "eu-west", display_name: "whoami" }),
      buildStackTemplate({ id: "st-2", key: "us-east", display_name: "whoami" })
    ]);

    await openAt("/stacks", { [STACK]: json(twins), [STACKS]: page([{ ...twins.stack, template_count: 2 }]) });

    expect(screen.getAllByRole("link", { name: /^whoami/ }).map((link) => link.textContent)).toEqual(["whoami · eu-west", "whoami · us-east"]);
  });

  describe("with a connection waiting to be finished in AWS", () => {
    const LINK = "https://console.aws.amazon.com/cloudformation/home";
    const waiting = { ...awsAnswers, [`${STACK}/aws-connection`]: json(buildAWSConnection({ status: "waiting", quick_create_url: LINK })) };

    // @openspec ui/every-page#a-link-to-github-or-aws
    it("tells a screen reader that a link to AWS opens a new tab", async () => {
      await openAt("/stacks/stack-1/cloud-credentials", waiting);

      expect(screen.getByRole("link", { name: /^Open AWS.*\(opens in a new tab\)$/ })).toHaveAttribute("target", "_blank");
    });

    // jsdom has no clipboard, as a browser over plain http has none.
    // @openspec ui/every-page#a-browser-that-cant-copy
    it("leaves the link to AWS as Open AWS's address where the browser has no clipboard", async () => {
      await openAt("/stacks/stack-1/cloud-credentials", waiting);

      expect(screen.queryByRole("button", { name: "Copy link" })).not.toBeInTheDocument();
      expect(screen.getByRole("link", { name: /^Open AWS/ })).toHaveAttribute("href", LINK);
    });
  });

  // What the page asked the server to change, in order.
  const changes = (requests: { method: string; url: string }[]) => requests.filter((request) => request.method !== "GET").map((request) => `${request.method} ${request.url}`);

  // @openspec ui/every-page#pressing-it-again
  it.each([["Approve", "approve"], ["Discard", "discard"]])("takes one press of %s while it is at work", async (name, action) => {
    const waiting = buildRun({ operation: "apply", status: "waiting_approval", plan_summary: { add: 1, change: 0, destroy: 0 } });
    const requests = await openAt(RUN_PAGE, { ...onRun(waiting), [`POST ${RUN}/${action}`]: unanswered });

    await press(name);
    await press(name);

    expect(changes(requests)).toEqual([`POST ${RUN}/${action}`]);
  });

  /** Fills a field and sends its form again and again: twice by its button, then by Enter. */
  async function sendAgainAndAgain(field: string, button: string) {
    type(field, "network");
    const form = screen.getByRole("textbox", { name: field }).closest("form")!;
    await press(button, form);
    await press(button, form);
    fireEvent.submit(form);
    await advance(200);
  }

  // @openspec ui/every-page#pressing-it-again
  it("registers a template once, however often Register template is pressed", async () => {
    const requests = await openAt("/templates/new", { [`POST ${TEMPLATES}`]: unanswered });

    await sendAgainAndAgain("Repository", "Register template");

    expect(changes(requests)).toEqual([`POST ${TEMPLATES}`]);
  });

  // @openspec ui/every-page#pressing-it-again
  it("changes a template's ref once, however often Change ref is pressed", async () => {
    const requests = await openAt("/templates/tpl-1/variables", { [`PATCH ${TEMPLATES}/tpl-1`]: unanswered });
    await press("Change ref");

    await sendAgainAndAgain("Ref", "Change ref");

    expect(changes(requests)).toEqual([`PATCH ${TEMPLATES}/tpl-1`]);
  });

  // What openplan asks about: the page, the button that asks, the one that
  // confirms, what it then sends, and what the server holds.
  describe("that asks first", () => {
    const working = buildRun({ operation: "apply", status: "running" });
    const waitingDestroy = buildRun({ operation: "destroy", status: "waiting_approval", plan_summary: { add: 0, change: 0, destroy: 3 } });
    const connected = { ...awsAnswers, [`${STACK}/aws-connection`]: json(buildAWSConnection({ status: "connected" })) };
    const asked: [string, string, string, string, string, Record<string, Answer>][] = [
      ["deleting a stack", "/stacks/stack-1/settings", "Delete", "Delete stack", `DELETE ${STACK}`, {}],
      ["deleting a registered template", "/templates/tpl-1/variables", "Delete", "Delete template", `DELETE ${TEMPLATES}/tpl-1`, {}],
      ["ending a run", RUN_PAGE, "End run", "End run", `POST ${RUN}/end`, onRun(working)],
      ["approving a destroy", RUN_PAGE, "Destroy", "Confirm destroy", `POST ${RUN}/approve`, onRun(waitingDestroy)],
      ["disconnecting AWS", "/stacks/stack-1/cloud-credentials", "Disconnect", "Disconnect AWS", `DELETE ${STACK}/aws-connection`, connected]
    ];
    const question = () => screen.getByRole("group", { name: "Confirm" });

    // @openspec ui/every-page#before-it-does-it
    it.each(asked)("does nothing about %s until you confirm", async (_, url, ask, confirm, sent, answers) => {
      const requests = await openAt(url, { ...answers, [sent]: unanswered });

      await press(ask);

      expect(within(question()).getByRole("button", { name: confirm })).toBeInTheDocument();
      expect(changes(requests)).toEqual([]);
    });

    // @openspec ui/every-page#pressing-it-again
    it.each(asked)("goes ahead with %s once, however often you confirm", async (_, url, ask, confirm, sent, answers) => {
      const requests = await openAt(url, { ...answers, [sent]: unanswered });
      await press(ask);

      await press(confirm, question());
      await press(confirm, question());

      expect(changes(requests)).toEqual([sent]);
    });

    // @openspec ui/every-page#a-request-to-quote
    it.each(asked)("quotes the request ID when openplan fails at %s", async (_, url, ask, confirm, sent, answers) => {
      await openAt(url, { ...answers, [sent]: fault() });
      await press(ask);

      await press(confirm, question());

      expect(screen.getByText(/req-7/)).toBeInTheDocument();
    });
  });

  // Create stack, Register template, Change ref and Variables test this
  // themselves.
  describe("whose form is refused", () => {
    // @openspec ui/every-page#a-form-that-is-refused
    it("keeps an Environment entry as typed", async () => {
      await openAt("/stacks/stack-1/environment", { [`POST ${STACK}/credentials`]: invalidFields({ pointer: "#/name", detail: "name is reserved" }) });
      type("Name", "TF_LOG");
      type("Value", "debug");

      await press("Add secret");

      expect(screen.getByText("name is reserved")).toBeInTheDocument();
      expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("TF_LOG");
      expect(screen.getByRole("textbox", { name: "Value" })).toHaveValue("debug");
    });

    // @openspec ui/every-page#a-form-that-is-refused
    it("keeps the values typed into Change revision", async () => {
      await openAt("/stacks/stack-1/templates/st-1/change-revision", {
        "/v1/tenants/tenant-1/stack-templates/st-1/change-revision": invalidFields({ pointer: "#/config/region", detail: "region is not allowed" })
      });
      type("region", "mars-1");

      await press("Change revision");

      expect(screen.getByText("region is not allowed")).toBeInTheDocument();
      expect(screen.getByRole("textbox", { name: "region" })).toHaveValue("mars-1");
    });

    // @openspec ui/every-page#a-form-that-is-refused
    it("keeps the values typed into Add template", async () => {
      await openAt("/stacks/stack-1/templates/new", { [`POST ${STACK}/templates`]: invalidFields({ pointer: "#/config/region", detail: "region is not allowed" }) });
      await pickVpc();
      type("region", "mars-1");

      await press("Add template");

      expect(screen.getByText("region is not allowed")).toBeInTheDocument();
      expect(screen.getByRole("textbox", { name: "region" })).toHaveValue("mars-1");
    });

    // @openspec ui/every-page#a-form-that-is-refused
    it("keeps the account typed into Connect AWS", async () => {
      await openAt("/stacks/stack-1/cloud-credentials", {
        ...awsAnswers,
        [`PUT ${STACK}/aws-connection`]: invalidFields({ pointer: "#/account_id", detail: "account_id must be 12 digits" })
      });
      await press("Connect AWS");
      type("AWS account ID", "123456789012");
      fireEvent.click(screen.getByRole("radio", { name: /^Change everything but IAM/ }));

      await press(/^Open AWS to create the roles/);

      expect(screen.getByText("An AWS account ID is 12 digits")).toBeInTheDocument();
      expect(screen.getByRole("textbox", { name: "AWS account ID" })).toHaveValue("123456789012");
    });
  });

  // The session ends in 10 minutes, whatever this tab does, so it is due to go
  // to sign in a minute before; what someone has typed holds that off until the
  // 10 minutes are up, and for a minute more.
  describe("as its session is about to end", () => {
    const ending = { ...editor, session_expires_at: "2026-03-14T05:10:00Z" };
    const NINE_MINUTES = 9 * 60_000;
    const forms = [
      ["Create stack", "/stacks/new", "Name"],
      ["Register template", "/templates/new", "Root path"],
      ["an Environment", "/stacks/stack-1/environment", "Name"],
      ["a template's Variables", "/stacks/stack-1/templates/st-1/variables", "region"],
      ["Change revision", "/stacks/stack-1/templates/st-1/change-revision", "region"]
    ];

    // Stubbed once the page is open: the router reads the real one to get there.
    function stubSignIn() {
      const assign = vi.fn();
      vi.stubGlobal("location", { pathname: "/", search: "", assign });
      return assign;
    }

    // @openspec ui/sign-in#a-session-about-to-end
    it("goes to sign in a minute before the end when nothing is typed", async () => {
      await openAt("/stacks/new", {}, ending);
      const assign = stubSignIn();

      await advance(NINE_MINUTES);

      expect(assign).toHaveBeenCalledTimes(1);
    });

    // Held off for the 2 minutes, it goes at the 11th, and the page with it.
    // @openspec ui/every-page#a-session-about-to-end
    it("has lost what was typed by the time someone comes back from signing in", async () => {
      await openAt("/stacks/new", {}, ending);
      const assign = stubSignIn();
      type("Name", "half-typed");
      await advance(NINE_MINUTES + 120_000);
      expect(assign).toHaveBeenCalledTimes(1);

      cleanup();
      vi.unstubAllGlobals();
      await openAt("/stacks/new");

      expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("");
    });

    // @openspec ui/every-page#a-session-about-to-end
    it.each(forms)("waits for what is typed into %s before going to sign in", async (_, url, field) => {
      await openAt(url, {}, ending);
      const assign = stubSignIn();
      type(field, "half-typed");

      await advance(NINE_MINUTES + 60_000);

      expect(assign).not.toHaveBeenCalled();
    });

    // @openspec ui/every-page#a-session-about-to-end
    it("waits for what is typed into Add template before going to sign in", async () => {
      await openAt("/stacks/stack-1/templates/new", {}, ending);
      await pickVpc();
      const assign = stubSignIn();
      type("region", "half-typed");

      await advance(NINE_MINUTES + 60_000);

      expect(assign).not.toHaveBeenCalled();
    });
  });
});
