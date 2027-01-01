import { useEffect } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { queryKeys } from "../../api/queryKeys";
import { useTemplateRunsQuery } from "../../api/queries";
import { useTenantID } from "../../auth/useTenantID";

// The stack and the open template's runs are each polled on their own, so
// either can be the first to see that a run started, moved or ended. When it
// is the stack, useStackQuery reads the runs again. When it is the runs, this
// reads the stack again, so the template's header doesn't trail the runs under
// it. That is also how a run started, approved or discarded here shows there:
// each of them reads the runs again. The panel calls it, so it runs on every
// tab.
//
// What needs attention comes after the stack: it drops a failure as soon as a
// new run starts, and until the stack shows that run, the template would read
// as if neither had happened.
export function useRefreshStackOnRunChange(stackId: string, stackTemplateId: string): void {
  const tenantID = useTenantID();
  const queryClient = useQueryClient();
  const newestRun = useTemplateRunsQuery(tenantID, stackTemplateId).data?.[0];
  const moved = newestRun && `${newestRun.id}:${newestRun.status}`;

  useEffect(() => {
    if (moved === undefined) {
      return;
    }
    void queryClient
      .invalidateQueries({ queryKey: queryKeys.stack(tenantID, stackId) })
      .then(() => queryClient.invalidateQueries({ queryKey: queryKeys.attention(tenantID) }));
  }, [moved, stackId, tenantID, queryClient]);
}
