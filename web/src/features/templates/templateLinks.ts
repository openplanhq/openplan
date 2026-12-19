import type { TemplateRevision } from "../../api/types";

const GITHUB = "https://github.com";

/** Where a module's code is: a revision, or an installed template's labels from one. */
type ModuleSource = Pick<TemplateRevision, "repo_owner" | "repo_name" | "source_ref" | "root_path">;
type LinkedRevision = ModuleSource & Pick<TemplateRevision, "resolved_commit_sha">;

// Each segment of a ref or a path is encoded on its own, so release/1.2 keeps
// its slash while a # or a space cannot end the URL early. "." and empty
// segments name nothing: ./modules/eks/ is modules/eks.
function pathSegments(path: string): string[] {
  return path
    .trim()
    .split("/")
    .filter((segment) => segment !== "" && segment !== ".");
}

function segments(path: string): string {
  return pathSegments(path).map(encodeURIComponent).join("/");
}

/** A module's folder as a person reads it: ./modules/eks/ is modules/eks, the root is "". */
export function modulePath(rootPath: string): string {
  return pathSegments(rootPath).join("/");
}

/**
 * Where a module's code is, as one value: owner/repo/path, or owner/repo for a
 * module at the repository's root. The stacks preview and the templates list
 * both write a template's source this way.
 */
export function templateSource(source: { repo_owner: string; repo_name: string; root_path: string }): string {
  const path = modulePath(source.root_path);
  return `${source.repo_owner}/${source.repo_name}${path ? `/${path}` : ""}`;
}

/** The repository on GitHub, which every repository is cloned from. */
export function repositoryURL(source: Pick<ModuleSource, "repo_owner" | "repo_name">): string {
  return `${GITHUB}/${encodeURIComponent(source.repo_owner.trim())}/${encodeURIComponent(source.repo_name.trim())}`;
}

/** The branch or tag on GitHub. */
export function refURL(source: ModuleSource): string {
  return `${repositoryURL(source)}/tree/${segments(source.source_ref)}`;
}

/** The module's folder at its ref; the ref itself for a module at the root. */
export function moduleTreeURL(source: ModuleSource): string {
  const path = segments(source.root_path);
  return path === "" ? refURL(source) : `${refURL(source)}/${path}`;
}

/** A revision's commit on GitHub. */
export function commitURL(revision: LinkedRevision): string {
  return `${repositoryURL(revision)}/commit/${encodeURIComponent(revision.resolved_commit_sha.trim())}`;
}

/** The root path as written, or null for a module at the repository root. */
export function rootPathOf(rootPath: string): string | null {
  const trimmed = rootPath.trim();
  return trimmed === "" || trimmed === "." ? null : trimmed;
}
