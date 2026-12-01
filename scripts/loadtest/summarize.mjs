// Joins one load test step's files (see step.sh) into one row of results.csv.
//
//   node summarize.mjs ids <step dir>                      the runs' ids, for runs.sql
//   node summarize.mjs row <step dir> <N> <K> <k6 exit> <results.csv>
//
// The README explains every column. Times are seconds, memory MiB.

import { appendFileSync, existsSync, readFileSync } from "node:fs";
import { join } from "node:path";

const [mode, dir, ...rest] = process.argv.slice(2);
const read = (name) => readFileSync(join(dir, name), "utf8");
const lines = (name) => read(name).split("\n").filter(Boolean);

// k6 writes each console line as JSON (--log-format json); the run's own JSON
// is the message after its prefix.
const runs = lines("measure-console.log")
  .map((line) => JSON.parse(line).msg)
  .filter((msg) => msg && msg.startsWith("loadtest-run "))
  .map((msg) => JSON.parse(msg.slice("loadtest-run ".length)));

if (mode === "ids") {
  console.log(runs.map((run) => run.run_id).join(","));
  process.exit(0);
}
if (mode !== "row") throw new Error("usage: summarize.mjs ids|row <step dir> …");
const [n, k, k6Exit, resultsFile] = rest;

const mib = (bytes) => bytes / 2 ** 20;
const median = (xs) => {
  const s = [...xs].sort((a, b) => a - b);
  return s.length ? (s.length % 2 ? s[(s.length - 1) / 2] : (s[s.length / 2 - 1] + s[s.length / 2]) / 2) : NaN;
};
const max = (xs) => (xs.length ? Math.max(...xs) : NaN);

// Step times, from the database.
const steps = lines("steps.csv").slice(1).map((line) => {
  const [run, step, status, seconds] = line.split(",");
  return { run, step, status, seconds: Number(seconds) };
});
const stepSeconds = (name) => steps.filter((s) => s.step === name && s.status === "succeeded").map((s) => s.seconds);

// Sandbox usage, from the wrapper. A run's three run-terraform sandboxes are
// init, workspace select and plan, in that order: nothing in the sandbox says
// which command it ran, but the executor runs them one after another and the
// wrapper logs each as it is deleted.
const usage = lines("usage.ndjson").map((line) => JSON.parse(line));
const terraformCommands = ["init", "select", "plan"];
const perRun = new Map();
for (const u of usage) {
  if (!u.run) continue;
  const r = perRun.get(u.run) ?? { sandboxes: [], terraform: 0 };
  const command = u.activity === "run-terraform" ? terraformCommands[r.terraform++] : u.activity;
  r.sandboxes.push({ ...u, command });
  perRun.set(u.run, r);
}
const measured = runs.map((run) => perRun.get(run.run_id)?.sandboxes ?? []);
const peaks = (command) => measured.flat().filter((s) => s.command === command).map((s) => mib(s.memory_peak_bytes));
const runPeaks = measured.map((sandboxes) => max(sandboxes.map((s) => mib(s.memory_peak_bytes))));

// The pods' cgroups, from the sampler: throttling over the step, and peaks.
const samples = lines("samples.csv").slice(1).map((line) => {
  const [at, target, memory, , periods, throttled, , oomKill] = line.split(",");
  const n = Number;
  return { at, target, memory: n(memory), periods: n(periods), throttled: n(throttled), oomKill: n(oomKill) };
});
const ofTarget = (target) => samples.filter((s) => s.target === target).sort((a, b) => a.at.localeCompare(b.at));
// Blank when the pod has no CPU limit: it can't be throttled.
const throttledPct = (target) => {
  const s = ofTarget(target);
  if (s.length < 2) return NaN;
  const periods = s.at(-1).periods - s[0].periods;
  return periods > 0 ? (100 * (s.at(-1).throttled - s[0].throttled)) / periods : NaN;
};
const lastOomKill = (target) => ofTarget(target).at(-1)?.oomKill ?? NaN;

const row = {
  n: Number(n),
  k: Number(k),
  k6_exit: Number(k6Exit),
  runs_ok: runs.filter((r) => r.status === "completed").length,
  runs_failed: runs.filter((r) => r.status !== "completed").length,
  run_s_med: median(runs.map(runSeconds)),
  run_s_max: max(runs.map(runSeconds)),
  wait_s_max: max(stepSeconds("waiting_for_executor")),
  fetch_s_med: median(stepSeconds("fetching_source")),
  init_s_med: median(stepSeconds("initializing")),
  init_s_max: max(stepSeconds("initializing")),
  plan_s_med: median(stepSeconds("planning")),
  plan_s_max: max(stepSeconds("planning")),
  init_peak_mib_max: max(peaks("init")),
  plan_peak_mib_med: median(peaks("plan")),
  plan_peak_mib_max: max(peaks("plan")),
  run_peak_mib_max: max(runPeaks),
  run_cpu_s_med: median(measured.map((sandboxes) => sandboxes.reduce((sum, s) => sum + s.cpu_usage_usec, 0) / 1e6)),
  sandbox_oom_kills: usage.reduce((sum, u) => sum + (u.oom_kill || 0), 0),
  pod_peak_mib: mib(Number(read("pod-peak.txt").trim())),
  n_x_run_peak_mib: Number(n) * max(runPeaks),
  pod_cpu_throttled_pct: throttledPct("executor"),
  pod_oom_kills: lastOomKill("executor"),
  executor_restarts: Number(read("restarts.txt").trim() || 0),
  floci_throttled_pct: throttledPct("floci"),
  floci_peak_mib: max(ofTarget("floci").map((s) => mib(s.memory))),
  postgres_throttled_pct: throttledPct("postgres"),
  temporal_throttled_pct: throttledPct("temporal"),
};

function runSeconds(run) {
  return (Date.parse(run.completed_at) - Date.parse(run.created_at)) / 1000;
}

const cell = (v) => (typeof v !== "number" || Number.isInteger(v) ? String(v) : Number.isNaN(v) ? "" : v.toFixed(1));
if (!existsSync(resultsFile)) appendFileSync(resultsFile, Object.keys(row).join(",") + "\n");
appendFileSync(resultsFile, Object.values(row).map(cell).join(",") + "\n");
