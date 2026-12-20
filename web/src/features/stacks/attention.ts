import type { AttentionItem } from "../../api/types";
import { pluralCount } from "../../shared/plural";
import { failedPhase } from "../runs/runIndicator";
import { stackTemplateRunPath } from "./templateSelection";

// What needs a person, counted the ways the stacks screens show it.

export interface StackAttention {
  waiting: number;
  destroyFailed: number;
  planFailed: number;
  applyFailed: number;
}

/** What failed in a run_failed item's run: its plan, or its apply. */
export function failedOperation(item: AttentionItem): "plan" | "apply" {
  return item.run ? failedPhase(item.run) : "plan";
}

/**
 * The kinds of trouble, worst first: a failed apply or destroy may have
 * changed real resources, a failed plan changed nothing, and a waiting plan
 * has changed nothing yet. The list rows' Chips and the order of a stack's
 * items read this rank.
 */
const RANK = ["applyFailed", "destroyFailed", "planFailed", "waiting"] as const satisfies readonly (keyof StackAttention)[];

/** Which kind of trouble an item is, failed runs by operation. */
function attentionKind(item: AttentionItem): keyof StackAttention {
  if (item.kind === "waiting_approval") return "waiting";
  if (item.kind === "destroy_failed") return "destroyFailed";
  return failedOperation(item) === "apply" ? "applyFailed" : "planFailed";
}

/** Counts each stack's items, by kind. A stack with none has no entry. */
export function attentionByStack(items: AttentionItem[]): Map<string, StackAttention> {
  const byStack = new Map<string, StackAttention>();
  for (const item of items) {
    const counts = byStack.get(item.stack.id) ?? { waiting: 0, destroyFailed: 0, planFailed: 0, applyFailed: 0 };
    counts[attentionKind(item)] += 1;
    byStack.set(item.stack.id, counts);
  }
  return byStack;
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
  const ranked = [...items].sort((a, b) => RANK.indexOf(attentionKind(a)) - RANK.indexOf(attentionKind(b)));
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

/** One kind of trouble on a list row: its Chip's tone and words, and how
    many items it stands for. */
export interface AttentionMark {
  tone: "destructive" | "warning";
  label: string;
  count: number;
}

/**
 * A stack's (or a template's, `single`) trouble in RANK order, kinds with none
 * left out. A template has at most one plan waiting, so its row gives no count.
 */
export function attentionMarks(attention: StackAttention, single = false): AttentionMark[] {
  const labels: Record<keyof StackAttention, (count: number) => string> = {
    applyFailed: (count) => runFailedChipLabel("apply", count),
    destroyFailed: (count) => runFailedChipLabel("destroy", count),
    planFailed: (count) => runFailedChipLabel("plan", count),
    waiting: (count) => (single ? "plan to approve" : waitingChipLabel(count))
  };
  return RANK.filter((kind) => attention[kind] > 0).map((kind) => ({
    tone: kind === "waiting" ? "warning" : "destructive",
    label: labels[kind](attention[kind]),
    count: attention[kind]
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
  const stacks = attentionByStack(items);
  let failed = 0;
  let waiting = 0;
  for (const counts of stacks.values()) {
    failed += counts.applyFailed + counts.destroyFailed + counts.planFailed;
    waiting += counts.waiting;
  }
  const parts: string[] = [];
  if (failed > 0) parts.push(`${failed} failed`);
  if (waiting > 0) parts.push(waitingChipLabel(waiting));
  return {
    lead: `${pluralCount(stacks.size, "stack needs", "stacks need")} attention`,
    breakdown: parts.join(", "),
    failed: failed > 0
  };
}

/** A list row's chip text for its waiting plans. */
function waitingChipLabel(waiting: number): string {
  return `${pluralCount(waiting, "plan", "plans")} to approve`;
}

/** A list row's chip text for its failed plans, applies or destroys: the
    word alone for one. */
function runFailedChipLabel(operation: "plan" | "apply" | "destroy", failed: number): string {
  if (failed === 1) {
    return `${operation} failed`;
  }
  return `${failed} ${operation === "apply" ? "applies" : `${operation}s`} failed`;
}

/** Where an item's run is read, or null when it has none. */
export function attentionRunPath(item: AttentionItem): string | null {
  return item.run && stackTemplateRunPath(item.stack.id, item.stack_template.id, item.run.run_number);
}
