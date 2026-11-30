import { fireEvent, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { TemplateRevision } from "../../api/types";
import { buildRevision, buildStackView, buildTemplate } from "../../test/builders";
import { json, stubRoutes } from "../../test/fetch";
import { renderPage } from "../../test/render";
import AddStackTemplateScreen from "./AddStackTemplateScreen";

const T = "/v1/tenants/tenant-1";
const page = <V,>(items: V[]) => json({ items, next_cursor: null });

// eks follows main and names main-2 latest.
const eks = buildTemplate({ id: "tpl-1", name: "eks", source_ref: "main", latest_template_revision_id: "main-2" });

async function chooseEks(revisions: TemplateRevision[]) {
  stubRoutes({
    [`${T}/templates`]: page([eks]),
    [`${T}/templates/tpl-1/revisions`]: page(revisions),
    [`${T}/stacks/stack-1`]: json(buildStackView()),
    ...Object.fromEntries(revisions.map((revision) => [`${T}/template-revisions/${revision.id}/variables`, page([])]))
  });
  renderPage(<AddStackTemplateScreen />, { url: "/stacks/stack-1/templates/new", path: "/stacks/:stackId/templates/new" });
  const search = await screen.findByRole("combobox", { name: "Search templates" });
  fireEvent.focus(search);
  fireEvent.click(await screen.findByRole("option", { name: /eks/ }));
}

describe("AddStackTemplateScreen", () => {
  it("defaults to the template's latest, past a newer commit from another branch", async () => {
    await chooseEks([buildRevision({ id: "feat-1", source_ref: "feat/karpenter" }), buildRevision({ id: "main-2", source_ref: "main" })]);

    const revision = await screen.findByRole("combobox", { name: "Revision" });
    expect(revision).toHaveTextContent(/^main/);
    expect(revision).toHaveTextContent("latest");
  });

  it("offers no install until a revision is chosen, when only another branch's is valid", async () => {
    await chooseEks([buildRevision({ id: "feat-1", source_ref: "feat/karpenter" }), buildRevision({ id: "main-2", source_ref: "main", status: "invalid" })]);

    expect(await screen.findByRole("combobox", { name: "Revision" })).toHaveTextContent("Choose a revision");
    expect(screen.queryByRole("button", { name: "Add template" })).not.toBeInTheDocument();
  });
});
