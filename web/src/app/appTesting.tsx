import { QueryClientProvider } from "@tanstack/react-query";
import { act, render } from "@testing-library/react";
import { RouterProvider } from "react-router";
import { buildMe } from "../test/builders";
import { json, page, stubRoutes } from "../test/fetch";
import type { Answer } from "../test/fetch";
import { testQueryClient } from "../test/render";
import { router } from "./router";

// The whole app, from its router down, against a server that only answers.
// Shared by the tests of its addresses (router) and of what every page does
// (everyPage).

export const STACKS = "/v1/tenants/tenant-1/stacks";
export const STACK = `${STACKS}/stack-1`;
export const TEMPLATES = "/v1/tenants/tenant-1/templates";

/** The app at url, signed in as me, against a server with no stacks but what
    more answers. Its query client fails at once, unless given the app's own. */
export async function openApp(url: string, me = buildMe(), more: Record<string, Answer> = {}, queryClient = testQueryClient()) {
  const requests = stubRoutes({
    "/v1/me": json(me),
    "/v1/version": json({ version: "v0.6.0" }),
    [STACKS]: page([]),
    "/v1/tenants/tenant-1/attention": page([]),
    [TEMPLATES]: page([]),
    ...more
  });
  await act(() => router.navigate(url));
  render(
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  );
  return requests;
}
