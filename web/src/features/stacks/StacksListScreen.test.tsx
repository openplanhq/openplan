import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { Route, Routes } from "react-router";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AttentionItem, StackActivity, StackListItem } from "../../api/types";
import type { Me } from "../../auth/types";
import { buildAttention, buildMe, buildStackListItem, viewer } from "../../test/builders";
import { inTurn, json, page, problem, stubRoutes } from "../../test/fetch";
import type { Answer } from "../../test/fetch";
import { renderPage } from "../../test/render";
import StacksLayout from "./StacksLayout";
import StacksListScreen from "./StacksListScreen";

const STACKS = "/v1/tenants/tenant-1/stacks";
const ATTENTION = "/v1/tenants/tenant-1/attention";

const payments = buildStackListItem({ id: "stack-1", name: "Payments" });
const staging = buildStackListItem({ id: "stack-2", name: "Staging", slug: "staging" });

const serverError = () => problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500);
const unavailable = () => problem({ type: "about:blank", title: "Service Unavailable", status: 503 }, 503);
const unanswered = () => new Promise<Response>(() => {});

/** The stacks index with payments and staging, and nothing needing attention. */
function routesWith(overrides: Record<string, Answer> = {}) {
  return stubRoutes({
    [STACKS]: page([payments, staging]),
    [ATTENTION]: page<AttentionItem>([]),
    ...overrides
  });
}

/** Answers the list by what it is searched by, each search in turn. */
function searchedBy(answers: Record<string, Answer>) {
  return routesWith({
    [STACKS]: (url) => {
      const answer = answers[new URLSearchParams(url.split("?")[1]).get("q") ?? ""];
      return typeof answer === "function" ? answer(url) : answer.clone();
    }
  });
}

const stackCreator = buildMe({ global_capabilities: { can_create_stack: true, can_manage_templates: false, can_read_templates: true, can_manage_platform_access: false } });

function renderStacks(me: Me = buildMe()) {
  return renderPage(
    <Routes>
      <Route element={<StacksLayout />}>
        <Route path="/stacks" element={<StacksListScreen />} />
      </Route>
    </Routes>,
    { url: "/stacks", me }
  );
}

function searchBox() {
  return screen.getByRole("searchbox", { name: "Search stacks" });
}

function searchFor(text: string) {
  fireEvent.change(searchBox(), { target: { value: text } });
}

/** The names listed, in order. */
function listed() {
  return within(screen.getByRole("list", { name: "Stacks" })).getAllByRole("link").map((link) => link.textContent);
}

describe("StacksListScreen", () => {
  // @openspec ui/every-page#still-loading
  it("says it is loading the stacks until they arrive", () => {
    routesWith({ [STACKS]: unanswered });

    renderStacks();

    expect(screen.getByRole("status")).toHaveTextContent("Loading stacks…");
  });

  it("offers Create stack to someone who may create one", async () => {
    routesWith();

    renderStacks(stackCreator);

    expect(await screen.findByRole("link", { name: "Create stack" })).toHaveAttribute("href", "/stacks/new");
  });

  it("does not offer Create stack to someone who may not", async () => {
    routesWith();
    renderStacks();

    await screen.findByRole("list", { name: "Stacks" });

    expect(screen.queryByRole("link", { name: "Create stack" })).not.toBeInTheDocument();
  });

  // Which is by neither their names nor their ids.
  // @openspec ui/stacks#stacks-that-are-running
  // @openspec ui/stacks#stacks-that-arent-running
  it("lists the stacks in the order the server gives them", async () => {
    routesWith({ [STACKS]: page([staging, payments]) });
    renderStacks();

    await screen.findByRole("list", { name: "Stacks" });

    expect(listed()).toEqual(["Staging", "Payments"]);
  });

  // Two items on two stacks: one waiting plan on payments, one failed destroy on staging.
  const onTwoStacks = page([
    buildAttention("waiting_approval"),
    buildAttention("destroy_failed", { stack: { id: "stack-2", name: "Staging", slug: "staging" }, stack_template: { id: "st-9", key: "dns", workspace_name: "dns", display_name: "", shares_name: false } })
  ]);

  // @openspec ui/stacks#how-many-stacks-need-attention
  it("says how many stacks need attention, linking to the list of what does", async () => {
    routesWith({ [ATTENTION]: onTwoStacks });

    renderStacks();

    expect(await screen.findByRole("link", { name: /^2 stacks need attention/ })).toHaveAttribute("href", "/stacks/attention");
  });

  // @openspec ui/stacks#how-much-failed-and-how-much-waits
  it("says how many failed and how many plans wait", async () => {
    routesWith({ [ATTENTION]: onTwoStacks });

    renderStacks();

    expect(await screen.findByText("1 failed, 1 plan to approve")).toBeInTheDocument();
  });

  // @openspec ui/stacks#something-failed
  it("marks the summary failed when anything failed", async () => {
    routesWith({ [ATTENTION]: onTwoStacks });

    renderStacks();

    expect(await screen.findByRole("link", { name: /^2 stacks need attention/ })).toHaveAttribute("data-tone", "failed");
  });

  // @openspec ui/stacks#plans-only-wait
  it("marks the summary waiting when nothing failed", async () => {
    routesWith({ [ATTENTION]: page([buildAttention("waiting_approval")]) });

    renderStacks();

    expect(await screen.findByRole("link", { name: /^1 stack needs attention/ })).toHaveAttribute("data-tone", "attention");
  });

  // @openspec ui/stacks#all-is-well
  it("shows no summary when nothing needs attention", async () => {
    routesWith();
    renderStacks();

    await screen.findByRole("list", { name: "Stacks" });

    expect(screen.queryByRole("link", { name: /needs? attention/ })).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#attention-cant-be-read
  it("still lists the stacks when what needs attention fails to load", async () => {
    routesWith({ [ATTENTION]: serverError() });
    renderStacks();

    expect(await screen.findByRole("list", { name: "Stacks" })).toBeInTheDocument();
  });

  // @openspec ui/stacks#someone-who-may-create-stacks
  it("tells someone who may create a stack that there are none yet, and how to make one", async () => {
    routesWith({ [STACKS]: page([]) });

    renderStacks(stackCreator);

    expect(await screen.findByText("Create a stack for each environment you deploy to, such as prod or staging.")).toBeInTheDocument();
  });

  // The header's, and the one under the message.
  // @openspec ui/stacks#someone-who-may-create-stacks
  it("offers Create stack when there are no stacks", async () => {
    routesWith({ [STACKS]: page([]) });
    renderStacks(stackCreator);

    await screen.findByRole("heading", { name: "No stacks yet" });

    expect(screen.getAllByRole("link", { name: "Create stack" }).map((link) => link.getAttribute("href"))).toEqual(["/stacks/new", "/stacks/new"]);
  });

  // @openspec ui/stacks#a-platform-viewer
  it("tells a platform viewer, who sees every stack, when there will be one", async () => {
    routesWith({ [STACKS]: page([]) });

    renderStacks(viewer);

    expect(await screen.findByText("Stacks appear here once someone creates one.")).toBeInTheDocument();
  });

  // @openspec ui/stacks#someone-with-no-role
  it("tells someone with no role anywhere that they have no access, in place of the empty state", async () => {
    routesWith({ [STACKS]: page([]) });

    renderStacks(buildMe());

    expect(await screen.findByRole("heading", { name: "You don't have access to any stacks" })).toBeInTheDocument();
    expect(screen.queryByText("No stacks yet")).not.toBeInTheDocument();
  });

  it("lists the stacks someone can see even where their capabilities say they have no role", async () => {
    // An older api, in an upgrade, makes a stack readable before its templates.
    routesWith();

    renderStacks(buildMe());

    expect(await screen.findByRole("list", { name: "Stacks" })).toBeInTheDocument();
  });

  it("offers no Create stack in the empty state to someone who may not create one", async () => {
    routesWith({ [STACKS]: page([]) });
    renderStacks(viewer);

    await screen.findByRole("heading", { name: "No stacks yet" });

    expect(screen.queryByRole("link", { name: "Create stack" })).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#more-stacks-than-one-page
  it("asks for 20 stacks at a time, the next from where the last ones ended", async () => {
    const requests = routesWith({ [STACKS]: inTurn(page([payments], "cursor-2"), page([staging])) });
    renderStacks();

    fireEvent.click(await screen.findByRole("button", { name: "Load more" }));

    await screen.findByRole("link", { name: "Staging" });
    expect(requests.map((request) => request.url).filter((url) => url.startsWith(STACKS))).toEqual([
      `${STACKS}?limit=20`,
      `${STACKS}?limit=20&cursor=cursor-2`
    ]);
  });

  // @openspec ui/stacks#more-stacks-than-one-page
  it("adds the next stacks under those already shown", async () => {
    routesWith({ [STACKS]: inTurn(page([payments], "cursor-2"), page([staging])) });
    renderStacks();

    fireEvent.click(await screen.findByRole("button", { name: "Load more" }));

    await screen.findByRole("link", { name: "Staging" });
    expect(listed()).toEqual(["Payments", "Staging"]);
  });

  // A browser takes the focus from a disabled button, and Tab starts over at the
  // top of the page. jsdom doesn't, so what shows is that it isn't disabled.
  it("keeps Load more in the keyboard's reach while the next stacks load, and asks for them once", async () => {
    let answer = () => {};
    const slow = new Promise<void>((resolve) => (answer = resolve));
    const requests = routesWith({ [STACKS]: (url) => (url.includes("cursor=2") ? slow.then(() => page([staging], "3")) : page([payments], "2")) });
    renderStacks();
    const more = await screen.findByRole("button", { name: "Load more" });

    fireEvent.click(more);
    await waitFor(() => expect(more).toHaveTextContent("Loading…"));
    fireEvent.click(more);

    expect(more).toBeEnabled();
    expect(more).toHaveAttribute("aria-disabled", "true");
    expect(requests.filter((request) => request.url.includes("cursor=2"))).toHaveLength(1);
    answer();
    expect(await screen.findByRole("link", { name: "Staging" })).toBeInTheDocument();
  });

  // Payments stopped running between the two reads, so it is on both pages.
  // @openspec ui/stacks#a-stack-that-moves-while-you-load-more
  it("lists a stack that is on two pages once", async () => {
    routesWith({ [STACKS]: inTurn(page([payments], "cursor-2"), page([payments, staging])) });
    renderStacks();

    fireEvent.click(await screen.findByRole("button", { name: "Load more" }));

    await screen.findByRole("link", { name: "Staging" });
    expect(listed()).toEqual(["Payments", "Staging"]);
  });

  // @openspec ui/stacks#the-last-page
  it("offers no Load more once every stack is shown", async () => {
    routesWith();
    renderStacks();

    await screen.findByRole("list", { name: "Stacks" });

    expect(screen.queryByRole("button", { name: "Load more" })).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#the-next-page-fails
  it("offers to try again when the next page fails", async () => {
    routesWith({ [STACKS]: inTurn(page([payments], "cursor-2"), serverError()) });
    renderStacks();

    fireEvent.click(await screen.findByRole("button", { name: "Load more" }));

    expect(await screen.findByText("More stacks couldn't be loaded.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
  });

  // @openspec ui/stacks#the-next-page-fails
  it("keeps the stacks already shown when the next page fails", async () => {
    routesWith({ [STACKS]: inTurn(page([payments], "cursor-2"), serverError()) });
    renderStacks();

    fireEvent.click(await screen.findByRole("button", { name: "Load more" }));

    await screen.findByText("More stacks couldn't be loaded.");
    expect(listed()).toEqual(["Payments"]);
  });

  // @openspec ui/every-page#a-list-that-cant-be-loaded
  it("says the stacks failed to load", async () => {
    routesWith({ [STACKS]: serverError() });

    renderStacks();

    expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong while loading stacks.");
  });

  it("keeps Create stack in the header when the stacks fail to load", async () => {
    routesWith({ [STACKS]: serverError() });
    renderStacks(stackCreator);

    await screen.findByRole("alert");

    expect(screen.getByRole("link", { name: "Create stack" })).toBeInTheDocument();
  });

  // @openspec ui/every-page#a-list-that-cant-be-loaded
  it("loads the stacks again on Retry", async () => {
    routesWith({ [STACKS]: inTurn(serverError(), page([payments])) });
    renderStacks();

    fireEvent.click(await screen.findByRole("button", { name: "Retry" }));

    expect(await screen.findByRole("list", { name: "Stacks" })).toBeInTheDocument();
  });

  it("says the person is not permitted when the server refuses the list", async () => {
    routesWith({ [STACKS]: problem({ type: "about:blank", title: "Forbidden", status: 403 }, 403) });

    renderStacks();

    expect(await screen.findByRole("heading", { name: "Not permitted" })).toBeInTheDocument();
  });

  // @openspec ui/stacks#a-stack-that-isnt-loaded-yet
  it("searches on the server, for what is typed without the spaces around it", async () => {
    const requests = searchedBy({ "": page([payments]), stag: page([staging]) });
    renderStacks();
    await screen.findByRole("list", { name: "Stacks" });

    searchFor(" stag ");

    await screen.findByRole("link", { name: "Staging" });
    expect(listed()).toEqual(["Staging"]);
    expect(requests.map((request) => request.url)).toContain(`${STACKS}?q=stag&limit=20`);
  });

  // @openspec ui/stacks#where-it-matched
  it("marks what a search found", async () => {
    searchedBy({ "": page([payments]), stag: page([staging]) });
    renderStacks();
    await screen.findByRole("list", { name: "Stacks" });

    searchFor("stag");

    await screen.findByRole("link", { name: "Staging" });
    expect(screen.getAllByRole("mark").map((mark) => mark.textContent)).toEqual(["Stag"]);
  });

  // Whether nothing matches or there are no stacks isn't known then.
  it("says so when it can't tell whether there are any stacks at all, and tries again", async () => {
    const anyStack = inTurn(serverError(), page([payments]));
    routesWith({ [STACKS]: (url) => (url.includes("q=") ? page([]) : url.includes("limit=1&") || url.endsWith("limit=1") ? anyStack() : page([payments])) });
    renderStacks();
    await screen.findByRole("list", { name: "Stacks" });

    searchFor("zzz");

    expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong while loading stacks.");
    expect(screen.queryByText("No stacks match.")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByText("No stacks match.")).toBeInTheDocument();
  });

  it("asks for one stack, not every page, to tell that nothing matches from there being none", async () => {
    const requests = searchedBy({ "": page([payments], "cursor-2"), zzz: page([]) });
    renderStacks();
    await screen.findByRole("list", { name: "Stacks" });

    searchFor("zzz");

    await screen.findByText("No stacks match.");
    expect(requests.map((request) => request.url).filter((url) => url.startsWith(STACKS))).toEqual([`${STACKS}?limit=20`, `${STACKS}?q=zzz&limit=20`, `${STACKS}?limit=1`]);
  });

  // @openspec ui/stacks#more-results-than-one-page
  it("offers the next page of a search", async () => {
    const requests = searchedBy({ "": page([payments]), stag: inTurn(page([staging], "cursor-2"), page([buildStackListItem({ id: "stack-3", name: "Staging EU" })])) });
    renderStacks();
    await screen.findByRole("list", { name: "Stacks" });
    searchFor("stag");
    await screen.findByRole("link", { name: "Staging" });

    fireEvent.click(screen.getByRole("button", { name: "Load more" }));

    await screen.findByRole("link", { name: "Staging EU" });
    expect(listed()).toEqual(["Staging", "Staging EU"]);
    expect(requests.map((request) => request.url)).toContain(`${STACKS}?q=stag&limit=20&cursor=cursor-2`);
  });

  // @openspec ui/stacks#while-you-search
  it("goes on saying what needs attention on every stack while someone searches", async () => {
    routesWith({ [STACKS]: inTurn(page([payments, staging]), page([staging])), [ATTENTION]: onTwoStacks });
    renderStacks();
    await screen.findByRole("list", { name: "Stacks" });

    searchFor("stag");

    await waitFor(() => expect(listed()).toEqual(["Staging"]));
    expect(screen.getByRole("link", { name: /^2 stacks need attention/ })).toBeInTheDocument();
  });

  // @openspec ui/stacks#no-match
  it("says when no stack matches, rather than that there are none", async () => {
    searchedBy({ "": page([payments]), zzz: page([]) });
    renderStacks();
    await screen.findByRole("list", { name: "Stacks" });

    searchFor("zzz");

    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("No stacks match."));
    expect(screen.queryByText("No stacks yet")).not.toBeInTheDocument();
  });

  // @openspec ui/stacks#a-search-that-fails
  it.each([
    ["fails", serverError],
    ["finds openplan out of reach", unavailable]
  ])("keeps the box and what is typed when a search %s, and tries it again", async (_, failure) => {
    searchedBy({ "": page([payments]), stag: inTurn(failure(), page([staging])) });
    renderStacks();
    await screen.findByRole("list", { name: "Stacks" });

    searchFor("stag");

    expect(await screen.findByRole("alert")).toHaveTextContent("Something went wrong while loading stacks.");
    expect(searchBox()).toHaveValue("stag");
    expect(screen.queryByText("No stacks match.")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByRole("link", { name: "Staging" })).toBeInTheDocument();
  });

  // The usual way to correct a typo: the box is where they are typing.
  it.each([
    ["found nothing", () => page([]), "No stacks match."],
    ["failed", serverError, "Something went wrong while loading stacks."]
  ])("keeps the box and its focus when a search that %s is cleared", async (_, answer, said) => {
    searchedBy({ "": page([payments]), zzz: answer() });
    renderStacks();
    await screen.findByRole("list", { name: "Stacks" });
    const box = searchBox();
    box.focus();
    searchFor("zzz");
    await screen.findByText(said);

    searchFor("");

    expect(box).toHaveFocus();
    await screen.findByRole("list", { name: "Stacks" });
    expect(box).toHaveFocus();
  });
});

// The page is left open, or an answer is slow. The clock is fake, and settle
// lets what the page asks for arrive.
describe("StacksListScreen over time", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date"] });
    vi.setSystemTime(Date.parse("2026-03-14T05:21:00Z"));
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  async function advance(ms: number) {
    await act(() => vi.advanceTimersByTimeAsync(ms));
  }
  const settle = () => advance(300);

  const withActivity = (stack: StackListItem, kind: StackActivity["kind"], at: string, applied = 0) => ({
    ...stack,
    applied_template_count: applied,
    activity: { kind, at }
  });

  /** A row's text, by its stack's name. */
  function row(name: string) {
    return screen.getByRole("link", { name }).closest("li");
  }

  // @openspec ui/stacks#a-run-ends
  it("says a run ended, and how many templates are applied now, within 30 seconds", async () => {
    routesWith({
      [STACKS]: inTurn(
        page([withActivity(payments, "running", "2026-03-14T05:20:00Z", 1)]),
        page([withActivity(payments, "ran", "2026-03-14T05:21:10Z", 2)])
      )
    });
    renderStacks();
    await settle();
    expect(row("Payments")).toHaveTextContent("1 template appliedRunning now");

    await advance(30_000);

    expect(row("Payments")).toHaveTextContent("2 templates appliedRan just now");
  });

  // @openspec ui/stacks#a-run-starts
  it("puts a stack first once a run starts on it, one that wasn't loaded too", async () => {
    const archive = buildStackListItem({ id: "stack-9", name: "Archive" });
    routesWith({ [STACKS]: inTurn(page([payments, staging], "cursor-2"), page([withActivity(archive, "running", "2026-03-14T05:21:10Z"), payments], "cursor-3")) });
    renderStacks();
    await settle();

    await advance(30_000);

    expect(listed()).toEqual(["Archive", "Payments"]);
    expect(row("Archive")).toHaveTextContent("Running now");
  });

  // @openspec ui/stacks#someone-changes-a-stack
  it("moves a stack up and says it changed once someone changes it", async () => {
    routesWith({ [STACKS]: inTurn(page([payments, staging]), page([withActivity(staging, "changed", "2026-03-14T05:21:10Z"), payments])) });
    renderStacks();
    await settle();

    await advance(30_000);

    expect(listed()).toEqual(["Staging", "Payments"]);
    expect(row("Staging")).toHaveTextContent("Changed just now");
  });

  // @openspec ui/stacks#the-list-cant-be-brought-up-to-date
  it("keeps the stacks shown when bringing them up to date fails", async () => {
    routesWith({ [STACKS]: inTurn(page([payments]), serverError()) });
    renderStacks();
    await settle();

    await advance(30_000);

    expect(listed()).toEqual(["Payments"]);
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("leaves a list that never loaded at its error, for Retry, and doesn't ask again by itself", async () => {
    const requests = routesWith({ [STACKS]: serverError() });
    renderStacks();
    await settle();

    await advance(65_000);

    expect(screen.getByRole("alert")).toBeInTheDocument();
    expect(requests.filter((request) => request.url.startsWith(STACKS))).toHaveLength(1);
  });

  // @openspec ui/stacks#still-searching
  it("keeps the last results while a new search is on its way", async () => {
    searchedBy({ "": page([payments, staging]), stag: unanswered });
    renderStacks();
    await settle();

    searchFor("stag");
    await settle();

    expect(listed()).toEqual(["Payments", "Staging"]);
    expect(screen.queryByText("No stacks match.")).not.toBeInTheDocument();
  });

  // The last answer was none, and is for other words. At 200 ms nothing has
  // been asked yet; by 300 ms it has, and isn't answered.
  // @openspec ui/stacks#still-searching
  it("doesn't say nothing matches of a search that has no answer yet, after one that found nothing", async () => {
    searchedBy({ "": page([payments]), zzz: page([]), pay: unanswered });
    renderStacks();
    await settle();
    searchFor("zzz");
    await settle();
    await settle();
    expect(screen.getByText("No stacks match.")).toBeInTheDocument();

    searchFor("pay");
    await advance(200);

    expect(screen.getByRole("status")).toHaveTextContent("Searching…");
    await advance(100);
    expect(screen.getByRole("status")).toHaveTextContent("Searching…");
    expect(screen.queryByText("No stacks match.")).not.toBeInTheDocument();
  });
});
