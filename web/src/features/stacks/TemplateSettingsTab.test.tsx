import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { queryKeys } from "../../api/queryKeys";
import type { StackTemplate, TemplateRun } from "../../api/types";
import type { StackCapabilities } from "../../auth/types";
import { buildRevision, buildRun, buildStackTemplate, buildStackView } from "../../test/builders";
import { json, page, problem, stubRoutes } from "../../test/fetch";
import { renderTemplateSection } from "../../test/render";
import TemplateSettingsTab from "./TemplateSettingsTab";

// An installed template's Settings tab: the revision it is set to, and what
// locks Change revision. Its other action is in TemplateDestroyPanel.test.tsx.

interface Server {
  capabilities?: Partial<StackCapabilities>;
  template?: Partial<StackTemplate>;
  runs?: TemplateRun[];
  revisions?: Response;
}

/** By default network (st-1), active, for an operator, with no runs, set to
    rev-1: commit 1111111… of modules/vpc, from main. */
function routesWith({
  capabilities = { can_operate: true },
  template = {},
  runs = [],
  revisions = page([buildRevision({ id: "rev-1", root_path: "modules/vpc", resolved_commit_sha: "1111111aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" })])
}: Server = {}) {
  return stubRoutes({
    "/v1/tenants/tenant-1/stacks/stack-1": json(buildStackView(capabilities, [buildStackTemplate(template)])),
    "/v1/tenants/tenant-1/attention": page([]),
    "/v1/tenants/tenant-1/templates/tpl-1/revisions": revisions,
    "/v1/tenants/tenant-1/stack-templates/st-1/runs": page(runs)
  });
}

function renderSettingsTab() {
  return renderTemplateSection("settings", <TemplateSettingsTab />);
}

async function revisionSection() {
  return within(await screen.findByRole("region", { name: "Revision" }));
}

describe("TemplateSettingsTab", () => {
  // @openspec ui/template-settings#the-installed-revision
  it("names the branch, commit and folder of the revision the template is set to", async () => {
    routesWith();
    renderSettingsTab();

    await (await revisionSection()).findByText("modules/vpc");

    // The commit's first seven characters.
    expect(screen.getByRole("region", { name: "Revision" })).toHaveTextContent("This template runs revision main · 1111111 of modules/vpc.");
  });

  // @openspec ui/template-settings#code-at-the-top-of-its-repository
  it("names the repository when the code is at its root", async () => {
    routesWith({ revisions: page([buildRevision({ id: "rev-1", root_path: ".", repo_owner: "acme", repo_name: "infra" })]) });
    renderSettingsTab();

    expect(await (await revisionSection()).findByText("acme/infra")).toBeInTheDocument();
  });

  // @openspec ui/template-settings#the-revision-cant-be-loaded
  it("still names the branch when the revision can't be read", async () => {
    routesWith({ revisions: problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500) });

    renderSettingsTab();

    await revisionSection();
    expect(screen.getByRole("region", { name: "Revision" })).toHaveTextContent("This template runs revision main.");
  });

  // @openspec ui/template-settings#nothing-stands-in-the-way
  it("leads to Change revision when nothing locks it", async () => {
    routesWith();
    renderSettingsTab();

    fireEvent.click(await (await revisionSection()).findByRole("link", { name: "Change revision" }));

    expect(await screen.findByText("the template's change-revision section")).toBeInTheDocument();
  });

  // @openspec ui/template-settings#someone-who-may-only-look
  it("says who may change the revision to someone who may only view the stack", async () => {
    routesWith({ capabilities: {} });
    renderSettingsTab();

    const revision = await revisionSection();

    expect(await revision.findByText("Changing the revision requires operator access.")).toBeInTheDocument();
    expect(revision.getByRole("button", { name: "Change revision" })).toBeDisabled();
  });

  // @openspec ui/template-settings#a-run-is-going
  it("says to wait for a run that is going before changing the revision", async () => {
    routesWith({ runs: [buildRun({ run_number: 3, status: "running" })] });
    renderSettingsTab();

    const revision = await revisionSection();

    expect(await revision.findByText("Wait for run #3 before changing the revision.")).toBeInTheDocument();
    expect(revision.getByRole("button", { name: "Change revision" })).toBeDisabled();
  });

  // @openspec ui/template-settings#a-plan-waits
  it("says to apply or discard a waiting plan before changing the revision", async () => {
    routesWith({ runs: [buildRun({ run_number: 3, operation: "apply", status: "waiting_approval" })] });
    renderSettingsTab();

    const revision = await revisionSection();

    expect(await revision.findByText("Apply or discard run #3 before changing the revision.")).toBeInTheDocument();
    expect(revision.getByRole("button", { name: "Change revision" })).toBeDisabled();
  });

  // @openspec ui/template-settings#a-destroy-is-under-way
  it("says a destroy is under way, rather than offer another revision", async () => {
    routesWith({ template: { lifecycle: "destroying" } });
    renderSettingsTab();

    const revision = await revisionSection();

    expect(await revision.findByText("Destroy in progress.")).toBeInTheDocument();
    expect(revision.getByRole("button", { name: "Change revision" })).toBeDisabled();
  });

  // @openspec ui/template-settings#a-destroy-that-stopped-partway
  it("offers no other revision to a template whose destroy failed, saying why", async () => {
    routesWith({ template: { lifecycle: "failed" } });
    renderSettingsTab();

    const revision = await revisionSection();

    expect(await revision.findByText("A template whose destroy failed cannot change revision.")).toBeInTheDocument();
    expect(revision.getByRole("button", { name: "Change revision" })).toBeDisabled();
  });

  // A destroy's own plan locks the revision as any run does; after a destroy
  // that failed, the failure is still the reason.
  const destroysInTheWay: [string, Partial<TemplateRun>, string][] = [
    ["a destroy is being planned", { status: "running" }, "Wait for run #7 before changing the revision."],
    ["a destroy's plan waits for approval", { status: "waiting_approval" }, "Apply or discard run #7 before changing the revision."]
  ];
  // @openspec ui/template-settings#a-run-is-going
  // @openspec ui/template-settings#a-plan-waits
  it.each(destroysInTheWay)("offers no other revision while %s, naming its run", async (_, run, reason) => {
    routesWith({ runs: [buildRun({ run_number: 7, operation: "destroy", ...run })] });
    renderSettingsTab();

    const revision = await revisionSection();

    expect(await revision.findByText(reason)).toBeInTheDocument();
    expect(revision.getByRole("button", { name: "Change revision" })).toBeDisabled();
  });

  // @openspec ui/template-settings#a-failed-destroy-about-to-be-tried-again
  it.each(destroysInTheWay)("still says the destroy failed while %s again", async (_, run) => {
    routesWith({ template: { lifecycle: "failed" }, runs: [buildRun({ run_number: 7, operation: "destroy", ...run })] });
    const { queryClient } = renderSettingsTab();
    const revision = await revisionSection();

    await waitFor(() => expect(queryClient.getQueryState(queryKeys.templateRuns("tenant-1", "st-1"))?.status).toBe("success"));

    expect(revision.getByText("A template whose destroy failed cannot change revision.")).toBeInTheDocument();
    expect(revision.getByRole("button", { name: "Change revision" })).toBeDisabled();
  });
});
