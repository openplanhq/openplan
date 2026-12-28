import { describe, expect, it } from "vitest";
import { buildRevision, buildTemplate } from "../../test/builders";
import {
  activeRevisions,
  defaultRevision,
  filterHits,
  templateLatest,
  matchesTemplateFilter,
  revisionSourceLabel,
  searchTemplates,
  sharedNameTags,
  shortCommitSHA,
  templateDisplayName,
  templateRootPathLabel,
  templatesByName,
  templatesWithRevision
} from "./templateWorkflow";

const names = (templates: { name: string }[]) => templates.map((t) => t.name);

describe("templatesWithRevision", () => {
  // @openspec ui/add-template#a-template-that-never-synced
  it("leaves out a template no sync has produced a revision for", () => {
    const templates = [buildTemplate({ id: "a", latest_template_revision_id: "rev-1" }), buildTemplate({ id: "b", latest_template_revision_id: "" })];

    expect(templatesWithRevision(templates).map((t) => t.id)).toEqual(["a"]);
  });
});

describe("templatesByName", () => {
  // @openspec ui/templates#the-order-of-the-list
  it("sorts by name, ignoring case", () => {
    expect(names(templatesByName([buildTemplate({ name: "dns" }), buildTemplate({ name: "Cache" })]))).toEqual(["Cache", "dns"]);
  });

  it("sorts numbers in names by value", () => {
    expect(names(templatesByName([buildTemplate({ name: "vpc-10" }), buildTemplate({ name: "vpc-2" })]))).toEqual(["vpc-2", "vpc-10"]);
  });

  it("keeps the API's order for equal names", () => {
    const templates = [buildTemplate({ id: "newer", name: "dns" }), buildTemplate({ id: "older", name: "DNS" })];

    expect(templatesByName(templates).map((t) => t.id)).toEqual(["newer", "older"]);
  });

  it("does not reorder the list it was given", () => {
    const templates = [buildTemplate({ name: "dns" }), buildTemplate({ name: "cache" })];

    templatesByName(templates);

    expect(names(templates)).toEqual(["dns", "cache"]);
  });
});

describe("activeRevisions", () => {
  it("keeps only active revisions, in the API's order", () => {
    const revisions = [
      buildRevision({ id: "r4", status: "validating" }),
      buildRevision({ id: "r3", status: "active" }),
      buildRevision({ id: "r2", status: "invalid" }),
      buildRevision({ id: "r1", status: "active" })
    ];

    expect(activeRevisions(revisions).map((r) => r.id)).toEqual(["r3", "r1"]);
  });
});

describe("defaultRevision", () => {
  // eks follows main, and its latest is main's newest commit. Revisions come
  // newest first, as the API lists them.
  const template = buildTemplate({ source_ref: "main", latest_template_revision_id: "main-2" });

  it("is the template's latest, past a newer commit from another branch", () => {
    const revisions = [buildRevision({ id: "feat-1", source_ref: "feat/x" }), buildRevision({ id: "main-2" })];

    expect(defaultRevision(template, revisions)?.id).toBe("main-2");
  });

  it("is the template's latest even when that commit was first synced from another branch", () => {
    // main fast-forwarded onto a commit feat/x's sync had already recorded.
    const revisions = [buildRevision({ id: "main-2", source_ref: "feat/x" })];

    expect(defaultRevision(template, revisions)?.id).toBe("main-2");
  });

  it("is the newest active revision on the template's own ref when its latest failed validation", () => {
    const revisions = [
      buildRevision({ id: "feat-1", source_ref: "feat/x" }),
      buildRevision({ id: "main-2", status: "invalid" }),
      buildRevision({ id: "main-1" })
    ];

    expect(defaultRevision(template, revisions)?.id).toBe("main-1");
  });

  it("is null when only another branch has an active revision", () => {
    const revisions = [buildRevision({ id: "feat-1", source_ref: "feat/x" }), buildRevision({ id: "main-2", status: "invalid" })];

    expect(defaultRevision(template, revisions)).toBeNull();
  });
});

describe("templateLatest", () => {
  const template = buildTemplate({ source_ref: "main", latest_template_revision_id: "main-2" });

  it("is the revision the template names latest, whatever its state", () => {
    const revisions = [buildRevision({ id: "feat-1", source_ref: "feat/x" }), buildRevision({ id: "main-2", status: "invalid" })];

    expect(templateLatest(template, revisions)?.id).toBe("main-2");
  });

  it("is the newest revision on the template's own ref before it names one", () => {
    const unnamed = buildTemplate({ source_ref: "main", latest_template_revision_id: "" });
    const revisions = [buildRevision({ id: "feat-1", source_ref: "feat/x" }), buildRevision({ id: "main-1" })];

    expect(templateLatest(unnamed, revisions)?.id).toBe("main-1");
  });

  it("is null when only another branch has a revision", () => {
    const unnamed = buildTemplate({ source_ref: "main", latest_template_revision_id: "" });

    expect(templateLatest(unnamed, [buildRevision({ id: "feat-1", source_ref: "feat/x" })])).toBeNull();
  });
});

describe("matchesTemplateFilter", () => {
  const template = buildTemplate({
    name: "Network",
    repo_owner: "acme",
    repo_name: "infra",
    root_path: "modules/vpc",
    source_ref: "feat/proxmox-instance-chart",
    description: "Shared VPC",
    tags: ["core"]
  });

  it("matches everything for an empty query", () => {
    expect(matchesTemplateFilter(template, "   ")).toBe(true);
  });

  it.each([
    ["the name, ignoring case", "netw"],
    ["the repository as owner/name", "acme/infra"],
    ["the root path", "modules/"],
    ["where the code lives, from the repository into the path", "infra/modules"],
    ["the branch", "feat/"],
    ["the description", "shared"],
    ["a tag", "core"]
  ])("matches %s", (_, query) => {
    expect(matchesTemplateFilter(template, query)).toBe(true);
  });

  it("ignores the spaces around the query", () => {
    expect(matchesTemplateFilter(template, "  vpc  ")).toBe(true);
  });

  it("refuses a query found nowhere", () => {
    expect(matchesTemplateFilter(template, "redis")).toBe(false);
  });
});

describe("searchTemplates", () => {
  it("lists every template by name when nothing is typed", () => {
    expect(names(searchTemplates([buildTemplate({ name: "dns" }), buildTemplate({ name: "cache" })], " ").map((m) => m.template))).toEqual(["cache", "dns"]);
  });

  // @openspec ui/add-template#what-you-type
  it("requires every word to match", () => {
    expect(searchTemplates([buildTemplate({ name: "redis" })], "redis cluster")).toEqual([]);
  });

  it("marks the letters of a name a word matched as a run", () => {
    expect(searchTemplates([buildTemplate({ name: "network" })], "work")[0].nameHits).toEqual([3, 4, 5, 6]);
  });

  // @openspec ui/add-template#a-few-letters-of-a-name
  it("matches a name's letters in order, apart", () => {
    // e, k and c of "eks-cluster" at 0, 1 and 4.
    expect(searchTemplates([buildTemplate({ name: "eks-cluster" })], "ekc")[0].nameHits).toEqual([0, 1, 4]);
  });

  // @openspec ui/add-template#a-few-letters-of-a-name
  it("refuses a name whose letters lie too far apart to be meant", () => {
    // "a" at 0 and "b" at 17: a span of 18, over the limit of 8 for two letters.
    expect(searchTemplates([buildTemplate({ name: "a-very-long-name-b" })], "ab")).toEqual([]);
  });

  // @openspec ui/add-template#what-you-type
  it("marks the letters of the repository a word matched", () => {
    // "redis" at 5 to 9 of "acme/redis".
    const template = buildTemplate({ name: "cache", repo_owner: "acme", repo_name: "redis" });

    expect(searchTemplates([template], "redis")[0].repositoryHits).toEqual([5, 6, 7, 8, 9]);
  });

  it("does not match the repository's letters apart", () => {
    const template = buildTemplate({ name: "cache", repo_owner: "acme", repo_name: "redis" });

    expect(searchTemplates([template], "rds")).toEqual([]);
  });

  // @openspec ui/add-template#what-you-type
  it("matches the root path as a run of letters", () => {
    const template = buildTemplate({ name: "cache", root_path: "modules/redis" });

    expect(searchTemplates([template], "redis")[0].pathHits).toEqual([8, 9, 10, 11, 12]);
  });

  // @openspec ui/add-template#the-best-match
  it("ranks a match in the name above a better one only in the repository", () => {
    // "redis" starts a word of "acme/redis" but sits inside "myredis": the
    // repository match scores higher on its own, and the name's still wins.
    const inRepository = buildTemplate({ name: "cache", repo_owner: "acme", repo_name: "redis" });
    const inName = buildTemplate({ name: "myredis", repo_name: "infra" });

    expect(names(searchTemplates([inRepository, inName], "redis").map((m) => m.template))).toEqual(["myredis", "cache"]);
  });

  // @openspec ui/add-template#the-start-of-a-word
  it("ranks a word starting a part of the name above one inside it", () => {
    // Both names are six letters with "net" at 3, and by name "a-xnet" comes
    // first: only starting a word puts "zz-net" ahead.
    const starts = buildTemplate({ name: "zz-net" });
    const inside = buildTemplate({ name: "a-xnet" });

    expect(names(searchTemplates([inside, starts], "net").map((m) => m.template))).toEqual(["zz-net", "a-xnet"]);
  });

  // @openspec ui/add-template#two-names-that-start-with-it
  it("ranks the shorter of two names a word starts", () => {
    const longer = buildTemplate({ name: "redis-operator" });
    const shorter = buildTemplate({ name: "redis" });

    expect(names(searchTemplates([longer, shorter], "redis").map((m) => m.template))).toEqual(["redis", "redis-operator"]);
  });
});

describe("templateDisplayName", () => {
  it("is the name when one is set", () => {
    expect(templateDisplayName({ name: " Network ", root_path: "modules/vpc", repo_name: "infra" })).toBe("Network");
  });

  it("falls back to the root path when the name is blank", () => {
    expect(templateDisplayName({ name: " ", root_path: "modules/vpc", repo_name: "infra" })).toBe("modules/vpc");
  });

  it("falls back to the repository for a nameless module at the root", () => {
    expect(templateDisplayName({ name: "", root_path: ".", repo_name: "infra" })).toBe("infra");
  });
});

describe("templateRootPathLabel", () => {
  it("is the root path", () => {
    expect(templateRootPathLabel("modules/vpc", "Network")).toBe("modules/vpc");
  });

  it("is empty for a module at the root", () => {
    expect(templateRootPathLabel(".", "Network")).toBe("");
  });

  // @openspec ui/add-template#two-templates-of-the-same-name
  it("is empty when the path is already the name", () => {
    expect(templateRootPathLabel("modules/vpc", "modules/vpc")).toBe("");
  });
});

describe("revisionSourceLabel", () => {
  it("is the root path", () => {
    expect(revisionSourceLabel({ root_path: "modules/vpc", repo_owner: "acme", repo_name: "infra" })).toBe("modules/vpc");
  });

  it("is the repository for a module at the root", () => {
    expect(revisionSourceLabel({ root_path: ".", repo_owner: "acme", repo_name: "infra" })).toBe("acme/infra");
  });
});

describe("shortCommitSHA", () => {
  it("is the first seven characters, trimmed", () => {
    expect(shortCommitSHA(" 0123456789abcdef ")).toBe("0123456");
  });
});

describe("sharedNameTags", () => {
  const at = (id: string, name: string, owner: string, repo: string, path: string) =>
    buildTemplate({ id, name, repo_owner: owner, repo_name: repo, root_path: path });

  it("tags two templates of one name by the folder that tells them apart", () => {
    const tags = sharedNameTags([
      at("a", "openplan", "openplanhq", "openplan", "examples/openplan-lightsail/openplan"),
      at("b", "openplan", "openplanhq", "openplan", "examples/openplan-proxmox/openplan")
    ]);

    expect([tags.get("a"), tags.get("b")]).toEqual(["openplan-lightsail", "openplan-proxmox"]);
  });

  // @openspec ui/templates#a-name-that-templates-share
  it("tags two templates of one path by their repository", () => {
    const tags = sharedNameTags([at("a", "eks", "acme", "infra", "modules/eks"), at("b", "eks", "acme", "platform", "modules/eks")]);

    expect([tags.get("a"), tags.get("b")]).toEqual(["acme/infra", "acme/platform"]);
  });

  // @openspec ui/templates#a-name-that-templates-share
  it("tags each of three templates that share a name", () => {
    const tags = sharedNameTags([
      at("a", "vpc", "acme", "infra", "a/vpc"),
      at("b", "vpc", "acme", "infra", "b/vpc"),
      at("c", "vpc", "acme", "infra", "c/vpc")
    ]);

    expect([tags.get("a"), tags.get("b"), tags.get("c")]).toEqual(["a", "b", "c"]);
  });

  it("tags templates that differ at two levels by both, so no two tags are alike", () => {
    // aws/prod/vpc shares aws with aws/staging and prod with gcp/prod: only
    // aws/prod is its alone. vpc ends every one, so no tag repeats it.
    const tags = sharedNameTags([
      at("a", "vpc", "acme", "infra", "aws/prod/vpc"),
      at("b", "vpc", "acme", "infra", "aws/staging/vpc"),
      at("c", "vpc", "acme", "infra", "gcp/prod/vpc"),
      at("d", "vpc", "acme", "infra", "gcp/staging/vpc")
    ]);

    expect([tags.get("a"), tags.get("b"), tags.get("c"), tags.get("d")]).toEqual(["aws/prod", "aws/staging", "gcp/prod", "gcp/staging"]);
  });

  it("tags a template from the level that tells it apart down to the levels they all end in", () => {
    // Terragrunt's live/<environment>/<region>/vpc: eu-west-1 is the third's
    // alone; the first two share us-east-1, so their environment comes too.
    const tags = sharedNameTags([
      at("a", "vpc", "acme", "infra", "live/prod/us-east-1/vpc"),
      at("b", "vpc", "acme", "infra", "live/staging/us-east-1/vpc"),
      at("c", "vpc", "acme", "infra", "live/prod/eu-west-1/vpc")
    ]);

    expect([tags.get("a"), tags.get("b"), tags.get("c")]).toEqual(["prod/us-east-1", "staging/us-east-1", "eu-west-1"]);
  });

  it("gives no tag to a name no other template has", () => {
    const tags = sharedNameTags([at("a", "dns", "acme", "infra", "dns"), at("b", "vpc", "acme", "infra", "vpc")]);

    expect(tags.has("a")).toBe(false);
  });
});

describe("filterHits", () => {
  it("marks every place the query is found, ignoring case and the spaces around it", () => {
    // "Lightsail" at 18-26 and "lightsail" at 37-45 of the path.
    expect(filterHits("examples/openplan-Lightsail/openplan-lightsail", " lightsail ")).toEqual([
      18, 19, 20, 21, 22, 23, 24, 25, 26, 37, 38, 39, 40, 41, 42, 43, 44, 45
    ]);
  });

  it("marks nothing for an empty query", () => {
    expect(filterHits("examples/s3", "  ")).toEqual([]);
  });
});
