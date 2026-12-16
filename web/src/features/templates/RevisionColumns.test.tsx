import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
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

  it("marks the revision a template runs current", () => {
    render(<RevisionColumns revision={featureRevision} latest={false} current />);

    expect(screen.getByText("current")).toBeInTheDocument();
  });

  it("marks no revision current unless told it is", () => {
    render(<RevisionColumns revision={featureRevision} latest />);

    expect(screen.queryByText("current")).not.toBeInTheDocument();
  });

  it("adds no focus stop of its own inside a picker option", async () => {
    // Registered 2026-03-14T05:21Z (buildRevision), seen four days on. Only Date is fake.
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(Date.parse("2026-03-18T05:21:00Z"));
    try {
      render(
        <button type="button">
          <RevisionColumns revision={featureRevision} latest={false} />
        </button>
      );

      await userEvent.tab();

      expect(screen.getByRole("button")).toHaveFocus();
      expect(screen.getByText("4 days ago")).not.toHaveAttribute("tabindex");
    } finally {
      vi.useRealTimers();
    }
  });
});
