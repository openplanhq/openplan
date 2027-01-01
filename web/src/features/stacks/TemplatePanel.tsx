import { useEffect, useState } from "react";
import type { ReactNode } from "react";
import { Check } from "lucide-react";
import { Outlet, useParams } from "react-router";
import { useAttentionQuery, useStackQuery } from "../../api/queries";
import type { StackTemplate } from "../../api/types";
import { useTenantID } from "../../auth/useTenantID";
import StatusLabel from "../../shared/StatusLabel";
import { useRefreshStackOnRunChange } from "../runs/useRefreshStackOnRunChange";
import { attentionByStackTemplate } from "./attention";
import { StackTemplateContext } from "./stackTemplateContext";
import StackTemplateStatusLabel from "./StackTemplateStatusLabel";
import { stackTemplateLabel } from "./stackWorkflow";
import TemplateTabs from "./TemplateTabs";
import UpdateNotice from "./UpdateNotice";
import LoadError from "../../shared/LoadError";
import LoadingLine from "../../shared/LoadingLine";
import Separator from "../../shared/Separator";
import { cn } from "@/lib/utils";

// The right side of the stack's page: one template, its state and its tabs.
// It is the template's own page, inside the stack's. The route below it draws
// the tab into <Outlet />, except on the stack's index, which passes the
// default template's Runs tab as children.
//
// The stack's route guard has already loaded the stack, so the template is
// read from cache. The content is keyed on the template, so a tab's local
// state, such as unsaved variable edits, never carries over to another.
export default function TemplatePanel({ stackTemplateId, children }: { stackTemplateId?: string; children?: ReactNode }) {
  const tenantID = useTenantID();
  const params = useParams<{ stackId: string; stackTemplateId: string }>();
  const stackId = params.stackId ?? "";
  const id = stackTemplateId ?? params.stackTemplateId ?? "";
  const stackQuery = useStackQuery(tenantID, stackId);
  const templates = stackQuery.data?.templates ?? [];
  const found = templates.find((candidate) => candidate.id === id) ?? null;
  // A destroy that finishes takes its template out of the stack, while
  // whoever approved it may still be reading its run. A template this panel
  // has shown and then lost was destroyed: the panel keeps it, says so, and
  // drops the tabs, whose sections are gone with it.
  const [lastSeen, setLastSeen] = useState<StackTemplate | null>(null);
  if (found && found !== lastSeen) {
    setLastSeen(found);
  }
  const destroyed = !found && lastSeen?.id === id;
  const stackTemplate = found ?? (destroyed ? lastSeen : null);
  // A template the cached stack lacks may only be newer than it: one just
  // added, or added from another tab (#296). So the panel reads the stack
  // again, once per template and once per Retry, before it says the template
  // is not installed. That answer then stays while the stack is read on its
  // timer, rather than giving way to loading each time.
  const { status, error, refetch } = stackQuery;
  const [readAgainFor, setReadAgainFor] = useState("");
  const readAgain = !stackTemplate && readAgainFor !== id && status !== "pending";
  useEffect(() => {
    if (!readAgain) {
      return;
    }
    let wanted = true;
    void refetch().then(() => {
      if (wanted) {
        setReadAgainFor(id);
      }
    });
    return () => {
      wanted = false;
    };
  }, [readAgain, id, refetch]);
  // What needs a person on this template, which the status label reads.
  const attention = attentionByStackTemplate(useAttentionQuery(tenantID).data ?? []).get(id);
  useRefreshStackOnRunChange(stackId, stackTemplate?.id ?? "");

  if (!stackTemplate) {
    if (readAgainFor !== id) {
      return <LoadingLine className="px-7 py-6">Loading template…</LoadingLine>;
    }
    if (status === "error") {
      return (
        <LoadError live className="px-7 py-6" error={error} onRetry={() => setReadAgainFor("")}>
          Something went wrong while loading this stack.
        </LoadError>
      );
    }
    return (
      <p className="px-7 py-6 text-meta text-muted-foreground">
        That template is not installed on this stack.
      </p>
    );
  }

  return (
    <StackTemplateContext.Provider value={{ stackId, stackTemplate }}>
      <div className="flex min-w-0 flex-col">
        <div className={cn("flex flex-col gap-5 border-b border-divider px-7 pt-6", destroyed && "pb-6")}>
          <div className="flex min-w-0 flex-col gap-2">
            <h2 className="font-heading text-title wrap-anywhere">{stackTemplateLabel(stackTemplate, templates)}</h2>
            <div className="flex flex-wrap items-center gap-2 text-meta text-muted-foreground">
              {destroyed ? (
                <StatusLabel icon={Check} tone="settled">
                  destroyed
                </StatusLabel>
              ) : (
                <StackTemplateStatusLabel stackTemplate={stackTemplate} attention={attention} />
              )}
              <Separator />
              <span className="font-mono text-meta">{stackTemplate.source_ref}</span>
              {!destroyed && <UpdateNotice stackId={stackId} stackTemplate={stackTemplate} />}
            </div>
          </div>
          {!destroyed && <TemplateTabs stackId={stackId} stackTemplateId={stackTemplate.id} />}
        </div>
        <div key={stackTemplate.id} className="flex min-w-0 flex-col gap-5 px-7 pt-5 pb-7">
          {children ?? <Outlet />}
        </div>
      </div>
    </StackTemplateContext.Provider>
  );
}
