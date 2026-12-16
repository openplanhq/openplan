-- A command line signs in through the device flow: it asks for a pair of
-- codes, a person confirms the short one in a browser that is already signed
-- in, and the command line's next poll is answered with a session of its own.

-- What holds a session now decides its bounds and what it may do: only a
-- browser's session may approve a command line's sign-in, or a command line
-- could renew itself past its absolute bound for ever. Every row so far was a
-- browser's.
alter table sessions
	add column kind text not null default 'browser' check (kind in ('browser', 'cli')),
	-- The machine a command line's session was asked from, as it reported
	-- itself. For people to tell sessions apart; empty on a browser's.
	add column label text not null default '';

-- device_code_hash, not device_code, for the reason sessions holds id_hash:
-- the value handed to the command line is 32 bytes of CSPRNG output, and a
-- dump of this table yields none that can be redeemed.
--
-- user_code is stored as it is. It has to be found by what a person types,
-- it lives ten minutes, and it opens nothing without a signed-in browser.
--
-- No tenant_id, as on sessions: this is an authentication fact, and the
-- deployment serves one configured tenant.
create table device_authorizations (
	device_code_hash text primary key,
	user_code text not null,
	client_name text not null,
	status text not null check (status in ('pending', 'approved', 'denied')),
	created_at timestamptz not null,
	expires_at timestamptz not null,
	last_polled_at timestamptz,
	-- The approver, copied from their session. The command line's session is
	-- built from these, so they exist exactly when the request is approved.
	subject text not null default '',
	name text not null default '',
	preferred_username text not null default '',
	email text not null default '',
	constraint device_authorizations_approver check ((status = 'approved') = (subject <> ''))
);

-- A user code names one request for as long as its row stands. A code is
-- minted at random, so a clash is a retry with another, never a second row.
create unique index device_authorizations_user_code_idx on device_authorizations (user_code);

-- Supports dropping the requests nobody answered in time.
create index device_authorizations_expires_at_idx on device_authorizations (expires_at);
