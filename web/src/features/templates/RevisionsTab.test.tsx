import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { TemplateRevision } from "../../api/types";
import { buildRevision, buildTemplate } from "../../test/builders";
import RevisionsTab from "./RevisionsTab";
import { TemplateContext } from "./templateContext";

// eks follows main; feat/karpenter was synced into it after main's latest.
const onMain = buildRevision({
  id: "main-1",
  source_ref: "main",
  resolved_commit_sha: "9e7d3b2aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  commit_subject: "Bump the EKS module to 20.8"
});
const onFeature = buildRevision({
  id: "feat-1",
  source_ref: "feat/karpenter",
  resolved_commit_sha: "c41f8a0bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
  commit_subject: "Add the Karpenter node IAM role"
});

function renderTab(revisions: TemplateRevision[] = [onFeature, onMain]) {
  const template = buildTemplate({ source_ref: "main", latest_template_revision_id: onMain.id });
  render(
    <TemplateContext.Provider value={{ template, revisions, latest: onMain }}>
      <RevisionsTab />
    </TemplateContext.Provider>
  );
}

function row(subject: string) {
  return screen.getByText(subject).closest("tr") as HTMLElement;
}

describe("RevisionsTab", () => {
  it("lists every revision with no header row", () => {
    renderTab();

    expect(screen.queryAllByRole("columnheader")).toHaveLength(0);
    expect(screen.getAllByRole("row")).toHaveLength(2);
  });

  it("names each revision's branch", () => {
    renderTab();

    expect(within(row("Add the Karpenter node IAM role")).getByText("feat/karpenter")).toBeInTheDocument();
    expect(within(row("Bump the EKS module to 20.8")).getByText("main")).toBeInTheDocument();
  });

  it("links each commit to GitHub by its short SHA", () => {
    renderTab();

    expect(within(row("Add the Karpenter node IAM role")).getByRole("link", { name: /c41f8a0/ })).toHaveAttribute(
      "href",
      "https://github.com/acme/infra/commit/c41f8a0bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
    );
  });

  it("marks the template's latest, not the newer commit from another branch", () => {
    renderTab();

    expect(within(row("Bump the EKS module to 20.8")).getByText("latest")).toBeInTheDocument();
    expect(within(row("Add the Karpenter node IAM role")).queryByText("latest")).not.toBeInTheDocument();
  });

  it("says the list holds every branch's commits, naming none", () => {
    renderTab();

    expect(screen.getByText(/^Every commit registered, newest first\./)).toBeInTheDocument();
  });
});
