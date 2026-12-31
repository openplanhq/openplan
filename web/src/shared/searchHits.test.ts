import { describe, expect, it } from "vitest";
import { filterHits, searchHits, tagHits } from "./searchHits";

describe("filterHits", () => {
  it("marks every place the query is found, ignoring case and the spaces around it", () => {
    // "Lightsail" at 18-26 and "lightsail" at 37-45 of the path.
    expect(filterHits("examples/openplan-Lightsail/openplan-lightsail", " lightsail ")).toEqual([
      18, 19, 20, 21, 22, 23, 24, 25, 26, 37, 38, 39, 40, 41, 42, 43, 44, 45
    ]);
  });

  it("marks nothing for an empty query", () => {
    expect(filterHits("examples/s3", "  ")).toEqual([]);
  });
});

describe("searchHits", () => {
  it("marks every word wherever it is, whatever the order and the case", () => {
    // "Plat" at 0-3 and "prod" at 9-12.
    expect(searchHits("Platform prod", " prod  PLAT ")).toEqual([0, 1, 2, 3, 9, 10, 11, 12]);
  });

  it("marks a letter once where two words share it", () => {
    expect(searchHits("prod", "pro rod")).toEqual([0, 1, 2, 3]);
  });

  it("marks nothing for an empty search", () => {
    expect(searchHits("prod", "  ")).toEqual([]);
  });
});

describe("tagHits", () => {
  it("marks a tag typed without its space across the space it is drawn with", () => {
    // "env: production": "env:" at 0-3, "prod" at 5-8.
    expect(tagHits("env", "production", "env:prod")).toEqual([0, 1, 2, 3, 5, 6, 7, 8]);
  });

  it("marks a word of the value where the value is drawn", () => {
    expect(tagHits("env", "production", "prod")).toEqual([5, 6, 7, 8]);
  });

  it("marks a word of the key", () => {
    expect(tagHits("team", "platform", "team")).toEqual([0, 1, 2, 3]);
  });
});
