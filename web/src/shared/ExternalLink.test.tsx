import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import ExternalLink from "./ExternalLink";

describe("ExternalLink", () => {
  // @openspec ui/every-page#a-link-to-github-or-aws
  it("opens in a new tab, and says so", () => {
    render(
      <ExternalLink href="https://github.com/acme/infra" site="GitHub">
        acme/infra
      </ExternalLink>
    );

    expect(screen.getByRole("link", { name: "acme/infra, on GitHub (opens in a new tab)" })).toHaveAttribute("target", "_blank");
  });

  it("says where it goes without its arrow", () => {
    render(
      <ExternalLink href="https://github.com/acme/infra/tree/main/modules/eks" site="GitHub" term="Path" arrow={false}>
        modules/eks
      </ExternalLink>
    );

    expect(screen.getByRole("link", { name: "Path: modules/eks, on GitHub (opens in a new tab)" })).toHaveAttribute(
      "href",
      "https://github.com/acme/infra/tree/main/modules/eks"
    );
  });

  it("names a value by the whole of it, wherever it may wrap", () => {
    render(
      <ExternalLink href="https://github.com/acme/infra/tree/feat/proxmox-instance-chart" site="GitHub" term="Ref">
        feat/proxmox-instance-chart
      </ExternalLink>
    );

    expect(screen.getByRole("link", { name: "Ref: feat/proxmox-instance-chart, on GitHub (opens in a new tab)" })).toBeInTheDocument();
  });

  it("names a value its caller lays out by its label", () => {
    render(
      <ExternalLink href="https://github.com/acme/infra" site="GitHub" term="Repository" label="acme/infra">
        <span>acme</span>
        <span>/infra</span>
      </ExternalLink>
    );

    expect(screen.getByRole("link", { name: "Repository: acme/infra, on GitHub (opens in a new tab)" })).toBeInTheDocument();
  });
});
