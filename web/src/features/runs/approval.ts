import type { TemplateRun, TemplateRunExecution } from "../../api/types";

// Who approved a run's apply, and when. An auto-approved run was approved by
// whoever started it, as they started it: auto-approve is an approval given
// in advance, which takes the same access as approving a plan (StartTemplateRun
// in internal/app/service.go records it then).
export interface Approval {
  actorDisplayName: string;
  at: string;
  auto: boolean;
}

// The run's approval, from the run itself when it was auto-approved, so it
// shows from the start, or from the apply someone started by approving its
// plan. Undefined until that plan is approved, or until the run's executions
// arrive.
export function approvalOf(run: Pick<TemplateRun, "auto_approve" | "trigger_actor_display_name" | "created_at" | "executions">): Approval | undefined {
  if (run.auto_approve) {
    return { actorDisplayName: run.trigger_actor_display_name, at: run.created_at, auto: true };
  }
  const apply = approvedApply(run.executions);
  return apply && { actorDisplayName: apply.actor_display_name, at: apply.started_at, auto: false };
}

// The apply someone started by approving the run's plan: its actor is the
// approver, its start the moment they approved. An apply that follows a plan
// was approved; an auto-approved apply, the run's only phase, was started
// like a plan, and its approval is the run's (approvalOf).
export function approvedApply(executions: TemplateRunExecution[] | undefined): TemplateRunExecution | undefined {
  if (!executions?.some((execution) => execution.phase === "plan")) {
    return undefined;
  }
  return executions.find((execution) => execution.phase === "apply");
}
