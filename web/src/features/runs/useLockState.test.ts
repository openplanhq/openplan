import { renderHook, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { buildRun, buildStackView } from "../../test/builders";
import { json, problem, stubRoutes } from "../../test/fetch";
import { queryKeys } from "../../api/queryKeys";
import { sessionWrapper, testQueryClient } from "../../test/render";
import { useLockState } from "./lockReasons";

const runsPage = (...runs: ReturnType<typeof buildRun>[]) => json({ items: runs, next_cursor: null });

function lockStateWith(stack: Response, runs: Response, lifecycle = "active") {
  stubRoutes({ "/v1/tenants/tenant-1/stacks/stack-1": stack, "/v1/tenants/tenant-1/stack-templates/st-1/runs": runs });
  const queryClient = testQueryClient();
  return { queryClient, ...renderHook(() => useLockState("stack-1", { id: "st-1", lifecycle }), { wrapper: sessionWrapper(queryClient) }) };
}

describe("useLockState", () => {
  it("knows an operator may operate", async () => {
    const { result } = lockStateWith(json(buildStackView({ can_operate: true })), runsPage());

    await waitFor(() => expect(result.current.canOperate).toBe(true));
  });

  it("knows a viewer may not operate, once the stack has said so", async () => {
    const { queryClient, result } = lockStateWith(json(buildStackView({ can_operate: false })), runsPage());

    await waitFor(() => expect(queryClient.getQueryState(queryKeys.stack("tenant-1", "stack-1"))?.status).toBe("success"));

    expect(result.current.canOperate).toBe(false);
  });

  it("finds the unfinished run among the template's runs", async () => {
    const { result } = lockStateWith(json(buildStackView()), runsPage(buildRun({ id: "run-2", status: "waiting_approval" }), buildRun({ id: "run-1", status: "completed" })));

    await waitFor(() => expect(result.current.activeRun?.id).toBe("run-2"));
  });

  it("finds no run in flight once every run has finished", async () => {
    const { result } = lockStateWith(json(buildStackView()), runsPage(buildRun({ status: "completed" }), buildRun({ status: "failed" })));

    await waitFor(() => expect(result.current).toMatchObject({ runs: "success", activeRun: null }));
  });

  it("says the runs failed to load when their first read fails", async () => {
    const { result } = lockStateWith(json(buildStackView()), problem({ type: "about:blank", title: "Internal Server Error", status: 500 }, 500));

    await waitFor(() => expect(result.current.runs).toBe("error"));
  });

  it("carries the template's lifecycle", () => {
    const { result } = lockStateWith(json(buildStackView()), runsPage(), "destroying");

    expect(result.current.lifecycle).toBe("destroying");
  });
});
