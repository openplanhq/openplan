import type { Template, TemplateRevision } from "../../api/types";
import { rootPathOf, templateSource } from "./templateLinks";

/**
 * The templates Add template offers: those a sync has produced a revision
 * for. A template whose first sync is still running, or failed, has nothing
 * to install yet. The registry lists it all the same, and says why.
 */
export function templatesWithRevision(templates: Template[]): Template[] {
  return templates.filter((template) => template.latest_template_revision_id !== "");
}

/**
 * Every template in one list, by name, for the templates page. People look
 * for a template by what it is; its repository is a detail of it, so it is
 * not a heading. Ties keep the API's order, newest first.
 */
export function templatesByName(templates: Template[]): Template[] {
  return [...templates].sort((a, b) =>
    templateDisplayName(a).localeCompare(templateDisplayName(b), undefined, { sensitivity: "base", numeric: true })
  );
}

/**
 * The revisions of a template that can actually be installed.
 *
 * Order is the order received, which is the API's `created_at desc, id desc` —
 * most recently registered first. Callers rely on that (the revision pickers
 * offer them in this order), so this filters and
 * never sorts: sorting on `created_at` alone would drop the id tiebreaker and
 * let revisions registered in the same tick shuffle between renders.
 */
export function activeRevisions(templateRevisions: TemplateRevision[]): TemplateRevision[] {
  return templateRevisions.filter((templateRevision) => templateRevision.status === "active");
}

/**
 * The template's latest revision, whatever its state: the one the server
 * names, or before it names one, the newest on the template's own ref. Never
 * simply the newest revision, which can be another branch's (#747). Null when
 * only other branches have revisions. It names and describes the template.
 */
export function templateLatest(
  template: Pick<Template, "latest_template_revision_id" | "source_ref">,
  templateRevisions: TemplateRevision[]
): TemplateRevision | null {
  return (
    templateRevisions.find((revision) => revision.id === template.latest_template_revision_id) ??
    templateRevisions.find((revision) => revision.source_ref === template.source_ref) ??
    null
  );
}

/**
 * The revision an install or a revision change should default to, and the one
 * marked latest: the template's latest when it passed validation, otherwise
 * the newest active revision on the template's own ref, otherwise none.
 *
 * Not simply the newest active revision: a template holds commits from every
 * branch synced into it (#747), and a feature branch's newer commit must never
 * be the default. The template's latest comes first, not a filter on ref,
 * because the server makes a commit latest by the ref its sync ran on, and a
 * commit first synced from a feature branch keeps that branch's name. Its
 * fallback keeps a template whose newest commit failed validation installable
 * at the last one that passed.
 */
export function defaultRevision(
  template: Pick<Template, "latest_template_revision_id" | "source_ref">,
  templateRevisions: TemplateRevision[]
): TemplateRevision | null {
  const active = activeRevisions(templateRevisions);
  return (
    active.find((revision) => revision.id === template.latest_template_revision_id) ??
    active.find((revision) => revision.source_ref === template.source_ref) ??
    null
  );
}

/**
 * Whether the template's latest contains a revision's commit, so that moving
 * from the one to the other drops nothing, or null when that isn't known.
 *
 * What the last sync found in the latest's history comes first (#978): it is
 * always about the latest in place, since moving latest forgets it. Without
 * an answer, a revision of the template's own ref counts as contained; it is
 * never asked about. The ref can't come first: a revision keeps the branch it
 * was first synced from, also once merged, and a template pointed at another
 * ref keeps the old one's latest until the new one syncs.
 */
export function latestContains(template: Pick<Template, "source_ref">, revision: TemplateRevision): boolean | null {
  return revision.in_latest_history ?? (revision.source_ref === template.source_ref ? true : null);
}

/**
 * Whether a template matches what someone typed in the list's filter: its
 * name, where its code lives (owner/repo/path, as its row shows it), its
 * branch, description or tags, ignoring case and the spaces around the query.
 * An empty query matches everything.
 */
export function matchesTemplateFilter(template: Template, query: string): boolean {
  const needle = query.trim().toLowerCase();
  if (needle === "") {
    return true;
  }
  return [templateDisplayName(template), templateSource(template), template.source_ref, template.description, ...template.tags].some((text) =>
    text.toLowerCase().includes(needle)
  );
}

/**
 * Where a filter query is found in text, as the indices of every matching
 * character, so the list can mark what made a row match. Case and the spaces
 * around the query are ignored, as matchesTemplateFilter ignores them.
 */
export function filterHits(text: string, query: string): number[] {
  const needle = query.trim().toLowerCase();
  if (needle === "") {
    return [];
  }
  const haystack = text.toLowerCase();
  const hits: number[] = [];
  for (let at = haystack.indexOf(needle); at !== -1; at = haystack.indexOf(needle, at + needle.length)) {
    for (let index = at; index < at + needle.length; index++) {
      hits.push(index);
    }
  }
  return hits;
}

/** A template found by searchTemplates, and which characters of it matched. */
export interface TemplateSearchMatch {
  template: Template;
  /** What the template is called, as templateDisplayName says it. */
  name: string;
  /** "owner/name". */
  repository: string;
  /** Indices into the name, the repository and the root path, for highlighting. */
  nameHits: number[];
  repositoryHits: number[];
  pathHits: number[];
}

/**
 * The templates matching what someone typed in the Add template search, best
 * first. Every word must match the name, the repository or the root path.
 * Names match fuzzily, their letters in order; the repository and the path
 * only as a run of letters, so a short word cannot light up every long path.
 * With nothing typed, every template, by name.
 */
export function searchTemplates(templates: Template[], query: string): TemplateSearchMatch[] {
  const words = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const scored: Array<{ match: TemplateSearchMatch; score: number }> = [];

  for (const template of templatesByName(templates)) {
    const match: TemplateSearchMatch = {
      template,
      name: templateDisplayName(template),
      repository: `${template.repo_owner}/${template.repo_name}`,
      nameHits: [],
      repositoryHits: [],
      pathHits: []
    };
    let score = 0;
    let matchesEveryWord = true;
    for (const word of words) {
      // A word found only in the repository or the path ranks below one found
      // in the name, since the name is what people search for.
      const candidates = [
        { hits: match.nameHits, found: scoreWord(word, match.name, true), penalty: 0 },
        { hits: match.repositoryHits, found: scoreWord(word, match.repository, false), penalty: 60 },
        { hits: match.pathHits, found: scoreWord(word, template.root_path, false), penalty: 60 }
      ];
      let best: (typeof candidates)[number] | null = null;
      for (const candidate of candidates) {
        if (candidate.found && (!best?.found || candidate.found.score - candidate.penalty > best.found.score - best.penalty)) {
          best = candidate;
        }
      }
      if (!best?.found) {
        matchesEveryWord = false;
        break;
      }
      score += best.found.score - best.penalty;
      best.hits.push(...best.found.hits);
    }
    if (matchesEveryWord) {
      scored.push({ match, score });
    }
  }

  if (words.length === 0) {
    return scored.map(({ match }) => match);
  }
  // Ties go to the shorter name: "redis" before "redis-operator".
  return scored
    .sort((a, b) => b.score - a.score || a.match.name.length - b.match.name.length)
    .map(({ match }) => match);
}

// How well one word matches one string, and where; null when it does not. A
// run of letters beats letters apart, and either beats more for starting a
// word ("-", "_", "/", "." or a space before it) and for starting earlier.
function scoreWord(word: string, text: string, fuzzy: boolean): { score: number; hits: number[] } | null {
  const haystack = text.toLowerCase();
  const startsWord = (index: number) => index === 0 || "-_/. ".includes(haystack[index - 1]);

  const at = haystack.indexOf(word);
  if (at >= 0) {
    return {
      score: 100 + (startsWord(at) ? 30 : 0) - at - haystack.length * 0.5,
      hits: Array.from({ length: word.length }, (_, offset) => at + offset)
    };
  }
  if (!fuzzy) {
    return null;
  }

  const hits: number[] = [];
  let score = 0;
  for (let index = 0; index < haystack.length && hits.length < word.length; index++) {
    if (haystack[index] !== word[hits.length]) {
      continue;
    }
    const follows = hits.length > 0 && hits[hits.length - 1] === index - 1;
    score += 1 + (startsWord(index) ? 4 : 0) + (follows ? 3 : 0);
    hits.push(index);
  }
  if (hits.length < word.length) {
    return null;
  }
  // Letters spread across a long name are more likely chance than intent.
  const span = hits[hits.length - 1] - hits[0] + 1;
  if (span > Math.max(word.length * 3, word.length + 6)) {
    return null;
  }
  return { score: score - (span - word.length) * 0.5, hits };
}

/**
 * The tag beside each name that more than one template goes by, keyed by
 * template id: the levels of its owner/repo/path from the nearest one that
 * tells it from every other template of that name, down to the levels they
 * all end in (often the name's own folder), which tell none apart and are
 * left out. openplan-lightsail beside one openplan; aws/prod beside one vpc
 * when aws/staging and gcp/prod are vpc too. Two templates share a name but
 * never a repository and path, so a tag always exists, and since it is all
 * of what tells its template apart, no two are alike. The owner and the
 * repository read only together: acme/infra beside one eks. A name no other
 * template has gets no tag.
 */
export function sharedNameTags(templates: Template[]): Map<string, string> {
  const byName = new Map<string, Template[]>();
  for (const template of templates) {
    const name = templateDisplayName(template);
    byName.set(name, [...(byName.get(name) ?? []), template]);
  }
  const ending = (segments: string[], length: number) => segments.slice(-length).join("/");
  const tags = new Map<string, string>();
  for (const group of byName.values()) {
    if (group.length < 2) {
      continue;
    }
    const parts = group.map((template) => templateSource(template).split("/"));
    let shared = 0;
    while (parts.every((segments) => segments.length > shared && ending(segments, shared + 1) === ending(parts[0], shared + 1))) {
      shared++;
    }
    group.forEach((template, index) => {
      const mine = parts[index];
      const others = parts.filter((_, other) => other !== index);
      let length = shared + 1;
      while (length < mine.length && others.some((other) => ending(other, length) === ending(mine, length))) {
        length++;
      }
      // Segments 0 and 1 are the owner and the repository.
      const from = mine.length - length;
      tags.set(template.id, mine.slice(from <= 1 ? 0 : from, Math.max(mine.length - shared, 2)).join("/"));
    });
  }
  return tags;
}

/**
 * What to call a template, or a revision of one. `name` comes from a
 * revision and can be blank, so fall through to the root path and finally
 * the repository. A root path of "." names nothing and is skipped.
 */
export function templateDisplayName(named: Pick<Template, "name" | "root_path" | "repo_name">): string {
  return named.name.trim() || rootPathOf(named.root_path) || named.repo_name;
}

/**
 * The root path as a subline, or "" when it would add nothing — a module at the
 * repository root, or a path already serving as the template's name.
 */
export function templateRootPathLabel(rootPath: string, name: string): string {
  const path = rootPathOf(rootPath);
  return path === null || path === name ? "" : path;
}

/**
 * Where a revision's code lives, as a person would name it: its root path,
 * or the repository for a template that sits at the repository's root.
 */
export function revisionSourceLabel(revision: Pick<TemplateRevision, "root_path" | "repo_owner" | "repo_name">): string {
  return rootPathOf(revision.root_path) ?? `${revision.repo_owner}/${revision.repo_name}`;
}

export function shortCommitSHA(commitSHA: string): string {
  return commitSHA.trim().slice(0, 7);
}
