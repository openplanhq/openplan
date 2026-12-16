#!/usr/bin/env node
/**
 * Runs a template for real against a running stack: registers
 * scripts/cloud/template from this repository, adds it to a new stack, starts
 * an apply, approves its plan and waits for it to finish. It is what proves
 * the executor works: the sandbox clones the source, downloads a provider,
 * plans and applies. Exits non-zero at the first step that fails.
 *
 * The template is cloned from GitHub, so the ref must be pushed:
 *
 *   OPENPLAN_USER=admin@openplan.local OPENPLAN_PASS=<in docs/authentication.md> \
 *     OPENPLAN_SOURCE_REF=$(git branch --show-current) \
 *     NO_PROXY='*' node scripts/cloud/run-check.cjs
 */
const assert = require("node:assert/strict");
const { chromium } = require("playwright");

const api = process.env.OPENPLAN_API_URL ?? "http://localhost:8081";
const web = process.env.OPENPLAN_WEB_URL ?? "http://localhost:5173";
const user = process.env.OPENPLAN_USER;
const pass = process.env.OPENPLAN_PASS;
const ref = process.env.OPENPLAN_SOURCE_REF;
if (!user || !pass || !ref) {
  console.error("set OPENPLAN_USER, OPENPLAN_PASS and OPENPLAN_SOURCE_REF");
  process.exit(2);
}

function step(text) {
  console.log("ok  " + text);
}

// A browser session's cookie, from a sign-in through Dex.
async function signIn() {
  const browser = await chromium.launch({ args: ["--host-resolver-rules=MAP dex.localhost 127.0.0.1", "--no-proxy-server"] });
  const context = await browser.newContext();
  const page = await context.newPage();
  await page.goto(web + "/signin");
  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForURL(/dex\.localhost/);
  await page.fill("input[name=login]", user);
  await page.fill("input[name=password]", pass);
  await page.click("button[type=submit]");
  await page.waitForURL(new RegExp("^" + web));
  const cookie = (await context.cookies()).find((c) => c.name === "openplan_session");
  await browser.close();
  assert.ok(cookie, "the sign-in set no session cookie");
  return "openplan_session=" + cookie.value;
}

(async () => {
  const cookie = await signIn();
  async function call(method, path, body) {
    const response = await fetch(api + path, { method, headers: { cookie }, body: body === undefined ? undefined : JSON.stringify(body) });
    const text = await response.text();
    assert.ok(response.ok, `${method} ${path}: ${response.status} ${text}`);
    return text ? JSON.parse(text) : null;
  }
  async function until(what, read, done, seconds = 300) {
    for (let waited = 0; waited < seconds; waited += 2) {
      const value = await read();
      if (done(value)) return value;
      await new Promise((resolve) => setTimeout(resolve, 2000));
    }
    assert.fail(`${what} did not happen within ${seconds}s`);
  }
  const tenant = "/v1/tenants/" + (await call("GET", "/v1/me")).tenant_id;
  step("signed in through Dex");

  const registered = await call("POST", tenant + "/templates", {
    repo_owner: "openplanhq", repo_name: "openplan", source_ref: ref, root_path: "scripts/cloud/template"
  });
  const template = await until("the template's sync", () => call("GET", `${tenant}/templates/${registered.id}`),
    (t) => !["syncing", "stalled"].includes(t.latest_sync?.status));
  assert.ok(["synced", "up_to_date"].includes(template.latest_sync.status), "sync: " + JSON.stringify(template.latest_sync));
  step(`the API cloned the template at ${ref} and read its variables`);

  const slug = "cloud-check-" + Date.now().toString(36);
  const stack = await call("POST", tenant + "/stacks", { name: slug, slug, tags: {} });
  const stackTemplate = await call("POST", `${tenant}/stacks/${stack.id}/templates`, {
    template_revision_id: template.latest_template_revision_id, key: "pet", config: { length: 3 }
  });
  step("a stack has the template, with length = 3");

  const started = await call("POST", `${tenant}/stack-templates/${stackTemplate.id}/runs`, { operation: "apply" });
  const planned = await until("the plan", () => call("GET", `${tenant}/template-runs/${started.id}`),
    (run) => !["queued", "running"].includes(run.status));
  assert.equal(planned.status, "waiting_approval", "the run: " + JSON.stringify({ status: planned.status, error: planned.error_summary, command: planned.command_error }));
  step("the executor's sandbox cloned the source, downloaded the provider and planned");

  const changes = await call("GET", `${tenant}/template-runs/${started.id}/changes`);
  assert.deepEqual((changes.items ?? changes).map((change) => [change.address, change.action]), [["random_pet.name", "create"]]);
  step("the plan creates random_pet.name and nothing else");

  await call("POST", `${tenant}/template-runs/${started.id}/approve`);
  const applied = await until("the apply", () => call("GET", `${tenant}/template-runs/${started.id}`),
    (run) => ["completed", "failed", "canceled"].includes(run.status));
  assert.equal(applied.status, "completed", "the run: " + JSON.stringify({ status: applied.status, error: applied.error_summary, command: applied.command_error }));
  step("approved, and the apply completed");

  const logs = await call("GET", `${tenant}/template-runs/${started.id}/logs`);
  step("its logs: " + (logs.items ?? logs).map((log) => log.name).join(", "));
})().catch((error) => {
  console.error("FAILED: " + (error.stack ?? error));
  process.exit(1);
});
