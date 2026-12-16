#!/usr/bin/env node
/**
 * Signs a command line in against a running stack, for real: starts the
 * device flow as a command line would, approves it at /cli in a headless
 * browser after a sign-in through Dex, collects the session, and checks what
 * the session may and may not do. Exits non-zero at the first thing that is
 * not as docs/authentication.md says.
 *
 * It needs the stack up (scripts/cloud/stack.sh up) and Playwright, which a
 * Claude Code cloud session has. Credentials come from the environment, as
 * in scripts/drive-web.mjs; on the local stack they are Dex's static user:
 *
 *   OPENPLAN_USER=admin@openplan.local OPENPLAN_PASS=<in docs/authentication.md> \
 *     NO_PROXY='*' node scripts/cloud/sign-in-check.cjs
 */
const assert = require("node:assert/strict");
const { chromium } = require("playwright");

const api = process.env.OPENPLAN_API_URL ?? "http://localhost:8081";
const user = process.env.OPENPLAN_USER;
const pass = process.env.OPENPLAN_PASS;
if (!user || !pass) {
  console.error("set OPENPLAN_USER and OPENPLAN_PASS");
  process.exit(2);
}

function post(path, body, cookie) {
  return fetch(api + path, {
    method: "POST",
    body: body === undefined ? undefined : JSON.stringify(body),
    headers: cookie ? { cookie } : {},
    redirect: "manual"
  });
}

function step(text) {
  console.log("ok  " + text);
}

(async () => {
  const started = await post("/v1/auth/device", { client_name: "sign-in-check" });
  assert.equal(started.status, 200);
  const codes = await started.json();
  step(`a command line is given the code ${codes.user_code}`);

  const waiting = await post("/v1/auth/device/token", { device_code: codes.device_code });
  assert.equal(waiting.status, 409);
  assert.match((await waiting.json()).type, /device-authorization-pending$/);
  step("its poll says pending until someone decides");

  // Chromium resolves *.localhost itself only for names it treats as
  // loopback; the rule makes Dex's name explicit. No proxy: all of this is on
  // this machine.
  const browser = await chromium.launch({ args: ["--host-resolver-rules=MAP dex.localhost 127.0.0.1", "--no-proxy-server"] });
  const page = await browser.newPage();
  await page.goto(codes.verification_uri_complete);
  await page.waitForURL(/\/signin\?return_to=/);
  step("the link it prints sends a signed-out browser to sign in");

  await page.getByRole("button", { name: "Sign in" }).click();
  await page.waitForURL(/dex\.localhost/);
  await page.fill("input[name=login]", user);
  await page.fill("input[name=password]", pass);
  await page.click("button[type=submit]");
  await page.getByRole("button", { name: "Approve sign-in" }).waitFor();
  assert.equal(new URL(page.url()).searchParams.get("code"), codes.user_code);
  step("signing in at the identity provider returns to the code");

  await page.getByRole("button", { name: "Approve sign-in" }).click();
  await page.getByRole("heading", { name: "The CLI is signed in" }).waitFor();
  await browser.close();
  step("approving says the command line is signed in");

  // The first poll was under an interval ago.
  await new Promise((resolve) => setTimeout(resolve, (codes.interval + 0.2) * 1000));
  const collected = await post("/v1/auth/device/token", { device_code: codes.device_code });
  assert.equal(collected.status, 200);
  const cookie = "openplan_session=" + (await collected.json()).session;
  const me = await fetch(api + "/v1/me", { headers: { cookie } });
  assert.equal(me.status, 200);
  step(`the next poll gives a session that is ${(await me.json()).display_name}'s`);

  assert.equal((await post("/v1/auth/device/token", { device_code: codes.device_code })).status, 404);
  step("the device code gives its session once");

  const next = await (await post("/v1/auth/device", {})).json();
  assert.equal((await post(`/v1/auth/device/codes/${next.user_code}/approve`, undefined, cookie)).status, 403);
  step("the command line's session cannot approve another sign-in");

  assert.equal((await post("/v1/auth/logout", undefined, cookie)).status, 303);
  assert.equal((await fetch(api + "/v1/me", { headers: { cookie } })).status, 401);
  step("logging out ends the session");
})().catch((error) => {
  console.error("FAILED: " + (error.stack ?? error));
  process.exit(1);
});
