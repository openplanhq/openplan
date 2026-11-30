import { CircleHelp, Stamp } from "lucide-react";
import { describe, expect, it } from "vitest";
import { PLATFORM_ROLES, STACK_ROLES, roleDefinition, roleRank } from "./roles";

describe("role ladders", () => {
  // Highest first, as internal/authorization/authorization-model.fga defines them.
  it("orders the stack roles from owner down to viewer", () => {
    expect(STACK_ROLES.map((role) => role.value)).toEqual(["owner", "approver", "operator", "viewer"]);
  });

  it("orders the platform roles from admin down to viewer, without root, which is never granted", () => {
    expect(PLATFORM_ROLES.map((role) => role.value)).toEqual(["admin", "editor", "viewer"]);
  });
});

describe("roleDefinition", () => {
  it("is the known role's definition", () => {
    expect(roleDefinition(STACK_ROLES, "approver").icon).toBe(Stamp);
  });

  it("gives a role the UI doesn't know its raw word and the unknown icon", () => {
    expect(roleDefinition(STACK_ROLES, "auditor")).toEqual({ value: "auditor", description: "", icon: CircleHelp });
  });
});

describe("roleRank", () => {
  it("ranks the top of the ladder 0", () => {
    expect(roleRank(STACK_ROLES, "owner")).toBe(0);
  });

  it("ranks a lower role further down", () => {
    expect(roleRank(STACK_ROLES, "viewer")).toBe(3);
  });

  it("ranks an unknown role below every known one", () => {
    // The stack ladder has 4 roles, at 0 to 3.
    expect(roleRank(STACK_ROLES, "auditor")).toBe(4);
  });
});
