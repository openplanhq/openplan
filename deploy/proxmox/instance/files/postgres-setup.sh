#!/bin/sh
# The instance's role and its four databases, as the provisioner role. Every
# statement can run again: a setup that failed halfway finishes on the next
# sync. The password is set each time, so the Secret stays the truth.
set -eu
psql -v ON_ERROR_STOP=1 -v role="openplan_$INSTANCE" -v instance="$INSTANCE" \
  -v password="$(cat "$WORK/db-password")" <<'SQL'
SELECT format('CREATE ROLE %I LOGIN', :'role')
  WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = :'role')\gexec
ALTER ROLE :"role" LOGIN PASSWORD :'password';
-- From Postgres 16, a database is created for a role only by a member that
-- may SET it; the provisioner made the role, so it can grant itself that.
GRANT :"role" TO CURRENT_USER WITH INHERIT FALSE, SET TRUE;
SELECT format('CREATE DATABASE %I OWNER %I', name, :'role')
  FROM unnest(ARRAY[
    format('openplan_%s', :'instance'),
    format('temporal_%s', :'instance'),
    format('temporal_visibility_%s', :'instance'),
    format('dex_%s', :'instance')
  ]) AS name
  WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = name)\gexec
SQL
