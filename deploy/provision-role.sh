#!/bin/sh
set -eu
psql -X -h db -U postgres -d kkkshare -v ON_ERROR_STOP=1 <<'SQL'
\getenv app_password DB_APP_PASSWORD
SELECT format('CREATE ROLE kkkshare_web LOGIN PASSWORD %L', :'app_password')
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname='kkkshare_web')\gexec
ALTER ROLE kkkshare_web WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD :'app_password';
REVOKE ALL ON DATABASE kkkshare FROM PUBLIC;
GRANT CONNECT ON DATABASE kkkshare TO kkkshare_web;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO kkkshare_web;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO kkkshare_web;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO kkkshare_web;
SQL
