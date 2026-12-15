import type { TemplateRunExecution } from "../../api/types";

// The apply someone started by approving the run's plan: its actor is the
// approver, its start the moment they approved. An apply that follows a plan
// was approved; an auto-approved apply, the run's only phase, was started
// like a plan and approved by no one. Undefined until the run is approved, or
// until its executions arrive.
export function approvalOf(executions: TemplateRunExecution[] | undefined): TemplateRunExecution | undefined {
  if (!executions?.some((execution) => execution.phase === "plan")) {
    return undefined;
  }
  return executions.find((execution) => execution.phase === "apply");
}
