import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { buildRevision, buildTemplate } from "../../test/builders";
import { TemplateChoiceState } from "./TemplateSearch";

describe("TemplateChoiceState", () => {
  it("reports the template's latest state, not a newer branch's", () => {
    // main's latest is fine; a newer feat/x commit failed validation.
    const template = buildTemplate({ source_ref: "main", latest_template_revision_id: "main-1" });
    const revisions = [buildRevision({ id: "feat-1", source_ref: "feat/x", status: "invalid" }), buildRevision({ id: "main-1" })];

    render(<TemplateChoiceState template={template} revisions={revisions} />);

    expect(screen.queryByText(/failed validation/i)).not.toBeInTheDocument();
    expect(screen.getByText("1 revision")).toBeInTheDocument();
  });

  it("reports the template's latest when it failed validation", () => {
    const template = buildTemplate({ source_ref: "main", latest_template_revision_id: "main-2" });
    const revisions = [buildRevision({ id: "main-2", status: "invalid" }), buildRevision({ id: "main-1" })];

    render(<TemplateChoiceState template={template} revisions={revisions} />);

    expect(screen.getByText(/failed validation/i)).toBeInTheDocument();
  });
});
