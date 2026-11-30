import { screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { TemplateRevision } from "../../api/types";
import { buildRevision, buildStackTemplate, buildStackView, buildTemplate } from "../../test/builders";
import { json, stubRoutes } from "../../test/fetch";
import { renderPage } from "../../test/render";
import ChangeRevisionScreen from "./ChangeRevisionScreen";
import { StackTemplateContext } from "./stackTemplateContext";

const T = "/v1/tenants/tenant-1";
const page = <V,>(items: V[]) => json({ items, next_cursor: null });

// eks is installed at main's oldest commit; it follows main.
const installed = buildRevision({ id: "main-1", source_ref: "main", commit_subject: "Pin the AWS provider" });
const mainLatest = buildRevision({ id: "main-2", source_ref: "main", commit_subject: "Bump the EKS module" });
const feature = buildRevision({ id: "feat-1", source_ref: "feat/karpenter", commit_subject: "Add the Karpenter role" });

function renderChange(revisions: TemplateRevision[], latestID: string, template: Response | null = null) {
  stubRoutes({
    [`${T}/templates/tpl-1`]: template ?? json(buildTemplate({ id: "tpl-1", source_ref: "main", latest_template_revision_id: latestID })),
    [`${T}/templates/tpl-1/revisions`]: page(revisions),
    [`${T}/stacks/stack-1`]: json(buildStackView()),
    ...Object.fromEntries(revisions.map((revision) => [`${T}/template-revisions/${revision.id}/variables`, page([])]))
  });
  const stackTemplate = buildStackTemplate({ template_id: "tpl-1", desired_template_revision_id: installed.id });
  renderPage(
    <StackTemplateContext.Provider value={{ stackId: "stack-1", stackTemplate }}>
      <ChangeRevisionScreen />
    </StackTemplateContext.Provider>
  );
}

describe("ChangeRevisionScreen", () => {
  it("preselects the template's latest, past a newer commit from another branch", async () => {
    renderChange([feature, mainLatest, installed], mainLatest.id);

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent(/Bump the EKS module.*main/);
  });

  it("chooses nothing when the only other revisions are another branch's", async () => {
    // The stack already runs main's latest.
    renderChange([feature, installed], installed.id);

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent("Choose a revision");
    expect(screen.getByRole("button", { name: "Change revision" })).toBeDisabled();
  });

  it("says so when the template can't be read", async () => {
    renderChange([feature, mainLatest, installed], mainLatest.id, new Response("{}", { status: 500 }));

    expect(await screen.findByText("Something went wrong while loading revisions.")).toBeInTheDocument();
  });
});
