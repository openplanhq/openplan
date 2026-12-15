import type { ReactNode } from "react";
import { useParams } from "react-router-dom";
import { useCredentials, useStackQuery } from "../../api/queries";
import { useTenantID } from "../../auth/useTenantID";
import { useQueryErrorBoundary } from "../../shared/queryErrorBoundary";
import EnvironmentTabs from "./EnvironmentTabs";
import LoadError from "../../shared/LoadError";
import LoadingLine from "../../shared/LoadingLine";
import StackSectionPanel from "./StackSectionPanel";

// /stacks/:stackId/environment: the stack's Secrets and Variables tabs, in
// the panel beside its templates, where a template's own Environment tab is
// drawn too.
export default function EnvironmentScreen() {
  const tenantID = useTenantID();
  const { stackId = "" } = useParams<{ stackId: string }>();
  const stackName = useStackQuery(tenantID, stackId).data?.stack.name ?? stackId;
  const { list, create, remove } = useCredentials(tenantID, { scope: "stacks", id: stackId });
  const boundary = useQueryErrorBoundary(list.error);
  // A list that never arrived is not an empty one, so the tabs and their form
  // wait for it rather than invite a second copy of an entry. A failed refetch
  // keeps the list it had.
  const failed = list.status === "error" && list.data === undefined;

  // A refusal fills the panel on its own, as the route's guard draws one,
  // rather than sitting under the section's title.
  if (failed && boundary !== null) {
    return <>{boundary}</>;
  }

  let content: ReactNode;
  if (list.status === "pending") {
    content = (
      <LoadingLine>Loading environment…</LoadingLine>
    );
  } else if (failed) {
    content = (
      <LoadError error={list.error} onRetry={() => void list.refetch()}>
        Something went wrong while loading the environment.
      </LoadError>
    );
  } else {
    content = (
      <EnvironmentTabs
        secrets={{
          emptyTitle: "No secrets in this environment",
          emptyDescription: "Secrets added here are available to every template in this stack."
        }}
        variables={{
          emptyTitle: "No variables in this environment",
          emptyDescription: "Variables added here are available to every template in this stack."
        }}
        credentials={list.data ?? []}
        loading={list.isPending}
        busy={create.isPending || remove.isPending}
        onCreate={async (credential) => {
          await create.mutateAsync(credential);
        }}
        onDelete={(id) => remove.mutateAsync(id)}
      />
    );
  }

  return (
    <StackSectionPanel title="Environment" scope={`Every template in ${stackName} runs with these. A template's own Environment overrides any of the same name.`}>
      {content}
    </StackSectionPanel>
  );
}
