import { describe, expect, it } from "vitest";
import { buildRevision } from "../../test/builders";
import { commitURL, moduleTreeURL, refURL, repositoryURL, rootPathOf, templateSource } from "./templateLinks";

const sha = "0123456789abcdef0123456789abcdef01234567";

describe("GitHub links", () => {
  const revision = buildRevision({ repo_owner: "acme", repo_name: "infra", source_ref: "main", root_path: "modules/eks", resolved_commit_sha: sha });

  it("links the repository", () => {
    expect(repositoryURL(revision)).toBe("https://github.com/acme/infra");
  });

  it("links the ref", () => {
    expect(refURL(revision)).toBe("https://github.com/acme/infra/tree/main");
  });

  it("links the module's folder at its ref", () => {
    expect(moduleTreeURL(revision)).toBe("https://github.com/acme/infra/tree/main/modules/eks");
  });

  it("links the commit", () => {
    expect(commitURL(revision)).toBe(`https://github.com/acme/infra/commit/${sha}`);
  });

  it("links the ref itself as the folder of a module at the root", () => {
    expect(moduleTreeURL(buildRevision({ source_ref: "main", root_path: "." }))).toBe("https://github.com/acme/infra/tree/main");
  });

  it("keeps a ref's slashes while encoding each segment", () => {
    // "#" would end the URL early and " " is not allowed in one.
    expect(moduleTreeURL(buildRevision({ source_ref: "release/1.2 #3", root_path: "" }))).toBe("https://github.com/acme/infra/tree/release/1.2%20%233");
  });

  it("drops the . and empty segments of a root path", () => {
    expect(moduleTreeURL(buildRevision({ source_ref: "main", root_path: "./modules//eks/" }))).toBe("https://github.com/acme/infra/tree/main/modules/eks");
  });

  it("trims the owner, name and commit", () => {
    expect(commitURL(buildRevision({ repo_owner: " acme ", repo_name: " infra ", resolved_commit_sha: ` ${sha} ` }))).toBe(`https://github.com/acme/infra/commit/${sha}`);
  });
});

describe("rootPathOf", () => {
  it.each(["", ".", "  .  "])("is null for a module at the root, written %j", (rootPath) => {
    expect(rootPathOf(rootPath)).toBeNull();
  });

  it("is the path as written, trimmed", () => {
    expect(rootPathOf(" modules/eks ")).toBe("modules/eks");
  });
});

describe("templateSource", () => {
  it("writes where a module lives as owner, repository and path", () => {
    expect(templateSource({ repo_owner: "acme", repo_name: "infra", root_path: "modules/eks" })).toBe("acme/infra/modules/eks");
  });

  it("writes a module at the repository's root as the repository alone", () => {
    expect(templateSource({ repo_owner: "acme", repo_name: "infra", root_path: "." })).toBe("acme/infra");
  });
});
