import { Check, Diff, Hourglass, LoaderCircle, Minus, TriangleAlert } from "lucide-react";
import type { AttentionItem, StackTemplate } from "../../api/types";
import { formatDateTime, formatTimestamp } from "../../shared/formatTimestamp";
import StatusLabel from "../../shared/StatusLabel";
import type { StatusIndicator } from "../../shared/StatusLabel";
import { failedOperation } from "./attention";
import { stackTemplateStatus } from "./stackWorkflow";
import type { StatusTone } from "./stackWorkflow";

const BY_TONE: Record<StatusTone, Omit<StatusIndicator, "label">> = {
  settled: { icon: Check, tone: "success", strong: false },
  waiting: { icon: Diff, tone: "attention", strong: false },
  unapplied: { icon: Minus, tone: "idle", strong: false },
  failed: { icon: TriangleAlert, tone: "failed", strong: true },
  progress: { icon: LoaderCircle, tone: "settled", strong: false }
};

// A plan waits while its run does, which only the attention list knows. The
// template's pending plan won't do: it stays pending through the apply it
// becomes, until that ends (issue 567). The list polls slowly, but the
// stack's page refreshes it as a plan starts to wait, and Approve and
// Discard refresh it as one stops.
function isWaiting(attention: AttentionItem | undefined): attention is AttentionItem & { kind: "waiting_approval" } {
  return attention?.kind === "waiting_approval";
}

/**
 * openplan UI's status for one installed template. A plan waiting for
 * approval outranks the live state: it is the one thing a person can act on.
 * Everything else is stackTemplateStatus, drawn with an icon instead of a dot.
 */
function stackTemplateIndicator(stackTemplate: StackTemplate, attention: AttentionItem | undefined): StatusIndicator {
  if (isWaiting(attention)) {
    return { label: "waiting for approval", icon: Hourglass, tone: "attention", strong: true };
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
 * The event a row dates: a waiting plan, then a failed run (only with its
 * time: a failed destroy without one has nothing to say), then the last
 * apply. Nothing while a destroy runs, rather than the apply it is undoing.
 */
export function stackTemplateEvent(stackTemplate: StackTemplate, attention: AttentionItem | undefined): StackTemplateEvent | null {
  if (isWaiting(attention)) {
    return attention.at ? { verb: "Planned", at: attention.at } : { verb: "Planned" };
  }
  if (stackTemplate.lifecycle === "failed" || attention?.kind === "run_failed") {
    return attention?.at ? { verb: "Failed", at: attention.at } : null;
  }
  if (stackTemplate.lifecycle === "destroying" || !stackTemplate.last_applied_at) {
    return null;
  }
  return { verb: "Applied", at: stackTemplate.last_applied_at };
}

/** What last happened to the template, as the stack page's list and panel write it. */
export function stackTemplateActivity(stackTemplate: StackTemplate, attention: AttentionItem | undefined): string {
  const event = stackTemplateEvent(stackTemplate, attention);
  if (event === null) {
    // Only a template nothing is happening to was never applied.
    const busy = stackTemplate.lifecycle === "failed" || stackTemplate.lifecycle === "destroying" || attention?.kind === "run_failed";
    return !busy && stackTemplate.live_state === "never" ? "Never applied" : "";
  }
  if (!event.at) {
    return event.verb;
  }
  // An apply is dated to the day; a plan or a failure, usually recent, to the minute.
  return `${event.verb} ${event.verb === "Applied" ? formatTimestamp(event.at) : formatDateTime(event.at)}`;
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
