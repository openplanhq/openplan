import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { InfiniteData, QueryClient } from "@tanstack/react-query";
import * as client from "./client";
import { classifyQueryError } from "./problems";
import { queryKeys } from "./queryKeys";
import { isMovingRun, isSyncSettled, isTerminalRunStatus } from "./polling";
import type { AWSConnection, CredentialOwner, CredentialRequest, ListPage, StartAWSConnectionRequest, PlanChangesState, StackListItem, StackTemplate, StackView, Template, TemplateRun } from "./types";

// What getNextPageParam gives back: the next page's cursor, or undefined on
// the last page, which is how TanStack Query knows there is no next page.
function nextCursor<T>(page: ListPage<T>): string | undefined {
  return page.next_cursor ?? undefined;
}

/**
 * Which openplan is running, read once a page load: a new api comes with a new
 * page. A failure isn't tried again, since nobody is waiting on the answer and
 * an api too old to have one never will.
 */
export function useVersionQuery() {
  return useQuery({ queryKey: queryKeys.version, queryFn: client.getVersion, staleTime: Infinity, retry: false });
}

const STACKS_PAGE_SIZE = 20;
const STACKS_POLL_INTERVAL_MS = 30_000;

/**
 * The stacks the caller can view, a page at a time: those that are running,
 * then the last active first. q searches on the server, so a stack beyond the
 * loaded pages is still found. Each q is its own list; the previous one stays
 * on screen while the next loads.
 *
 * Runs and other people move the stacks, with nothing here to invalidate the
 * list, so it is polled, every page of it that is loaded. One that never
 * loaded isn't: polling would swing it between its error and loading, and it
 * has a Retry.
 */
export function useStacksQuery(tenantID: string, q = "") {
  return useInfiniteQuery({
    queryKey: queryKeys.stackList(tenantID, q),
    queryFn: ({ pageParam }) => client.listStacks(tenantID, { cursor: pageParam, limit: STACKS_PAGE_SIZE, q }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: nextCursor,
    select: stackItems,
    placeholderData: keepPreviousData,
    refetchInterval: (query) => (query.state.data === undefined ? false : STACKS_POLL_INTERVAL_MS)
  });
}

/**
 * Whether there is any stack at all for the caller, which a search that finds
 * nothing can't say. One is enough to know, so one is all it asks for.
 */
export function useAnyStackQuery(tenantID: string, enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.anyStack(tenantID),
    queryFn: async () => (await client.listStacks(tenantID, { limit: 1 })).items.length > 0,
    enabled,
    refetchInterval: (query) => (query.state.data === undefined ? false : STACKS_POLL_INTERVAL_MS)
  });
}

// A stack that stops running between two pages is on both of them. It is
// listed where it came first.
function stackItems(data: InfiniteData<ListPage<StackListItem>, string | undefined>): StackListItem[] {
  const listed = new Set<string>();
  return pageItems(data).filter((stack) => !listed.has(stack.id) && listed.add(stack.id));
}

// A plan reaches waiting_approval, or a destroy fails or resumes, in the
// executor, with nothing here to invalidate the list, so it is polled; slowly,
// since it looks across every stack.
const ATTENTION_POLL_INTERVAL_MS = 30_000;

export function useAttentionQuery(tenantID: string) {
  return useQuery({
    queryKey: queryKeys.attention(tenantID),
    queryFn: () => client.listAttention(tenantID),
    refetchInterval: ATTENTION_POLL_INTERVAL_MS
  });
}

/** Every template, polled while any of them is syncing. */
export function useTemplatesQuery(tenantID: string) {
  return useQuery({
    queryKey: queryKeys.templates(tenantID),
    queryFn: () => client.listTemplates(tenantID),
    refetchInterval: (query: { state: { data?: Template[] } }) => templatesRefetchInterval(query.state.data)
  });
}

/**
 * One template, polled while its latest sync is syncing. Disabled for an
 * empty id, so a screen enables it once there is a sync to follow.
 */
export function useTemplateQuery(tenantID: string, templateID: string) {
  return useQuery({
    queryKey: queryKeys.template(tenantID, templateID),
    queryFn: () => client.getTemplate(tenantID, templateID),
    enabled: templateID !== "",
    refetchInterval: (query: { state: { data?: Template } }) => templateRefetchInterval(query.state.data)
  });
}

/** Every revision of one template, newest first. */
export function useTemplateRevisionsQuery(tenantID: string, templateID: string) {
  return useQuery({
    queryKey: queryKeys.templateRevisions(tenantID, templateID),
    queryFn: () => client.listTemplateRevisions(tenantID, templateID),
    enabled: templateID !== ""
  });
}

/**
 * One stack with its templates, kept up to date while it is on screen: quickly
 * while a run on any of them moves, and slowly otherwise, for a run that
 * someone else starts. Like a runs list, one that never loaded isn't polled.
 */
export function useStackQuery(tenantID: string, stackID: string) {
  const queryClient = useQueryClient();
  const queryKey = queryKeys.stack(tenantID, stackID);
  return useQuery({
    queryKey,
    queryFn: async () => {
      const before = queryClient.getQueryData<StackView>(queryKey);
      const stack = await client.getStack(tenantID, stackID);
      if (before) {
        await followRuns(queryClient, tenantID, before, stack);
      }
      return stack;
    },
    enabled: stackID !== "",
    refetchInterval: (query) => stackRefetchInterval(query.state.data)
  });
}

// Where the stack shows that a run started, moved or ended, what else the page
// says about it is read again, so the two don't contradict each other: the
// template's runs, and what needs attention.
//
// A run that is gone holds the stack back until what needs attention is there.
// The stack can't say that the run failed, only that none is going, so without
// it a first apply that failed would read as never applied for a moment.
async function followRuns(queryClient: QueryClient, tenantID: string, before: StackView, after: StackView): Promise<void> {
  const runsBefore = new Map(before.templates.map(({ id, active_run }) => [id, active_run]));
  const moved = after.templates.filter(({ id, active_run }) => {
    const was = runsBefore.get(id);
    return was?.id !== active_run?.id || was?.status !== active_run?.status;
  });
  if (moved.length === 0) {
    return;
  }
  for (const { id } of moved) {
    void queryClient.invalidateQueries({ queryKey: queryKeys.templateRuns(tenantID, id) });
  }
  const attention = queryClient.refetchQueries({ queryKey: queryKeys.attention(tenantID) });
  if (moved.some(({ active_run }) => !active_run)) {
    await attention;
  }
}

function stackRefetchInterval(stack: StackView | undefined): number | false {
  if (stack === undefined) {
    return false;
  }
  return stack.templates.some(({ active_run }) => active_run && isMovingRun(active_run)) ? POLL_INTERVAL_MS : SETTLED_RUNS_POLL_INTERVAL_MS;
}

/**
 * One owner's credentials, with values only for those that are not sensitive,
 * and the two mutations that change them; each refreshes the list.
 */
export function useCredentials(tenantID: string, owner: CredentialOwner) {
  const queryClient = useQueryClient();
  const queryKey = queryKeys.credentials(tenantID, owner.scope, owner.id);
  const onSuccess = () => queryClient.invalidateQueries({ queryKey });
  return {
    list: useQuery({ queryKey, queryFn: () => client.listCredentials(tenantID, owner), enabled: owner.id !== "" }),
    create: useMutation({ mutationFn: (body: CredentialRequest) => client.createCredential(tenantID, owner, body), onSuccess }),
    remove: useMutation({ mutationFn: (credentialID: string) => client.deleteCredential(tenantID, owner, credentialID), onSuccess })
  };
}

// How often a waiting connection is read again: someone else may confirm or
// cancel it, often from the AWS tab, and the page should follow.
const AWS_CONNECTION_POLL_MS = 5000;

/**
 * One owner's AWS connection: null when it has none. Read again when the
 * window gets focus back (coming back from the AWS tab), and every few
 * seconds while it waits, so someone else's confirmation shows without a
 * reload.
 */
export function useAwsConnectionQuery(tenantID: string, owner: CredentialOwner) {
  return useQuery({
    queryKey: queryKeys.awsConnection(tenantID, owner.scope, owner.id),
    queryFn: () => client.getAWSConnection(tenantID, owner),
    enabled: owner.id !== "",
    refetchOnWindowFocus: true,
    refetchInterval: (query: { state: { data?: AWSConnection | null } }) => (query.state.data?.status === "waiting" ? AWS_CONNECTION_POLL_MS : false)
  });
}

/**
 * Every template's credentials in one stack, for its Cloud credentials page:
 * one request rather than one a template (#854). Only who manages the
 * stack's credentials may read them, so an empty stackID, for anyone else,
 * reads nothing. A template's own page writes them under its own key; this
 * list is read again as the stack's page mounts, as every query is.
 */
export function useStackTemplateCredentialsQuery(tenantID: string, stackID: string) {
  return useQuery({
    queryKey: queryKeys.stackTemplateCredentials(tenantID, stackID),
    queryFn: () => client.listStackTemplateCredentials(tenantID, stackID),
    enabled: stackID !== ""
  });
}

/**
 * Every template's own AWS connection in one stack, for its Cloud
 * credentials page: one request rather than one a template (#854). Read
 * again when the window gets focus back, as one connection is, but never
 * polled: a template's own connection is started and waited on from its own
 * page, which polls it there.
 */
export function useStackTemplateAwsConnectionsQuery(tenantID: string, stackID: string) {
  return useQuery({
    queryKey: queryKeys.stackTemplateAwsConnections(tenantID, stackID),
    queryFn: () => client.listStackTemplateAWSConnections(tenantID, stackID),
    enabled: stackID !== "",
    refetchOnWindowFocus: true
  });
}

/**
 * Whether openplan knows account holds its identity provider, asked by a
 * Connect AWS form in owner: read once the account is 12 digits.
 */
export function useAwsIdentityProviderQuery(tenantID: string, owner: CredentialOwner, account: string) {
  return useQuery({
    queryKey: queryKeys.awsIdentityProvider(tenantID, account),
    queryFn: () => client.getAWSIdentityProvider(tenantID, owner, account),
    enabled: /^\d{12}$/.test(account)
  });
}

/**
 * The writes that change one owner's AWS connection. Each answers
 * with the connection as it now is, so the answer replaces it in place; a
 * refused one reads it again, since a refusal (someone connected or
 * cancelled it meanwhile) can mean it moved. Apart from the read, so a view
 * that only writes doesn't read the connection again as it mounts.
 */
export function useAwsConnectionWrites(tenantID: string, owner: CredentialOwner) {
  const queryClient = useQueryClient();
  const queryKey = queryKeys.awsConnection(tenantID, owner.scope, owner.id);
  // A read still on its way began before this answer, so it is dropped
  // rather than let it put back what the write just changed.
  const answered = async (connection: AWSConnection | null) => {
    await queryClient.cancelQueries({ queryKey });
    queryClient.setQueryData(queryKey, connection);
  };
  const onError = () => queryClient.invalidateQueries({ queryKey });
  return {
    start: useMutation({ mutationFn: (body: StartAWSConnectionRequest) => client.startAWSConnection(tenantID, owner, body), onSuccess: answered, onError }),
    confirm: useMutation({ mutationFn: () => client.confirmAWSConnection(tenantID, owner), onSuccess: answered, onError }),
    disconnect: useMutation({ mutationFn: () => client.disconnectAWS(tenantID, owner), onSuccess: () => answered(null), onError }),
    cancel: useMutation({ mutationFn: () => client.cancelAWSConnection(tenantID, owner), onSuccess: () => answered(null), onError })
  };
}

export function useTemplateRevisionVariablesQuery(tenantID: string, templateRevisionID: string) {
  return useQuery({
    queryKey: queryKeys.templateRevisionVariables(tenantID, templateRevisionID),
    queryFn: () => client.getTemplateRevisionVariables(tenantID, templateRevisionID),
    enabled: templateRevisionID !== "",
    placeholderData: keepPreviousData
  });
}

const POLL_INTERVAL_MS = 1500;

// Once a run has settled, or every run in a list or on a stack has, nothing on
// screen can move. Runs this page starts invalidate the list themselves, and a
// plan approved or discarded here reaches the cache on its own, so the slow
// poll only has to catch what another tab or someone else did.
const SETTLED_RUNS_POLL_INTERVAL_MS = 30_000;

// A template with no sync, or one not yet read, has nothing to follow.
function templateRefetchInterval(template: Template | undefined): number | false {
  const status = template?.latest_sync?.status;
  return status && !isSyncSettled(status) ? POLL_INTERVAL_MS : false;
}

// The list carries every template's latest sync, so a sync started anywhere,
// or before a reload, is followed to its outcome without a Sync press here.
function templatesRefetchInterval(templates: Template[] | undefined): number | false {
  return templates?.some((template) => templateRefetchInterval(template) !== false) ? POLL_INTERVAL_MS : false;
}

// A run's own page follows the run while it moves, polls it slowly while its
// plan waits for approval, which can be days, and stops once it is over. Until
// the run is first read it polls fast, as it always has.
function runRefetchInterval(run: TemplateRun | undefined, poll: boolean): number | false {
  if (!poll || (run && isTerminalRunStatus(run.status))) {
    return false;
  }
  return !run || isMovingRun(run) ? POLL_INTERVAL_MS : SETTLED_RUNS_POLL_INTERVAL_MS;
}

export function useTemplateRunQuery(tenantID: string, runID: string, options: { poll: boolean }) {
  return useQuery({
    queryKey: queryKeys.templateRun(tenantID, runID),
    queryFn: () => client.getTemplateRun(tenantID, runID),
    enabled: runID !== "",
    refetchInterval: (query: { state: { data?: TemplateRun } }) => runRefetchInterval(query.state.data, options.poll)
  });
}

// A runs list polls fast while a run in it is moving, and slowly once all of
// them have settled. It stops while its first load is failing: a poll starts a
// fresh fetch, and a fresh fetch of a query with no data puts it back to
// pending, so a list that cannot load would swing between "loading" and
// "failed" for as long as the page is open. Once it has loaded, a failed poll
// keeps polling under the runs already on screen.
function runsRefetchInterval(state: { data?: TemplateRun[]; fetchFailureCount: number }): number | false {
  // (state.data is every run loaded so far, across the pages read.)
  if (state.data === undefined) {
    return state.fetchFailureCount > 0 ? false : POLL_INTERVAL_MS;
  }
  return state.data.some(isMovingRun) ? POLL_INTERVAL_MS : SETTLED_RUNS_POLL_INTERVAL_MS;
}

type RunPages = InfiniteData<ListPage<TemplateRun>, string | undefined>;

// A paged list's loaded items, every page in order.
function pageItems<T>(data: InfiniteData<ListPage<T>, string | undefined>): T[] {
  return data.pages.flatMap((page) => page.items);
}

function runsOf(data: RunPages | undefined): TemplateRun[] | undefined {
  return data && pageItems(data);
}

/**
 * A template's runs, newest first: the first page, and older pages as the
 * history asks for them. Every reader shares the one list. Lock state,
 * notices and refresh need only the first page: at most one run is in flight
 * per template, and it is always the newest.
 *
 * A poll refetches each loaded page in turn from the first, so a run started
 * since shifts the pages rather than leaving a gap between them.
 */
export function useTemplateRunsQuery(tenantID: string, stackTemplateID: string) {
  return useInfiniteQuery({
    queryKey: queryKeys.templateRuns(tenantID, stackTemplateID),
    queryFn: ({ pageParam }) => client.listTemplateRuns(tenantID, stackTemplateID, { cursor: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: nextCursor,
    select: runsOf,
    enabled: stackTemplateID !== "",
    refetchInterval: (query) => runsRefetchInterval({ data: runsOf(query.state.data), fetchFailureCount: query.state.fetchFailureCount })
  });
}

/** The runs in the cache right now, for a check made at click time. */
export function cachedTemplateRuns(queryClient: QueryClient, tenantID: string, stackTemplateID: string): TemplateRun[] | undefined {
  return runsOf(queryClient.getQueryData<RunPages>(queryKeys.templateRuns(tenantID, stackTemplateID)));
}

/**
 * One run by its number, for a run's page when the loaded runs don't hold it.
 * Only its id is used from here on: a number names one run for good, so this
 * is read once, and the run itself is followed by id.
 */
export function useTemplateRunByNumberQuery(tenantID: string, stackTemplateID: string, runNumber: string, options: { enabled: boolean }) {
  return useQuery({
    queryKey: queryKeys.templateRunByNumber(tenantID, stackTemplateID, runNumber),
    queryFn: () => client.getTemplateRunByNumber(tenantID, stackTemplateID, runNumber),
    enabled: options.enabled && stackTemplateID !== "" && runNumber !== "",
    staleTime: Infinity
  });
}

// A run's log list refetches whenever the run moves. The previous list stays
// on screen while it does, but only for the same run: another run's phases
// would be requested under this run's id.
/**
 * Every resource change a run's plan lists, read once its list exists. The
 * whole list, because the view filters and counts the changes, which a
 * partial list would get wrong.
 */
export function useTemplateRunChangesQuery(tenantID: string, runID: string, state: PlanChangesState | "") {
  return useQuery({
    queryKey: queryKeys.templateRunChanges(tenantID, runID, state),
    queryFn: () => client.listTemplateRunChanges(tenantID, runID),
    enabled: runID !== "" && (state === "complete" || state === "truncated"),
    staleTime: Infinity
  });
}

export function useTemplateRunLogsQuery(tenantID: string, runID: string, statusTag: string) {
  return useQuery({
    queryKey: queryKeys.templateRunLogs(tenantID, runID, statusTag),
    queryFn: () => client.listTemplateRunLogs(tenantID, runID),
    enabled: runID !== "",
    placeholderData: (previous, previousQuery) => (previousQuery?.queryKey[2] === runID ? previous : undefined)
  });
}

// A command's log is uploaded once: RunTerraform never retries, and the
// workflow saves each command's spool exactly once. So a log's body never
// changes under its name, and is fetched once; keying it on uploaded_at would
// only fetch it twice when the stream ends complete before the list says so.
// Only a complete log has a body: the API refuses one for a log that is live
// or lost, so only the component for a complete log calls this.
export function useTemplateRunLogQuery(tenantID: string, runID: string, name: string) {
  return useQuery({
    queryKey: queryKeys.templateRunLog(tenantID, runID, name),
    queryFn: () => client.getTemplateRunLog(tenantID, runID, name),
    enabled: runID !== "" && name !== "",
    staleTime: Infinity,
    placeholderData: keepPreviousData
  });
}

// Register, Sync and Change ref answer with the template, its latest_sync the
// sync they queued. It replaces itself in its own read, so useTemplateQuery
// starts from that sync rather than an older read, and in the list, so the
// list polls while the sync runs and its row learns how it ended. A template
// just registered is not in the list yet: the register panel refetches it.
function cacheTemplate(queryClient: QueryClient, tenantID: string, template: Template) {
  queryClient.setQueryData(queryKeys.template(tenantID, template.id), template);
  queryClient.setQueryData<Template[]>(queryKeys.templates(tenantID), (templates) =>
    templates?.map((candidate) => (candidate.id === template.id ? template : candidate))
  );
}

export function useRegisterTemplateMutation(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: Parameters<typeof client.registerTemplate>[1]) => client.registerTemplate(tenantID, body),
    onSuccess: (template) => cacheTemplate(queryClient, tenantID, template)
  });
}

export function useSyncTemplateMutation(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (templateID: string) => client.syncTemplate(tenantID, templateID),
    onSuccess: (template) => cacheTemplate(queryClient, tenantID, template)
  });
}

export function useChangeTemplateRefMutation(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ templateID, sourceRef }: { templateID: string; sourceRef: string }) => client.changeTemplateRef(tenantID, templateID, sourceRef),
    onSuccess: (template) => cacheTemplate(queryClient, tenantID, template)
  });
}

// A deleted template leaves the list; its own reads are dropped rather than
// refetched into a 404.
export function useDeleteTemplateMutation(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (templateID: string) => client.deleteTemplate(tenantID, templateID),
    onSuccess: (_, templateID) => {
      queryClient.removeQueries({ queryKey: queryKeys.template(tenantID, templateID) });
      queryClient.removeQueries({ queryKey: queryKeys.templateRevisions(tenantID, templateID) });
      return queryClient.invalidateQueries({ queryKey: queryKeys.templates(tenantID), exact: true });
    }
  });
}

export function useCreateStackMutation(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: Parameters<typeof client.createStack>[1]) => client.createStack(tenantID, body),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.stacks(tenantID) });
    }
  });
}

// The answer is the stack as it is now, so its pages show it at once. The lists
// of stacks are dropped, as after a delete, so the stacks page the person goes
// back to never shows the old name first. All of it is read again, refused or
// not: a refusal may be news of what someone else did to the stack.
export function useUpdateStackMutation(tenantID: string, stackID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (changes: Parameters<typeof client.updateStack>[2]) => client.updateStack(tenantID, stackID, changes),
    onSuccess: (stack) => {
      queryClient.setQueryData<StackView>(queryKeys.stack(tenantID, stackID), (view) => view && { ...view, stack });
      queryClient.removeQueries({ queryKey: queryKeys.stacks(tenantID), type: "inactive" });
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.stack(tenantID, stackID) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.stacks(tenantID) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.attention(tenantID) });
    }
  });
}

// A deleted stack leaves the lists. Both are dropped, not read again here, so
// the stacks page the person lands on next never shows it for a moment first.
// Its own read is asked for again instead: whoever is still on one of its pages
// is told it isn't there. So is /v1/me, since it may have been the only stack
// that let them read templates.
//
// It resolves to whether this deleted the stack. A 404 is false, not a failure:
// the stack isn't there for the person either way, but the server says the same
// of one deleted already and of one their access to ended.
export function useDeleteStackMutation(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (stackID: string) => {
      try {
        await client.deleteStack(tenantID, stackID);
        return true;
      } catch (error) {
        if (classifyQueryError(error) === 404) {
          return false;
        }
        throw error;
      }
    },
    onSuccess: (_, stackID) => {
      queryClient.removeQueries({ queryKey: queryKeys.stacks(tenantID) });
      queryClient.removeQueries({ queryKey: queryKeys.attention(tenantID) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.stack(tenantID, stackID) });
      void queryClient.invalidateQueries({ queryKey: queryKeys.me });
    }
  });
}

export function useAddTemplateToStackMutation(tenantID: string, stackID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (body: Parameters<typeof client.addTemplateToStack>[2]) => client.addTemplateToStack(tenantID, stackID, body),
    onSuccess: () => {
      // Adding one is a change, which moves the stack up the list.
      void queryClient.invalidateQueries({ queryKey: queryKeys.stacks(tenantID) });
      // Not awaited: the new template's panel says it is loading until the
      // stack has the template. The add's own response cannot be cached in
      // its place: it has no display name or ref.
      void queryClient.invalidateQueries({ queryKey: queryKeys.stack(tenantID, stackID) });
    }
  });
}

export function useUpdateStackTemplateConfigMutation(tenantID: string, stackID: string) {
  return useStackTemplateMutation(tenantID, stackID, client.updateStackTemplateConfig);
}

export function useChangeStackTemplateRevisionMutation(tenantID: string, stackID: string) {
  return useStackTemplateMutation(tenantID, stackID, client.changeStackTemplateRevision);
}

// A config update and a revision change both answer with the stack template,
// which no caller reads: the stack, which lists its templates, is refetched
// instead.
function useStackTemplateMutation<Body>(tenantID: string, stackID: string, call: (tenantID: string, stackTemplateID: string, body: Body) => Promise<StackTemplate>) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (variables: { stackTemplateID: string; body: Body }) => call(tenantID, variables.stackTemplateID, variables.body),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: queryKeys.stack(tenantID, stackID) })
  });
}

export function useStartTemplateRunMutation(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (variables: { stackTemplateID: string; body: Parameters<typeof client.startTemplateRun>[2] }) =>
      client.startTemplateRun(tenantID, variables.stackTemplateID, variables.body),
    onSuccess: (run) => {
      queryClient.setQueryData(queryKeys.templateRun(tenantID, run.id), run);
    }
  });
}

export function useApproveRunMutation(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (runID: string) => client.approveRun(tenantID, runID),
    onSuccess: (run) => {
      // The approval answers with the run, so the screen moves off "waiting
      // for approval" without reading it again.
      queryClient.setQueryData(queryKeys.templateRun(tenantID, run.id), run);
      queryClient.invalidateQueries({ queryKey: queryKeys.attention(tenantID) });
      // The runs list and the stack are polled slowly while the run waits.
      // Reading the runs now puts both back on the fast poll
      // (useRefreshStackOnRunChange).
      queryClient.invalidateQueries({ queryKey: queryKeys.templateRuns(tenantID, run.stack_template_id) });
    }
  });
}

export function useDiscardRunMutation(tenantID: string) {
  return useRunEndingMutation(tenantID, client.discardRun);
}

// An ended run fails, which frees its template just as a discard does.
export function useEndRunMutation(tenantID: string) {
  return useRunEndingMutation(tenantID, client.endRun);
}

// A discard and an end both finish the run on screen and answer with nothing,
// so they refresh the same reads.
function useRunEndingMutation(tenantID: string, end: typeof client.discardRun) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (variables: { runID: string; body: Parameters<typeof client.discardRun>[2] }) =>
      end(tenantID, variables.runID, variables.body),
    onSuccess: (_data, variables) => {
      queryClient.invalidateQueries({ queryKey: queryKeys.templateRun(tenantID, variables.runID) });
      queryClient.invalidateQueries({ queryKey: queryKeys.attention(tenantID) });
      // As on approval. Neither answers with the run, so the template comes
      // from the run on screen.
      const run = queryClient.getQueryData<TemplateRun>(queryKeys.templateRun(tenantID, variables.runID));
      if (run) {
        queryClient.invalidateQueries({ queryKey: queryKeys.templateRuns(tenantID, run.stack_template_id) });
      }
    }
  });
}

export function useStackGrantsQuery(tenantID: string, stackID: string) {
  return useQuery({
    queryKey: queryKeys.stackGrants(tenantID, stackID),
    queryFn: () => client.listStackGrants(tenantID, stackID),
    enabled: stackID !== ""
  });
}

export function useSearchUsersQuery(tenantID: string, stackID: string, query: string) {
  return useQuery({
    queryKey: queryKeys.userSearch(tenantID, stackID, query),
    queryFn: async () => (await client.searchUsers(tenantID, stackID, query, { limit: 20 })).items,
    enabled: query.length >= 2,
    // The last answer stays while the next query loads, so the stack-access
    // search list doesn't close, and blink, on every keystroke. Only for a
    // query that narrows it: an unrelated one would show the wrong people.
    placeholderData: (previous, previousQuery) => {
      const previousSearch = previousQuery?.queryKey[2];
      return previousSearch !== undefined && query.startsWith(previousSearch) ? previous : undefined;
    }
  });
}

// The role mutations read the list again after a refusal too: the server refuses
// to take the last owner's or admin's role, and the page offered it only
// because its list was out of date.
export function useAssignStackRoleMutation(tenantID: string, stackID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ userSub, role }: { userSub: string; role: string }) => client.assignStackRole(tenantID, stackID, userSub, { role }),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: queryKeys.stackGrants(tenantID, stackID) })
  });
}

export function useRevokeStackRoleMutation(tenantID: string, stackID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (userSub: string) => client.revokeStackRole(tenantID, stackID, userSub),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: queryKeys.stackGrants(tenantID, stackID) })
  });
}

export function usePlatformGrantsQuery(tenantID: string) {
  return useQuery({
    queryKey: queryKeys.platformGrants(tenantID),
    queryFn: () => client.listPlatformGrants(tenantID)
  });
}

export function useAssignPlatformRoleMutation(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ userSub, role }: { userSub: string; role: string }) => client.assignPlatformRole(tenantID, userSub, { role }),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: queryKeys.platformGrants(tenantID) })
  });
}

export function useRevokePlatformRoleMutation(tenantID: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (userSub: string) => client.revokePlatformRole(tenantID, userSub),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: queryKeys.platformGrants(tenantID) })
  });
}
