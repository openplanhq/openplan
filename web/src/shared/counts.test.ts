import { describe, expect, it } from "vitest";
import { matchCountLabel } from "./matchCountLabel";
import { pluralCount, pluralWord } from "./plural";

describe("pluralWord", () => {
  it("is the singular for exactly one", () => {
    expect(pluralWord(1, "plan", "plans")).toBe("plan");
  });

  it("is the plural for none", () => {
    expect(pluralWord(0, "plan", "plans")).toBe("plans");
  });
});

describe("pluralCount", () => {
  it("puts the count before its word", () => {
    expect(pluralCount(2, "plan", "plans")).toBe("2 plans");
  });
});

describe("matchCountLabel", () => {
  it("counts every match when all are shown", () => {
    expect(matchCountLabel(1, 1)).toBe("1 match");
  });

  it("says how many of how many are shown, and to narrow, when the list is cut", () => {
    expect(matchCountLabel(120, 20)).toBe("20 of 120 matches · keep typing to narrow");
  });
});
