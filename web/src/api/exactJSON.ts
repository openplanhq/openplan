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
}

const SPACE = /[ \t\n\r]*/y;
const NUMBER = /-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?/y;
// A string token, up to its closing quote; JSON.parse then reads it, and
// refuses what JSON's grammar does (raw control characters, bad escapes).
const STRING = /"(?:[^"\\]|\\.)*"/y;
const LITERALS: Record<string, unknown> = { true: true, false: false, null: null };

/**
 * Parses JSON as JSON.parse does, except that numbers become ExactNumbers:
 * every number, or, given exactUnder, only those inside a member of that name
 * (so a response keeps its config exact and everything else as usual).
 * Throws a SyntaxError for text that isn't JSON.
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
  // Reads the items of an object or array up to close, one per readItem.
  const items = (close: string, readItem: () => void) => {
    skipSpace();
    if (text[at] === close) {
      at++;
      return;
    }
    for (;;) {
      readItem();
      skipSpace();
      if (text[at] === close) {
        at++;
        return;
      }
      expect(",");
    }
  };

  const value = (exact: boolean): unknown => {
    skipSpace();
    if (text[at] === "{") {
      at++;
      const object: Record<string, unknown> = {};
      items("}", () => {
        skipSpace();
        const key = JSON.parse(take(STRING) ?? fail()) as string;
        expect(":");
        // defineProperty, so a "__proto__" key is a member as JSON.parse makes
        // it, not a prototype.
        Object.defineProperty(object, key, { value: value(exact || key === exactUnder), enumerable: true, writable: true, configurable: true });
      });
      return object;
    }
    if (text[at] === "[") {
      at++;
      const array: unknown[] = [];
      items("]", () => array.push(value(exact)));
      return array;
    }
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

  const result = value(exactUnder === undefined);
  skipSpace();
  if (at !== text.length) fail();
  return result;
}

/**
 * Writes JSON as JSON.stringify does, with ExactNumbers as their text. indent
 * pretty-prints as JSON.stringify(value, null, indent) would.
 */
export function stringifyExact(value: unknown, indent = 0): string {
  return write(value, indent, "");
}

function write(value: unknown, indent: number, pad: string): string {
  if (value instanceof ExactNumber) return value.text;
  // JSON.stringify gives undefined for undefined and functions; in an array
  // they are null, and objects leave them out below.
  if (value === null || typeof value !== "object") return JSON.stringify(value) ?? "null";
  const inner = pad + " ".repeat(indent);
  const parts = Array.isArray(value)
    ? value.map((item) => write(item, indent, inner))
    : Object.entries(value)
        .filter(([, member]) => member !== undefined && typeof member !== "function")
        .map(([key, member]) => `${JSON.stringify(key)}:${indent > 0 ? " " : ""}${write(member, indent, inner)}`);
  const [open, close] = Array.isArray(value) ? ["[", "]"] : ["{", "}"];
  if (parts.length === 0) return open + close;
  return indent > 0 ? `${open}\n${inner}${parts.join(`,\n${inner}`)}\n${pad}${close}` : `${open}${parts.join(",")}${close}`;
}
