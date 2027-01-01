import { parseExact, stringifyExact } from "../../api/exactJSON";
import type { StackTemplate, TemplateRevision, TemplateVariable } from "../../api/types";

type LabelledStackTemplate = Pick<StackTemplate, "id" | "key" | "display_name" | "workspace_name">;

// The name an install goes by: its template's name in the catalogue, or its
// workspace's when the revision has none. No ref suffix: the ref is a
// revision's, not the install's name, and the revision panel shows it where
// it is about a specific commit.
//
// Two installs of one template in a stack share that name, so where another
// of the stack's installs goes by it too, each label adds a tag from its key
// (issue #859, option A, the owner, 2026-12-15): the key itself if someone
// set one, else the end of the ID, which is what the key defaults to.
// stackTemplates are the stack's installs; it may hold this one too.
export function stackTemplateLabel(stackTemplate: LabelledStackTemplate, stackTemplates: readonly LabelledStackTemplate[]): string {
  const name = installName(stackTemplate);
  const shared = stackTemplates.some((other) => other.id !== stackTemplate.id && installName(other) === name);
  return taggedStackTemplateLabel(stackTemplate, shared);
}

// stackTemplateLabel for a reader that doesn't hold the stack's installs,
// and so is told whether another of them goes by the same name.
export function taggedStackTemplateLabel(stackTemplate: LabelledStackTemplate, sharesName: boolean): string {
  const name = installName(stackTemplate);
  return sharesName ? `${name} · ${keyTag(stackTemplate)}` : name;
}

function installName(stackTemplate: LabelledStackTemplate): string {
  return stackTemplate.display_name || stackTemplate.workspace_name;
}

// The last eight characters of an ID that stands in for the key are the
// ones its workspace's name ends with too.
function keyTag(stackTemplate: LabelledStackTemplate): string {
  return stackTemplate.key && stackTemplate.key !== stackTemplate.id ? stackTemplate.key : stackTemplate.id.slice(-8);
}

function canChangeStackTemplateRevision(stackTemplate: StackTemplate | null, templateRevision: TemplateRevision | null): boolean {
  if (!stackTemplate || !templateRevision || templateRevision.status !== "active") {
    return false;
  }
  if (stackTemplate.desired_template_revision_id === templateRevision.id) {
    return false;
  }
  return stackTemplate.template_id === templateRevision.template_id;
}

interface RevisionChangeVariablePartition {
  added: TemplateVariable[];
  carried: TemplateVariable[];
  removed: TemplateVariable[];
}

/**
 * Revisions this stack template can change to: active revisions of the same
 * template, minus the one already desired. The API's order is
 * preserved, but it is not treated as commit ancestry or recency.
 */
export function revisionChangeCandidates(
  revisions: TemplateRevision[],
  stackTemplate: StackTemplate | null
): TemplateRevision[] {
  if (!stackTemplate) {
    return [];
  }
  return revisions.filter((revision) => canChangeStackTemplateRevision(stackTemplate, revision));
}

/**
 * Compares the installed revision's variables against a target revision's, by
 * name. Carried variables carry the *target* revision's definition, because
 * that is what the revision change will be validated against — a variable can stay
 * named the same while becoming required or changing type.
 */
export function partitionRevisionChangeVariables(
  currentVariables: TemplateVariable[],
  targetVariables: TemplateVariable[]
): RevisionChangeVariablePartition {
  const currentNames = new Set(currentVariables.map((variable) => variable.name));
  const targetNames = new Set(targetVariables.map((variable) => variable.name));
  return {
    added: targetVariables.filter((variable) => !currentNames.has(variable.name)),
    carried: targetVariables.filter((variable) => currentNames.has(variable.name)),
    removed: currentVariables.filter((variable) => !targetNames.has(variable.name))
  };
}

/**
 * Save is available when the edited values differ from what is stored on the
 * stack template. It takes no revision: the template screen always renders the
 * installed template's desired revision, so there is no selection that could
 * disagree with it. Encoded values are compared, so re-spacing JSON alone is
 * not a change; a number spelled differently (1.50 for 1.5) is, since numbers
 * are kept as written (#734), though the server reads both as one value. Text that doesn't parse counts as one: Save stays enabled and
 * the click is what shows the error.
 */
export function canSaveInstalledTemplateConfig(
  stackTemplate: StackTemplate | null,
  variables: TemplateVariable[],
  variableValues: Record<string, string>
): boolean {
  if (!stackTemplate) {
    return false;
  }
  const current = configFromVariableValues(variables, variableValues);
  if (Object.keys(current.errors).length > 0) {
    return true;
  }
  const saved = configFromVariableValues(variables, variableValuesFromConfig(stackTemplate.config, variables)).config;
  const currentNames = Object.keys(current.config);
  if (currentNames.length !== Object.keys(saved).length) {
    return true;
  }
  return currentNames.some((name) => !(name in saved) || stringifyExact(current.config[name]) !== stringifyExact(saved[name]));
}

// Terraform's simple types keep a plain input and are sent as typed: the
// server converts "3" to a number and "true" to a bool the way Terraform does.
const simpleVariableTypes = new Set(["string", "number", "bool"]);

// isStructuredVariable says whether a variable's value is edited as JSON.
// An untyped variable counts: Terraform reads a missing type as `any`, so its
// value can be a list or an object, and a plain string is typed in quotes.
export function isStructuredVariable(variable: Pick<TemplateVariable, "type_expression">): boolean {
  return !simpleVariableTypes.has(variable.type_expression.trim());
}

export function variableValuesFromConfig(config: Record<string, unknown>, variables: TemplateVariable[]): Record<string, string> {
  const values: Record<string, string> = {};
  for (const variable of variables) {
    const value = config[variable.name];
    if (value == null) {
      values[variable.name] = "";
    } else {
      values[variable.name] = isStructuredVariable(variable) ? stringifyExact(value, 2) : String(value);
    }
  }
  return values;
}

interface EncodedConfig {
  config: Record<string, unknown>;
  /** Field text that isn't valid JSON, by variable name. Such a variable is
      left out of config, so a caller must not send config while this has any. */
  errors: Record<string, string>;
}

// configFromVariableValues turns the field text into the request's config.
// Empty text means "not set", so the variable is left out and its default
// applies. The shape against the type is the server's check, not this one's.
// A sensitive variable is never sent, whatever text its slot holds: config is
// stored in the clear, and its value comes from a TF_VAR_ secret. Numbers are
// kept as typed (#734), so the client must send config with stringifyExact.
export function configFromVariableValues(variables: TemplateVariable[], values: Record<string, string>): EncodedConfig {
  const config: Record<string, unknown> = {};
  const errors: Record<string, string> = {};
  for (const variable of variables) {
    if (variable.sensitive) {
      continue;
    }
    const text = values[variable.name]?.trim() ?? "";
    if (text === "") {
      continue;
    }
    if (!isStructuredVariable(variable)) {
      config[variable.name] = text;
      continue;
    }
    try {
      config[variable.name] = parseExact(text);
    } catch {
      errors[variable.name] = `${variable.name} is not valid JSON`;
    }
  }
  return { config, errors };
}

// The five looks a template's state takes; StackTemplateStatusLabel draws each.
export type StatusTone = "settled" | "progress" | "waiting" | "failed" | "unapplied";

interface StackTemplateStatus {
  label: string;
  tone: StatusTone;
  /** What the state means, for the detail panel. The list row shows only the
      icon, so this is where the vocabulary is actually taught. */
  description: string;
}

// stackTemplateStatus answers "is desired state live?" for one row of the list.
// It is deliberately a projection of live_state alone: plan_state answers a
// different question, whether the plan waiting for approval still describes
// desired state, and the approval refuses one that does not.
//
// lifecycle is read first because a template being torn down keeps the
// last_applied_* pointers of the apply that put it live, so live_state would
// report a destroying template as applied.
export function stackTemplateStatus(stackTemplate: StackTemplate): StackTemplateStatus {
  if (stackTemplate.lifecycle === "destroying") {
    return {
      label: "destroying",
      tone: "progress",
      description: "A destroy run is tearing this template's resources down."
    };
  }
  // Only an interrupted destroy sets this lifecycle — a failed apply leaves the
  // template active — so the label says destroy rather than claiming the
  // infrastructure itself failed.
  if (stackTemplate.lifecycle === "failed") {
    return {
      label: "destroy failed",
      tone: "failed",
      description: "A destroy run stopped before it finished. Some resources may still exist."
    };
  }
  switch (stackTemplate.live_state) {
    case "matches":
      // The last apply's intent equals desired. It does not claim reality still
      // matches — that is drift, and it needs a refresh to observe — so this
      // says applied rather than in sync.
      return {
        label: "applied",
        tone: "settled",
        description: "The last apply ran the revision and config that are desired now."
      };
    case "differs":
      // Live infrastructure no longer matches what was asked for, so this is
      // the one row state that wants attention. It keeps the warning tone and
      // "not applied" takes a muted one: a template nobody has applied yet is
      // not a problem to be drawn to.
      return {
        label: "changed",
        tone: "waiting",
        description: "The revision or config changed after the last apply. Plan, then apply, to bring it live."
      };
    default:
      return {
        label: "not applied",
        tone: "unapplied",
        description: "Nothing has been applied yet, so this template has no live resources."
      };
  }
}

/**
 * The slug the server makes from a stack's name when it is given none, to show
 * it before the stack has it: slugFromName in internal/app/service.go, which
 * is tested on the same cases. What the server makes is what counts.
 */
export function slugFromName(name: string): string {
  return name
    .replace(/İ/g, "i") // Lowercased here it is two characters, and one in Go.
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-|-$/g, "");
}
