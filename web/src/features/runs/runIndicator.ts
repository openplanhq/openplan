import { Ban, Check, Clock, Equal, FileText, Hourglass, LoaderCircle, TriangleAlert } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { TemplateRun, TemplateRunStep } from "../../api/types";
import type { StatusIndicator } from "../../shared/StatusLabel";

type RunFields = Pick<TemplateRun, "operation" | "status" | "plan_summary" | "auto_approve">;

// runHeadline says where a run is in one word from a fixed list (issue 795):
// queued, planning, applying, waiting for approval, approved, applied,
// planned, no changes, destroyed, plan failed, apply failed, discarded. A
// status names no step and no error, which belong on the run's page, and no
// operation, which the destroy tag beside the run number says. The one
// exception is destroyed: it says what the run left behind, as applied does.
// The words are lowercase, as openplan UI's status words are in rows and
// beside a title.
//
// A saved plan that someone discarded ends canceled, and reads as discarded;
// nothing else ends canceled, since a run ended by hand ends failed.
//
// A plan run only ever plans, so it reads as planning until it ends. An
// auto-approved apply run never plans on its own, so it reads as applying
// throughout. Any other run has plan counts only once a plan with changes has
// finished, so one that has them and is still working is applying; failedPhase
// says which half a failed one failed.
function runHeadline(run: RunFields): string {
  if (run.status === "queued") {
    return "queued";
  }
  if (run.operation === "plan") {
    return planRunHeadline(run);
  }
  if (run.auto_approve) {
    return autoApprovedRunHeadline(run);
  }

  const planned = run.plan_summary !== null && run.plan_summary !== undefined;

  switch (run.status) {
    case "waiting_approval":
      return "waiting for approval";
    case "approved":
      return "approved";
    case "completed":
      if (!planned) {
        return "no changes";
      }
      return run.operation === "destroy" ? "destroyed" : "applied";
    case "failed":
      return failedPhase(run) === "plan" ? "plan failed" : "apply failed";
    case "canceled":
      return "discarded";
    default:
      return planned ? "applying" : "planning";
  }
}

/** What failed in a failed run: its plan, or its apply. A plan run only
    plans. Any other run plans first unless auto-approved, so one that failed
    with no plan failed planning and changed nothing. The attention list
    counts failures by this too, so it and the run's headline agree. */
export function failedPhase(run: Pick<RunFields, "operation" | "plan_summary" | "auto_approve">): "plan" | "apply" {
  if (run.operation === "plan") {
    return "plan";
  }
  return run.auto_approve || run.plan_summary ? "apply" : "plan";
}

function planRunHeadline(run: Pick<TemplateRun, "status" | "plan_summary">): string {
  switch (run.status) {
    case "completed":
      return run.plan_summary ? "planned" : "no changes";
    case "failed":
      return "plan failed";
    default:
      return "planning";
  }
}

function autoApprovedRunHeadline(run: Pick<TemplateRun, "status">): string {
  switch (run.status) {
    case "completed":
      return "applied";
    case "failed":
      return "apply failed";
    default:
      return "applying";
  }
}

const STEP_LABELS: Record<TemplateRunStep, string> = {
  waiting_for_executor: "waiting for an executor",
  preparing_workspace: "preparing workspace",
  fetching_source: "fetching source",
  restoring_plan: "restoring saved plan",
  initializing: "initializing",
  selecting_workspace: "selecting workspace",
  planning: "planning",
  saving_plan: "saving plan",
  applying: "applying"
};

// Steps the status already names: a "planning" step under planning says nothing.
const STATUS_STEPS = new Set<TemplateRunStep>(["planning", "applying"]);

/**
 * The step a running run is on, or the one a failed run failed on, in words,
 * for the run's page: a slow clone reads as a clone there, since the status
 * never names a step. Null for any other run, a step the status already
 * names, and a step from a backend newer than this client.
 */
export function runStepLabel(run: Pick<TemplateRun, "status" | "step">): string | null {
  if ((run.status !== "running" && run.status !== "failed") || STATUS_STEPS.has(run.step as TemplateRunStep)) {
    return null;
  }
  return STEP_LABELS[run.step as TemplateRunStep] ?? null;
}

// A finished run's icon says what it left behind: nothing changed, a plan to
// read, or changes made.
const COMPLETED_ICONS: Record<string, LucideIcon> = {
  "no changes": Equal,
  planned: FileText
};

/**
 * openplan UI's status for one run. Only a plan waiting for approval and a
 * failure are coloured; a run queued or still working stays grey.
 */
export function runIndicator(run: RunFields): StatusIndicator {
  const label = runHeadline(run);
  switch (run.status) {
    case "queued":
      return { label, icon: Clock, tone: "settled", strong: false };
    case "waiting_approval":
      return { label, icon: Hourglass, tone: "attention", strong: true };
    case "failed":
      return { label, icon: TriangleAlert, tone: "failed", strong: true };
    case "canceled":
      return { label, icon: Ban, tone: "idle", strong: false };
    case "completed":
      return { label, icon: COMPLETED_ICONS[label] ?? Check, tone: "settled", strong: false };
    default:
      return { label, icon: LoaderCircle, tone: "settled", strong: false };
  }
}

// runProgressTag changes whenever a run moves: a new status, or a new step
// within one. Queries that must refresh as a run progresses, such as its
// logs, key on it.
export function runProgressTag(run: Pick<TemplateRun, "status" | "step">): string {
  return `${run.status}:${run.step}`;
}
