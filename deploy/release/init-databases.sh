#!/bin/sh
# Creates the databases and roles the services of docker-compose.release.yaml
# use, on its one Postgres. Dex's and Temporal's roles get the passwords the
# compose file passes in, DEX_DB_PASSWORD and TEMPORAL_DB_PASSWORD.
#
# The postgres-init service runs it on every `up`, so each statement skips what
# exists already. That includes a role: a password changed after the first run
# has to be changed in Postgres too.
#
# It differs from the repository's deploy/postgres/init.sh, which runs inside
# the postgres container on its first start, in creating openplan's database
# here and not the tests' one.
#
# OpenFGA has no entry here: it is embedded in the API and its tables live in
# the application database, created by the API at startup. That is what lets a
# tuple write join the same transaction as the domain write that caused it.
set -eu

# The host matters: this script runs in a container built from the postgres
# image, so it has a psql client but no server of its own. The repository's
# deploy/postgres/init.sh gets away with a local socket because it is bind-
# mounted INTO the postgres container; a standalone compose file has to reach
# the postgres service over the network instead.
psql -v ON_ERROR_STOP=1 -h postgres -U openplan -d postgres \
	-v dex_password="$DEX_DB_PASSWORD" \
	-v temporal_password="$TEMPORAL_DB_PASSWORD" <<-'EOSQL'
	-- The application database. The api service connects to this one, and the
	-- API creates its own tables at startup.
	SELECT 'CREATE DATABASE openplan OWNER openplan'
	WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'openplan')\gexec

	-- The passwords come in as psql variables, which %L quotes as literals,
	-- so a password of the operator's own cannot break out of the statement.
	SELECT format('CREATE ROLE dex LOGIN PASSWORD %L', :'dex_password')
	WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'dex')\gexec
	SELECT 'CREATE DATABASE dex OWNER dex'
	WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'dex')\gexec

	SELECT format('CREATE ROLE temporal LOGIN PASSWORD %L', :'temporal_password')
	WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'temporal')\gexec
	SELECT 'CREATE DATABASE temporal OWNER temporal'
	WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'temporal')\gexec
	SELECT 'CREATE DATABASE temporal_visibility OWNER temporal'
	WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'temporal_visibility')\gexec
EOSQL
