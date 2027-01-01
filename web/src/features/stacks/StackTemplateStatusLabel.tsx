import { Check, Diff, LoaderCircle, Minus, TriangleAlert } from "lucide-react";
import { isMovingRun } from "../../api/polling";
import type { AttentionItem, StackTemplate } from "../../api/types";
import StatusLabel from "../../shared/StatusLabel";
import type { StatusIndicator } from "../../shared/StatusLabel";
import { runIndicator } from "../runs/runIndicator";
import { failedOperation } from "./attention";
import { stackTemplateStatus } from "./stackWorkflow";
import type { StatusTone } from "./stackWorkflow";

const BY_TONE: Record<StatusTone, Omit<StatusIndicator, "label">> = {
  settled: { icon: Check, tone: "success", strong: false },
  waiting: { icon: Diff, tone: "attention", strong: false },
  unapplied: { icon: Minus, tone: "idle", strong: false },
  failed: { icon: TriangleAlert, tone: "failed", strong: true }
};

/** Whether a plan of the template waits for approval. Its pending plan can't
    say: it stays pending through the apply it becomes, until that ends. */
export function isWaiting({ active_run }: StackTemplate): boolean {
  return active_run?.status === "waiting_approval";
}

/**
 * What openplan is doing to the template right now, or null when nothing is
 * going: the run in the list of runs' own word, so the two always agree. A
 * plan that waits isn't going: it waits for a person. A destroy under way is
 * the exception to the word, since its run only says applying.
 */
export function goingIndicator({ lifecycle, active_run }: StackTemplate): StatusIndicator | null {
  if (lifecycle === "destroying") {
    return { label: "destroying", icon: LoaderCircle, tone: "settled", strong: false };
  }
  return active_run && isMovingRun(active_run) ? runIndicator(active_run) : null;
}

/**
 * openplan UI's status for one installed template. A run that hasn't finished
 * outranks what came before it: what it is doing, or that its plan waits for
 * a person. Everything else is stackTemplateStatus, drawn with an icon
 * instead of a dot.
 */
function stackTemplateIndicator(stackTemplate: StackTemplate, attention: AttentionItem | undefined): StatusIndicator {
  const unfinished = goingIndicator(stackTemplate) ?? (stackTemplate.active_run && runIndicator(stackTemplate.active_run));
  if (unfinished) {
    return unfinished;
  }
  // A plan or apply that failed last is what needs a person now, over the
  // live state it left behind, applied or not.
  if (attention?.kind === "run_failed") {
    return { label: `${failedOperation(attention)} failed`, ...BY_TONE.failed };
  }
  const status = stackTemplateStatus(stackTemplate);
  return { label: status.label, ...BY_TONE[status.tone] };
}

/** What last happened to a template, and when, if anything is worth dating. */
export interface StackTemplateEvent {
  verb: "Applied" | "Planned" | "Failed";
  /** Absent only for a waiting plan whose time is not on record. */
  at?: string;
}

/**
 * The event a row dates when nothing is going: a waiting plan, then a failed
 * run (only with its time: a failed destroy without one has nothing to say),
 * then the last apply.
 */
export function stackTemplateEvent(stackTemplate: StackTemplate, attention: AttentionItem | undefined): StackTemplateEvent | null {
  if (isWaiting(stackTemplate)) {
    return { verb: "Planned", at: stackTemplate.pending_plan_at };
  }
  if (stackTemplate.lifecycle === "failed" || attention?.kind === "run_failed") {
    return attention?.at ? { verb: "Failed", at: attention.at } : null;
  }
  return stackTemplate.last_applied_at ? { verb: "Applied", at: stackTemplate.last_applied_at } : null;
}

export default function StackTemplateStatusLabel({
  stackTemplate,
  attention,
  className
}: {
  stackTemplate: StackTemplate;
  attention: AttentionItem | undefined;
  className?: string;
}) {
  return <StatusLabel indicator={stackTemplateIndicator(stackTemplate, attention)} className={className} />;
}
