import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { TemplateLatestSync } from "../../api/types";
import { buildTemplate } from "../../test/builders";
import { renderPage } from "../../test/render";
import TemplateSync from "./TemplateSync";

// eks follows main. Its latest sync finished; the server says whether it
// recorded something new (synced) or not (up_to_date), and on which ref.
function renderSync(sync: Partial<TemplateLatestSync>) {
  const template = buildTemplate({
    source_ref: "main",
    latest_sync: {
      status: "synced",
      source_ref: "main",
      error_summary: "",
      resolved_commit_sha: "c41f8a0bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
      requested_at: "2026-10-06T11:00:00Z",
      completed_at: "2026-10-06T11:02:00Z",
      ...sync
    }
  });
  renderPage(<TemplateSync template={template} heading={<h2>eks</h2>} source={null} about={null} />);
}

describe("TemplateSync", () => {
  it("names the branch a sync of another ref synced", () => {
    renderSync({ source_ref: "feat/karpenter" });

    expect(screen.getByRole("status")).toHaveTextContent(/^synced commit c41f8a0 from feat\/karpenter/);
  });

  it("names no branch for a sync of the template's own ref", () => {
    renderSync({});

    expect(screen.getByRole("status")).toHaveTextContent(/^synced commit c41f8a0(?! from)/);
  });

  it("names the branch another ref's sync found nothing new on", () => {
    renderSync({ status: "up_to_date", source_ref: "feat/karpenter" });

    expect(screen.getByRole("status")).toHaveTextContent(/^feat\/karpenter up to date/);
  });

  it("names the branch whose sync failed, so it never reads as the template's own", () => {
    renderSync({ status: "failed", source_ref: "feat/typo", error_summary: "clone failed", completed_at: "2026-10-06T11:02:00Z" });

    expect(screen.getByRole("alert")).toHaveTextContent(/Sync of feat\/typo failed/);
  });
});
