import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { buildRevision } from "../../test/builders";
import RevisionColumns from "./RevisionColumns";

const featureRevision = buildRevision({
  source_ref: "feat/karpenter-consolidation-and-disruption-budgets",
  resolved_commit_sha: "c41f8a0e9b1d2c3f4a5b6c7d8e9f0a1b2c3d4e5f"
});

describe("RevisionColumns", () => {
  it("names the branch the revision was synced from, whole on hover", () => {
    render(<RevisionColumns revision={featureRevision} latest={false} />);

    expect(screen.getByTitle("feat/karpenter-consolidation-and-disruption-budgets")).toHaveTextContent(
      "feat/karpenter-consolidation-and-disruption-budgets"
    );
  });

  it("shows the commit by its short SHA", () => {
    render(<RevisionColumns revision={featureRevision} latest={false} />);

    // The first seven characters of the SHA, as git abbreviates it.
    expect(screen.getByText("c41f8a0")).toBeInTheDocument();
  });

  it("marks the latest revision", () => {
    render(<RevisionColumns revision={featureRevision} latest />);

    expect(screen.getByText("latest")).toBeInTheDocument();
  });

  it("marks no other revision latest", () => {
    render(<RevisionColumns revision={featureRevision} latest={false} />);

    expect(screen.queryByText("latest")).not.toBeInTheDocument();
  });
});
