---
name: verify
description: Build, launch, and drive the openplan web frontend to observe a change at runtime
---

# Verifying web/ changes at runtime

The frontend is a Vite SPA (`npm run dev` in `web/`, port 5173) that proxies
`/v1`, `/oidc/` and `/healthz` to the api on `http://localhost:8081` (see
`vite.config.ts`). There is no mock sign-in: every screen needs a real
session, which only Dex gives. The API's JSON is snake_case
(`effective_capabilities`, `global_capabilities`): `web/src/api/types.ts` is
the shape the screens read.

## First: the unit tests

Most changes are proved here, without a backend: `npm test` (Vitest,
Node 22). Screens are rendered through the router and query client with
`fetch`, the clock and `EventSource` faked; the helpers are in `web/src/test/`
(`builders.ts` for API objects, `fetch.ts`'s `stubRoutes` keyed by
`"METHOD /path"`, `render.tsx`, `runPage.tsx`, `eventSource.ts`). jsdom
computes no CSS, so layout, focus rings and truncation need a browser.

## Against the Compose stack

1. Start the stack as README.md says
   (`OPENPLAN_PULL_POLICY=build docker compose up -d --wait`, api on 8081),
   then `npm run dev` in `web/`. It must be `localhost:5173`: the OIDC client
   registers only that redirect URI.
2. Sign in as Dex's static `admin@openplan.local`. On a new stack it has no
   role yet; the page's line names another Compose project, so run this one:
   `docker compose -p openplan-compose exec api openplan-api make-admin <id>`.
   `member@openplan.local` has no role either, for trying grants on someone
   else. Their passwords are in the comment above `staticPasswords` in
   `deploy/dex/config.yaml`.
3. Drive it with `scripts/drive-web.mjs`, which signs in through Dex in
   headless Chrome and then clicks, navigates, probes and screenshots. Its
   header lists the flags. `--respond <glob>=<json>` and
   `--fail <glob>=<status>` answer chosen API calls, which is how to see
   empty, error and edge states the real data doesn't have.

## Against the Docker Desktop install (https://openplan.localhost)

Sign in on `https://openplan.localhost` once, then serve your working tree
through a throwaway Vite config (keep it outside the repo), so the session
cookie carries over:

```ts
// web/vite.local.config.ts: don't commit
import base from "./vite.config";
export default {
  ...base,
  server: {
    allowedHosts: ["openplan.localhost"],
    proxy: { "/v1": { target: "https://openplan.localhost", changeOrigin: true, secure: false } }
  }
};
```

Run `npx vite --config vite.local.config.ts --port 5174` and open
`http://openplan.localhost:5174`.

## Headless Chrome

`/usr/bin/chromium` on Linux, `/Applications/Google Chrome.app/Contents/MacOS/Google Chrome`
on a Mac. For a one-off look, `--headless=new --screenshot=out.png
--window-size=1280,800` with `--virtual-time-budget=6000`, or Chrome dumps
the page before React renders. Check desktop widths only: 1280 is the
reference and 1024 the narrowest.
