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

type Answer = Response | (() => Response | Promise<Response>);

export function stubFetch(...answers: Answer[]): RecordedRequest[] {
  const requests: RecordedRequest[] = [];
  const queue = [...answers];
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
      const answer = queue.shift();
      if (answer === undefined) {
        throw new Error(`unexpected request: ${init.method ?? "GET"} ${url}`);
      }
      return typeof answer === "function" ? answer() : answer.clone();
    })
  );
  return requests;
}

export function json(body: unknown, init: ResponseInit = {}): Response {
  return new Response(JSON.stringify(body), { status: 200, headers: { "content-type": "application/json" }, ...init });
}

export function problem(body: Record<string, unknown>, status: number): Response {
  return new Response(JSON.stringify(body), { status, headers: { "content-type": "application/problem+json" } });
}

export function noContent(): Response {
  return new Response(null, { status: 204 });
}
