# Authentication and Authorization

This document defines how openplan authenticates through Dex and the OpenFGA
model used for per-stack authorization. The broader
trust model and authorization invariants remain in the
[authentication and authorization security architecture](security-architecture.md).

## Identity Provider

[Dex](https://dexidp.io) is openplan's identity provider in every deployment,
and the only way in: openplan holds no passwords and checks no credential of
its own. Every other way to sign in — a corporate OIDC or SAML provider,
GitHub, LDAP — is a Dex connector, so openplan integrates with exactly one
provider. The API speaks standard OIDC to the issuer named by
`OIDC_ISSUER_URL`, as one confidential client registered in Dex's
`staticClients`.

The client's one redirect URI is derived, never configured separately:

```text
Redirect URIs:
  <OPENPLAN_PUBLIC_URL>/v1/auth/callback
```

Allowed web origins stay empty: the browser only ever calls the API's own
origin, so no CORS configuration exists anywhere in `internal/api`.

### Dex on the local stack

Compose runs [Dex](https://dexidp.io) v2.45.1 at `http://dex.localhost:5556/dex`,
configured by `deploy/dex/config.yaml` and stored in its own `dex` database on
the shared Postgres server. It registers the `openplan-api` client with the
same `OIDC_CLIENT_SECRET` the API reads, and two static password users:
`admin@openplan.local` / `admin-local-only` and `member@openplan.local` /
`member-local-only`. Neither has a role: see "The first admin" below. The
second is for trying access grants on someone other than yourself.
Local users are Dex's password DB; add more to `staticPasswords` in the config,
or through Dex's gRPC API, which takes a bcrypt hash and never plaintext.

`dex.localhost` resolves to loopback in the browser and to the Dex container
through its Compose network alias, so one issuer string satisfies both — the
API compares the discovery document's issuer to `OIDC_ISSUER_URL` byte for
byte. `curl` resolves `*.localhost` to its own loopback and ignores the alias,
so test from inside a container with `wget` instead.

Dex v2.45.1 keeps no browser session, advertises no `end_session_endpoint`,
and sends no back-channel logout; see "Logout" below for what that means today
and what changes once a Dex release ships sessions. Dex's `sub` is
`base64url(protobuf{user_id, connector_id})`, stable for a given user and
connector.

## OIDC Client and Claims

There is one client. The API is the only OIDC client and the only party that
ever talks to the provider: `/v1/auth/login`, `/v1/auth/callback`, and
`/v1/auth/logout` on the API run the entire authorization-code exchange
server-side with PKCE S256, holding the client secret, and the browser receives
nothing but an httpOnly session cookie (see "Browser Session" below).

The API verifies **ID tokens**, not access tokens, and checks `aud` against
`OIDC_CLIENT_ID`. An ID token's `aud` is the client ID by construction, so
nothing on Dex needs configuring to mint the right audience.

## Global Roles

Global roles are relationships on the OpenFGA `platform` singleton, not IdP
claims. Nothing in an ID token grants authority; see "OpenFGA Stack
Authorization" below.

### The first admin

openplan never comes with an admin, and giving someone the role takes already
being one. Whoever runs the server starts it off:

- **`openplan-api make-admin <id>`,** run in the api's container, makes someone
  who has signed in an admin at once. This is the way for people. It is also
  the way back in when no admin can help: see
  [Make someone an admin](operations.md#make-someone-an-admin).
- **`OPENPLAN_FIRST_ADMIN_IDS`** is for automation, such as previews. At a start
  where nobody is an admin, everyone it names becomes one before the API
  serves, all of them or none, with an audit event each. Where someone already
  is, it changes nobody, so an admin removed on Access doesn't come back with a
  restart. The log says what it did.

An id is Dex's `sub`, never an email: an upstream connector can assert any
address, whereas the `sub` includes the connector, so a GitHub user who shares
an address with someone else can't claim their role. An id Dex can't have
issued, such as an email or two ids with a comma between them, stops the start.
One that is well formed and wrong becomes an admin nobody can sign in as, and
uses the setting up: `make-admin` gets you in, and Access removes the other.

An admin is an identity-provider user plus a tuple, nothing more. openplan
holds no password, so a lost one is reset at the provider.

Up to v0.5.0 there was a `root` role above admin, given to whoever
`OPENPLAN_ROOT_SUBJECT` named. It is gone. The API refuses to start while that
setting is there, and removes the role from everyone who still has it, at every
start: see [Upgrading](operations.md#from-v050-or-earlier-root-is-gone).

## API Runtime Security Configuration

The API validates its authentication and authorization configuration before it
connects to Postgres or Temporal or starts its HTTP listener.

| Variable | Sensitive | Purpose |
|---|---:|---|
| `OPENPLAN_ENVIRONMENT` | No | Optional runtime mode; empty defaults to `development`; valid values are `development` and `production` |
| `OIDC_ISSUER_URL` | No | Required exact issuer URL of Dex |
| `OIDC_CLIENT_ID` | No | Required OAuth client ID; also the ID token audience the verifier checks against |
| `OIDC_CLIENT_SECRET` | Yes | Required; the API is a confidential client and authenticates as one when it exchanges a code |
| `OPENPLAN_PUBLIC_URL` | No | Required; the origin the browser reaches. The API derives its own OIDC redirect URI (`<OPENPLAN_PUBLIC_URL>/v1/auth/callback`) and post-logout redirect URI from it — never from `Host` or `X-Forwarded-Proto`, which an attacker can set |
| `SESSION_ENCRYPTION_KEY` | Yes | Required 32-byte key (raw, base64, or hex) that seals the short-lived login transaction cookie (`state`, `nonce`, PKCE verifier, `return_to`) and encrypts each session row's stored ID token at rest |
| `OPENPLAN_WORKLOAD_IDENTITY_ISSUER` | No | Optional OIDC issuer named by the tokens template runs exchange for AWS credentials; defaults to `<OPENPLAN_PUBLIC_URL>/oidc`. Must be `https://` with no port, reachable by AWS, and chosen once: see [workload identity](workload-identity.md) |
| `OPENPLAN_SESSION_ABSOLUTE_TTL` | No | Optional hard cap on a session from sign-in, never extended; defaults to `8h` |
| `OPENPLAN_SESSION_IDLE_TTL` | No | Optional idle bound, sliding on activity; defaults to `1h`; must not exceed `OPENPLAN_SESSION_ABSOLUTE_TTL` |
| `OPENPLAN_FIRST_ADMIN_IDS` | No | Optional, for automation: the `sub` of each person who becomes an admin at a start where nobody is one, separated by spaces; see "The first admin" above |
| `OPENFGA_STORE_NAME` | No | Optional name of the store the API adopts; defaults to `openplan` |

The tenant is the authoritative security boundary. openplan is single-tenant:
every deployment serves the one built-in tenant `default`, and there is no
setting for it. Every authenticated tenant-scoped route compares its
`{tenant_id}` path value with `default` before decoding a body or accessing
application services, repositories, logs, artifacts, or authorization data.
Missing, malformed, and mismatched tenant paths return `404` without disclosing
whether a referenced resource exists.

The React application reads the tenant from `GET /v1/me` (`tenant_id`) and
scopes every request to it, so the frontend has no tenant setting of its own.

Development permits the documented loopback HTTP issuer. Production must be
selected explicitly with `OPENPLAN_ENVIRONMENT=production`; it requires HTTPS for
external dependencies and refuses every key and password `.env.example` and the
compose files ship: the example `SESSION_ENCRYPTION_KEY` and
`CREDENTIAL_ENCRYPTION_KEY` in any encoding, and the example passwords in
`OIDC_CLIENT_SECRET`, `S3_SECRET_ACCESS_KEY` and the `POSTGRES_URL` and
`VALKEY_URL` connection URLs. A published password is refused in any of these,
not only the one it ships in, and the startup error names every setting at
fault without quoting a value. The example user names and S3 access key ID are
identifiers, not secrets, and are accepted. Unknown modes and unsafe URLs or
identifiers stop startup. The executor reads `OPENPLAN_ENVIRONMENT` too, and in
production refuses the example passwords in the two of these settings it
holds, its own `VALKEY_URL` and `S3_SECRET_ACCESS_KEY`; the Helm chart runs it
in production.

There is nothing to record for OpenFGA. It runs inside the API process, creates
its tables in the application database, and resolves the store and the
authorization model from the model in this repository at startup — adopting an
existing store and model when they match, and refusing to start when more than
one matches, because picking one would silently decide which tuples count.

`OIDC_AUDIENCE` is retired: it named a resource identifier that used to be
forced into an access token's `aud`, and that concept does not exist for the
ID token the API verifies now. Setting it is a hard startup error rather than
a silently ignored or aliased variable — this codebase carries no
compatibility shims, and a config file that still names the old variable
should fail loudly rather than start with a meaning it no longer has. Set
`OIDC_CLIENT_ID` instead.

## API Token Verification

The API accepts compact **ID tokens** — not access tokens, and not opaque
tokens — for the configured issuer and `OIDC_CLIENT_ID`. Signature, issuer,
audience, expiry (with a small acceptable clock skew), and subject checks
complete before identity data is returned. During the login callback the
handler additionally compares the token's `nonce` claim against the one it
sealed into the transaction cookie; PKCE plus a confidential client already
closes code injection, so this is defence in depth rather than the
load-bearing control.

Provider discovery and JWKS signing keys are cached. A new or replaced signing
key triggers one bounded refresh, so routine key rotation does not require an
API restart. A fresh cached key continues to work through a short provider
outage. If the verifier cannot fetch required public keys, it fails closed and
exposes no token or provider-response detail.

AUTH-007 middleware owns HTTP status mapping and credential parsing.

## API Request Authentication

The `openplan_session` cookie is the only credential `/v1` accepts. The
middleware hashes it, looks up the session row, and checks `Session.IsLive`
against openplan's own bounds — see "Browser Session" below. The IdP is not
consulted on this path at all; the ID token behind the session was verified
once, at the callback, and its claims copied onto the row there.

An `Authorization` header authenticates nothing. openplan previously accepted an
`Authorization: Bearer <id-token>` header for "a CLI or service-to-service
caller," and that was removed because:

- **Nothing used it.** There is no CLI in this repository; the executor reaches
  only Temporal and the artifact store and never calls the API; and the web
  client sends no `Authorization` header — it relies on the cookie.
- **A CLI could not have used it.** The flow is server-side, so no endpoint
  hands a token to a caller, and no refresh token is stored. A CLI would have
  had to re-run the whole browser flow every time the token expired.
- **It made the ID token a key.** RP-initiated logout necessarily puts that
  token in a URL, where it reaches browser history and every access log in
  between. While the Bearer path existed, a copy read out of one of those
  worked against every `/v1` route.
- **A signed token cannot be revoked.** Logout, back-channel logout, and an
  admin disabling an account all mark a session row. None of them can reach a
  JWT somebody already holds.

A non-browser caller therefore wants a credential openplan issues and can revoke
— personal access tokens, the device authorization flow, or service accounts —
not a re-used ID token. None of those exist yet.

The two health probes (`/healthz` and `/readyz`; see
[operations.md](operations.md)), the four `/v1/auth/*` routes below and the workload identity
issuer's two documents (`/oidc/.well-known/openid-configuration` and
`/oidc/.well-known/jwks.json`, which a cloud fetches to check a run's token)
remain public, and they are the only paths that do: every other path needs a session, inside `/v1` or not,
so a route added under a new prefix is protected by default. A missing,
unknown, expired, or revoked cookie receives `401` as the API's RFC 9457
problem document (`application/problem+json`, `"type": "about:blank"`,
`"status": 401`); no response carries a token, a claim or a verifier
detail, and every failed sign-in gets the same page. The api's log line for a
failed sign-in (`auth callback`) does say why: which check failed, the
verifier's verdict, the IdP's error, or the token endpoint's error response.
No log line holds a token. When
the session can't be read at all, because Postgres is down or the lookup
fails, the request gets `503` in the same shape instead. It still fails
closed, but the browser shows a retryable error rather than sending every
open tab to sign-in over a session that may be live.

After authentication, the request context contains an `authentication.Principal` with
the immutable subject and safe display claims — `Name`, `PreferredUsername`,
`Email`, and `ExpiresAt` (openplan's own idle/absolute bound). It carries no role
claim: OpenFGA is the sole authorization source, so nothing from the token
feeds an access decision. Handlers and application services obtain it with
`authentication.PrincipalFromContext` rather than parsing HTTP headers or tokens.

## Browser Session

The browser never speaks OIDC. Three API routes run the entire
authorization-code flow on its behalf, plus one more the IdP calls directly:

| Route | Purpose |
|---|---|
| `GET /v1/auth/login` | Starts the OIDC flow: generates `state`, `nonce`, and a PKCE verifier, seals them into the transaction cookie, and redirects to the IdP |
| `GET /v1/auth/callback` | Redeems the code on the back channel, verifies the resulting ID token, creates a session row, hands the browser the session cookie, and ends the session the browser held before, if any |
| `POST /v1/auth/logout` | Revokes the session row, clears the session cookie, and redirects to the IdP's RP-initiated logout where there is one |
| `POST /v1/auth/backchannel-logout` | Unauthenticated; ends sessions on Dex's own instruction — see "Logout" below |

The sign-in screen itself is a client route, `/signin`, not a server-rendered
page. It is one "Sign in" button that navigates to `GET /v1/auth/login`; every
credential prompt is the provider's. It is a button rather than an automatic
redirect so that a lost session lands on a page the user chooses to leave,
instead of spending a trip to the provider on every bounce.

`GET /v1/auth/login` takes a `return_to` query parameter, the one place the flow
accepts untrusted input, and `authentication.SafeReturnTo` reduces it to a same-origin
path or `/`. Absolute, protocol-relative (`//host`, `/\host`),
userinfo-bearing, control-character, and unnormalized paths are all refused. So
is anything under `/v1`, percent-encoded or not: no API path is a place for a
browser to land, and one of them is a trap — `return_to=/v1/auth/login` would
make the callback restart the login it has just finished, and with an SSO
session standing the browser loops until it gives up. The SPA's own loop guard
cannot catch that, because server-side redirects never load a page for it to
count. `/signin` carries the same parameter and applies the same rule to it in
the client before handing it on, so neither side has to trust the other to have
done it.

Two cookies carry the interactive flow:

| | `openplan_session` | `openplan_auth_tx` |
|---|---|---|
| Contents | an opaque 43-character reference to a session row — not a token | sealed `{state, nonce, code_verifier, return_to}` |
| Path | `/` | `/v1/auth` |
| Max-Age | none (session cookie) | 600s |
| `HttpOnly` | yes | yes |
| `SameSite` | `Lax` | `Lax` |
| `Secure` | production only | production only |

Both are `SameSite=Lax`, not `Strict`. The IdP's callback to
`/v1/auth/callback` is a cross-site top-level GET — the browser is navigating
back from the IdP's origin, not from openplan's own origin — and `Strict`
would withhold the transaction cookie on exactly that request, breaking every
login. It would look like a random state-mismatch failure rather than an
obviously misconfigured cookie.

`Lax` still stops CSRF on every mutating route in this API, because `Lax`
withholds the cookie from a cross-site request unless it is a top-level GET
navigation. A forged cross-site form or script can `POST`, `PUT`, or
`DELETE` all it wants; the browser will not attach `openplan_session` to any of
it, so the request arrives unauthenticated. This holds only because every
mutating route in the API is `POST`, `PUT`, or `DELETE` — a mutating `GET`
would defeat it, so there is not one, and there is no separate CSRF token.

`openplan_session` needs no encryption: it carries no claims to protect, only 32
bytes of CSPRNG output rendered as base64. The database never stores that
value, only its SHA-256 hash (`id_hash`), so a leaked row of the `sessions`
table yields no usable cookie, and a tampered cookie value simply hashes to no
row — indistinguishable from an expired session. The transaction cookie
**is** sealed with AEAD (`SESSION_ENCRYPTION_KEY`), because `state` is only
meaningful if the browser cannot forge it — an attacker who can set a cookie
can set a query parameter too, and unsealed state would let login-CSRF back
in.

### Session Lifetime

A session is openplan's own record, not Dex's. A row in the `sessions` table
(`internal/postgres/migrations/0018_sessions.sql`) is a session openplan issues,
expires, and revokes on its own terms, which an ID token cannot offer: its
`exp` is fixed when it is minted, so it cannot slide on activity, and a copy of
it cannot be revoked. Dex v2.45.1 keeps no browser session of its own, so
nothing on the provider side supplies either. The session cookie once held the
raw ID token, with exactly those limits.
`internal/authentication.Session` is the Go type; `internal/authentication.SessionStore` is the
persistence interface the cookie path of `RequireAuthentication` depends on.

`handleAuthCallback` copies the verified ID token's claims onto the row once,
at sign-in — subject, name, preferred username, email, and the `sid` claim
when Dex sends one (only with Dex sessions enabled; see "Logout" below). Every
later request authenticates against that row; the ID token is never
re-verified or re-read after the callback. Session length is therefore set in
openplan's config, not by Dex's `expiry.idTokens`.

Two independent bounds decide whether a session is live (`Session.IsLive`):

| Bound | Config | Default | Behavior |
|---|---|---|---|
| Absolute | `OPENPLAN_SESSION_ABSOLUTE_TTL` | `8h` | Set once at sign-in and never extended — a hard cap from `CreatedAt`, not slid by activity |
| Idle | `OPENPLAN_SESSION_IDLE_TTL` | `1h` | Slides on activity, but the row is written back at most once every 5 minutes (`SessionTouchInterval`), not on every request |

The session's effective expiry is the earlier of the two (`Session.ExpiresAt`),
which is what `/v1/me` reports as `session_expires_at` so the SPA can
re-authenticate proactively rather than being surprised by a `401` mid-action.
That proactive path is deliberately one-sided: asking `/v1/me` again is itself
a request and would slide the very bound it is checking, so the SPA only
re-checks when it has made some *other* request since the snapshot. A tab
nobody is using makes none, so it makes no noise at its expiry either and the
idle bound is reached — the alternative is a browser that renews itself once an
hour forever and an idle bound that can never fire. An open live-log stream is
not activity either: opening it is a request like any other, but its checks
every 20 seconds that the session is still live
(`authentication.Reauthenticate`) never slide the bound, and the stream ends
once the session does.
`OPENPLAN_SESSION_IDLE_TTL` must not exceed `OPENPLAN_SESSION_ABSOLUTE_TTL` — the
API refuses to start otherwise, since an unreachable idle bound is a
configuration mistake, not a permissive setting. Revocation (`RevokedAt`) is
checked first in `IsLive` and is unconditional: a revoked session is dead
regardless of either bound, which is what lets back-channel logout end a
session immediately instead of waiting on a TTL.

Because claims are copied once, a change at Dex — a renamed user, a deleted
password entry, a removed connector — is not observed by openplan until the
session ends. Dex v2.45.1 sends no back-channel logout, so today that staleness
window is bounded only by the idle and absolute bounds; once Dex sends one, the
window closes as soon as the notification arrives (see "Logout" below). That
trade is deliberate: session bounds openplan controls, at the cost of display
claims that are a snapshot rather than live.

The row also keeps the raw ID token, encrypted at rest, solely so
`handleAuthLogout` can pass it to Dex as `id_token_hint` during RP-initiated
logout. Dex v2.45.1 advertises no `end_session_endpoint`, so today the token is
stored and never sent; it is kept for a Dex release with browser sessions,
which makes RP-initiated logout necessary. Despite that parameter's name it is
the whole token, not a reference to one. It is encrypted with
`SESSION_ENCRYPTION_KEY` — the same required key that seals the transaction
cookie above, through a separate cipher instance
(`encryptSession`/`decryptSession` in `internal/postgres/store.go`) so the two
uses stay independently testable.

Expired rows are swept out of the table, not left in it. Revoking marks a row
rather than deleting it and expiry is a comparison made at read time, so
nothing else would ever remove one — and every row holds an encrypted ID
token. `authentication.ReapSessions` runs as a goroutine alongside the API server
(`cmd/api/main.go`) and every 15 minutes deletes rows whose absolute bound has
passed, the query the `sessions_absolute_expires_at_idx` index exists for. It
sweeps on the absolute bound alone: a row past it is dead whatever its idle
bound says, and the absolute TTL is therefore the cap on how long any dead row
can linger. Several API replicas sweeping at once is harmless — a `DELETE`
over a closed range is idempotent — so there is no leader election.

Rotating `SESSION_ENCRYPTION_KEY` therefore invalidates every stored session,
not only an in-flight login: `SessionByHash` decrypts the stored ID token on
every lookup, and a session created under the old key fails that decrypt. A
row that won't open under the current key can never become valid again, so
it is treated as no session: the request gets `401` and the browser goes to
sign-in, and the row is deleted then rather than at its absolute bound. Only
a store that can't be read at all is a `503`. Every replica has to change
the key together: one still on the old key deletes the sessions the others
create. See "Rotating secrets" in
[operations.md](operations.md#rotating-secrets).

There is still no refresh token — that part of the design is unchanged.
Storing and rotating one was evaluated and rejected: correct handling needs a
transactional store with row locking to survive concurrent requests racing a
single-use refresh token, and the new cookie has nowhere reliable to ride out
on a streaming log response. What has
changed is what "expired" means: it is no longer the IdP's ID token `exp` but
openplan's own idle and absolute bounds.

### What ends a session, and what does not

openplan never contacts Dex after the callback — no refresh, no userinfo call
— so nothing that happens at Dex ends an openplan session early unless Dex
sends a back-channel logout, which v2.45.1 does not. This is the independence
the app-owned session was built for.

Signing in again in the same browser, as another account or the same one, ends
the session that browser held. The callback revokes it once the new one is
stored, so a copy of the old cookie stops working too. A sign-in that fails
leaves it alone, and the person's sessions in other browsers stay. If the
revoke fails, the sign-in still stands: the API logs the failure, and the old
session ends at its own bounds. Open tabs share the cookie, so their next
request carries the new session; an open live-log stream ends at its next check
and reconnects with it.

Re-authentication is **not** silent for Dex's own password users. Dex v2.45.1
keeps no browser session, so when an openplan session expires the trip through
`/v1/auth/login` ends at Dex's password prompt. That is the safer of the two
possible behaviours, and it is worth being deliberate about: silent
re-authentication is the provider renewing someone without asking, which is
exactly what would nullify `OPENPLAN_SESSION_IDLE_TTL`. An abandoned browser
whose openplan session idled out would simply be resumed.

An upstream connector is the exception. GitHub, or a corporate provider behind
a Dex connector, keeps its own session, and a sign-in through it can be
silent, so for those users **openplan's idle bound is only as strong as the
upstream provider's own idle timeout.** The same will hold for Dex itself once
it has browser sessions: its `sessions.validIfNotUsedFor` must then be no
longer than `OPENPLAN_SESSION_IDLE_TTL`. Because openplan never returns to Dex
after sign-in, Dex's idle timer starts at sign-in, so a Dex idle bound no
longer than openplan's has always run out by the time openplan's does.

### Logout

`POST /v1/auth/logout` revokes the session row and clears the cookie. Revoking
the row rather than only clearing the cookie is what makes logout real: a copy
of the cookie taken beforehand stops working too. Dex v2.45.1 advertises no
`end_session_endpoint`, so `EndSessionURL` returns nothing and the browser goes
to the site root. With no Dex session to end, that is a complete logout: the
next sign-in asks for the password again.

Two pieces of code exist for a Dex release that ships browser sessions (Dex
#4945, merged to master behind `DEX_SESSIONS_ENABLED` and not in v2.45.1).
Checked against Dex master, both work as written and need only Dex
configuration:

- **RP-initiated logout.** With a Dex session standing, revoking openplan's row
  is not enough: the next "Sign in" would be answered silently from Dex's own
  cookie, returning the same user. Logout therefore redirects on to Dex's
  `end_session_endpoint` with the stored ID token as `id_token_hint`. Dex skips
  its confirmation page only when the hint matches its current session, and it
  checks the hint's signature and issuer but not its expiry, so a hint from a
  sign-in hours ago still works. The client must list `<OPENPLAN_PUBLIC_URL>/`
  in `postLogoutRedirectURIs`.
- **Back-channel logout.** `POST /v1/auth/backchannel-logout` lets Dex end
  openplan sessions when a Dex session ends — at Dex's logout endpoint, or when
  an operator deletes the session through Dex's API — instead of waiting on
  openplan's bounds. The client registers it as `backchannelLogoutURI`; see
  "Back-Channel Logout" below.

Dex's MFA also requires browser sessions, so turning MFA on means turning both
of these on.

Logout redirects rather than returning Dex's logout URL in a JSON body. That
URL carries the raw ID token as `id_token_hint`, and there is no reason to hand
that to script on the origin. A `Location` header on a `303` is not
script-readable. The route is `POST`, not `GET`, so a cross-site image tag
cannot trigger it — though `SameSite=Lax` would already make such a request
arrive without the session cookie regardless.

The token does still travel in a URL the browser navigates to, so it reaches
browser history, Dex's access log, and any proxy in between. That is normal
and is what the spec assumes: an ID token is an identity assertion issued to
one client, not a credential. It is only true here because `/v1` no longer
accepts bearer tokens — while it did, a copy read out of any of those logs was
a working API credential that survived the very logout that wrote it there.

### Back-Channel Logout

`POST /v1/auth/backchannel-logout` is unauthenticated by necessity: it is
called by Dex's own server, which holds no openplan cookie and no bearer
token. The credential is the logout token itself (OIDC Back-Channel Logout
1.0), verified against the same JWKS and issuer that verify ID tokens
(`OIDCVerifier.VerifyLogoutToken`). openplan checks signature, issuer, audience,
`iat` freshness (2-minute maximum age), the required
`http://schemas.openid.net/event/backchannel-logout` event, and rejects any
token carrying `nonce` — its presence would mean an ID token is being replayed
as a logout token, which would let anyone holding one revoke another user's
sessions.

A logout token identifies what to revoke by `sid` or `sub`, and openplan prefers
the narrower one, so signing one device out does not sign the user out
everywhere. Dex puts the same `sid` in the ID token and the logout token, so
with Dex a `sid` match (`RevokeSessionsByIDPSessionID`) revokes exactly one
browser session. The handler also falls back to `sub` for a provider that
leaves `sid` out of one token or the other: a `sub`-only token revokes every
session for that user (`RevokeSessionsBySubject`), and a `sid` that matches
nothing revokes that user's sessions that carry no `sid` of their own. The
endpoint returns `200` whether or not anything matched — whether openplan holds
a session for a given `sid` is not something an unauthenticated caller gets to
learn.

The URI must be **reachable from Dex**, not from the browser. The callback and
post-logout redirect URIs are resolved by the browser, so `OPENPLAN_PUBLIC_URL`
(e.g. `http://localhost:5173` on the reference stack) is correct for them, but
a back-channel logout is a server-to-server POST from Dex's own process. On the
Compose network that is `http://api:8081/v1/auth/backchannel-logout`;
`http://localhost:5173` inside Dex's container is its own loopback, and the
notification would silently never arrive. The reference stack registers
nothing yet, since v2.45.1 would never call it.

Until Dex calls this endpoint, sessions end at their own absolute and idle
bounds, exactly as if it did not exist. The endpoint only closes the gap
between "Dex considers this session over" and "openplan does too."

## Identity Projection

Grant display names and the user-search box read a local `users` table, not
Dex.

There is nothing to read from Dex here. `/userinfo` only ever describes the
bearer of the token presented, so it cannot look up a third user, and Dex's
gRPC API (v2.45.1) lists only its own password-DB entries, never someone who
signs in through a connector. openplan previously read a directory from one
provider's admin API. That is gone.

Instead, every ID token openplan verifies already carries what the UI needs, and
the callback writes it down:

| Column | Source |
|---|---|
| `sub` | the `sub` claim — the only stable key, and the same string that becomes `user:<sub>` in an OpenFGA tuple |
| `display_name` | the first non-empty of `name`, `preferred_username`, `email`, `sub` |
| `email` | the `email` claim, which may be empty |
| `first_seen_at` | set on the first sign-in and never updated |
| `last_seen_at` | moved on every sign-in |

The write happens in the OIDC callback, before the session row is created, and
a failure there fails the sign-in. Ordering it first is what makes the useful
statement true: **a session row exists only for a subject that is in the
projection.**

This is a projection, not a directory. openplan is not the source of truth for
identity and performs no account lifecycle: nothing creates, disables, or
deletes a row except a sign-in. A changed name or email is picked up the next
time that person signs in.

### Accepted limitation: a user must sign in before they can be granted a role

A person who has never signed in is not in the projection, does not appear in
the search box, and cannot be granted a role — `PUT .../grants/{user_sub}`
answers `422 validation-failed` with a `not_signed_in` issue on `#/user_sub`. They sign in once, which lands them in the projection, and
are grantable from then on.

This is deliberate, and it has an ordering consequence worth knowing before you
hit it: to give a colleague access, they must sign in first, and only then can
you grant them a role. `openplan-api make-admin` holds to it too. Only
`OPENPLAN_FIRST_ADMIN_IDS` doesn't: it can name someone who has never signed
in, since a preview install has nobody to click for it.

There is no pending-grant mechanism and no email-to-`sub` reconciliation, both
of which would mean inventing an identity openplan has not been told about. SCIM
is the answer if pre-provisioning is ever genuinely required, and is
out of scope here and in the security architecture.

## OpenFGA Stack Authorization

The model defines `user`, `platform`, `stack` and `catalog` types. On a stack, only the
four direct stack roles can be assigned to a user; the permission relations
are derived and cannot be assigned directly. The platform roles (`viewer`,
`editor`, `admin`) are under "Platform roles" in the
[security architecture](security-architecture.md#platform-roles).

### Role and Permission Matrix

| Direct stack role | `can_view` | `can_operate` | `can_approve` | `can_manage_access` | Meaning |
|---|---:|---:|---:|---:|---|
| `owner` | Allowed | Allowed | Allowed | Allowed | Everything an approver can, and manage access |
| `approver` | Allowed | Allowed | Allowed | Denied | Everything an operator can, and approve |
| `operator` | Allowed | Allowed | Denied | Denied | View and operate |
| `viewer` | Allowed | Denied | Denied | Denied | View only |

The roles are a ladder, viewer < operator < approver < owner: each one holds
every permission of the role below it. The derived relations are exactly:

- `can_manage_access = owner or admin from parent`
- `can_manage_credentials = can_manage_access` (Environment secrets and variables)
- `can_approve = can_manage_access or approver`
- `can_operate = can_approve or operator`
- `can_view = can_operate or viewer or can_view from parent`

`parent` is the platform, so a platform `admin` holds every stack permission, and a platform `viewer` or `editor` can view every stack.

Templates are in the tenant's `catalog`, whose `parent` is the platform too:

- `can_manage = can_edit from parent`
- `can_view = viewer or can_view from parent`

Its `viewer`s are never people. They are each stack's
`member = owner or operator or approver or viewer`, so holding any role on any
stack reads the templates: see "Reading templates" in the
[security architecture](security-architecture.md#reading-templates).

`operator` always means the per-stack OpenFGA role in this repository. The
person or pipeline that configures and deploys the services is the deployment
administrator.

The model is authored in OpenFGA's DSL at
`internal/authorization/authorization-model.fga`, which is what changes to
permissions are written and reviewed in and the only form of the model in the
repository. The API embeds that file and transforms it to the wire format in
process at startup; see
[local development](development.md#the-authorization-model).

### Runtime Authorization Behavior

- Stack creation requires `can_create_stack` on the platform singleton. The
  stack row, the audit event, the `owner` relationship for the creator's
  immutable subject, the `parent` edge that lets platform administrators
  reach the stack, and the stack's place in the template catalog are all written
  in **one Postgres transaction**. A stack that
  exists is therefore always one its creator can reach, and a failed grant
  leaves no stack behind. Creation is synchronous: the response describes a
  usable stack, and there is nothing to poll.
- Deleting a stack removes every relationship stored on it, the `parent` edge
  with the grants, and its place in the template catalog, in the transaction that marks it deleted and records the
  audit event. Every route under a stack asks whether the caller can view it,
  so from that commit it is `404` for everyone, platform administrators
  included.
- Role changes are the same shape. The current grants are read, the last-owner
  or last-admin guard is applied, and the converging writes are made — all
  inside the transaction that records the audit event. Platform role changes
  also take turns, so the second of two at the same moment sees what the first
  did. Stack role changes don't yet: two concurrent demotions of different
  owners can each see two, pass the guard, and leave the stack with none
  (#244).
- The authorization queue kinds are retired. `grant_stack_owner`,
  `mark_stack_ready` and `reconcile_stack_grant` existed only because a tuple
  write could not commit with the domain write that caused it.
- Higher-consistency confirmation is gone with them. It existed because a
  rejected remote write might still have landed; inside a transaction the write
  lands or the caller rolls back, and there is no third outcome.
- A denial is an answer and reaches the caller as `403` (or `404` where a route
  refuses to disclose existence). Anything else — a database failure, a timeout,
  a malformed request this code built — is an error, never a decision, and
  reaches the caller as `500`. A failure can never be rendered as a refusal:
  callers reach `ErrForbidden` only when the check returned `(false, nil)`, or
  when a platform role change, in its turn, reads that its author is no longer
  an admin.

### Endpoint Permission Matrix

The API enforces permissions in the application layer. Frontend button
visibility is never an authorization boundary.

Every path below is under `/v1/tenants/{tenant_id}`. `GET /v1/me` and
`GET /v1/version` need only a session. A stack template, run or Environment entry is authorized through
the stack it belongs to.

| Route | Required permission |
|---|---|
| `POST /templates` | Catalog `can_manage` |
| `GET /templates` | Catalog `can_view` |
| `GET /templates/{template_id}` | Catalog `can_view` |
| `PATCH /templates/{template_id}` | Catalog `can_manage` |
| `DELETE /templates/{template_id}` | Catalog `can_manage` |
| `POST /templates/{template_id}/syncs` | Catalog `can_manage` |
| `GET /templates/{template_id}/revisions` | Catalog `can_view` |
| `GET /template-revisions/{template_revision_id}/variables` | Catalog `can_view` |
| `POST /stacks` | Platform `can_create_stack` |
| `GET /stacks` | `can_view`, checked in `BatchCheck` batches until the page is full; a platform `admin` skips the per-stack check |
| `GET /attention` | `can_view`: only the stacks the caller can view are read |
| `GET /stacks/{stack_id}` | `can_view` |
| `DELETE /stacks/{stack_id}` | `can_manage_access` |
| `POST /stacks/{stack_id}/templates` | `can_operate` |
| `POST`, `GET /stacks/{stack_id}/credentials`; `DELETE /stacks/{stack_id}/credentials/{credential_id}` | `can_manage_credentials` |
| `GET /stacks/{stack_id}/template-credentials` | `can_manage_credentials` |
| `GET /stacks/{stack_id}/aws-connection` | `can_view` |
| `PUT`, `DELETE /stacks/{stack_id}/aws-connection`; `POST .../confirm`; `GET .../identity-provider` | `can_manage_credentials` |
| `GET /stacks/{stack_id}/template-aws-connections` | `can_view` |
| `GET /stacks/{stack_id}/grants` | `can_manage_access` |
| `PUT`, `DELETE /stacks/{stack_id}/grants/{user_sub}` | `can_manage_access` |
| `PUT /stack-templates/{stack_template_id}/config` | `can_operate` |
| `POST /stack-templates/{stack_template_id}/change-revision` | `can_operate` |
| `POST /stack-templates/{stack_template_id}/runs` | `can_operate`; `can_approve` too with `auto_approve` |
| `GET /stack-templates/{stack_template_id}/runs`, `.../runs/{run_number}` | `can_view` |
| `POST`, `GET /stack-templates/{stack_template_id}/credentials`; `DELETE .../credentials/{credential_id}` | `can_manage_credentials` |
| `GET /stack-templates/{stack_template_id}/aws-connection` | `can_view` |
| `PUT`, `DELETE /stack-templates/{stack_template_id}/aws-connection`; `POST .../confirm`; `GET .../identity-provider` | `can_manage_credentials` |
| `GET /template-runs/{run_id}`, `.../changes`, `.../logs`, `.../logs/{name}`, `.../logs/{name}/events` | `can_view` |
| `POST /template-runs/{run_id}/approve` | `can_approve` |
| `POST /template-runs/{run_id}/discard` | `can_operate` |
| `POST /template-runs/{run_id}/end` | `can_operate` |
| `GET /users/search` | `can_operate` on the stack its `stack_id` names; without one, platform `can_manage_platform_access` |
| `GET /queue` | A session: it lists the caller's own items |
| `GET /platform/grants`; `PUT`, `DELETE /platform/grants/{user_sub}` | Platform `can_manage_platform_access` |

Stack templates, runs, logs, log artifacts, and credential identifiers returned
with a stack inherit the owning stack decision. Non-administrator stack lists
read tenant stacks from Postgres in stable `(created_at, id)` keyset batches of
at most 50 candidates and authorize each batch through `BatchCheck(can_view)`,
until the requested page holds `limit` visible stacks plus one that proves a
next page exists, or the tenant runs out. The next page resumes after the last
stack returned. A timeout, a result count mismatch, or a later-batch failure
discards the page and returns `500`; a short page is never returned in its
place, because it would tell the caller they have access to less than they
do.

A target that is missing, or on a stack the caller can't view, returns
`404 not_found`, for a write as for a read, so stack, stack-template and run
identifiers cannot be enumerated by comparing statuses. Only a caller who can
view the stack, and may not do what they asked, gets `403 forbidden`.
An authorization failure -- a database error, a timeout, or a missing runtime
authorization -- fails closed as `500` and never produces an allowed operation
or an unfiltered list. A denial stays distinct: it is `(false, nil)` at the
boundary and becomes `403` or `404`, so a failure can never be rendered as a
refusal.

### Store and Model Resolution

There is no provisioning step and no verification command. The API resolves both
identifiers itself at startup, by the same rules the retired provisioner used:

- a store whose name matches `OPENFGA_STORE_NAME` (default `openplan`) is adopted;
  one is created only when absent
- a stored model semantically equal to the repository model is adopted; a new
  immutable version is written only when none matches
- **more than one matching store, or more than one matching model, fails
  startup.** Picking one would silently decide which tuples count, so it refuses
  rather than choosing

Repeated starts converge rather than duplicating, and a restart adopts the same
store and model rather than minting a model id that existing tuples were never
written against. A model definition change writes a new immutable version on the
next start, with no configuration to update.

Because resolution is content-addressed by the model in this repository, nothing
has to be recorded between phases and nothing has to be pasted into an
environment file. OpenFGA's own tables live in the application database, created
at startup — which is also what lets a tuple write join the same transaction as
the domain write that caused it.
