import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { buildRun, buildStackTemplate, buildStackView, buildTemplate } from "../test/builders";
import { inTurn, json, noContent, problem, stubFetch, stubRoutes } from "../test/fetch";
import { testQueryClient } from "../test/render";
import {
  cachedTemplateRuns,
  useAddTemplateToStackMutation,
  useApproveRunMutation,
  useAttentionQuery,
  useCreateStackMutation,
  useCredentials,
  useDeleteStackMutation,
  useDeleteTemplateMutation,
  useDiscardRunMutation,
  useSearchUsersQuery,
  useStackQuery,
  useStacksQuery,
  useSyncTemplateMutation,
  useTemplateQuery,
  useTemplateRunLogsQuery,
  useTemplateRunQuery,
  useTemplateRunsQuery,
  useTemplatesQuery,
  useUpdateStackMutation,
  useUpdateStackTemplateConfigMutation,
  useVersionQuery
} from "./queries";
import { queryKeys } from "./queryKeys";
import type { Template, TemplateRun, TemplateSyncStatus } from "./types";

const T = "t1";

function wrapperFor(queryClient: QueryClient) {
  return ({ children }: { children: ReactNode }) => <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}

function hook<R>(use: () => R, queryClient: QueryClient = testQueryClient()) {
  return { queryClient, ...renderHook(use, { wrapper: wrapperFor(queryClient) }) };
}

function syncing(status: TemplateSyncStatus, overrides: Partial<Template> = {}): Template {
  return buildTemplate({
    latest_sync: { status, source_ref: "main", error_code: "", error_summary: "", resolved_commit_sha: "", requested_at: "2026-03-14T05:00:00Z" },
    ...overrides
  });
}

const page = <T,>(items: T[], next_cursor: string | null = null) => json({ items, next_cursor });

/** stack-1 with two templates, the second with this unfinished run, or none. */
function stackWithRun(active_run: TemplateRun | null) {
  return json(buildStackView({}, [buildStackTemplate({ id: "st-1", active_run: null }), buildStackTemplate({ id: "st-2", active_run })]));
}

function isInvalidated(queryClient: QueryClient, key: readonly unknown[]) {
  return queryClient.getQueryState(key)?.isInvalidated;
}

// The library's own client reads again on every mount and focus, and tries a
// failure three times more, so what these count is the query's doing.
describe("the running version", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("is read once a page load, whoever mounts it and whenever the window is returned to", async () => {
    const requests = stubRoutes({ "/v1/version": json({ version: "v0.6.0" }) });
    const queryClient = new QueryClient();
    const first = hook(() => useVersionQuery(), queryClient);
    await act(() => vi.advanceTimersByTimeAsync(0));

    first.unmount();
    hook(() => useVersionQuery(), queryClient);
    window.dispatchEvent(new Event("visibilitychange"));
    await act(() => vi.advanceTimersByTimeAsync(60_000));

    expect(requests).toHaveLength(1);
  });

  it("is not asked for again after a failure", async () => {
    const requests = stubRoutes({ "/v1/version": problem({ type: "about:blank", title: "Not Found", status: 404 }, 404) });
    hook(() => useVersionQuery(), new QueryClient());

    await act(() => vi.advanceTimersByTimeAsync(60_000));

    expect(requests).toHaveLength(1);
  });
});

describe("polling", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date"] });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  async function advance(ms: number) {
    await act(() => vi.advanceTimersByTimeAsync(ms));
  }

  // @openspec ui/every-page#a-template-that-is-syncing
  it("follows a template's sync every 1.5s until it settles", async () => {
    const requests = stubFetch(json(syncing("syncing")), json(syncing("syncing")), json(syncing("synced")));
    hook(() => useTemplateQuery(T, "tpl-1"));
    await advance(0);

    // Reads at 0, 1.5s and 3s; the third finds the sync settled.
    await advance(10_000);

    expect(requests.length).toBe(3);
  });

  it("does not read a template with no id", async () => {
    const requests = stubFetch();
    hook(() => useTemplateQuery(T, ""));

    await advance(5000);

    expect(requests.length).toBe(0);
  });

  it("polls the template list while any template in it is syncing", async () => {
    const requests = stubFetch(page([syncing("synced"), syncing("syncing")]), page([syncing("synced"), syncing("failed")]));
    hook(() => useTemplatesQuery(T));
    await advance(0);

    await advance(10_000);

    // Read at 0 and 1.5s; the second read finds every sync settled.
    expect(requests.length).toBe(2);
  });

  // @openspec ui/every-page#a-run-under-way
  it("follows a run every 1.5s until it ends", async () => {
    const requests = stubFetch(json(buildRun({ status: "running" })), json(buildRun({ status: "completed" })));
    hook(() => useTemplateRunQuery(T, "run-1", { poll: true }));
    await advance(0);

    await advance(10_000);

    expect(requests.length).toBe(2);
  });

  it("reads a run once when told not to poll", async () => {
    const requests = stubFetch(json(buildRun({ status: "running" })));
    hook(() => useTemplateRunQuery(T, "run-1", { poll: false }));
    await advance(0);

    await advance(10_000);

    expect(requests.length).toBe(1);
  });

  it("does not poll a run that has ended", async () => {
    const requests = stubFetch(json(buildRun({ status: "completed" })));
    hook(() => useTemplateRunQuery(T, "run-1", { poll: true }));
    await advance(0);

    await advance(60_000);

    expect(requests.length).toBe(1);
  });

  // A plan can wait for days, as on the runs list (#1064); approving or
  // discarding it here puts the outcome in the cache without a read.
  it("polls a run only every 30s while its plan waits for approval", async () => {
    const requests = stubFetch(json(buildRun({ status: "waiting_approval" })), json(buildRun({ status: "waiting_approval" })));
    hook(() => useTemplateRunQuery(T, "run-1", { poll: true }));
    await advance(0);

    await advance(29_000);
    const beforeThirty = requests.length;
    await advance(1000);

    expect([beforeThirty, requests.length]).toEqual([1, 2]);
  });

  // @openspec ui/every-page#a-run-under-way
  it("follows a run every 1.5s again from the moment its plan is approved here", async () => {
    const approved = json(buildRun({ id: "run-1", status: "approved" }));
    const requests = stubRoutes({
      "/v1/tenants/t1/template-runs/run-1": inTurn(json(buildRun({ id: "run-1", status: "waiting_approval" })), approved),
      "POST /v1/tenants/t1/template-runs/run-1/approve": approved
    });
    const queryClient = testQueryClient();
    hook(() => useTemplateRunQuery(T, "run-1", { poll: true }), queryClient);
    const approve = hook(() => useApproveRunMutation(T), queryClient);
    await advance(0);

    await act(() => approve.result.current.mutateAsync("run-1"));
    await advance(3000);

    // Read on open, then at 1.5s and 3s after the approval: the 30s wait that
    // the plan put on the page is dropped, not waited out.
    expect(requests.filter((request) => request.method === "GET")).toHaveLength(3);
  });

  // @openspec ui/every-page#a-run-under-way
  // @openspec ui/stack-page#the-open-template-is-applied
  // @openspec ui/installed-template#a-plan-starts-to-wait-while-you-look
  // @openspec ui/installed-template#an-apply-ends-while-you-look
  it("polls a runs list every 1.5s while a run in it moves", async () => {
    const moving = page([buildRun({ status: "running" })]);
    const requests = stubFetch(moving, page([buildRun({ status: "running" })]), page([buildRun({ status: "running" })]));
    hook(() => useTemplateRunsQuery(T, "st-1"));
    await advance(0);

    await advance(3000);

    expect(requests.length).toBe(3);
  });

  // @openspec ui/every-page#a-run-someone-else-starts
  it("polls a settled runs list only every 30s", async () => {
    const requests = stubFetch(page([buildRun({ status: "completed" })]), page([buildRun({ status: "completed" })]));
    hook(() => useTemplateRunsQuery(T, "st-1"));
    await advance(0);

    await advance(29_000);
    const beforeThirty = requests.length;
    await advance(1000);

    expect([beforeThirty, requests.length]).toEqual([1, 2]);
  });

  it("stops polling a runs list whose first load failed, so it doesn't swing between loading and failed", async () => {
    const requests = stubFetch(problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500));
    hook(() => useTemplateRunsQuery(T, "st-1"));
    await advance(0);

    await advance(60_000);

    expect(requests.length).toBe(1);
  });

  it("polls a stack every 1.5s while a run on any of its templates moves", async () => {
    const requests = stubRoutes({ "/v1/tenants/t1/stacks/stack-1": stackWithRun(buildRun({ status: "running" })) });
    hook(() => useStackQuery(T, "stack-1"));
    await advance(0);

    await advance(3000);

    expect(requests.length).toBe(3);
  });

  // A plan can wait for days, and a run someone else starts is seen by then.
  it.each([
    ["nothing runs", null],
    ["a plan waits for approval", buildRun({ status: "waiting_approval" })]
  ])("polls a stack only every 30s while %s on it", async (_, run) => {
    const requests = stubRoutes({ "/v1/tenants/t1/stacks/stack-1": stackWithRun(run) });
    hook(() => useStackQuery(T, "stack-1"));
    await advance(0);

    await advance(29_000);
    const beforeThirty = requests.length;
    await advance(1000);

    expect([beforeThirty, requests.length]).toEqual([1, 2]);
  });

  it("stops polling a stack whose first load failed, so its page doesn't swing between loading and failed", async () => {
    const requests = stubFetch(problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500));
    hook(() => useStackQuery(T, "stack-1"));
    await advance(0);

    await advance(60_000);

    expect(requests.length).toBe(1);
  });

  /** A stack whose run is as first, then as then, while what needs attention
      answers the second time only when let to. */
  async function asAttentionIsHeld(first: TemplateRun, then: TemplateRun | null) {
    let letGo = () => {};
    const held = new Promise<Response>((resolve) => {
      letGo = () => resolve(page([]));
    });
    let moved = false;
    stubRoutes({
      "/v1/tenants/t1/stacks/stack-1": () => stackWithRun(moved ? then : first),
      "/v1/tenants/t1/attention": () => (moved ? held : page([]))
    });
    const { result } = hook(() => {
      useAttentionQuery(T);
      return useStackQuery(T, "stack-1").data?.templates[1].active_run?.status;
    });
    await advance(0);

    moved = true;
    // Past the poll at 1.5s, so that its answer has been drawn.
    await advance(1501);
    return { result, letGo };
  }

  // The stack can't say that a run failed, only that none is going.
  it("gives a stack whose run ended only once what needs attention is read again", async () => {
    const { result, letGo } = await asAttentionIsHeld(buildRun({ status: "running" }), null);
    const whileHeld = result.current;
    letGo();
    await advance(1);

    expect([whileHeld, result.current]).toEqual(["running", undefined]);
  });

  it("gives a stack whose run only moved on without waiting for what needs attention", async () => {
    const { result } = await asAttentionIsHeld(buildRun({ status: "queued" }), buildRun({ status: "running" }));

    expect(result.current).toBe("running");
  });

  it("polls attention every 30s", async () => {
    const requests = stubFetch(page([]), page([]), page([]));
    hook(() => useAttentionQuery(T));
    await advance(0);

    await advance(60_000);

    expect(requests.length).toBe(3);
  });
});

describe("paged lists", () => {
  it("gives the stacks list's loaded pages as one list", async () => {
    stubFetch(page([{ id: "s1" }], "c1"), page([{ id: "s2" }]));
    const { result } = hook(() => useStacksQuery(T));
    await waitFor(() => expect(result.current.data).toBeDefined());

    await act(() => result.current.fetchNextPage());

    await waitFor(() => expect(result.current.data?.map((stack) => stack.id)).toEqual(["s1", "s2"]));
  });

  it("asks for the next page by its cursor", async () => {
    const requests = stubFetch(page([{ id: "s1" }], "c1"), page([{ id: "s2" }]));
    const { result } = hook(() => useStacksQuery(T, "pay"));
    await waitFor(() => expect(result.current.data).toBeDefined());

    await act(() => result.current.fetchNextPage());

    expect(requests[1].url).toBe("/v1/tenants/t1/stacks?q=pay&limit=20&cursor=c1");
  });

  it("reads the runs in the cache at click time", async () => {
    stubFetch(page([buildRun({ id: "r2" })], "c1"));
    const { queryClient, result } = hook(() => useTemplateRunsQuery(T, "st-1"));
    await waitFor(() => expect(result.current.data).toBeDefined());

    expect(cachedTemplateRuns(queryClient, T, "st-1")?.map((run) => run.id)).toEqual(["r2"]);
  });
});

describe("placeholders", () => {
  it("keeps a run's log list on screen while it reloads for that run's next step", async () => {
    stubFetch(page([{ name: "plan-1" }]), () => new Promise<Response>(() => {}));
    const { result, rerender } = renderHook(({ tag }) => useTemplateRunLogsQuery(T, "run-1", tag), {
      wrapper: wrapperFor(testQueryClient()),
      initialProps: { tag: "running:planning" }
    });
    await waitFor(() => expect(result.current.data).toBeDefined());

    rerender({ tag: "running:saving_plan" });

    expect(result.current.data).toEqual([{ name: "plan-1" }]);
  });

  it("drops the log list when another run's is loading", async () => {
    stubFetch(page([{ name: "plan-1" }]), () => new Promise<Response>(() => {}));
    const { result, rerender } = renderHook(({ runID }) => useTemplateRunLogsQuery(T, runID, "running:planning"), {
      wrapper: wrapperFor(testQueryClient()),
      initialProps: { runID: "run-1" }
    });
    await waitFor(() => expect(result.current.data).toBeDefined());

    rerender({ runID: "run-2" });

    expect(result.current.data).toBeUndefined();
  });

  it("keeps the people found while a narrower search loads", async () => {
    stubFetch(page([{ sub: "u1" }]), () => new Promise<Response>(() => {}));
    const { result, rerender } = renderHook(({ q }) => useSearchUsersQuery(T, "stack-1", q), {
      wrapper: wrapperFor(testQueryClient()),
      initialProps: { q: "ad" }
    });
    await waitFor(() => expect(result.current.data).toBeDefined());

    rerender({ q: "ada" });

    expect(result.current.data).toEqual([{ sub: "u1" }]);
  });

  it("drops the people found when the search changes to something else", async () => {
    stubFetch(page([{ sub: "u1" }]), () => new Promise<Response>(() => {}));
    const { result, rerender } = renderHook(({ q }) => useSearchUsersQuery(T, "stack-1", q), {
      wrapper: wrapperFor(testQueryClient()),
      initialProps: { q: "ada" }
    });
    await waitFor(() => expect(result.current.data).toBeDefined());

    rerender({ q: "bob" });

    expect(result.current.data).toBeUndefined();
  });

  it("does not search for fewer than two characters", () => {
    const requests = stubFetch();

    hook(() => useSearchUsersQuery(T, "stack-1", "a"));

    expect(requests.length).toBe(0);
  });
});

describe("mutations", () => {
  it("put the template a sync answers with into its own read and the list", async () => {
    stubFetch(json(syncing("syncing", { id: "tpl-1" })));
    const queryClient = testQueryClient();
    queryClient.setQueryData(queryKeys.templates(T), [syncing("synced", { id: "tpl-1" }), syncing("synced", { id: "tpl-2" })]);
    const { result } = hook(() => useSyncTemplateMutation(T), queryClient);

    await act(() => result.current.mutateAsync("tpl-1"));

    const statuses = (queryClient.getQueryData<Template[]>(queryKeys.templates(T)) ?? []).map((t) => t.latest_sync?.status);
    expect([queryClient.getQueryData<Template>(queryKeys.template(T, "tpl-1"))?.latest_sync?.status, statuses]).toEqual(["syncing", ["syncing", "synced"]]);
  });

  it("drop a deleted template's own reads and refresh the list", async () => {
    stubFetch(noContent());
    const queryClient = testQueryClient();
    queryClient.setQueryData(queryKeys.templates(T), []);
    queryClient.setQueryData(queryKeys.template(T, "tpl-1"), buildTemplate());
    queryClient.setQueryData(queryKeys.templateRevisions(T, "tpl-1"), []);
    const { result } = hook(() => useDeleteTemplateMutation(T), queryClient);

    await act(() => result.current.mutateAsync("tpl-1"));

    expect([
      queryClient.getQueryState(queryKeys.template(T, "tpl-1")),
      queryClient.getQueryState(queryKeys.templateRevisions(T, "tpl-1")),
      isInvalidated(queryClient, queryKeys.templates(T))
    ]).toEqual([undefined, undefined, true]);
  });

  it("drop the stacks list and what needs attention once a stack is deleted", async () => {
    stubFetch(noContent());
    const queryClient = testQueryClient();
    queryClient.setQueryData(queryKeys.stackList(T, "pay"), { pages: [], pageParams: [] });
    queryClient.setQueryData(queryKeys.attention(T), []);
    const { result } = hook(() => useDeleteStackMutation(T), queryClient);

    await act(() => result.current.mutateAsync("stack-1"));

    expect([queryClient.getQueryState(queryKeys.stackList(T, "pay")), queryClient.getQueryState(queryKeys.attention(T))]).toEqual([undefined, undefined]);
  });

  it("read a deleted stack again, for whoever is still on its page", async () => {
    stubFetch(noContent());
    const queryClient = testQueryClient();
    queryClient.setQueryData(queryKeys.stack(T, "stack-1"), buildStackView());
    const { result } = hook(() => useDeleteStackMutation(T), queryClient);

    await act(() => result.current.mutateAsync("stack-1"));

    expect(isInvalidated(queryClient, queryKeys.stack(T, "stack-1"))).toBe(true);
  });

  // The stacks page the person goes back to must not show the old name first.
  it("drop the stacks lists that aren't on the page once a stack is changed", async () => {
    stubFetch(json({ ...buildStackView().stack, name: "Billing" }));
    const queryClient = testQueryClient();
    queryClient.setQueryData(queryKeys.stackList(T, "pay"), { pages: [], pageParams: [] });
    const { result } = hook(() => useUpdateStackMutation(T, "stack-1"), queryClient);

    await act(() => result.current.mutateAsync({ name: "Billing" }));

    expect(queryClient.getQueryState(queryKeys.stackList(T, "pay"))).toBeUndefined();
  });

  it.each([
    ["changed", () => json({ ...buildStackView().stack, name: "Billing" })],
    ["refused a change", () => problem({ type: "about:blank", title: "Not Found", status: 404 }, 404)]
  ])("read a stack and what needs attention again once it is %s", async (_, answer) => {
    stubFetch(answer());
    const queryClient = testQueryClient();
    queryClient.setQueryData(queryKeys.stack(T, "stack-1"), buildStackView());
    queryClient.setQueryData(queryKeys.attention(T), []);
    const { result } = hook(() => useUpdateStackMutation(T, "stack-1"), queryClient);

    await act(() => result.current.mutateAsync({ name: "Billing" }).catch(() => {}));

    expect([isInvalidated(queryClient, queryKeys.stack(T, "stack-1")), isInvalidated(queryClient, queryKeys.attention(T))]).toEqual([true, true]);
  });

  it("refresh every page of the stacks list after creating a stack", async () => {
    stubFetch(json({ id: "s9" }, { status: 201 }));
    const queryClient = testQueryClient();
    queryClient.setQueryData(queryKeys.stackList(T, "pay"), { pages: [], pageParams: [] });
    const { result } = hook(() => useCreateStackMutation(T), queryClient);

    await act(() => result.current.mutateAsync({ name: "Payments", slug: "payments", tags: {} }));

    expect(isInvalidated(queryClient, queryKeys.stackList(T, "pay"))).toBe(true);
  });

  // The new template's panel waits for the stack to have it, so the add
  // need not hold the person on the form while the stack reloads (#296).
  it("resolve adding a template once the server has it, reading the stack again without waiting", async () => {
    // The stack's first read, the add, then the reload, held open.
    const requests = stubFetch(json(buildStackView()), json({ id: "st-9" }, { status: 201 }), () => new Promise<Response>(() => {}));
    const queryClient = testQueryClient();
    const stack = hook(() => useStackQuery(T, "stack-1"), queryClient);
    await waitFor(() => expect(stack.result.current.data).toBeDefined());
    const { result } = hook(() => useAddTemplateToStackMutation(T, "stack-1"), queryClient);

    await act(() => result.current.mutateAsync({ template_revision_id: "rev-1", config: {} }));

    expect(requests.map((request) => `${request.method} ${request.url}`)).toEqual([
      "GET /v1/tenants/t1/stacks/stack-1",
      "POST /v1/tenants/t1/stacks/stack-1/templates",
      "GET /v1/tenants/t1/stacks/stack-1"
    ]);
  });

  it("refresh the stack after a config update", async () => {
    stubFetch(json({}));
    const queryClient = testQueryClient();
    queryClient.setQueryData(queryKeys.stack(T, "stack-1"), buildStackView());
    const { result } = hook(() => useUpdateStackTemplateConfigMutation(T, "stack-1"), queryClient);

    await act(() => result.current.mutateAsync({ stackTemplateID: "st-1", body: { config: {} } }));

    expect(isInvalidated(queryClient, queryKeys.stack(T, "stack-1"))).toBe(true);
  });

  it("put the approved run on screen and refresh attention and the template's runs", async () => {
    const approved = buildRun({ id: "run-1", stack_template_id: "st-1", status: "approved" });
    stubFetch(json(approved));
    const queryClient = testQueryClient();
    queryClient.setQueryData(queryKeys.attention(T), []);
    queryClient.setQueryData(queryKeys.templateRuns(T, "st-1"), { pages: [], pageParams: [] });
    const { result } = hook(() => useApproveRunMutation(T), queryClient);

    await act(() => result.current.mutateAsync("run-1"));

    expect([
      queryClient.getQueryData(queryKeys.templateRun(T, "run-1")),
      isInvalidated(queryClient, queryKeys.attention(T)),
      isInvalidated(queryClient, queryKeys.templateRuns(T, "st-1"))
    ]).toEqual([approved, true, true]);
  });

  it("refresh the discarded run, attention, and the runs of the template it belongs to", async () => {
    stubFetch(noContent());
    const queryClient = testQueryClient();
    queryClient.setQueryData(queryKeys.templateRun(T, "run-1"), buildRun({ id: "run-1", stack_template_id: "st-7" }));
    queryClient.setQueryData(queryKeys.attention(T), []);
    queryClient.setQueryData(queryKeys.templateRuns(T, "st-7"), { pages: [], pageParams: [] });
    const { result } = hook(() => useDiscardRunMutation(T), queryClient);

    await act(() => result.current.mutateAsync({ runID: "run-1", body: { reason: "" } }));

    expect([
      isInvalidated(queryClient, queryKeys.templateRun(T, "run-1")),
      isInvalidated(queryClient, queryKeys.attention(T)),
      isInvalidated(queryClient, queryKeys.templateRuns(T, "st-7"))
    ]).toEqual([true, true, true]);
  });

  it("refresh an owner's credentials after one is stored", async () => {
    // The list's first read, the store, then the list's reload.
    const requests = stubFetch(page([]), json({ id: "c1" }, { status: 201 }), page([{ id: "c1" }]));
    const owner = { scope: "stacks", id: "stack-1" } as const;
    const { result } = hook(() => useCredentials(T, owner));
    await waitFor(() => expect(result.current.list.data).toBeDefined());

    await act(() => result.current.create.mutateAsync({ name: "AWS_REGION", value: "eu-west-1", sensitive: false }));

    await waitFor(() => expect(result.current.list.data).toEqual([{ id: "c1" }]));
    expect(requests.map((r) => r.method)).toEqual(["GET", "POST", "GET"]);
  });
});
