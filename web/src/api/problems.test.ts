import { describe, expect, it } from "vitest";
import { buildFieldError, buildProblem } from "../test/builders";
import { apiErrorMessage, classifyQueryError, fieldErrors, fieldsShown, isProblem, quotableRequestId } from "./problems";

describe("fieldErrors", () => {
  it("keys each error under the prefix by the rest of its pointer", () => {
    const error = buildProblem({ errors: [buildFieldError("#/config/region", "region is required")] });

    expect(fieldErrors(error, "#/config/")).toEqual({ region: "region is required" });
  });

  it("leaves out errors under another prefix and errors with no pointer", () => {
    const error = buildProblem({
      errors: [buildFieldError("#/name", "name is too long"), { parameter: "limit", issue: "out_of_range", detail: "limit is too big" }]
    });

    expect(fieldErrors(error, "#/config/")).toEqual({});
  });

  it("keeps the first error on a field, which the server lists as the most basic", () => {
    const error = buildProblem({
      errors: [buildFieldError("#/config/size", "size is required"), buildFieldError("#/config/size", "size is out of range")]
    });

    expect(fieldErrors(error, "#/config/")).toEqual({ size: "size is required" });
  });

  it("undoes URI and RFC 6901 escapes in the key", () => {
    // "a%20b~1c~0d": %20 is a space, ~1 is "/", ~0 is "~".
    const error = buildProblem({ errors: [buildFieldError("#/config/a%20b~1c~0d", "bad")] });

    expect(fieldErrors(error, "#/config/")).toEqual({ "a b/c~d": "bad" });
  });

  it("decodes ~01 to ~1, undoing ~1 before ~0 as RFC 6901 requires", () => {
    const error = buildProblem({ errors: [buildFieldError("#/config/a~01", "bad")] });

    expect(fieldErrors(error, "#/config/")).toEqual({ "a~1": "bad" });
  });

  it("keeps a malformed URI escape as sent", () => {
    const error = buildProblem({ errors: [buildFieldError("#/config/100%", "bad")] });

    expect(fieldErrors(error, "#/config/")).toEqual({ "100%": "bad" });
  });

  it("is empty for an error that is not a problem", () => {
    expect(fieldErrors(new Error("offline"), "#/config/")).toEqual({});
  });
});

describe("fieldsShown", () => {
  const shown = fieldsShown("#/config/", ["region", "a/b"]);

  it("accepts a pointer to a key the form renders", () => {
    expect(shown("#/config/region")).toBe(true);
  });

  it("accepts an escaped pointer to a key the form renders", () => {
    expect(shown("#/config/a~1b")).toBe(true);
  });

  it("refuses a key the form doesn't render, so its error stays in the summary", () => {
    expect(shown("#/config/zone")).toBe(false);
  });

  it("refuses a rendered key under another prefix", () => {
    expect(shown("#/region")).toBe(false);
  });
});

describe("isProblem", () => {
  it("is true for a problem of that type", () => {
    expect(isProblem(buildProblem({ type: "https://openplan.run/problems/conflict" }), "https://openplan.run/problems/conflict")).toBe(true);
  });

  it("is false for a problem of another type", () => {
    expect(isProblem(buildProblem({ type: "about:blank" }), "https://openplan.run/problems/conflict")).toBe(false);
  });

  it("is false for an error that is not a problem", () => {
    expect(isProblem(new Error("about:blank"), "about:blank")).toBe(false);
  });
});

describe("quotableRequestId", () => {
  it("is the request id of a server fault", () => {
    expect(quotableRequestId(buildProblem({ status: 500, request_id: "req-1" }))).toBe("req-1");
  });

  it("is empty for a client error, which has no log line to search for", () => {
    expect(quotableRequestId(buildProblem({ status: 499, request_id: "req-1" }))).toBe("");
  });

  it("is empty for an error that is not a problem", () => {
    expect(quotableRequestId(new Error("offline"))).toBe("");
  });
});

describe("classifyQueryError", () => {
  it.each([401, 403, 404, 503])("classifies a %i problem as its status", (status) => {
    expect(classifyQueryError(buildProblem({ status }))).toBe(status);
  });

  // @openspec ui/every-page#openplan-cant-answer-for-now
  it.each([502, 504])("classifies a proxy's %i, with no api behind it, as the api being unavailable", (status) => {
    expect(classifyQueryError(buildProblem({ status }))).toBe(503);
  });

  it.each([400, 409, 500])("leaves a %i problem to the screen", (status) => {
    expect(classifyQueryError(buildProblem({ status }))).toBeNull();
  });

  it("leaves an error that is not a problem to the screen", () => {
    expect(classifyQueryError(new TypeError("Failed to fetch"))).toBeNull();
  });
});

describe("apiErrorMessage", () => {
  it("is the problem's detail", () => {
    expect(apiErrorMessage(buildProblem({ detail: "The stack name is taken." }), "Request failed")).toBe("The stack name is taken.");
  });

  it("is the problem's title when it has no detail", () => {
    expect(apiErrorMessage(buildProblem({ title: "Conflict", status: 409 }), "Request failed")).toBe("Conflict");
  });

  it("is the fallback when the problem has neither detail nor title", () => {
    expect(apiErrorMessage(buildProblem({ title: "" }), "Request failed")).toBe("Request failed");
  });

  // @openspec ui/every-page#a-request-to-quote
  it("quotes the request id of a server fault", () => {
    const error = buildProblem({ status: 500, detail: "Something went wrong.", request_id: "req-1" });

    expect(apiErrorMessage(error, "Request failed")).toBe("Something went wrong. Request ID: req-1.");
  });

  it("lists field errors joined as written, without the detail", () => {
    const error = buildProblem({
      detail: "2 fields need attention.",
      errors: [buildFieldError("#/name", "name is required"), buildFieldError("#/slug", "slug is too long")]
    });

    expect(apiErrorMessage(error, "Request failed")).toBe("name is required; slug is too long");
  });

  it("leaves out the field errors the screen draws inline", () => {
    const error = buildProblem({
      errors: [buildFieldError("#/config/region", "region is required"), buildFieldError("#/config/zone", "zone is unknown")]
    });

    expect(apiErrorMessage(error, "Request failed", fieldsShown("#/config/", ["region"]))).toBe("zone is unknown");
  });

  it("keeps a parameter error when some are drawn inline, since it has no field", () => {
    const error = buildProblem({ errors: [{ parameter: "limit", issue: "out_of_range", detail: "limit is too big" }] });

    expect(apiErrorMessage(error, "Request failed", () => true)).toBe("limit is too big");
  });

  it("is empty when every field error is drawn inline", () => {
    const error = buildProblem({ errors: [buildFieldError("#/config/region", "region is required")] });

    expect(apiErrorMessage(error, "Request failed", fieldsShown("#/config/", ["region"]))).toBe("");
  });

  it("is the message of an error that is not a problem", () => {
    expect(apiErrorMessage(new TypeError("Failed to fetch"), "Request failed")).toBe("Failed to fetch");
  });

  it("is the fallback for an error with no message", () => {
    expect(apiErrorMessage(new Error(""), "Request failed")).toBe("Request failed");
  });

  it("is the fallback for a thrown value that is not an error", () => {
    expect(apiErrorMessage("boom", "Request failed")).toBe("Request failed");
  });
});
