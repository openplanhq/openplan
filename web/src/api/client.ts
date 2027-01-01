import { loginLoopDetected } from "../auth/loginAttempts";
import { parseExact, stringifyExact } from "./exactJSON";
import type { Me } from "../auth/types";
import type {
  ApiProblem,
  AttentionItem,
  AWSConnection,
  AWSIdentityProvider,
  CredentialMetadata,
  CredentialOwner,
  CredentialRequest,
  GrantView,
  ListPage,
  Operation,
  PlanResourceChange,
  ProblemFieldError,
  Stack,
  StackBlocker,
  StackListItem,
  StackTemplate,
  StackView,
  StartAWSConnectionRequest,
  Template,
  TemplateRevision,
  TemplateRun,
  TemplateRunLog,
  TemplateVariable,
  UserProfile
} from "./types";

// A failed request, carrying the server's problem document. message is the
// problem's detail, so a screen that only shows text still says something
// specific; a screen that acts on the failure reads type instead.
export class ApiRequestError extends Error {
  readonly type: string;
  readonly status: number;
  readonly title: string;
  readonly detail: string;
  readonly errors: ProblemFieldError[];
  readonly blockers: StackBlocker[];
  readonly requestId: string;

  constructor(problem: ApiProblem) {
    super(problem.detail || problem.title);
    this.name = "ApiRequestError";
    this.type = problem.type;
    this.status = problem.status;
    this.title = problem.title;
    this.detail = problem.detail ?? "";
    this.errors = problem.errors ?? [];
    this.blockers = problem.blockers ?? [];
    this.requestId = problem.request_id ?? "";
  }
}

interface RegisterTemplateRequest {
  repo_owner: string;
  repo_name: string;
  source_ref: string;
  root_path: string;
}

interface CreateStackRequest {
  name: string;
  slug: string;
  tags: Record<string, string>;
}

interface AddTemplateToStackRequest {
  template_revision_id: string;
  key?: string;
  config: Record<string, unknown>;
}

interface UpdateStackTemplateConfigRequest {
  config: Record<string, unknown>;
}

interface ChangeStackTemplateRevisionRequest {
  target_template_revision_id: string;
  config?: Record<string, unknown>;
}

interface StartRunRequest {
  operation: Operation;
  // Applies straight away, with no saved plan. Only an apply run takes it,
  // and it needs approve access on the stack.
  auto_approve?: boolean;
}

// The optional body of a discard or an end: why, recorded with the run.
interface RunReasonRequest {
  reason: string;
}

export function getMe(): Promise<Me> {
  return requestJSON("/v1/me");
}

/** The build of openplan the api is: a release (v0.6.0), the commit of any
    other published build, or dev. */
export function getVersion(): Promise<{ version: string }> {
  return requestJSON("/v1/version");
}

// Encodes every segment, fixed ones included (they encode to themselves).
function tenantPath(tenantID: string, ...segments: string[]): string {
  return ["/v1/tenants", ...[tenantID, ...segments].map((segment) => encodeURIComponent(segment))].join("/");
}

// Registering answers with the template, whose latest_sync is the sync it
// queued. A source registered already answers with its template, syncing
// again.
export function registerTemplate(tenantID: string, body: RegisterTemplateRequest): Promise<Template> {
  return requestJSON(tenantPath(tenantID, "templates"), {
    method: "POST",
    body: JSON.stringify(body)
  });
}

export function getTemplate(tenantID: string, templateID: string): Promise<Template> {
  return requestJSON(tenantPath(tenantID, "templates", templateID));
}

// Answers with the template, whose latest_sync is the sync just queued.
export function syncTemplate(tenantID: string, templateID: string): Promise<Template> {
  return requestJSON(tenantPath(tenantID, "templates", templateID, "syncs"), {
    method: "POST",
    body: JSON.stringify({})
  });
}

// Points the template at another ref of its repository. Answers with the
// template on its new ref, whose latest_sync is the sync of that ref just
// queued.
export function changeTemplateRef(tenantID: string, templateID: string, sourceRef: string): Promise<Template> {
  return requestJSON(tenantPath(tenantID, "templates", templateID), {
    method: "PATCH",
    body: JSON.stringify({ source_ref: sourceRef })
  });
}

// Refused with template-in-use while any stack uses the template.
export function deleteTemplate(tenantID: string, templateID: string): Promise<void> {
  return requestNoContent(tenantPath(tenantID, "templates", templateID), { method: "DELETE" });
}

export async function getTemplateRevisionVariables(tenantID: string, templateRevisionID: string): Promise<TemplateVariable[]> {
  return listItems<TemplateVariable>(tenantPath(tenantID, "template-revisions", templateRevisionID, "variables"));
}

// Where a list starts and how much of it to read. cursor is the previous
// page's next_cursor; without one, the first page.
interface PageOptions {
  cursor?: string;
  limit?: number;
}

function pageQuery(options: PageOptions & { q?: string }): string {
  const params = new URLSearchParams();
  if (options.q) {
    params.set("q", options.q);
  }
  if (options.limit !== undefined) {
    params.set("limit", String(options.limit));
  }
  if (options.cursor) {
    params.set("cursor", options.cursor);
  }
  const query = params.toString();
  return query === "" ? "" : `?${query}`;
}

// The largest page the API serves, for a caller that reads every page.
const MAX_PAGE_LIMIT = 100;

/** Follows next_cursor from the first page to the last and returns every item. */
async function listAll<T>(fetchPage: (cursor: string | undefined) => Promise<ListPage<T>>): Promise<T[]> {
  const items: T[] = [];
  let cursor: string | undefined;
  do {
    const page = await fetchPage(cursor);
    items.push(...page.items);
    cursor = page.next_cursor ?? undefined;
  } while (cursor !== undefined);
  return items;
}

function listEvery<T>(path: string): Promise<T[]> {
  return listAll((cursor) => requestJSON<ListPage<T>>(`${path}${pageQuery({ cursor, limit: MAX_PAGE_LIMIT })}`));
}

// A list that is always one page: its items, never null.
async function listItems<T>(path: string): Promise<T[]> {
  const page = await requestJSON<ListPage<T>>(path);
  return page.items ?? [];
}

// Every template, read a page at a time: the registry sorts them by name
// and filters them as someone types, which needs the whole set.
export function listTemplates(tenantID: string): Promise<Template[]> {
  return listEvery(tenantPath(tenantID, "templates"));
}

// Every revision of one template, newest first, read a page at a time.
export function listTemplateRevisions(tenantID: string, templateID: string): Promise<TemplateRevision[]> {
  return listEvery(tenantPath(tenantID, "templates", templateID, "revisions"));
}

export function createStack(tenantID: string, body: CreateStackRequest): Promise<Stack> {
  return requestJSON(tenantPath(tenantID, "stacks"), {
    method: "POST",
    body: JSON.stringify(body)
  });
}

/** Changes the fields it is given, and answers with the stack as it is now.
    The tags given replace all the stack has. */
export function updateStack(tenantID: string, stackID: string, changes: Partial<CreateStackRequest>): Promise<Stack> {
  return requestJSON(tenantPath(tenantID, "stacks", stackID), {
    method: "PATCH",
    body: JSON.stringify(changes)
  });
}

// Refused with stack-in-use, naming what is in the way, until every template
// applied in the stack is destroyed.
export function deleteStack(tenantID: string, stackID: string): Promise<void> {
  return requestNoContent(tenantPath(tenantID, "stacks", stackID), { method: "DELETE" });
}

/** One page of the stacks the caller can view: those that are running, then
    the last active first. q is words of the name, the slug or the tags. */
export function listStacks(tenantID: string, options: PageOptions & { q?: string } = {}): Promise<ListPage<StackListItem>> {
  return requestJSON(`${tenantPath(tenantID, "stacks")}${pageQuery(options)}`);
}

/** Lists plans waiting for approval and failed destroys on every visible stack. */
export function listAttention(tenantID: string): Promise<AttentionItem[]> {
  return listItems(tenantPath(tenantID, "attention"));
}

// Each template's config keeps its numbers exact (#734): the screens show it
// and send it back, so a number float64 cannot hold would change unasked.
export async function getStack(tenantID: string, stackID: string): Promise<StackView> {
  return parseExact(await requestText(tenantPath(tenantID, "stacks", stackID)), "config") as StackView;
}

function credentialsPath(tenantID: string, owner: CredentialOwner, ...segments: string[]): string {
  return tenantPath(tenantID, owner.scope, owner.id, "credentials", ...segments);
}

/** Lists an owner's credentials; a value comes back only for a credential that is not sensitive. */
export function listCredentials(tenantID: string, owner: CredentialOwner): Promise<CredentialMetadata[]> {
  return listItems(credentialsPath(tenantID, owner));
}

/** Stores one credential; the answer carries the value only when it is not sensitive. */
export function createCredential(tenantID: string, owner: CredentialOwner, body: CredentialRequest): Promise<CredentialMetadata> {
  return requestJSON(credentialsPath(tenantID, owner), { method: "POST", body: JSON.stringify(body) });
}

export function deleteCredential(tenantID: string, owner: CredentialOwner, credentialID: string): Promise<void> {
  return requestNoContent(credentialsPath(tenantID, owner, credentialID), { method: "DELETE" });
}

/** Every template's credentials in one stack, by template; values as listCredentials gives them. */
export function listStackTemplateCredentials(tenantID: string, stackID: string): Promise<CredentialMetadata[]> {
  return listItems(tenantPath(tenantID, "stacks", stackID, "template-credentials"));
}

/** Every template's own AWS connection in one stack, by template; a template with none isn't listed. */
export function listStackTemplateAWSConnections(tenantID: string, stackID: string): Promise<AWSConnection[]> {
  return listItems(tenantPath(tenantID, "stacks", stackID, "template-aws-connections"));
}

function awsConnectionPath(tenantID: string, owner: CredentialOwner, ...segments: string[]): string {
  return tenantPath(tenantID, owner.scope, owner.id, "aws-connection", ...segments);
}

/** An owner's AWS connection, or null when it has none (the API's 404). */
export async function getAWSConnection(tenantID: string, owner: CredentialOwner): Promise<AWSConnection | null> {
  try {
    return await requestJSON<AWSConnection>(awsConnectionPath(tenantID, owner));
  } catch (error) {
    if (error instanceof ApiRequestError && error.status === 404) {
      return null;
    }
    throw error;
  }
}

/** Whether a start in account would register openplan's identity provider, as far as openplan knows. */
export function getAWSIdentityProvider(tenantID: string, owner: CredentialOwner, account: string): Promise<AWSIdentityProvider> {
  return requestJSON(`${awsConnectionPath(tenantID, owner, "identity-provider")}?${new URLSearchParams({ account_id: account })}`);
}

/** Starts a waiting connection, or replaces the waiting one; the answer carries its quick-create link. */
export function startAWSConnection(tenantID: string, owner: CredentialOwner, body: StartAWSConnectionRequest): Promise<AWSConnection> {
  return requestJSON(awsConnectionPath(tenantID, owner), { method: "PUT", body: JSON.stringify(body) });
}

/** Records that the roles were created in AWS: from then on runs sign in with them. */
export function confirmAWSConnection(tenantID: string, owner: CredentialOwner): Promise<AWSConnection> {
  return requestJSON(awsConnectionPath(tenantID, owner, "confirm"), { method: "POST" });
}

/** Removes the connection, waiting or connected; what it made in AWS stays there. */
export function disconnectAWS(tenantID: string, owner: CredentialOwner): Promise<void> {
  return requestNoContent(awsConnectionPath(tenantID, owner), { method: "DELETE" });
}

/** Cancels a start: removes the connection only while it is waiting, and
    refuses (aws-connection-exists) once someone has confirmed it. */
export function cancelAWSConnection(tenantID: string, owner: CredentialOwner): Promise<void> {
  return requestNoContent(`${awsConnectionPath(tenantID, owner)}?status=waiting`, { method: "DELETE" });
}

export function addTemplateToStack(tenantID: string, stackID: string, body: AddTemplateToStackRequest): Promise<StackTemplate> {
  return requestJSON(tenantPath(tenantID, "stacks", stackID, "templates"), {
    method: "POST",
    body: stringifyExact(body)
  });
}

export function updateStackTemplateConfig(tenantID: string, stackTemplateID: string, body: UpdateStackTemplateConfigRequest): Promise<StackTemplate> {
  return requestJSON(tenantPath(tenantID, "stack-templates", stackTemplateID, "config"), {
    method: "PUT",
    body: stringifyExact(body)
  });
}

export function changeStackTemplateRevision(tenantID: string, stackTemplateID: string, body: ChangeStackTemplateRevisionRequest): Promise<StackTemplate> {
  return requestJSON(tenantPath(tenantID, "stack-templates", stackTemplateID, "change-revision"), {
    method: "POST",
    body: stringifyExact(body)
  });
}

export function startTemplateRun(tenantID: string, stackTemplateID: string, body: StartRunRequest): Promise<TemplateRun> {
  return requestJSON(tenantPath(tenantID, "stack-templates", stackTemplateID, "runs"), {
    method: "POST",
    body: JSON.stringify(body)
  });
}

export function getTemplateRun(tenantID: string, runID: string): Promise<TemplateRun> {
  return requestJSON(tenantPath(tenantID, "template-runs", runID));
}

/** One page of a template's runs, newest first. */
export function listTemplateRuns(tenantID: string, stackTemplateID: string, options: PageOptions = {}): Promise<ListPage<TemplateRun>> {
  return requestJSON(`${tenantPath(tenantID, "stack-templates", stackTemplateID, "runs")}${pageQuery(options)}`);
}

// A run's page is addressed by its number, which the runs list may not reach
// on its first page, so the run is read by number rather than found in it.
export function getTemplateRunByNumber(tenantID: string, stackTemplateID: string, runNumber: string): Promise<TemplateRun> {
  return requestJSON(tenantPath(tenantID, "stack-templates", stackTemplateID, "runs", runNumber));
}

// Every resource change of a run's plan, removals first. One run lists at
// most 1,000, so every page is read.
export function listTemplateRunChanges(tenantID: string, runID: string): Promise<PlanResourceChange[]> {
  return listEvery(tenantPath(tenantID, "template-runs", runID, "changes"));
}

export function listTemplateRunLogs(tenantID: string, runID: string): Promise<TemplateRunLog[]> {
  return listItems(tenantPath(tenantID, "template-runs", runID, "logs"));
}

// name is the log's name from the run's log list, such as "plan-1", not a
// run phase: one phase can write several logs.
export function getTemplateRunLog(tenantID: string, runID: string, name: string): Promise<string> {
  return requestText(templateRunLogPath(tenantID, runID, name));
}

// A live log's server-sent events, for an EventSource rather than fetch: the
// browser holds the stream open and reconnects it on its own.
export function templateRunLogEventsURL(tenantID: string, runID: string, name: string): string {
  return `${templateRunLogPath(tenantID, runID, name)}/events`;
}

function templateRunLogPath(tenantID: string, runID: string, name: string): string {
  return tenantPath(tenantID, "template-runs", runID, "logs", name);
}

// approveRun answers with the run, already approved, while its apply waits for
// an executor.
export function approveRun(tenantID: string, runID: string): Promise<TemplateRun> {
  return requestJSON(tenantPath(tenantID, "template-runs", runID, "approve"), {
    method: "POST",
    body: JSON.stringify({})
  });
}

// discardRun throws away a plan waiting for approval. A run that is planning
// or applying cannot be stopped.
export function discardRun(tenantID: string, runID: string, body: RunReasonRequest): Promise<void> {
  return requestNoContent(tenantPath(tenantID, "template-runs", runID, "discard"), {
    method: "POST",
    body: JSON.stringify(body)
  });
}

// endRun ends a queued or running run whose workflow is gone, as failed. A
// run that is still working cannot be stopped: the server refuses while its
// workflow runs (409), and when it can't ask Temporal (503).
export function endRun(tenantID: string, runID: string, body: RunReasonRequest): Promise<void> {
  return requestNoContent(tenantPath(tenantID, "template-runs", runID, "end"), {
    method: "POST",
    body: JSON.stringify(body)
  });
}

interface AssignStackRoleBody {
  role: string;
}

export function listStackGrants(tenantID: string, stackID: string): Promise<GrantView[]> {
  return listItems(tenantPath(tenantID, "stacks", stackID, "grants"));
}

// assignStackRole sets userSub's role on the stack, creating the grant or
// replacing the role they hold.
export function assignStackRole(tenantID: string, stackID: string, userSub: string, body: AssignStackRoleBody): Promise<GrantView> {
  return requestJSON(tenantPath(tenantID, "stacks", stackID, "grants", userSub), {
    method: "PUT",
    body: JSON.stringify(body)
  });
}

export function revokeStackRole(tenantID: string, stackID: string, userSub: string): Promise<void> {
  return requestNoContent(tenantPath(tenantID, "stacks", stackID, "grants", userSub), {
    method: "DELETE"
  });
}

// Who holds a platform role.
export function listPlatformGrants(tenantID: string): Promise<GrantView[]> {
  return listItems(tenantPath(tenantID, "platform", "grants"));
}

// assignPlatformRole sets userSub's platform role, creating the grant or
// replacing the role they hold, as assignStackRole does for a stack.
export function assignPlatformRole(tenantID: string, userSub: string, body: AssignStackRoleBody): Promise<GrantView> {
  return requestJSON(tenantPath(tenantID, "platform", "grants", userSub), {
    method: "PUT",
    body: JSON.stringify(body)
  });
}

export function revokePlatformRole(tenantID: string, userSub: string): Promise<void> {
  return requestNoContent(tenantPath(tenantID, "platform", "grants", userSub), {
    method: "DELETE"
  });
}

/**
 * One page of the people whose name or email matches q, ordered by name.
 * With a stack, the search is for that stack: naming it is what lets an
 * operator or above, not only a platform administrator, search. Without one
 * it searches the platform, which only people who manage platform access may.
 */
export function searchUsers(tenantID: string, stackID: string, q: string, options: PageOptions = {}): Promise<ListPage<UserProfile>> {
  const query = pageQuery({ ...options, q });
  const stack = stackID === "" ? "" : `${query === "" ? "?" : "&"}stack_id=${encodeURIComponent(stackID)}`;
  return requestJSON(`${tenantPath(tenantID, "users", "search")}${query}${stack}`);
}

// The app's own sign-in screen. Not a server route: it is a page with one
// button that starts the OIDC flow, so a lost session lands somewhere the user
// chooses to leave rather than bouncing straight to the identity provider.
const signInPath = "/signin";

// A full navigation rather than a router push: fetchWithAuth runs outside
// React, and a reload is also what re-reads the session state from scratch.
// The current page rides along as return_to so sign-in lands back on it.
export function goToSignIn(): void {
  const returnTo = `${globalThis.location.pathname}${globalThis.location.search}`;
  globalThis.location.assign(`${signInPath}?return_to=${encodeURIComponent(returnTo)}`);
}

// The OIDC authorization request, reached by a full navigation from the
// sign-in button. Never fetch: it redirects to the provider's origin, where an
// XHR dies on CORS.
export function ssoLoginURL(returnTo: string): string {
  return `/v1/auth/login?return_to=${encodeURIComponent(returnTo)}`;
}

// Every request this module makes carries the session cookie, and the server
// slides the session's idle bound on any request that arrives more than a touch
// interval after the last one. SessionProvider counts them so it can tell "the
// bound may have moved since our last snapshot" from "this tab has said
// nothing at all", which is what keeps its expiry timer from renewing an
// unattended tab forever.
let requestsMade = 0;

export function apiRequestsMade(): number {
  return requestsMade;
}

async function fetchWithAuth(path: string, init: RequestInit): Promise<Response> {
  const headers = new Headers(init.headers);
  if (!headers.has("content-type")) {
    headers.set("content-type", "application/json");
  }

  // The session cookie is httpOnly: the browser attaches it and this code
  // cannot read it. There is no bearer header and nothing to renew.
  const response = await fetch(path, { method: "GET", ...init, headers, credentials: "same-origin" });
  // Counted once the server has answered, so the count only ever covers
  // requests that actually reached it and could have slid the bound.
  requestsMade += 1;

  if (
    response.status === 401 &&
    !loginLoopDetected() &&
    // Already there. Navigating again would only reload the screen the user
    // is looking at.
    globalThis.location.pathname !== signInPath
  ) {
    // The one place a lost session is handled. Once the loop guard has tripped
    // the navigation is skipped and the 401 surfaces as an error instead, so
    // the browser stops bouncing and SessionProvider can explain what went
    // wrong.
    goToSignIn();
  }

  return response;
}

// A server-sent event stream, which the browser holds open and reconnects by
// itself, so it can't go through fetchWithAuth. Each connection the server
// accepts is counted as fetchWithAuth counts a request, since it slides the
// session's idle bound the same way. A stream the browser gives up on was
// refused, and EventSource can't say why: a /v1/me through fetchWithAuth
// asks, so a lost session takes the one way to sign-in, and any other refusal
// is left to the caller's own failure.
export function openEventStream(url: string): EventSource {
  // Same origin, so the session cookie travels with the request.
  const source = new EventSource(url);
  source.addEventListener("open", () => {
    requestsMade += 1;
  });
  source.addEventListener("error", () => {
    // An error while CONNECTING is a reconnect underway, not a refusal.
    if (source.readyState === EventSource.CLOSED) {
      // A probe that fails tells nothing; the caller has already failed the stream.
      fetchWithAuth("/v1/me", {}).catch(() => {});
    }
  });
  return source;
}

export function logout(): void {
  // A real form POST, never fetch. The response is a 303 whose Location carries
  // the ID token as id_token_hint; a navigation lets the browser follow it
  // without script ever reading that header. POST rather than a link so a
  // cross-site image tag cannot log the user out.
  const form = document.createElement("form");
  form.method = "POST";
  form.action = "/v1/auth/logout";
  document.body.appendChild(form);
  form.submit();
}

async function requestJSON<T>(path: string, init: RequestInit = {}): Promise<T> {
  const response = await fetchWithAuth(path, init);
  await throwForError(response);
  return response.json() as Promise<T>;
}

async function requestText(path: string, init: RequestInit = {}): Promise<string> {
  const response = await fetchWithAuth(path, init);
  await throwForError(response);
  return response.text();
}

async function requestNoContent(path: string, init: RequestInit = {}): Promise<void> {
  const response = await fetchWithAuth(path, init);
  await throwForError(response);
}

async function throwForError(response: Response): Promise<void> {
  if (response.ok) {
    return;
  }

  throw new ApiRequestError(await readProblem(response));
}

// readProblem accepts application/problem+json, which is what the API sends,
// and plain JSON. Anything else, such as a proxy's HTML 502, or a body that
// isn't a problem, becomes an about:blank problem for the status, so the
// caller always gets an ApiRequestError rather than a parse error.
async function readProblem(response: Response): Promise<ApiProblem> {
  const fallback: ApiProblem = { type: "about:blank", title: response.statusText || "Request failed", status: response.status };
  const contentType = response.headers.get("content-type") ?? "";
  if (!contentType.includes("application/problem+json") && !contentType.includes("application/json")) {
    return fallback;
  }
  try {
    const body = (await response.json()) as Partial<ApiProblem> | null;
    if (body === null || typeof body.type !== "string") {
      return fallback;
    }
    // The response's status wins: it is what actually happened.
    return { ...fallback, ...body, status: response.status } as ApiProblem;
  } catch {
    return fallback;
  }
}
