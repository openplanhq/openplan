import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import ExternalLink from "./ExternalLink";

describe("ExternalLink", () => {
  it("says where it goes without its arrow", () => {
    render(
      <ExternalLink href="https://github.com/acme/infra/tree/main/modules/eks" site="GitHub" term="Path" arrow={false}>
        modules/eks
      </ExternalLink>
    );

    // jsdom drops the space after the hidden "Path:"; a browser keeps it.
    expect(screen.getByRole("link", { name: /^Path: ?modules\/eks, on GitHub \(opens in a new tab\)$/ })).toHaveAttribute(
      "href",
      "https://github.com/acme/infra/tree/main/modules/eks"
    );
  });
});
