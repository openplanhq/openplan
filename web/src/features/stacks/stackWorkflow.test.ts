import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { ExactNumber } from "../../api/exactJSON";
import { buildRevision, buildStackTemplate, buildVariable } from "../../test/builders";
import {
  canSaveInstalledTemplateConfig,
  configFromVariableValues,
  isStructuredVariable,
  partitionRevisionChangeVariables,
  revisionChangeCandidates,
  slugFromName,
  stackTemplateLabel,
  stackTemplateStatus,
  taggedStackTemplateLabel,
  variableValuesFromConfig
} from "./stackWorkflow";

describe("stackTemplateLabel", () => {
  it("is the display name when one is set", () => {
    const stackTemplate = buildStackTemplate({ display_name: "Core network", workspace_name: "network" });

    expect(stackTemplateLabel(stackTemplate, [stackTemplate])).toBe("Core network");
  });

  it("falls back to the workspace name when the display name is empty", () => {
    const stackTemplate = buildStackTemplate({ display_name: "", workspace_name: "network" });

    expect(stackTemplateLabel(stackTemplate, [stackTemplate])).toBe("network");
  });

  // @openspec ui/every-page#the-same-name-twice-on-a-stack
  it("adds the key someone set when another install in the stack goes by the same name", () => {
    const euWest = buildStackTemplate({ id: "st-1", key: "eu-west", display_name: "whoami" });
    const other = buildStackTemplate({ id: "st-2", key: "us-east", display_name: "whoami" });

    expect(stackTemplateLabel(euWest, [euWest, other])).toBe("whoami · eu-west");
  });

  // The key defaults to the ID; its last eight characters are 683ef4a0.
  // @openspec ui/every-page#the-same-name-twice-on-a-stack
  it("adds the end of the ID when the key is the ID", () => {
    const id = "stack_template_9c41d2e07b5a4f6e8d3c2b1a683ef4a0";
    const stackTemplate = buildStackTemplate({ id, key: id, display_name: "whoami" });
    const other = buildStackTemplate({ id: "st-2", key: "st-2", display_name: "whoami" });

    expect(stackTemplateLabel(stackTemplate, [stackTemplate, other])).toBe("whoami · 683ef4a0");
  });

  it("leaves a name no other install in the stack goes by as it is", () => {
    const whoami = buildStackTemplate({ id: "st-1", key: "eu-west", display_name: "whoami" });
    const dns = buildStackTemplate({ id: "st-2", key: "dns", display_name: "dns" });

    expect(stackTemplateLabel(whoami, [whoami, dns])).toBe("whoami");
  });
});

describe("taggedStackTemplateLabel", () => {
  it("adds the key when told another install shares the name", () => {
    const stackTemplate = buildStackTemplate({ key: "eu-west", display_name: "whoami" });

    expect(taggedStackTemplateLabel(stackTemplate, true)).toBe("whoami · eu-west");
  });

  it("is the name alone when told none does", () => {
    const stackTemplate = buildStackTemplate({ key: "eu-west", display_name: "whoami" });

    expect(taggedStackTemplateLabel(stackTemplate, false)).toBe("whoami");
  });
});

describe("revisionChangeCandidates", () => {
  // Installed on tpl-1 at rev-1.
  const installed = buildStackTemplate({ template_id: "tpl-1", desired_template_revision_id: "rev-1" });

  it("is empty without a stack template", () => {
    expect(revisionChangeCandidates([buildRevision({ id: "rev-2" })], null)).toEqual([]);
  });

  it("offers active revisions of the same template in the API's order", () => {
    const later = buildRevision({ id: "rev-3" });
    const earlier = buildRevision({ id: "rev-2" });

    expect(revisionChangeCandidates([later, earlier], installed).map((r) => r.id)).toEqual(["rev-3", "rev-2"]);
  });

  it("leaves out the revision already desired", () => {
    expect(revisionChangeCandidates([buildRevision({ id: "rev-1" })], installed)).toEqual([]);
  });

  it("leaves out revisions of another template", () => {
    expect(revisionChangeCandidates([buildRevision({ id: "rev-9", template_id: "tpl-2" })], installed)).toEqual([]);
  });

  it.each(["pending_validation", "validating", "invalid"] as const)("leaves out a revision that is %s", (status) => {
    expect(revisionChangeCandidates([buildRevision({ id: "rev-2", status })], installed)).toEqual([]);
  });
});

describe("partitionRevisionChangeVariables", () => {
  it("lists a variable only the target has as added", () => {
    const result = partitionRevisionChangeVariables([], [buildVariable("region")]);

    expect(result.added.map((v) => v.name)).toEqual(["region"]);
  });

  it("lists a variable only the installed revision has as removed", () => {
    const result = partitionRevisionChangeVariables([buildVariable("zone")], []);

    expect(result.removed.map((v) => v.name)).toEqual(["zone"]);
  });

  it("carries a variable both have with the target's definition", () => {
    const installedVariable = buildVariable("size", { type_expression: "string", required: false });
    const targetVariable = buildVariable("size", { type_expression: "number", required: true, template_revision_id: "rev-2" });

    const result = partitionRevisionChangeVariables([installedVariable], [targetVariable]);

    expect(result.carried).toEqual([targetVariable]);
  });
});

describe("isStructuredVariable", () => {
  it.each(["string", "number", "bool", "  number  "])("edits %j as plain text", (type_expression) => {
    expect(isStructuredVariable({ type_expression })).toBe(false);
  });

  it.each(["list(string)", "map(number)", "object({ name = string })", "any"])("edits %j as JSON", (type_expression) => {
    expect(isStructuredVariable({ type_expression })).toBe(true);
  });

  it("edits an untyped variable as JSON, since Terraform reads it as any", () => {
    expect(isStructuredVariable({ type_expression: "" })).toBe(true);
  });
});

describe("variableValuesFromConfig", () => {
  // @openspec ui/variables#a-long-number
  it("shows a stored number exactly, in a simple field and in structured text", () => {
    const variables = [buildVariable("count", { type_expression: "number" }), buildVariable("ids", { type_expression: "list(number)" })];
    const config = { count: new ExactNumber(PAST_2_53), ids: [new ExactNumber(PAST_2_53)] };

    expect(variableValuesFromConfig(config, variables)).toEqual({ count: PAST_2_53, ids: `[\n  ${PAST_2_53}\n]` });
  });

  it("shows an unset variable as empty text", () => {
    expect(variableValuesFromConfig({}, [buildVariable("region")])).toEqual({ region: "" });
  });

  it("shows a null value as empty text", () => {
    expect(variableValuesFromConfig({ region: null }, [buildVariable("region")])).toEqual({ region: "" });
  });

  it("shows a simple value as its plain text", () => {
    const variables = [buildVariable("count", { type_expression: "number" }), buildVariable("public", { type_expression: "bool" })];

    expect(variableValuesFromConfig({ count: 3, public: true }, variables)).toEqual({ count: "3", public: "true" });
  });

  it("shows a structured value as two-space indented JSON", () => {
    const variables = [buildVariable("zones", { type_expression: "list(string)" })];

    expect(variableValuesFromConfig({ zones: ["a", "b"] }, variables)).toEqual({ zones: '[\n  "a",\n  "b"\n]' });
  });

  it("ignores config keys no variable declares", () => {
    expect(variableValuesFromConfig({ stale: "x" }, [])).toEqual({});
  });
});

// 2^53 + 1, which a float64 rounds to 9007199254740992 (#734).
const PAST_2_53 = "9007199254740993";

describe("configFromVariableValues", () => {
  it("keeps a number in structured text as typed", () => {
    const result = configFromVariableValues([buildVariable("ids", { type_expression: "list(number)" })], { ids: `[${PAST_2_53}]` });

    expect(result.config).toEqual({ ids: [new ExactNumber(PAST_2_53)] });
  });

  // @openspec ui/variables#a-box-left-empty
  it("leaves out a variable whose text is blank, so its default applies", () => {
    const result = configFromVariableValues([buildVariable("region")], { region: "   " });

    expect(result).toEqual({ config: {}, errors: {} });
  });

  it("leaves out a variable with no text slot at all", () => {
    expect(configFromVariableValues([buildVariable("region")], {})).toEqual({ config: {}, errors: {} });
  });

  // @openspec ui/variables#a-value-you-change
  it("sends a simple variable's text trimmed and as a string, for the server to convert", () => {
    const result = configFromVariableValues([buildVariable("count", { type_expression: "number" })], { count: " 3 " });

    expect(result.config).toEqual({ count: "3" });
  });

  it("sends a structured variable's text parsed as JSON", () => {
    const result = configFromVariableValues([buildVariable("tags", { type_expression: "map(string)" })], { tags: '{"team": "core"}' });

    expect(result.config).toEqual({ tags: { team: "core" } });
  });

  it("reports text that isn't JSON by name and leaves the variable out of config", () => {
    const result = configFromVariableValues([buildVariable("tags", { type_expression: "map(string)" })], { tags: "{team: core}" });

    expect(result).toEqual({ config: {}, errors: { tags: "tags is not valid JSON" } });
  });

  // @openspec ui/variables#any-other-type
  it("refuses a bare word for an untyped variable, which must be quoted JSON", () => {
    const result = configFromVariableValues([buildVariable("name", { type_expression: "" })], { name: "hello" });

    expect(result.errors).toEqual({ name: "name is not valid JSON" });
  });

  it("never sends a sensitive variable, whatever its slot holds", () => {
    const result = configFromVariableValues([buildVariable("token", { sensitive: true })], { token: "s3cret" });

    expect(result).toEqual({ config: {}, errors: {} });
  });
});

describe("canSaveInstalledTemplateConfig", () => {
  const region = buildVariable("region");

  it("is false for a stored number float64 cannot hold, left as it was", () => {
    const ids = buildVariable("ids", { type_expression: "list(number)" });
    const stored = buildStackTemplate({ config: { ids: [new ExactNumber(PAST_2_53)] } });

    expect(canSaveInstalledTemplateConfig(stored, [ids], { ids: `[${PAST_2_53}]` })).toBe(false);
  });

  it("is true when only a number's spelling changes, since numbers are kept as written", () => {
    const ids = buildVariable("ids", { type_expression: "list(number)" });
    const stored = buildStackTemplate({ config: { ids: [new ExactNumber("1.50")] } });

    expect(canSaveInstalledTemplateConfig(stored, [ids], { ids: "[1.5]" })).toBe(true);
  });

  it("is true when such a number is changed by one", () => {
    const ids = buildVariable("ids", { type_expression: "list(number)" });
    const stored = buildStackTemplate({ config: { ids: [new ExactNumber(PAST_2_53)] } });

    // 9007199254740992 and 9007199254740993 are the same float64.
    expect(canSaveInstalledTemplateConfig(stored, [ids], { ids: "[9007199254740992]" })).toBe(true);
  });
  const zones = buildVariable("zones", { type_expression: "list(string)" });

  it("is false without a stack template", () => {
    expect(canSaveInstalledTemplateConfig(null, [region], { region: "eu" })).toBe(false);
  });

  it("is false when the fields hold what is stored", () => {
    const stored = buildStackTemplate({ config: { region: "eu" } });

    expect(canSaveInstalledTemplateConfig(stored, [region], { region: "eu" })).toBe(false);
  });

  it("is true when a value is edited", () => {
    const stored = buildStackTemplate({ config: { region: "eu" } });

    expect(canSaveInstalledTemplateConfig(stored, [region], { region: "us" })).toBe(true);
  });

  it("is true when a stored value is cleared", () => {
    const stored = buildStackTemplate({ config: { region: "eu" } });

    expect(canSaveInstalledTemplateConfig(stored, [region], { region: "" })).toBe(true);
  });

  it("is true when an unset value is filled in", () => {
    const stored = buildStackTemplate({ config: {} });

    expect(canSaveInstalledTemplateConfig(stored, [region], { region: "eu" })).toBe(true);
  });

  it("is false when structured JSON is only reformatted", () => {
    const stored = buildStackTemplate({ config: { zones: ["a", "b"] } });

    expect(canSaveInstalledTemplateConfig(stored, [zones], { zones: '["a","b"]' })).toBe(false);
  });

  it("is false for a number stored as a number and shown as its text", () => {
    const count = buildVariable("count", { type_expression: "number" });
    const stored = buildStackTemplate({ config: { count: 3 } });

    expect(canSaveInstalledTemplateConfig(stored, [count], { count: "3" })).toBe(false);
  });

  it("is true while a field holds text that isn't JSON, so the click can show the error", () => {
    const stored = buildStackTemplate({ config: { zones: ["a"] } });

    expect(canSaveInstalledTemplateConfig(stored, [zones], { zones: "[a" })).toBe(true);
  });

  it("is false when only a sensitive variable's slot is typed in, since it is never sent", () => {
    const token = buildVariable("token", { sensitive: true });
    const stored = buildStackTemplate({ config: {} });

    expect(canSaveInstalledTemplateConfig(stored, [token], { token: "s3cret" })).toBe(false);
  });
});

describe("stackTemplateStatus", () => {
  // @openspec ui/installed-template#a-destroy-under-way
  it("reads destroying while a destroy runs, even though the last apply is still live", () => {
    const status = stackTemplateStatus(buildStackTemplate({ lifecycle: "destroying", live_state: "matches" }));

    expect(status).toMatchObject({ label: "destroying", tone: "progress" });
  });

  // @openspec ui/installed-template#a-destroy-that-stopped-partway
  it("reads destroy failed for the failed lifecycle, which only an interrupted destroy sets", () => {
    const status = stackTemplateStatus(buildStackTemplate({ lifecycle: "failed", live_state: "matches" }));

    expect(status).toMatchObject({ label: "destroy failed", tone: "failed" });
  });

  // @openspec ui/installed-template#still-set-to-what-was-applied
  // @openspec ui/installed-template#a-run-that-found-nothing-to-change
  it("reads applied when the last apply matches desired state", () => {
    expect(stackTemplateStatus(buildStackTemplate({ live_state: "matches" }))).toMatchObject({ label: "applied", tone: "settled" });
  });

  // @openspec ui/installed-template#changed-since-the-last-apply
  it("reads changed when desired state moved on after the last apply", () => {
    expect(stackTemplateStatus(buildStackTemplate({ live_state: "differs" }))).toMatchObject({ label: "changed", tone: "waiting" });
  });

  // @openspec ui/installed-template#never-applied
  it("reads not applied when nothing has been applied", () => {
    expect(stackTemplateStatus(buildStackTemplate({ live_state: "never" }))).toMatchObject({ label: "not applied", tone: "unapplied" });
  });

  it("ignores the pending plan: a stale plan does not unsettle an applied template", () => {
    const status = stackTemplateStatus(buildStackTemplate({ live_state: "matches", plan_state: "stale" }));

    expect(status).toMatchObject({ label: "applied", tone: "settled" });
  });
});

// The server's own test reads these cases too (internal/app/slug_test.go), so
// the slug shown and the slug made can't come to disagree. Read, never
// imported: the image builds web/ alone, and type-checks its tests, so an
// import from outside would break it.
const slugCases = JSON.parse(readFileSync("../testdata/slug_cases.json", "utf8")) as { name: string; slug: string }[];

describe("slugFromName, by the cases the server makes slugs by", () => {
  it.each(slugCases)('gives "$slug" for "$name"', ({ name, slug }) => {
    expect(slugFromName(name)).toBe(slug);
  });
});
