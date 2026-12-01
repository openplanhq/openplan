import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { Breakable, piecesAfter } from "./breakAfter";

describe("piecesAfter", () => {
  it("cuts after each separator", () => {
    expect(piecesAfter("acme/infra/modules", "/")).toEqual(["acme/", "infra/", "modules"]);
  });

  it("cuts after any of several separators", () => {
    expect(piecesAfter("list(map(string))", "(")).toEqual(["list(", "map(", "string))"]);
  });

  it("leaves a trailing separator on the last piece", () => {
    expect(piecesAfter("modules/", "/")).toEqual(["modules/"]);
  });

  it("is the whole value when it has no separator", () => {
    expect(piecesAfter("infra", "/")).toEqual(["infra"]);
  });
});

describe("Breakable", () => {
  it("allows a break after each piece but the last", () => {
    const { container } = render(<Breakable pieces={["acme/", "infra/", "modules"]} />);

    expect(container.innerHTML).toBe("acme/<wbr>infra/<wbr>modules");
  });
});
