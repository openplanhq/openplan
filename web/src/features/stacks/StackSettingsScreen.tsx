import { useRef, useState } from "react";
import { Trash2 } from "lucide-react";
import { Link, useNavigate, useParams } from "react-router";
import { apiErrorMessage, isProblem } from "../../api/problems";
import { useDeleteStackMutation, useStackQuery } from "../../api/queries";
import { ApiRequestError } from "../../api/client";
import { problemTypes } from "../../api/types";
import type { StackBlocker, StackTemplate } from "../../api/types";
import { useTenantID } from "../../auth/useTenantID";
import { buttonClass } from "../../shared/buttonClass";
import type { DeletedLocationState } from "../../shared/DeletedNote";
import ErrorPanel from "../../shared/ErrorPanel";
import InlineConfirm from "../../shared/InlineConfirm";
import EditStackSection from "./EditStackSection";
import SettingsSection from "./SettingsSection";
import StackSectionPanel from "./StackSectionPanel";
import { stackTemplateLabel } from "./stackWorkflow";
import { stackTemplatePath, stackTemplateRunPath } from "./templateSelection";
import { cn } from "@/lib/utils";

// /stacks/:stackId/settings: what can be done to the stack itself, changing
// what it is called and deleting it, in the panel beside its templates. As a
// template's Settings tab does for destroying it, it keeps the irreversible
// action a step away from everyday work.
//
// Delete asks first, in place, then calls the server, which decides: only it
// knows whether an apply ever started on each template. Refused, the page lists
// what has to be done first, a line a template, each a link to where it is
// done. Gone, the person is on /stacks, which says so. An answer that lands
// after they left the page moves nobody.
export default function StackSettingsScreen() {
  const { stackId = "" } = useParams<{ stackId: string }>();
  // Keyed, so a question asked about one stack is never put about another.
  return <StackSettings key={stackId} stackId={stackId} />;
}

function StackSettings({ stackId }: { stackId: string }) {
  const tenantID = useTenantID();
  const navigate = useNavigate();
  const stackQuery = useStackQuery(tenantID, stackId);
  const name = stackQuery.data?.stack.name ?? stackId;
  const deleteStack = useDeleteStackMutation(tenantID);
  const [asking, setAsking] = useState(false);
  const deleteRef = useRef<HTMLButtonElement>(null);

  function close() {
    setAsking(false);
    // The question that held focus is gone; Delete is where to ask it again.
    deleteRef.current?.focus();
  }

  return (
    <StackSectionPanel title="Settings" scope={`For ${name} itself. Each template in it has its own Settings.`}>
      <div className="flex min-w-0 flex-col gap-3">
        {stackQuery.data && <EditStackSection stack={stackQuery.data.stack} />}
        <SettingsSection
          title="Delete stack"
          description={`Removes ${name} for everyone. Destroy every template that was applied in it first.`}
          reason=""
          action={
            <button
              ref={deleteRef}
              type="button"
              aria-expanded={asking}
              className={cn(buttonClass("outline"), "text-destructive hover:text-destructive aria-expanded:text-destructive pointer-coarse:h-11")}
              onClick={() => {
                // Asking again would forget a delete still on its way.
                if (!deleteStack.isPending) {
                  deleteStack.reset();
                  setAsking(true);
                }
              }}
            >
              Delete
            </button>
          }
        />
        {asking && (
          <InlineConfirm
            question={`Delete ${name}?`}
            confirmLabel="Delete stack"
            confirmIcon={Trash2}
            busy={deleteStack.isPending}
            onConfirm={() =>
              deleteStack.mutate(stackId, {
                onSuccess: (deleted) => {
                  // Replace: Back must not return to the address of a stack that is gone.
                  const state: DeletedLocationState = deleted ? { deleted: name } : { gone: name };
                  navigate("/stacks", { replace: true, state });
                },
                onError: () => {
                  close();
                  // What is in the way may be news to the rail too.
                  void stackQuery.refetch();
                }
              })
            }
            onCancel={close}
          >
            Nobody will be able to open it or its runs again, and its Environment and AWS connections are erased. This can't be undone. Any roles
            made for it in AWS stay there until you delete their CloudFormation stacks (<span className="font-mono text-foreground">openplan-…</span>).
          </InlineConfirm>
        )}
        {deleteStack.isError && <Refusal error={deleteStack.error} name={name} stackId={stackId} templates={stackQuery.data?.templates ?? []} />}
      </div>
    </StackSectionPanel>
  );
}

function Refusal({ error, name, stackId, templates }: { error: Error; name: string; stackId: string; templates: StackTemplate[] }) {
  if (!(error instanceof ApiRequestError) || !isProblem(error, problemTypes.stackInUse)) {
    return <ErrorPanel title={`Could not delete ${name}`} details={apiErrorMessage(error, "Request failed")} />;
  }
  return (
    <ErrorPanel title={`Can't delete ${name} yet`}>
      Something in it may still be running. First:
      <ul aria-label="In the way" className="mt-1 flex flex-col gap-1">
        {error.blockers.map((blocker) => (
          <li key={blocker.stack_template_id}>
            <Link to={blockerPath(stackId, blocker)} className="font-medium text-primary wrap-anywhere hover:underline">
              {nextStep(blocker, blockerLabel(blocker, templates))}
            </Link>
          </li>
        ))}
      </ul>
    </ErrorPanel>
  );
}

// A template by the name the rail beside it uses, or by its key if the stack
// read here is from before it was installed.
function blockerLabel(blocker: StackBlocker, templates: StackTemplate[]): string {
  const stackTemplate = templates.find((candidate) => candidate.id === blocker.stack_template_id);
  return stackTemplate ? stackTemplateLabel(stackTemplate, templates) : blocker.key || blocker.stack_template_id;
}

// Where what is in the way is dealt with: the run, or the template's Settings,
// where Destroy is.
function blockerPath(stackId: string, blocker: StackBlocker): string {
  return blocker.run_number === undefined
    ? stackTemplatePath(stackId, blocker.stack_template_id, "settings")
    : stackTemplateRunPath(stackId, blocker.stack_template_id, blocker.run_number);
}

function nextStep(blocker: StackBlocker, template: string): string {
  switch (blocker.reason) {
    case "run_unfinished":
      return blocker.run_status === "waiting_approval"
        ? `Approve or discard run #${blocker.run_number} of ${template}`
        : `Wait for run #${blocker.run_number} of ${template} to finish`;
    case "destroy_failed":
      return `Destroy ${template} again`;
    default:
      return `Destroy ${template}`;
  }
}
