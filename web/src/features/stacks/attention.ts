import type { AttentionItem } from "../../api/types";
import { pluralCount } from "../../shared/plural";
import { failedPhase } from "../runs/runIndicator";
import { stackTemplateRunPath } from "./templateSelection";

// What needs a person, said the ways the stacks screens say it.

/** What failed in a run_failed item's run: its plan, or its apply. */
export function failedOperation(item: AttentionItem): "plan" | "apply" {
  return item.run ? failedPhase(item.run) : "plan";
}

/**
 * The kinds of trouble, worst first: a failed apply or destroy may have
 * changed real resources, a failed plan changed nothing, and a waiting plan
 * has changed nothing yet. A template row's Chip and the order of a stack's
 * items read this rank.
 */
const RANK = ["applyFailed", "destroyFailed", "planFailed", "waiting"] as const;
export type Trouble = (typeof RANK)[number];

/** Which kind of trouble an item is, failed runs by operation. */
function troubleOf(item: AttentionItem): Trouble {
  if (item.kind === "waiting_approval") return "waiting";
  if (item.kind === "destroy_failed") return "destroyFailed";
  return failedOperation(item) === "apply" ? "applyFailed" : "planFailed";
}

/** One stack and its items, as Needs attention lists them. */
export interface StackItems {
  stack: AttentionItem["stack"];
  items: AttentionItem[];
}

/**
 * Items under their stack, worst first: a stack's items by rank, then in the
 * server's order (newest first), and the stacks by their worst item, then by
 * where it stands in that order. A stable sort by rank does both, since each
 * stack's worst item is the first of its items the sorted list reaches.
 */
export function groupAttentionByStack(items: AttentionItem[]): StackItems[] {
  const ranked = [...items].sort((a, b) => RANK.indexOf(troubleOf(a)) - RANK.indexOf(troubleOf(b)));
  const byStack = new Map<string, StackItems>();
  for (const item of ranked) {
    const group = byStack.get(item.stack.id) ?? { stack: item.stack, items: [] };
    group.items.push(item);
    byStack.set(item.stack.id, group);
  }
  return [...byStack.values()];
}

/** Each stack template's item, if it has one. A template whose destroy
    failed has two while its next destroy's plan waits (#576), and the plan
    is the one a person can act on, as the status label ranks them. */
export function attentionByStackTemplate(items: AttentionItem[]): Map<string, AttentionItem> {
  const byTemplate = new Map(items.map((item) => [item.stack_template.id, item]));
  for (const item of items) {
    if (item.kind === "waiting_approval") byTemplate.set(item.stack_template.id, item);
  }
  return byTemplate;
}

const TROUBLE_LABELS: Record<Trouble, string> = {
  applyFailed: "apply failed",
  destroyFailed: "destroy failed",
  planFailed: "plan failed",
  waiting: "plan to approve"
};

/** What is wrong with a template, worst first, as its Chip's tone and words. */
export function troubleMarks(troubles: Trouble[]): { tone: "destructive" | "warning"; label: string }[] {
  return RANK.filter((trouble) => troubles.includes(trouble)).map((trouble) => ({
    tone: trouble === "waiting" ? "warning" : "destructive",
    label: TROUBLE_LABELS[trouble]
  }));
}

/**
 * The summary line: how many stacks need attention, then how many things
 * failed (every kind together; Needs attention tells them apart) and how many
 * plans wait. `failed` turns the line red. Null when nothing needs attention,
 * since an all-clear line is noise.
 */
export function attentionSummary(items: AttentionItem[]): { lead: string; breakdown: string; failed: boolean } | null {
  if (items.length === 0) {
    return null;
  }
  const stacks = new Set(items.map((item) => item.stack.id)).size;
  const waiting = items.filter((item) => item.kind === "waiting_approval").length;
  const failed = items.length - waiting;
  const parts: string[] = [];
  if (failed > 0) parts.push(`${failed} failed`);
  if (waiting > 0) parts.push(`${pluralCount(waiting, "plan", "plans")} to approve`);
  return {
    lead: `${pluralCount(stacks, "stack needs", "stacks need")} attention`,
    breakdown: parts.join(", "),
    failed: failed > 0
  };
}

/** Where an item's run is read, or null when it has none. */
export function attentionRunPath(item: AttentionItem): string | null {
  return item.run && stackTemplateRunPath(item.stack.id, item.stack_template.id, item.run.run_number);
}
