#!/bin/sh
# SPDX-FileCopyrightText: 2026 Axolotl Team
# SPDX-License-Identifier: AGPL-3.0-or-later
#
# Creates one least-privilege role and schema per service. Runs once on first
# database initialization (docker-entrypoint-initdb.d).
set -eu

: "${AXL_DB_PASSWORD:?AXL_DB_PASSWORD is required}"

for service in announcements updates assets mirrors security analytics news axoadmin; do
  psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<SQL
DO \$\$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '${service}') THEN
    CREATE ROLE ${service} LOGIN PASSWORD '${AXL_DB_PASSWORD}';
  END IF;
END
\$\$;
CREATE SCHEMA IF NOT EXISTS ${service} AUTHORIZATION ${service};
GRANT CONNECT ON DATABASE ${POSTGRES_DB} TO ${service};
GRANT CREATE ON DATABASE ${POSTGRES_DB} TO ${service};
SQL
done
