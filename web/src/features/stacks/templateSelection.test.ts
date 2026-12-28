import { describe, expect, it } from "vitest";
import { buildStackTemplate } from "../../test/builders";
import { defaultStackTemplate, stacksPath, stackTemplatePath, stackTemplateRunPath, templateTabOf } from "./templateSelection";

describe("defaultStackTemplate", () => {
  it("is null for a stack with no templates", () => {
    expect(defaultStackTemplate([])).toBeNull();
  });

  // @openspec ui/stack-page#a-plan-to-approve
  it("is the first with a plan waiting for approval", () => {
    const templates = [
      buildStackTemplate({ id: "a", lifecycle: "failed" }),
      buildStackTemplate({ id: "b", pending_plan_run_id: "run-1" }),
      buildStackTemplate({ id: "c", pending_plan_run_id: "run-2" })
    ];

    expect(defaultStackTemplate(templates)?.id).toBe("b");
  });

  // @openspec ui/stack-page#a-destroy-that-failed
  it("is the first whose destroy failed when none has a plan waiting", () => {
    const templates = [buildStackTemplate({ id: "a" }), buildStackTemplate({ id: "b", lifecycle: "failed" })];

    expect(defaultStackTemplate(templates)?.id).toBe("b");
  });

  // @openspec ui/stack-page#nothing-needs-a-person
  it("is the first when none needs a person", () => {
    expect(defaultStackTemplate([buildStackTemplate({ id: "a" }), buildStackTemplate({ id: "b" })])?.id).toBe("a");
  });
});

describe("templateTabOf", () => {
  it.each([
    ["/stacks/s/templates/t/variables", "variables"],
    ["/stacks/s/templates/t/environment", "environment"],
    ["/stacks/s/templates/t/cloud-credentials", "cloud-credentials"],
    ["/stacks/s/templates/t/settings", "settings"],
    ["/stacks/s/templates/t/runs", "runs"]
  ])("puts %s on its own tab", (path, tab) => {
    expect(templateTabOf(path)).toBe(tab);
  });

  it("puts Change revision under Settings", () => {
    expect(templateTabOf("/stacks/s/templates/t/change-revision")).toBe("settings");
  });

  it("puts a run under Runs", () => {
    expect(templateTabOf("/stacks/s/templates/t/runs/12")).toBe("runs");
  });

  it("puts anywhere else on the stack's page under Runs", () => {
    expect(templateTabOf("/stacks/s")).toBe("runs");
  });
});

describe("stackTemplatePath", () => {
  it("defaults to the Runs tab", () => {
    expect(stackTemplatePath("s", "t")).toBe("/stacks/s/templates/t/runs");
  });

  it("names the section asked for", () => {
    expect(stackTemplatePath("s", "t", "change-revision")).toBe("/stacks/s/templates/t/change-revision");
  });
});

describe("stackTemplateRunPath", () => {
  it("nests a run under Runs, so that tab stays lit", () => {
    expect(templateTabOf(stackTemplateRunPath("s", "t", 3))).toBe("runs");
  });

  it("is the run's number under the template's runs", () => {
    expect(stackTemplateRunPath("s", "t", 3)).toBe("/stacks/s/templates/t/runs/3");
  });
});

describe("stacksPath", () => {
  it("selects the stack in the query, its id encoded as a URL component", () => {
    // encodeURIComponent: the space is %20, the slash %2F.
    expect(stacksPath("a b/c")).toBe("/stacks?stack=a%20b%2Fc");
  });
});
