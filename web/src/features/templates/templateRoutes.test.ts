import { describe, expect, it } from "vitest";
import { templatePath, templateTabOf } from "./templateRoutes";

describe("templateTabOf", () => {
  it("puts the revisions route on Revisions", () => {
    expect(templateTabOf("/templates/tpl-1/revisions")).toBe("revisions");
  });

  it("puts anywhere else on the page on Variables", () => {
    expect(templateTabOf("/templates/tpl-1")).toBe("variables");
  });
});

describe("templatePath", () => {
  it("defaults to the Variables tab", () => {
    expect(templatePath("tpl-1")).toBe("/templates/tpl-1/variables");
  });

  it("encodes an id that is a JSON identity tuple", () => {
    expect(templatePath('["acme","infra"]', "revisions")).toBe("/templates/%5B%22acme%22%2C%22infra%22%5D/revisions");
  });
});
