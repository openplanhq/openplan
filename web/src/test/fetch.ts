import { vi } from "vitest";

// fetch is the boundary the API client talks through; these fake it. Each
// request is recorded, and answered by the handler in order, so a test names
// exactly what the server says.

export interface RecordedRequest {
  url: string;
  method: string;
  headers: Headers;
  credentials: RequestCredentials | undefined;
  body: unknown;
  /** The body as sent, for a claim about its exact text. */
  rawBody: string | undefined;
}

/** What the server says, given the request's URL when that decides it. */
export type Answer = Response | ((url: string) => Response | Promise<Response>);

/** Answers each request with the next answer, in order. */
export function stubFetch(...answers: Answer[]): RecordedRequest[] {
  const queue = [...answers];
  return stubServer(() => queue.shift());
}

/** Answers each request by its path, query left off, for reads whose order
    the code does not fix. A path is answered the same every time. A key
    "POST /path" answers only that method there, ahead of the bare path, for
    a write sent to the path a read lists. */
export function stubRoutes(routes: Record<string, Answer>): RecordedRequest[] {
  return stubServer((url, method) => {
    const path = url.split("?")[0];
    return routes[`${method} ${path}`] ?? routes[path];
  });
}

/** A route's answers for stubRoutes, one per request in turn, the last
    repeating: a read that changes between one request and the next. */
export function inTurn(...answers: Response[]): () => Response {
  let next = 0;
  return () => answers[Math.min(next++, answers.length - 1)].clone();
}

function stubServer(answerFor: (url: string, method: string) => Answer | undefined): RecordedRequest[] {
  const requests: RecordedRequest[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      requests.push({
        url,
        method: init.method ?? "GET",
        headers: new Headers(init.headers),
        credentials: init.credentials,
        body: typeof init.body === "string" ? JSON.parse(init.body) : init.body,
        rawBody: typeof init.body === "string" ? init.body : undefined
      });
      const answer = answerFor(url, init.method ?? "GET");
      if (answer === undefined) {
        throw new Error(`unexpected request: ${init.method ?? "GET"} ${url}`);
      }
      return typeof answer === "function" ? answer(url) : answer.clone();
    })
  );
  return requests;
}

export function json(body: unknown, init: ResponseInit = {}): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" }, ...init });
}

/** A page of a list: its only one, unless it says where the next starts. */
export function page<T>(items: T[], next_cursor: string | null = null): Response {
  return json({ items, next_cursor });
}

/** A JSON answer given as its exact text, for a number past 2^53 that
    JSON.stringify would round on the way in. */
export function jsonText(text: string): Response {
  return new Response(text, { status: 200, headers: { "content-type": "application/json" } });
}

export function problem(body: Record<string, unknown>, status: number): Response {
  return new Response(JSON.stringify(body), { status, headers: { "content-type": "application/problem+json" } });
}

/** The API's refusal of a request's fields, each pointer with its reason. */
export function invalidFields(...errors: { pointer: string; detail: string; issue?: string }[]): Response {
  return problem(
    { type: "https://openplan.run/problems/validation", title: "Invalid request", status: 400, errors: errors.map((error) => ({ issue: "invalid", ...error })) },
    400
  );
}

export function noContent(): Response {
  return new Response(null, { status: 204 });
}
