// JSON that keeps numbers as written. A JavaScript number is a float64, so
// JSON.parse turns 9007199254740993 into 9007199254740992 before any reviver
// sees it, and a template's config would change on its way through the UI
// (#734). Config is the one place that matters: the server stores it exactly,
// and the apply gate compares it exactly.

/** A JSON number kept as its source text. */
export class ExactNumber {
  constructor(readonly text: string) {}

  toString(): string {
    return this.text;
  }

  // JSON.stringify would write an ExactNumber as {"text": ...}, which the
  // server would store as desired config. Config goes out through
  // stringifyExact; anything else meeting one is a bug, and says so.
  toJSON(): never {
    throw new TypeError("an ExactNumber must be written with stringifyExact");
  }
}

const SPACE = /[ \t\n\r]*/y;
const NUMBER = /-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?/y;
// A string token, up to its closing quote; JSON.parse then reads it, and
// refuses what JSON's grammar does (raw control characters, bad escapes).
// Unrolled, so a long string is one run of a character class rather than a
// backtracking step per character, which overflows past a few million.
const STRING = /"[^"\\]*(?:\\.[^"\\]*)*"/y;
const LITERALS: Record<string, unknown> = { true: true, false: false, null: null };

// An object or array still being read, and whether numbers inside it are
// exact. key is the member being read, in an object.
interface Open {
  container: Record<string, unknown> | unknown[];
  exact: boolean;
  key?: string;
}

/**
 * Parses JSON as JSON.parse does, except that numbers become ExactNumbers:
 * every number, or, given exactUnder, only those inside a member of that name
 * (so a response keeps its config exact and everything else as usual).
 * Throws a SyntaxError for text that isn't JSON.
 *
 * It reads with a stack of open containers rather than by recursion, so a
 * deeply nested config, which the server stores, cannot overflow the call
 * stack and take the stack's page down with it.
 */
export function parseExact(text: string, exactUnder?: string): unknown {
  let at = 0;
  const fail = (): never => {
    throw new SyntaxError(`Unexpected token at position ${at} in JSON`);
  };
  const take = (pattern: RegExp): string | null => {
    pattern.lastIndex = at;
    const match = pattern.exec(text);
    if (match === null || match[0] === "") return null;
    at = pattern.lastIndex;
    return match[0];
  };
  const skipSpace = () => void take(SPACE);
  const expect = (char: string) => {
    skipSpace();
    if (text[at] !== char) fail();
    at++;
  };
  const scalar = (exact: boolean): unknown => {
    const string = take(STRING);
    if (string !== null) return JSON.parse(string);
    const number = take(NUMBER);
    if (number !== null) return exact ? new ExactNumber(number) : Number(number);
    for (const literal of Object.keys(LITERALS)) {
      if (text.startsWith(literal, at)) {
        at += literal.length;
        return LITERALS[literal];
      }
    }
    return fail();
  };

  const open: Open[] = [];
  let result: unknown;
  // Puts a finished value in the container being read, or makes it the result.
  const place = (value: unknown) => {
    const top = open[open.length - 1];
    if (top === undefined) {
      result = value;
    } else if (Array.isArray(top.container)) {
      top.container.push(value);
    } else {
      // defineProperty, so a "__proto__" key is a member as JSON.parse makes
      // it, not a prototype.
      Object.defineProperty(top.container, top.key as string, { value, enumerable: true, writable: true, configurable: true });
    }
  };

  for (;;) {
    // One value: an object's key first, when inside an object.
    skipSpace();
    const top = open[open.length - 1];
    if (top !== undefined && !Array.isArray(top.container)) {
      top.key = JSON.parse(take(STRING) ?? fail()) as string;
      expect(":");
      skipSpace();
    }
    const exact = top === undefined ? exactUnder === undefined : top.exact || top.key === exactUnder;
    if (text[at] === "{" || text[at] === "[") {
      const container = text[at] === "{" ? {} : [];
      at++;
      open.push({ container, exact });
      skipSpace();
      if (text[at] !== (Array.isArray(container) ? "]" : "}")) continue;
      at++;
      open.pop();
      place(container);
    } else {
      place(scalar(exact));
    }
    // After a value: close what it ends, then a comma before the next one.
    for (;;) {
      skipSpace();
      const current = open[open.length - 1];
      if (current === undefined) {
        if (at !== text.length) fail();
        return result;
      }
      if (text[at] !== (Array.isArray(current.container) ? "]" : "}")) {
        expect(",");
        break;
      }
      at++;
      open.pop();
      place(current.container);
    }
  }
}

/**
 * Writes JSON as JSON.stringify does, with ExactNumbers as their text. indent
 * pretty-prints as JSON.stringify(value, null, indent) would.
 */
export function stringifyExact(value: unknown, indent = 0): string {
  const out: string[] = [];
  // What is left to write, last first: values, and the text between them. A
  // stack rather than recursion, for the depth parseExact reads.
  const work: Array<{ value: unknown; pad: string } | string> = [{ value, pad: "" }];
  while (work.length > 0) {
    const item = work.pop() as { value: unknown; pad: string } | string;
    if (typeof item === "string") {
      out.push(item);
      continue;
    }
    const { value: current, pad } = item;
    if (current instanceof ExactNumber) {
      out.push(current.text);
      continue;
    }
    // JSON.stringify gives undefined for undefined and functions; in an array
    // they are null, and objects leave them out.
    if (current === null || typeof current !== "object") {
      out.push(JSON.stringify(current) ?? "null");
      continue;
    }
    const isArray = Array.isArray(current);
    const members: Array<[string | undefined, unknown]> = isArray
      ? Array.from(current as unknown[], (member): [undefined, unknown] => [undefined, member])
      : Object.entries(current).filter(([, member]) => member !== undefined && typeof member !== "function");
    const [open, close] = isArray ? ["[", "]"] : ["{", "}"];
    if (members.length === 0) {
      out.push(open + close);
      continue;
    }
    const inner = pad + " ".repeat(indent);
    out.push(open);
    work.push(indent > 0 ? `\n${pad}${close}` : close);
    for (let index = members.length - 1; index >= 0; index--) {
      const [key, member] = members[index];
      work.push({ value: member, pad: inner });
      const before = index === 0 ? (indent > 0 ? `\n${inner}` : "") : indent > 0 ? `,\n${inner}` : ",";
      work.push(key === undefined ? before : `${before}${JSON.stringify(key)}:${indent > 0 ? " " : ""}`);
    }
  }
  return out.join("");
}
