import { QueryClient } from "@tanstack/react-query";
import { describe, expect, it } from "vitest";
import { queryKeys } from "./queryKeys";

// The keys' contract is what invalidating one reaches, so these go through a
// real QueryClient rather than comparing arrays.
function cacheWith(...keys: (readonly unknown[])[]): QueryClient {
  const client = new QueryClient();
  for (const key of keys) {
    client.setQueryData(key, "cached");
  }
  return client;
}

function isInvalidated(client: QueryClient, key: readonly unknown[]): boolean | undefined {
  return client.getQueryState(key)?.isInvalidated;
}

describe("queryKeys", () => {
  it("invalidating a tenant's stacks reaches every filtered page of its list", async () => {
    const client = cacheWith(queryKeys.stackList("t1", ""), queryKeys.stackList("t1", "pay"));

    await client.invalidateQueries({ queryKey: queryKeys.stacks("t1") });

    expect([isInvalidated(client, queryKeys.stackList("t1", "")), isInvalidated(client, queryKeys.stackList("t1", "pay"))]).toEqual([true, true]);
  });

  it("invalidating one tenant's stacks leaves another tenant's alone", async () => {
    const client = cacheWith(queryKeys.stackList("t2", ""));

    await client.invalidateQueries({ queryKey: queryKeys.stacks("t1") });

    expect(isInvalidated(client, queryKeys.stackList("t2", ""))).toBe(false);
  });

  it("invalidating a tenant's templates reaches each template under the list", async () => {
    const client = cacheWith(queryKeys.template("t1", "tpl-1"));

    await client.invalidateQueries({ queryKey: queryKeys.templates("t1") });

    expect(isInvalidated(client, queryKeys.template("t1", "tpl-1"))).toBe(true);
  });

  it("invalidating the templates list exactly leaves each template alone", async () => {
    const client = cacheWith(queryKeys.templates("t1"), queryKeys.template("t1", "tpl-1"));

    await client.invalidateQueries({ queryKey: queryKeys.templates("t1"), exact: true });

    expect(isInvalidated(client, queryKeys.template("t1", "tpl-1"))).toBe(false);
  });

  it("invalidating one stack leaves the stacks list alone", async () => {
    const client = cacheWith(queryKeys.stackList("t1", ""));

    await client.invalidateQueries({ queryKey: queryKeys.stack("t1", "stack-1") });

    expect(isInvalidated(client, queryKeys.stackList("t1", ""))).toBe(false);
  });

  it("keeps a user search's query at index 2, where the search's placeholder reads it", () => {
    expect(queryKeys.userSearch("t1", "stack-1", "ada")[2]).toBe("ada");
  });
});
