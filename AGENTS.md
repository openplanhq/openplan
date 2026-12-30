# Repository Guidelines

## Project Structure & Module Organization

This repository contains the `openplan` Terraform platform. Go services live in
`cmd/` (`api`, `executor`, and provisioning commands) and reusable backend code
is under `internal/`. Key boundaries include `internal/api`, `internal/app`,
`internal/postgres`, `internal/workflows`, `internal/activities`, and
`internal/runner`. The React/Vite frontend is in `web/`; infrastructure and
local dependencies are defined in `docker-compose.yaml` and the Dockerfiles.
Architecture and design notes are in `docs/`, while OpenFGA models are in
`openfga/`, authored in the `.fga` DSL and transformed to OpenFGA's wire format
in process.

## API Endpoints

`docs/openapi.yaml` is the only source of truth for the API: which endpoints
exist, who may call each one (its `security`), what it takes and what it
returns. To learn any of that, read the spec, not another document. To change
it, change the spec in the same PR as the code.

Never write it down in another document: name the route where a reader needs it
and link to the spec for the rest. A plan may describe the change it proposes,
not the endpoints as they are.

`postman/` is generated from the spec, never edited by hand; `CONTRIBUTING.md`
has the commands. The tests in `internal/api` hold the server to the spec:
routes, permissions, statuses and bodies. They check only the bodies they get, so
a new field needs a test that sends it.

## What the Product Must Do

`openspec/specs/` says what the product does and must keep doing: one spec per
page of the web app (`ui/`) and per area of the backend (`backend/`). A spec has
requirements, each with scenarios, and a test in this repo proves every
scenario.

**To learn how a page or an area behaves, read its spec before the code.**

**Before you change a page or an area, read its spec.** Keep every requirement
met. To drop or reword one, the owner decides. Change the spec, its tests and
the code in the same PR. A page or an area with no spec yet gets one with
the first change to it, covering what that change touches.

`openspec/changes/` holds drafts: requirements a page or an area should meet and
doesn't yet, one folder each. A draft is a proposal, not a decision to build it.
The PR that builds one moves its requirement into the spec and deletes the
draft.

**The link to the test** is a comment right above it, with the spec's path and
the scenario's name in lower case, without apostrophes, hyphens for the rest:

```go
// @openspec backend/auth/sign-in-and-sessions#a-copied-cookie
func TestLogout_EndsTheSession(t *testing.T) {
```

`make specs-check` fails when no test names a scenario, or a comment names a
scenario that isn't there. It can't tell whether that test is skipped from inside
(`t.Skip`, `describe.skip`), whether it proves what its scenario says, or whether
a spec's words are still right: check all three when you write or review a
change.

**Writing a spec:**

- Say what a person or a caller can see happen, never how the code does it. No
  endpoints: those are in `docs/openapi.yaml`.
- Plain words. One thing per requirement, with MUST. Name a scenario for its
  case, and no two in one spec alike.
- Only what is true today and proven by a test. What should be true is a draft.
- A decision's reason goes in "Why These Decisions" at the end of the spec, with
  whose it was and the date.
- This repo is public: never put a security weakness in a spec or a draft. Report
  it the way `CONTRIBUTING.md` ("Security") says.

The format is [OpenSpec](https://github.com/Fission-AI/OpenSpec)'s. We use its
validator, not its workflow or its agent skills.

## Build, Test, and Development Commands

Run backend tests and formatting from the repository root:

```bash
go test ./...
gofmt -w $(rg --files cmd internal -g '*.go')
```

Run frontend checks from `web/`:

```bash
npm install
npm run build
npm test
```

`npm run build` type-checks and builds the Vite app, tests included; `npm test`
runs them (Node 22, as CI does).
For local integration work, copy `.env.example` to `.env`, start the
dependencies as described in `README.md`, then run `go run ./cmd/api`. The
executor runs only in its Linux image, so keep it in Compose. Start the UI with
`npm run dev`.

## Coding Style & Naming Conventions

Use standard Go formatting (`gofmt`) and idiomatic Go names: exported symbols
use PascalCase and unexported symbols use camelCase. Keep packages focused on
their boundary and place interfaces near the consumer. Frontend code uses
TypeScript/React conventions: components and types use PascalCase, hooks use
`use...`.

## Testing Guidelines

Tests use the standard `testing` package with Testify helpers. There are two
kinds.

**Unit tests** cover a package through its exported contract (issue #685 tracks
adding them package by package). They test the contract, not the
implementation: a refactor that keeps behaviour must not break them, so never
assert internal state or call order unless the interaction is the contract.
Each test makes one claim, named after it, with arrange/act/assert and no logic
in the body; expected values are literals worked out by hand (say how in a
comment), never recomputed with the production code. Mock only the boundaries
we don't own (clock, network, filesystem, Temporal, exec); use real
collaborators otherwise. No real time, network or sleeps. Failure paths are
tested too. When a behaviour change makes a test wrong, change the test with
the code instead of adding new code beside the old.

The web app (`web/`) follows the same rules with Vitest and Testing Library
(`npm test`; issue #737 tracks adding them). Components are tested through
what a user sees and does (roles, labels, text), never through props, state or
class names; `fetch`, the clock and `EventSource` are the boundaries to fake,
and the router, query client and components stay real.

**Guard tests** check behaviour that would otherwise fail silently, in
production: the authorization model matrix and the differential test
(`internal/authorization`), the API spec against the server
(`internal/api/openapi_test.go` and `openapi_bodies_test.go`), the sandbox tests (`internal/sandbox/sandboxtest`,
`make sandbox-test`), the workflow replay test (`internal/workflows`,
`make workflow-replay`) and the release stack's check against the dev stack
(`deploy/release`).

Code whose contract is what Postgres does (`internal/postgres`,
`internal/migrationlock`) is tested against a real Postgres, not a mock of pgx:
`internal/postgres/postgrestest` gives each test a schema of its own (`Pool`,
`MigratedPool`, or `Config` for code that opens its own connections), dropped
when the test ends. It uses the database `OPENPLAN_POSTGRES_TEST_DSN` names,
which CI and `make check` set; without it those tests are skipped with the
reason.

`make differential-test` runs the authorization tests that need a real Postgres
(`docker compose up -d postgres` first). They skip silently without one, and one
of them -- `TestTransactionalWriteMatchesUpstream` -- is the only guard on
`internal/authorization/write.go`, which transcribes OpenFGA's own write path so
a tuple write can join our transaction. **Run it after every
`go get github.com/openfga/openfga@...`**: a transcription diverges silently, and
nothing else will tell you.

## Commit & Pull Request Guidelines

Use short, imperative, lowercase-prefixed commit subjects such as
`feat:`, `fix:`, `test:`, `refactor:`, or `docs:`. Pull requests should explain
the behavior change, call out configuration or migration impact, link related
issues/design documents, and list validation commands. Include UI screenshots
when frontend behavior or layout changes.

Always use the GitHub CLI (`gh`) for GitHub interactions, including inspecting
issues, pull requests, reviews, checks, and workflows, and for creating or
updating pull requests. Run `gh auth status` before account-authenticated
operations.

## Security & Configuration Tips

Treat `.env` credentials and tokens as local secrets; never commit them.
Provisioning output may contain sensitive identifiers, so copy only the
documented assignments into `.env` and do not execute bootstrap output.
