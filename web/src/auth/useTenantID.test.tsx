import { renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it } from "vitest";
import { buildMe } from "../test/builders";
import { AuthContext, useAuth } from "./AuthContext";
import { useTenantID } from "./useTenantID";

function session(me: ReturnType<typeof buildMe> | null) {
  return ({ children }: { children: ReactNode }) => (
    <AuthContext.Provider value={{ me, status: me ? "authenticated" : "loading", login: () => {}, logout: () => {} }}>{children}</AuthContext.Provider>
  );
}

describe("useTenantID", () => {
  it("is the tenant /v1/me reports", () => {
    const { result } = renderHook(() => useTenantID(), { wrapper: session(buildMe({ tenant_id: "acme" })) });

    expect(result.current).toBe("acme");
  });

  it("throws outside a loaded session, rather than calling the API for no tenant", () => {
    expect(() => renderHook(() => useTenantID(), { wrapper: session(null) })).toThrow("useTenantID must be used within a loaded session");
  });
});

describe("useAuth", () => {
  it("throws outside the session provider", () => {
    expect(() => renderHook(() => useAuth())).toThrow("useAuth must be used within an AuthProvider");
  });
});
