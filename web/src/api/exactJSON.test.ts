import { describe, expect, it } from "vitest";
import { ExactNumber, parseExact, stringifyExact } from "./exactJSON";

// 2^53 + 1: the first integer a float64 cannot hold, which JSON.parse reads
// as 9007199254740992.
const PAST_2_53 = "9007199254740993";

// How many arrays deep the first item goes, and what is at the bottom.
function depthOf(value: unknown): { depth: number; innermost: unknown } {
  let depth = 0;
  let current = value;
  while (Array.isArray(current)) {
    depth++;
    current = current[0];
  }
  return { depth, innermost: current };
}

describe("parseExact", () => {
  it("keeps a number float64 cannot hold as written", () => {
    expect(parseExact(PAST_2_53)).toEqual(new ExactNumber(PAST_2_53));
  });

  it("keeps a number's spelling, exponent and trailing zeros included", () => {
    expect(parseExact("[1.50, -2e+10, 0]")).toEqual([new ExactNumber("1.50"), new ExactNumber("-2e+10"), new ExactNumber("0")]);
  });

  it("reads strings, escapes, literals and nesting as JSON.parse does", () => {
    const text = '{"a": ["x\\"y\\u00e9", true, false, null], "b": {"c": {}}, "d": []}';

    expect(parseExact(text)).toEqual(JSON.parse(text));
  });

  it("keeps numbers exact only under the member named, and plain elsewhere", () => {
    const parsed = parseExact(`{"run_number": 7, "config": {"count": ${PAST_2_53}, "tags": [1]}}`, "config");

    expect(parsed).toEqual({ run_number: 7, config: { count: new ExactNumber(PAST_2_53), tags: [new ExactNumber("1")] } });
  });

  it("keeps a __proto__ key as a member, as JSON.parse does", () => {
    const parsed = parseExact('{"__proto__": {"polluted": true}}') as Record<string, unknown>;

    expect([Object.keys(parsed), Object.getPrototypeOf(parsed)]).toEqual([["__proto__"], Object.prototype]);
  });

  it("reads nesting far deeper than recursion could, as JSON.parse does", () => {
    // 10,000 levels: the server's decoder allows that many, and a recursive
    // reader overflows V8's stack at about 2,400.
    const parsed = parseExact(`{"config": ${"[".repeat(10_000)}1${"]".repeat(10_000)}}`, "config") as { config: unknown };

    expect(depthOf(parsed.config)).toEqual({ depth: 10_000, innermost: new ExactNumber("1") });
  });

  it.each([
    ["an unquoted word", "{team: core}"],
    ["a trailing comma", "[1,]"],
    ["a leading zero", "01"],
    ["trailing text", "true false"],
    ["an unclosed array", "[1"],
    ["a raw control character in a string", '"a\u0001b"'],
    ["nothing at all", "  "]
  ])("refuses %s", (_, text) => {
    expect(() => parseExact(text)).toThrow(SyntaxError);
  });
});

describe("ExactNumber", () => {
  it("refuses to be written by JSON.stringify, which would send it as an object", () => {
    expect(() => JSON.stringify({ count: new ExactNumber("1") })).toThrow("an ExactNumber must be written with stringifyExact");
  });
});

describe("stringifyExact", () => {
  it("writes an exact number as its text", () => {
    expect(stringifyExact({ count: new ExactNumber(PAST_2_53) })).toBe(`{"count":${PAST_2_53}}`);
  });

  it("writes everything else as JSON.stringify does", () => {
    const value = { a: ["x\"y", 1.5, true, null], b: {}, c: [] };

    expect(stringifyExact(value)).toBe(JSON.stringify(value));
  });

  it("indents as JSON.stringify does", () => {
    const value = { zones: ["a", "b"], tags: { team: "core" }, empty: [] };

    expect(stringifyExact(value, 2)).toBe(JSON.stringify(value, null, 2));
  });

  it("leaves out undefined members and writes undefined items as null, as JSON.stringify does", () => {
    expect(stringifyExact({ a: undefined, b: [undefined] })).toBe('{"b":[null]}');
  });

  it("writes back what parseExact read", () => {
    const text = `{"count":${PAST_2_53},"ratio":1.50,"tags":["a"]}`;

    expect(stringifyExact(parseExact(text))).toBe(text);
  });
});
