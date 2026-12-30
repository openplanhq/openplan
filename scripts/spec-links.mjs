// Ties openspec/specs to the tests that prove them, both ways.
//
//   node scripts/spec-links.mjs [root]      (`make specs-check` runs it)
//
// A test names the scenario it proves in a comment right above it, the spec's
// path and the scenario's name in lower case, without apostrophes, hyphens for
// the rest:
//
//   // @openspec backend/auth/sign-in-and-sessions#a-copied-cookie
//   func TestLogout_EndsTheSession(t *testing.T) {
//
// It fails for a scenario no test names, a comment that names no scenario, and
// a comment with no test under it, or an it.skip or it.todo. Whether those tests pass is their
// own suites' job. The link is in the test, not the spec, because rewriting a
// requirement would drop it there without a word (Fission-AI/OpenSpec#900).
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { pathToFileURL } from "node:url";

const TEST_FILE = /(_test\.go|\.test\.tsx?)$/;
const TAG = /^\s*\/\/\s*@openspec\b\s*(.*?)\s*$/;
// What a tag may sit on: a Go test or subtest, a Vitest test or group, or one
// row of a table test. A skipped or planned test proves nothing.
const TEST = /^\s*(func Test|t\.Run\(|(it|test|describe)(\.each\b|[(`])|["{[])/;

export const slug = (name) =>
  name.normalize("NFKC").toLowerCase().replace(/['’]/g, "").replace(/[^\p{L}\p{N}]+/gu, "-").replace(/^-|-$/g, "");

function files(root, dir, wanted) {
  return readdirSync(join(root, dir), { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile() && wanted.test(entry.name) && !entry.parentPath.includes("node_modules"))
    .map((entry) => relative(root, join(entry.parentPath, entry.name)))
    .sort();
}

export function check(root) {
  const problems = [];
  const scenarios = new Map();
  for (const file of files(root, "openspec/specs", /^spec\.md$/)) {
    const spec = relative("openspec/specs", file).replace(/\/spec\.md$/, "");
    // Any heading the validator takes for a scenario, however it is spelled.
    for (const [, name] of readFileSync(join(root, file), "utf8").matchAll(/^[ \t]*#{4,}[ \t]*(?:Scenario:)?(.+)$/gim)) {
      const id = `${spec}#${slug(name)}`;
      if (scenarios.has(id)) problems.push(`two scenarios named ${id}`);
      scenarios.set(id, false);
    }
  }
  let tags = 0;
  for (const file of ["cmd", "deploy", "internal", "web/src"].flatMap((dir) => files(root, dir, TEST_FILE))) {
    const lines = readFileSync(join(root, file), "utf8").split("\n");
    lines.forEach((line, index) => {
      const id = TAG.exec(line)?.[1];
      if (id === undefined) return;
      tags++;
      const where = `${file}:${index + 1}`;
      const under = lines.slice(index + 1).find((next) => !/^\s*\/\//.test(next)) ?? "";
      if (!scenarios.has(id)) problems.push(`${where}: no scenario ${id || "named"}`);
      else if (!TEST.test(under)) problems.push(`${where}: no running test under ${id}`);
      else scenarios.set(id, true);
    });
  }
  for (const [id, proven] of scenarios) if (!proven) problems.push(`no test for ${id}`);
  return { scenarios: scenarios.size, tags, problems };
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  const { scenarios, tags, problems } = check(process.argv[2] ?? ".");
  for (const problem of problems) console.error(problem);
  console.log(`${scenarios} scenarios, ${tags} tags, ${problems.length} problems`);
  process.exitCode = problems.length > 0 ? 1 : 0;
}
