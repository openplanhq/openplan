import { describe, expect, it } from "vitest";
import { buildRevision } from "../../test/builders";
import { githubLinks, rootPathOf, templateSource } from "./templateLinks";

const sha = "0123456789abcdef0123456789abcdef01234567";

describe("githubLinks", () => {
  it("links the repository, its ref, the module's folder and the commit", () => {
    const revision = buildRevision({ repo_owner: "acme", repo_name: "infra", source_ref: "main", root_path: "modules/eks", resolved_commit_sha: sha });

    expect(githubLinks(revision)).toEqual({
      repository: "https://github.com/acme/infra",
      ref: "https://github.com/acme/infra/tree/main",
      tree: "https://github.com/acme/infra/tree/main/modules/eks",
      commit: `https://github.com/acme/infra/commit/${sha}`
    });
  });

  it("links the ref itself as the tree of a module at the root", () => {
    const links = githubLinks(buildRevision({ source_ref: "main", root_path: "." }));

    expect(links.tree).toBe(links.ref);
  });

  it("keeps a ref's slashes while encoding each segment", () => {
    // "#" would end the URL early and " " is not allowed in one.
    expect(githubLinks(buildRevision({ source_ref: "release/1.2 #3", root_path: "" })).ref).toBe("https://github.com/acme/infra/tree/release/1.2%20%233");
  });

  it("drops the . and empty segments of a root path", () => {
    expect(githubLinks(buildRevision({ source_ref: "main", root_path: "./modules//eks/" })).tree).toBe("https://github.com/acme/infra/tree/main/modules/eks");
  });

  it("trims the owner, name and commit", () => {
    const links = githubLinks(buildRevision({ repo_owner: " acme ", repo_name: " infra ", resolved_commit_sha: ` ${sha} ` }));

    expect(links.commit).toBe(`https://github.com/acme/infra/commit/${sha}`);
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
