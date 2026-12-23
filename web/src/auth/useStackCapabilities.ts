import { classifyQueryError } from "../api/problems";
import { useStackQuery } from "../api/queries";
import { useTenantID } from "./useTenantID";
import type { StackCapabilities } from "./types";

// What the person may do on a stack, or undefined until that is known. A read
// again that answers 404 keeps the stack last read in the cache, but it has
// been deleted since, or their access to it ended, so what they could do no
// longer counts. The first such answer says so; its retries only repeat it.
export function useStackCapabilities(stackId: string): StackCapabilities | undefined {
  const tenantID = useTenantID();
  const { data, error, failureReason } = useStackQuery(tenantID, stackId);
  return classifyQueryError(error ?? failureReason) === 404 ? undefined : data?.stack.effective_capabilities;
}
