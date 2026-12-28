import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { afterEach, beforeEach, test } from "node:test";
import { check, slug } from "./spec-links.mjs";

let root;
const write = (file, text) => {
  mkdirSync(dirname(join(root, file)), { recursive: true });
  writeFileSync(join(root, file), text);
};

beforeEach(() => {
  root = mkdtempSync(join(tmpdir(), "spec-links-"));
  for (const dir of ["cmd", "deploy", "internal", "web/src"]) mkdirSync(join(root, dir), { recursive: true });
  write("openspec/specs/auth/sessions/spec.md", "### Requirement: Sessions end\n\n#### Scenario: Left idle\n");
});
afterEach(() => rmSync(root, { recursive: true }));

test("passes a scenario a Go test names", () => {
  write("internal/session_test.go", "// @openspec auth/sessions#left-idle\nfunc TestIdle(t *testing.T) {\n");
  assert.deepEqual(check(root).problems, []);
});

test("passes a scenario a web test names, through the comments under the tag", () => {
  write("web/src/a.test.tsx", '  // @openspec auth/sessions#left-idle\n  // Why it matters.\n  it.each([1, 2])("ends", () => {});\n');
  assert.deepEqual(check(root).problems, []);
});

test("passes a scenario one row of a table test names", () => {
  write("internal/session_test.go", '\t\t// @openspec auth/sessions#left-idle\n\t\t{"idle", 1},\n');
  assert.deepEqual(check(root).problems, []);
});

test("passes a scenario a named row, or a typed it.each, names", () => {
  write("openspec/specs/auth/sessions/spec.md", "#### Scenario: Left idle\n#### Scenario: In use\n");
  write("internal/session_test.go", '\t\t// @openspec auth/sessions#left-idle\n\t\t"left idle": {1},\n');
  write("web/src/a.test.ts", '// @openspec auth/sessions#in-use\nit.each<[number]>([[1]])("goes on", () => {});\n');
  assert.deepEqual(check(root).problems, []);
});

test("fails an unproven scenario whose heading is spelled another way, which the validator accepts", () => {
  write("openspec/specs/auth/sessions/spec.md", "#### scenario: Left idle\n");
  assert.deepEqual(check(root).problems, ["no test for auth/sessions#left-idle"]);
});

test("fails a scenario no test names", () => {
  assert.deepEqual(check(root).problems, ["no test for auth/sessions#left-idle"]);
});

test("fails a tag whose scenario was renamed, and the renamed scenario", () => {
  write("internal/session_test.go", "// @openspec auth/sessions#idle\nfunc TestIdle(t *testing.T) {\n");
  assert.deepEqual(check(root).problems, ["internal/session_test.go:1: no scenario auth/sessions#idle", "no test for auth/sessions#left-idle"]);
});

test("fails a tag left behind when its test was deleted", () => {
  write("internal/session_test.go", "// @openspec auth/sessions#left-idle\n\nfunc helper() {}\n");
  assert.deepEqual(check(root).problems, ["internal/session_test.go:1: no running test under auth/sessions#left-idle", "no test for auth/sessions#left-idle"]);
});

test("fails a tag on a skipped test", () => {
  write("web/src/a.test.ts", '// @openspec auth/sessions#left-idle\nit.skip("ends", () => {});\n');
  assert.equal(check(root).problems.length, 2);
});

test("fails two scenarios of one name in a spec, which a tag could not tell apart", () => {
  write("openspec/specs/auth/sessions/spec.md", "#### Scenario: Left idle\n#### Scenario: Left, idle\n");
  write("internal/session_test.go", "// @openspec auth/sessions#left-idle\nfunc TestIdle(t *testing.T) {\n");
  assert.deepEqual(check(root).problems, ["two scenarios named auth/sessions#left-idle"]);
});

test("names a scenario in lower case, without apostrophes, a hyphen for every run of other characters", () => {
  assert.equal(slug(' A token that says "admin" '), "a-token-that-says-admin");
  assert.equal(slug("Someone who doesn't"), "someone-who-doesnt");
});
