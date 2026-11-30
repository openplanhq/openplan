import { beforeEach, describe, expect, it, vi } from "vitest";
import { json, noContent, problem, stubFetch } from "../test/fetch";
import { ExactNumber } from "./exactJSON";
import {
  ApiRequestError,
  apiRequestsMade,
  createStack,
  deleteTemplate,
  getMe,
  addTemplateToStack,
  changeStackTemplateRevision,
  getStack,
  updateStackTemplateConfig,
  getTemplateRunLog,
  goToSignIn,
  listAttention,
  listStacks,
  listTemplates,
  logout,
  searchUsers,
  ssoLoginURL,
  templateRunLogEventsURL
} from "./client";

// The page the app is on, for the sign-in redirect; navigation is recorded,
// not performed.
function stubLocation(pathname = "/stacks/payments", search = "?tab=runs") {
  const assign = vi.fn();
  vi.stubGlobal("location", { pathname, search, assign });
  return assign;
}

beforeEach(() => {
  sessionStorage.clear();
});

async function rejection(promise: Promise<unknown>): Promise<ApiRequestError> {
  const error = await promise.then(
    () => null,
    (reason: unknown) => reason
  );
  if (!(error instanceof ApiRequestError)) {
    throw new Error(`expected an ApiRequestError, got ${String(error)}`);
  }
  return error;
}

describe("requests", () => {
  it("send the session cookie same-origin, with a JSON content type", async () => {
    const requests = stubFetch(json({ sub: "u1" }));

    await getMe();

    expect(requests[0]).toMatchObject({ url: "/v1/me", method: "GET", credentials: "same-origin" });
    expect(requests[0].headers.get("content-type")).toBe("application/json");
  });

  it("send a write's body as JSON with its method", async () => {
    const requests = stubFetch(json({ id: "s1" }, { status: 201 }));

    await createStack("t1", { name: "Payments", slug: "payments", tags: {} });

    expect(requests[0]).toMatchObject({ url: "/v1/tenants/t1/stacks", method: "POST", body: { name: "Payments", slug: "payments", tags: {} } });
  });

  it("encode every path segment", async () => {
    const requests = stubFetch(json({}));

    await getStack("t/1", "s 1");

    expect(requests[0].url).toBe("/v1/tenants/t%2F1/stacks/s%201");
  });

  it("return the answer's JSON", async () => {
    stubFetch(json({ sub: "u1", email: "ada@example.com" }));

    await expect(getMe()).resolves.toEqual({ sub: "u1", email: "ada@example.com" });
  });

  it("return a log as text", async () => {
    const requests = stubFetch(new Response("Plan: 1 to add", { status: 200, headers: { "content-type": "text/plain" } }));

    await expect(getTemplateRunLog("t1", "run-1", "plan-1")).resolves.toBe("Plan: 1 to add");
    expect(requests[0].url).toBe("/v1/tenants/t1/template-runs/run-1/logs/plan-1");
  });

  it("resolve a 204 with nothing", async () => {
    stubFetch(noContent());

    await expect(deleteTemplate("t1", "tpl-1")).resolves.toBeUndefined();
  });

  it("are counted once the server answers", async () => {
    stubFetch(json({}), json({}));
    const before = apiRequestsMade();

    await getMe();
    await getMe();

    expect(apiRequestsMade() - before).toBe(2);
  });

  it("are not counted when the network fails before an answer", async () => {
    stubFetch(() => Promise.reject(new TypeError("Failed to fetch")));
    const before = apiRequestsMade();

    await getMe().catch(() => undefined);

    expect(apiRequestsMade()).toBe(before);
  });
});

describe("a lost session", () => {
  it("sends the visitor to sign in, returning to the page they were on", async () => {
    const assign = stubLocation("/stacks/payments", "?tab=runs");
    stubFetch(problem({ type: "about:blank", title: "Unauthorized", status: 401 }, 401));

    await getMe().catch(() => undefined);

    expect(assign).toHaveBeenCalledWith("/signin?return_to=%2Fstacks%2Fpayments%3Ftab%3Druns");
  });

  it("does not reload the sign-in screen it is already on", async () => {
    const assign = stubLocation("/signin", "");
    stubFetch(problem({ type: "about:blank", title: "Unauthorized", status: 401 }, 401));

    await getMe().catch(() => undefined);

    expect(assign).not.toHaveBeenCalled();
  });

  it("stops redirecting once the sign-in loop guard has tripped", async () => {
    const assign = stubLocation();
    sessionStorage.setItem("openplan.auth.loginAttempts", "3");
    stubFetch(problem({ type: "about:blank", title: "Unauthorized", status: 401 }, 401));

    await getMe().catch(() => undefined);

    expect(assign).not.toHaveBeenCalled();
  });

  it("still fails the request as a 401", async () => {
    stubLocation();
    stubFetch(problem({ type: "about:blank", title: "Unauthorized", status: 401 }, 401));

    expect((await rejection(getMe())).status).toBe(401);
  });
});

describe("a failed request", () => {
  it("carries the server's problem document", async () => {
    stubFetch(
      problem(
        {
          type: "https://openplan.run/problems/validation",
          title: "Invalid request",
          status: 422,
          detail: "1 field needs attention.",
          request_id: "req-1",
          errors: [{ pointer: "#/name", issue: "required", detail: "name is required" }]
        },
        422
      )
    );

    const error = await rejection(createStack("t1", { name: "", slug: "x", tags: {} }));

    expect(error).toMatchObject({
      type: "https://openplan.run/problems/validation",
      title: "Invalid request",
      status: 422,
      detail: "1 field needs attention.",
      message: "1 field needs attention.",
      requestId: "req-1",
      errors: [{ pointer: "#/name", issue: "required", detail: "name is required" }]
    });
  });

  it("takes the response's status over the body's", async () => {
    stubFetch(problem({ type: "about:blank", title: "Conflict", status: 400 }, 409));

    expect((await rejection(getMe())).status).toBe(409);
  });

  it("reads a problem sent as plain JSON", async () => {
    stubFetch(json({ type: "about:blank", title: "Conflict", detail: "Taken." }, { status: 409 }));

    expect((await rejection(getMe())).detail).toBe("Taken.");
  });

  it("becomes an about:blank problem for a proxy's HTML page", async () => {
    stubFetch(new Response("<html>Bad Gateway</html>", { status: 502, statusText: "Bad Gateway", headers: { "content-type": "text/html" } }));

    expect(await rejection(getMe())).toMatchObject({ type: "about:blank", title: "Bad Gateway", status: 502, errors: [], requestId: "" });
  });

  it("becomes an about:blank problem for JSON with no problem type, ignoring its other fields", async () => {
    stubFetch(json({ title: "Oops", detail: "Upstream said no." }, { status: 500, statusText: "Internal Server Error" }));

    expect(await rejection(getMe())).toMatchObject({ type: "about:blank", title: "Internal Server Error", detail: "", status: 500 });
  });

  it("becomes an about:blank problem for a problem body that doesn't parse", async () => {
    stubFetch(new Response("{not json", { status: 500, statusText: "Internal Server Error", headers: { "content-type": "application/problem+json" } }));

    expect(await rejection(getMe())).toMatchObject({ type: "about:blank", title: "Internal Server Error" });
  });

  it("is titled Request failed when the status has no text", async () => {
    stubFetch(new Response("", { status: 500, statusText: "" }));

    expect((await rejection(getMe())).title).toBe("Request failed");
  });
});

describe("lists", () => {
  it("return every page of a list the screen needs whole", async () => {
    stubFetch(json({ items: [{ id: "a" }], next_cursor: "c1" }), json({ items: [{ id: "b" }], next_cursor: null }));

    await expect(listTemplates("t1")).resolves.toEqual([{ id: "a" }, { id: "b" }]);
  });

  it("read such a list a full page at a time, following each cursor", async () => {
    const requests = stubFetch(json({ items: [{ id: "a" }], next_cursor: "c1" }), json({ items: [{ id: "b" }], next_cursor: null }));

    await listTemplates("t1");

    expect(requests.map((r) => r.url)).toEqual(["/v1/tenants/t1/templates?limit=100", "/v1/tenants/t1/templates?limit=100&cursor=c1"]);
  });

  it("read a one-page list's null items as none", async () => {
    stubFetch(json({ items: null, next_cursor: null }));

    await expect(listAttention("t1")).resolves.toEqual([]);
  });

  it("ask for the filter, page size and cursor given", async () => {
    const requests = stubFetch(json({ items: [], next_cursor: null }));

    await listStacks("t1", { q: "pay", limit: 20, cursor: "c2" });

    expect(requests[0].url).toBe("/v1/tenants/t1/stacks?q=pay&limit=20&cursor=c2");
  });

  it("ask for the first page with no query when given no options", async () => {
    const requests = stubFetch(json({ items: [], next_cursor: null }));

    await listStacks("t1");

    expect(requests[0].url).toBe("/v1/tenants/t1/stacks");
  });
});

describe("searchUsers", () => {
  it("searches for a stack when one is named", async () => {
    const requests = stubFetch(json({ items: [], next_cursor: null }));

    await searchUsers("t1", "stack-1", "ada", { limit: 20 });

    expect(requests[0].url).toBe("/v1/tenants/t1/users/search?q=ada&limit=20&stack_id=stack-1");
  });

  it("names the stack as the only parameter when nothing is typed", async () => {
    const requests = stubFetch(json({ items: [], next_cursor: null }));

    await searchUsers("t1", "stack-1", "");

    expect(requests[0].url).toBe("/v1/tenants/t1/users/search?stack_id=stack-1");
  });

  it("searches the platform when no stack is named", async () => {
    const requests = stubFetch(json({ items: [], next_cursor: null }));

    await searchUsers("t1", "", "ada");

    expect(requests[0].url).toBe("/v1/tenants/t1/users/search?q=ada");
  });
});

describe("navigation", () => {
  it("goToSignIn carries the current page as return_to", () => {
    const assign = stubLocation("/templates", "");

    goToSignIn();

    expect(assign).toHaveBeenCalledWith("/signin?return_to=%2Ftemplates");
  });

  it("ssoLoginURL encodes where to return", () => {
    expect(ssoLoginURL("/stacks?q=a&b")).toBe("/v1/auth/login?return_to=%2Fstacks%3Fq%3Da%26b");
  });

  it("templateRunLogEventsURL is the log's path with /events", () => {
    expect(templateRunLogEventsURL("t1", "run-1", "apply-1")).toBe("/v1/tenants/t1/template-runs/run-1/logs/apply-1/events");
  });

  it("logout submits a POST form, so no other site can log the user out with a link", () => {
    let submitted: HTMLFormElement | undefined;
    vi.spyOn(HTMLFormElement.prototype, "submit").mockImplementation(function (this: HTMLFormElement) {
      submitted = this;
    });

    logout();

    expect([submitted?.method, new URL(submitted?.action ?? "").pathname]).toEqual(["post", "/v1/auth/logout"]);
  });
});

// 2^53 + 1, which a float64 rounds to 9007199254740992 (#734).
describe("template config numbers", () => {
  it("are read exactly from the stack", async () => {
    stubFetch(
      new Response('{"stack": {"id": "s1"}, "templates": [{"id": "st-1", "config": {"count": 9007199254740993}}]}', {
        headers: { "content-type": "application/json" }
      })
    );

    const view = await getStack("t1", "s1");

    expect(view.templates[0].config).toEqual({ count: new ExactNumber("9007199254740993") });
  });

  it("are sent exactly when a config is updated", async () => {
    const requests = stubFetch(json({}));

    await updateStackTemplateConfig("t1", "st-1", { config: { count: new ExactNumber("9007199254740993") } });

    expect(requests[0].rawBody).toBe('{"config":{"count":9007199254740993}}');
  });

  it("are sent exactly when a template is added", async () => {
    const requests = stubFetch(json({}, { status: 201 }));

    await addTemplateToStack("t1", "s1", { template_revision_id: "rev-1", config: { ids: [new ExactNumber("9007199254740993")] } });

    expect(requests[0].rawBody).toBe('{"template_revision_id":"rev-1","config":{"ids":[9007199254740993]}}');
  });

  it("are sent exactly when the revision changes", async () => {
    const requests = stubFetch(json({}));

    await changeStackTemplateRevision("t1", "st-1", { target_template_revision_id: "rev-2", config: { count: new ExactNumber("9007199254740993") } });

    expect(requests[0].rawBody).toBe('{"target_template_revision_id":"rev-2","config":{"count":9007199254740993}}');
  });
});
