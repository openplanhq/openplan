// The executor load test's driver (#586). N virtual users each plan their own
// installed template K times, so N plans run at once against one executor.
//
// setup() makes sure the `loadtest` stack, the template, N installs and the
// stack's Environment exist, creating only what's missing, then applies every
// install so each measured plan refreshes state that really exists in Floci.
// The state bucket must already exist in Floci: it is created from inside the
// cluster (see README), since Floci isn't reachable from where k6 runs.
//
// PHASE splits the two so the applies stay out of what step.sh measures:
// `prepare` runs setup with its applies and no plans, `measure` runs setup
// without applies and then the plans. Unset, it does both.
//
//   OPENPLAN_URL=https://openplan.example OPENPLAN_SESSION=<cookie> \
//   FLOCI_ENDPOINT=http://floci.<ns>.svc.cluster.local:4566 \
//   k6 run -e N=4 -e K=3 scripts/loadtest/runs.js
//
// Each finished run prints one `loadtest-run {...}` line, which the step's
// summary joins with the executor's usage lines and the database's step times.

import http from "k6/http";
import exec from "k6/execution";
import { sleep } from "k6";
import { Counter, Trend } from "k6/metrics";

const base = required("OPENPLAN_URL").replace(/\/$/, "");
const session = required("OPENPLAN_SESSION");
const flociEndpoint = required("FLOCI_ENDPOINT");
const N = positiveInt("N", 1);
const K = positiveInt("K", 3);
const templateRef = __ENV.TEMPLATE_REF || "feat/586-executor-load-test";
const stackSlug = "loadtest";
const phase = __ENV.PHASE || "all";
if (!["all", "prepare", "measure"].includes(phase)) throw new Error("PHASE must be prepare, measure or unset");
// Polling is the only way to follow a run; 2 s keeps the API's load from
// polling negligible next to the runs it watches.
const pollSeconds = 2;

export const options = {
  scenarios: {
    plans: {
      executor: "per-vu-iterations",
      vus: N,
      iterations: K,
      // A plan that waits for a session slot can take up to 10 minutes before
      // it even starts; leave room for K of them plus the plans themselves.
      maxDuration: `${K * 30}m`,
    },
  },
  // Setup applies N installs from nothing on the first series.
  setupTimeout: "60m",
  // The default summary's percentiles are what the README reads.
  summaryTrendStats: ["min", "med", "p(90)", "max"],
};

const runSeconds = new Trend("run_seconds");
const runsOk = new Counter("runs_ok");
const runsFailed = new Counter("runs_failed");

export function setup() {
  const tenant = api("GET", "/v1/me").tenant_id;
  const t = (path) => `/v1/tenants/${tenant}${path}`;

  const revision = syncTemplate(t);
  const stack = findOrCreateStack(t);
  ensureEnvironment(t, stack.id);

  const installed = api("GET", t(`/stacks/${stack.id}`)).templates;
  const installs = [];
  for (let i = 1; i <= N; i++) {
    const key = installKey(i);
    let install = installed.find((st) => st.key === key);
    if (!install) {
      install = api("POST", t(`/stacks/${stack.id}/templates`), {
        template_revision_id: revision,
        key,
        config: {},
      });
    } else if (install.desired_template_revision_id !== revision) {
      // A template changed since the last series: every install plans the
      // same code, or the runs aren't comparable.
      api("POST", t(`/stack-templates/${install.id}/change-revision`), {
        target_template_revision_id: revision,
      });
    }
    installs.push(install.id);
  }

  if (phase === "measure") return { tenant, installs };
  // Apply all at once and wait: an install already in step costs a no-change
  // apply, one that isn't gets its resources created in Floci.
  const apply = (id) => startRun(t, id, { operation: "apply", auto_approve: true });
  const applies = installs.map(apply);
  for (const [i, run] of applies.entries()) {
    let done = waitForRun(t, run.id);
    // Once more on failure: setup isn't measured, an apply converges when
    // repeated, and at N ≥ 2 an init now and then times out fetching the
    // provider, which shouldn't end the whole step.
    if (done.status !== "completed") done = waitForRun(t, apply(installs[i]).id);
    if (done.status !== "completed") {
      exec.test.abort(`setup apply ${done.id} ended ${done.status}: ${done.error_summary || ""}`);
    }
  }
  return { tenant, installs };
}

export default function (data) {
  if (phase === "prepare") return;
  const t = (path) => `/v1/tenants/${data.tenant}${path}`;
  // VU numbers run 1..N, one install each, so no two VUs share an install
  // (one installed template runs one operation at a time).
  const vu = exec.vu.idInTest;
  const run = startRun(t, data.installs[vu - 1], { operation: "plan" });
  const done = waitForRun(t, run.id);

  const ok = done.status === "completed";
  (ok ? runsOk : runsFailed).add(1);
  const seconds = (Date.parse(done.completed_at) - Date.parse(done.created_at)) / 1000;
  runSeconds.add(seconds, { status: done.status });
  console.log(
    "loadtest-run " +
      JSON.stringify({
        n: N,
        vu,
        iteration: exec.vu.iterationInScenario,
        run_id: done.id,
        status: done.status,
        created_at: done.created_at,
        completed_at: done.completed_at,
        error_summary: done.error_summary || "",
      }),
  );
}

function syncTemplate(t) {
  // Registering an already registered template returns it and syncs its ref
  // again, so this one call both creates and refreshes it.
  let template = api("POST", t("/templates"), {
    repo_owner: "openplanhq",
    repo_name: "openplan",
    source_ref: templateRef,
    root_path: "scripts/loadtest/template",
  });
  while (template.latest_sync && template.latest_sync.status === "syncing") {
    sleep(pollSeconds);
    template = api("GET", t(`/templates/${template.id}`));
  }
  const sync = template.latest_sync;
  if (!sync || !["up_to_date", "synced"].includes(sync.status)) {
    exec.test.abort(`template sync ended ${sync && sync.status}: ${(sync && sync.error_summary) || ""}`);
  }
  return template.latest_template_revision_id;
}

function findOrCreateStack(t) {
  const created = request("POST", t("/stacks"), { name: "Load test", slug: stackSlug }, http.expectedStatuses(201, 409));
  if (created.status === 201) return created.json();
  if (created.status !== 409) fail(created, "create the stack");
  // 409 is the slug taken: the stack is there from an earlier series.
  let cursor = "";
  for (;;) {
    const page = api("GET", t(`/stacks?limit=100${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`));
    const stack = page.items.find((s) => s.slug === stackSlug);
    if (stack) return stack;
    if (!page.next_cursor) exec.test.abort(`slug ${stackSlug} is taken but no stack has it`);
    cursor = page.next_cursor;
  }
}

function ensureEnvironment(t, stackID) {
  // Floci accepts any keys; none of these is a secret, so all stay readable.
  const want = {
    AWS_ENDPOINT_URL: flociEndpoint,
    AWS_ENDPOINT_URL_S3: flociEndpoint,
    AWS_ACCESS_KEY_ID: "test",
    AWS_SECRET_ACCESS_KEY: "test",
  };
  const have = api("GET", t(`/stacks/${stackID}/credentials`)).items;
  for (const [name, value] of Object.entries(want)) {
    const existing = have.find((c) => c.name === name);
    if (existing && existing.value === value) continue;
    // A value can't be edited, only deleted and created again.
    if (existing) api("DELETE", t(`/stacks/${stackID}/credentials/${existing.id}`));
    api("POST", t(`/stacks/${stackID}/credentials`), { name, value, sensitive: false });
  }
}

function startRun(t, installID, body) {
  return api("POST", t(`/stack-templates/${installID}/runs`), body);
}

function waitForRun(t, runID) {
  for (;;) {
    const run = api("GET", t(`/template-runs/${runID}`));
    if (["completed", "failed", "canceled"].includes(run.status)) return run;
    sleep(pollSeconds);
  }
}

function api(method, path, body) {
  const response = request(method, path, body);
  if (response.status < 200 || response.status > 299) fail(response, `${method} ${path}`);
  return response.status === 204 || !response.body ? null : response.json();
}

function request(method, path, body, responseCallback) {
  const params = {
    headers: { "Content-Type": "application/json", Cookie: `openplan_session=${session}` },
    // Polls would otherwise flood the summary with one URL per run.
    tags: { name: path.replace(/[a-z]+_[0-9a-f]{16,}/g, "{id}").replace(/\?.*/, "") },
  };
  // An explicit undefined callback turns off k6's default 2xx/3xx check, which
  // drops every other request from http_req_failed.
  if (responseCallback) params.responseCallback = responseCallback;
  const response = http.request(method, base + path, body === undefined ? null : JSON.stringify(body), params);
  // Every later call would fail the same way: stop the whole test.
  if (response.status === 401) exec.test.abort("401: the session cookie expired or is wrong");
  return response;
}

function fail(response, what) {
  throw new Error(`${what}: ${response.status} ${response.body}`);
}

function required(name) {
  const value = __ENV[name];
  if (!value) throw new Error(`${name} is required`);
  return value;
}

function positiveInt(name, fallback) {
  const value = __ENV[name] === undefined ? fallback : Number(__ENV[name]);
  if (!Number.isInteger(value) || value < 1) throw new Error(`${name} must be a positive integer`);
  return value;
}

function installKey(i) {
  return `lt-${String(i).padStart(3, "0")}`;
}
