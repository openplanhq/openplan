-- The keys the api signs workload identity tokens with (#808). Install-wide,
-- with no tenant: an install is one OIDC issuer, so every tenant's runs are
-- signed by the same keys. The newest row signs and every row is published, so
-- a later key can be added without breaking tokens already handed out.
--
-- Rows are ordered by id, never by created_at, which can tie or step backwards
-- with the clock.

create table workload_identity_keys (
	id          bigint      generated always as identity primary key,
	-- A PEM private key, encrypted with the credential cipher
	-- (CREDENTIAL_ENCRYPTION_KEY); never stored in plaintext.
	private_key text        not null,
	created_at  timestamptz not null default now()
);
