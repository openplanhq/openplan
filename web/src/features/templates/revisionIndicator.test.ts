import { LoaderCircle, TriangleAlert } from "lucide-react";
import { describe, expect, it } from "vitest";
import { revisionIndicator } from "./revisionIndicator";

describe("revisionIndicator", () => {
  it("says nothing for an active revision", () => {
    expect(revisionIndicator("active")).toBeNull();
  });

  it("reads waiting for validation, grey and moving", () => {
    expect(revisionIndicator("pending_validation")).toEqual({ label: "waiting for validation", icon: LoaderCircle, tone: "settled", strong: false });
  });

  it("reads validating, grey and moving", () => {
    expect(revisionIndicator("validating")).toEqual({ label: "validating", icon: LoaderCircle, tone: "settled", strong: false });
  });

  it("reads failed validation, strong, in the failed tone", () => {
    expect(revisionIndicator("invalid")).toEqual({ label: "failed validation", icon: TriangleAlert, tone: "failed", strong: true });
  });
});
