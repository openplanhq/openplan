import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import MiddleCut from "./MiddleCut";

describe("MiddleCut", () => {
  it("keeps the whole value in the page, cut only by style", () => {
    render(<MiddleCut value="acme/infra/modules/vm" />);

    expect(screen.getByTitle("acme/infra/modules/vm")).toHaveTextContent("acme/infra/modules/vm");
  });

  it("puts the last segment apart, so the end is what stays", () => {
    render(<MiddleCut value="acme/infra/modules/vm" />);

    expect(screen.getByText("/vm")).toBeInTheDocument();
    expect(screen.getByText("acme/infra/modules")).toBeInTheDocument();
  });

  it("shows a value with no slash once", () => {
    render(<MiddleCut value="infra" />);

    expect(screen.getByTitle("infra")).toHaveTextContent(/^infra$/);
  });

  it("marks the letters a filter matched, on both sides of the cut", () => {
    // "ra" is found in "infra" (the start) and in "grafana" (the last segment).
    render(<MiddleCut value="acme/infra/grafana" hits={[8, 9, 12, 13]} />);

    expect(screen.getAllByText("ra", { selector: "mark" })).toHaveLength(2);
  });
});
