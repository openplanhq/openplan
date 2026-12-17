import { act, renderHook } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { apiRequestsMade } from "../../api/client";
import { buildMe } from "../../test/builders";
import { FakeEventSource, stubEventSource } from "../../test/eventSource";
import { json, problem, stubFetch } from "../../test/fetch";
import { useLiveTemplateRunLog } from "./useLiveTemplateRunLog";

const URL = "/v1/tenants/t1/template-runs/run-1/logs/plan-1/events";

let opened: FakeEventSource[];

beforeEach(() => {
  opened = stubEventSource();
});

function follow() {
  const hook = renderHook(() => useLiveTemplateRunLog(URL));
  const send = (type: string, data?: unknown) => act(() => opened[0].emit(type, data));
  return { ...hook, send, source: opened[0] };
}

describe("useLiveTemplateRunLog", () => {
  it("opens the log's stream", () => {
    follow();

    expect(opened.map((source) => source.url)).toEqual([URL]);
  });

  it("keeps each piece, in the order it came", () => {
    const { result, send } = follow();

    send("log", { data: "Initializing...\n", offset: 0, end: 16 });
    send("log", { data: "Plan: 1 to add\n", offset: 16, end: 31 });

    expect(result.current.pieces).toEqual(["Initializing...\n", "Plan: 1 to add\n"]);
  });

  it("counts the bytes streamed by the end the server gave the last piece", () => {
    const { result, send } = follow();

    // 5 characters, but the server counts 7 bytes: the end is taken as sent.
    send("log", { data: "héllo", offset: 0, end: 7 });

    expect(result.current.streamedBytes).toBe(7);
  });

  it("notes a gap when a piece starts past the bytes streamed so far", () => {
    const { result, send } = follow();

    send("log", { data: "a", offset: 0, end: 1 });
    send("log", { data: "c", offset: 2, end: 3 });

    expect(result.current.gap).toBe(true);
  });

  it("notes no gap when each piece starts where the last ended", () => {
    const { result, send } = follow();

    send("log", { data: "a", offset: 0, end: 1 });
    send("log", { data: "b", offset: 1, end: 2 });

    expect(result.current.gap).toBe(false);
  });

  it("skips an event whose data isn't JSON", () => {
    const { result, send } = follow();

    send("log", "not json");
    send("log", { data: "a", offset: 0, end: 1 });

    expect(result.current.pieces).toEqual(["a"]);
  });

  it("says when the output outgrew what streams live", () => {
    const { result, send } = follow();

    send("log_truncated");

    expect(result.current.truncated).toBe(true);
  });

  it.each(["complete", "lost"])("ends, and closes the stream, when the log is %s", (state) => {
    const { result, send, source } = follow();

    send("log_end", { state });

    expect([result.current.ended, source.readyState]).toEqual([state, FakeEventSource.CLOSED]);
  });

  it("keeps following when the server stops following but the command runs on", () => {
    const { result, send, source } = follow();

    send("log_end", { state: "live" });

    expect([result.current.ended, source.readyState]).toEqual([null, FakeEventSource.CONNECTING]);
  });

  it("does not fail on an error while the browser reconnects", () => {
    const { result, send } = follow();

    send("error");

    expect(result.current.failed).toBe(false);
  });

  it("fails once the browser has given up on the stream", () => {
    stubFetch(json(buildMe()));
    const { result, send, source } = follow();
    source.readyState = FakeEventSource.CLOSED;

    send("error");

    expect(result.current.failed).toBe(true);
  });

  // The server slides the session's idle bound on a stream's request as on
  // any other, so the session's expiry timer must count it (#410).
  it("counts each connection the server accepts as a request, reconnects too", () => {
    const { send } = follow();
    const before = apiRequestsMade();

    send("open");
    send("open");

    expect(apiRequestsMade() - before).toBe(2);
  });

  it("sends the person to sign in when the stream was refused for a lost session", async () => {
    const assign = vi.fn();
    vi.stubGlobal("location", { pathname: "/stacks/stack-1/templates/st-1/runs/3", search: "", assign });
    stubFetch(problem({ type: "about:blank", title: "Unauthorized", status: 401 }, 401));
    const { send, source } = follow();
    source.readyState = FakeEventSource.CLOSED;

    send("error");

    await vi.waitFor(() => expect(assign).toHaveBeenCalledWith("/signin?return_to=%2Fstacks%2Fstack-1%2Ftemplates%2Fst-1%2Fruns%2F3"));
  });

  it("asks the server nothing while the browser reconnects", () => {
    const requests = stubFetch();
    const { send } = follow();

    send("error");

    expect(requests).toEqual([]);
  });

  it("closes the stream when the page leaves", () => {
    const { unmount, source } = follow();

    unmount();

    expect(source.readyState).toBe(FakeEventSource.CLOSED);
  });
});
