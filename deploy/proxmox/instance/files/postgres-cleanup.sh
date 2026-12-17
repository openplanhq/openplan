#!/bin/sh
# A deleted preview's databases and role. FORCE ends any session still open.
set -eu
psql -v ON_ERROR_STOP=1 -v role="openplan_$INSTANCE" -v instance="$INSTANCE" <<'SQL'
-- Dropping a database takes its owner: the provisioner holds the role with
-- SET but not INHERIT, so it becomes the role for the drops. A role that's
-- already gone (a rerun) leaves nothing to drop.
SELECT format('SET ROLE %I', :'role')
  WHERE EXISTS (SELECT FROM pg_roles WHERE rolname = :'role')\gexec
SELECT format('DROP DATABASE IF EXISTS %I WITH (FORCE)', name)
  FROM unnest(ARRAY[
    format('openplan_%s', :'instance'),
    format('temporal_%s', :'instance'),
    format('temporal_visibility_%s', :'instance'),
    format('dex_%s', :'instance')
  ]) AS name\gexec
RESET ROLE;
DROP ROLE IF EXISTS :"role";
SQL
