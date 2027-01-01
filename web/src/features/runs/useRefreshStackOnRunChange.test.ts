import { renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { queryKeys } from "../../api/queryKeys";
import type { TemplateRunStatus } from "../../api/types";
import { buildRun, buildStackView } from "../../test/builders";
import { json, stubFetch } from "../../test/fetch";
import { sessionWrapper, testQueryClient } from "../../test/render";
import { useRefreshStackOnRunChange } from "./useRefreshStackOnRunChange";

// The stack's page and the attention list are loaded; the template's newest
// run is in the given state.
async function withNewestRun(status: TemplateRunStatus) {
  stubFetch(json({ items: [buildRun({ id: "run-2", status }), buildRun({ id: "run-1", status: "completed" })], next_cursor: null }));
  const queryClient = testQueryClient();
  queryClient.setQueryData(queryKeys.stack("tenant-1", "stack-1"), buildStackView());
  queryClient.setQueryData(queryKeys.attention("tenant-1"), []);
  renderHook(() => useRefreshStackOnRunChange("stack-1", "st-1"), { wrapper: sessionWrapper(queryClient) });
  await waitFor(() => expect(queryClient.getQueryState(queryKeys.templateRuns("tenant-1", "st-1"))?.status).toBe("success"));
  return queryClient;
}

function refreshed(queryClient: ReturnType<typeof testQueryClient>) {
  return [queryClient.getQueryState(queryKeys.stack("tenant-1", "stack-1"))?.isInvalidated, queryClient.getQueryState(queryKeys.attention("tenant-1"))?.isInvalidated];
}

describe("useRefreshStackOnRunChange", () => {
  it.each(["completed", "failed", "canceled"] as const)("refreshes the stack and attention once the newest run is %s", async (status) => {
    const queryClient = await withNewestRun(status);

    await waitFor(() => expect(refreshed(queryClient)).toEqual([true, true]));
  });

  // @openspec ui/installed-template#a-plan-starts-to-wait-while-you-look
  it("refreshes the stack and attention once the newest run waits for approval", async () => {
    const queryClient = await withNewestRun("waiting_approval");

    await waitFor(() => expect(refreshed(queryClient)).toEqual([true, true]));
  });

  // The header says what the run is doing, so it can't wait for the run to end.
  it.each(["queued", "running", "approved"] as const)("refreshes the stack and attention once the newest run is %s", async (status) => {
    const queryClient = await withNewestRun(status);

    await waitFor(() => expect(refreshed(queryClient)).toEqual([true, true]));
  });
});
