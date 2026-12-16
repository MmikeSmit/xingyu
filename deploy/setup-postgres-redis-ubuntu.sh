#!/usr/bin/env bash
# Hardened Local PostgreSQL + Redis Provisioner for 2C4G Ubuntu Server
# - Binds strictly to 127.0.0.1 (zero public port exposure)
# - Tunes memory footprint (~128MB Postgres shared_buffers + 64MB Redis maxmemory) so existing services stay fast
# - Generates cryptographically random DB & Redis passwords into /etc/shier-cdk/db.env (0600)

set -euo pipefail

ENV_DIR="/etc/shier-cdk"
ENV_FILE="${ENV_DIR}/db.env"

if [[ -f "${ENV_FILE}" ]]; then
  echo "[INFO] ${ENV_FILE} already exists. Skipping credential regeneration."
  exit 0
fi

echo "[1/4] Installing PostgreSQL and Redis..."
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq postgresql postgresql-contrib redis-server openssl

PG_PASS="$(openssl rand -hex 24)"
REDIS_PASS="$(openssl rand -hex 24)"
DB_NAME="shier_cdk"
DB_USER="shier_cdk_app"

echo "[2/4] Hardening & tuning PostgreSQL for 2C4G server (127.0.0.1 only)..."
PG_CONF="$(find /etc/postgresql -name postgresql.conf | head -n 1)"
if [[ -n "${PG_CONF}" ]]; then
  sed -i "s/^#\?listen_addresses.*/listen_addresses = '127.0.0.1'/" "${PG_CONF}"
  sed -i "s/^#\?shared_buffers.*/shared_buffers = 128MB/" "${PG_CONF}"
  sed -i "s/^#\?work_mem.*/work_mem = 4MB/" "${PG_CONF}"
  sed -i "s/^#\?max_connections.*/max_connections = 60/" "${PG_CONF}"
fi
systemctl enable --now postgresql
systemctl restart postgresql

sudo -u postgres psql -v ON_ERROR_STOP=1 <<SQL
DO \$\$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = '${DB_USER}') THEN
    CREATE ROLE ${DB_USER} LOGIN PASSWORD '${PG_PASS}';
  ELSE
    ALTER ROLE ${DB_USER} WITH PASSWORD '${PG_PASS}';
  END IF;
END
\$\$;
SELECT 'CREATE DATABASE ${DB_NAME} OWNER ${DB_USER}'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = '${DB_NAME}')\gexec
GRANT ALL PRIVILEGES ON DATABASE ${DB_NAME} TO ${DB_USER};
SQL

echo "[3/4] Hardening & tuning Redis (127.0.0.1 only + requirepass + 64MB cap)..."
REDIS_CONF="/etc/redis/redis.conf"
sed -i "s/^bind .*/bind 127.0.0.1 ::1/" "${REDIS_CONF}"
sed -i "s/^#\? *protected-mode .*/protected-mode yes/" "${REDIS_CONF}"
sed -i "/^requirepass /d" "${REDIS_CONF}"
sed -i "/^maxmemory /d" "${REDIS_CONF}"
sed -i "/^maxmemory-policy /d" "${REDIS_CONF}"
cat >> "${REDIS_CONF}" <<EOF
requirepass ${REDIS_PASS}
maxmemory 64mb
maxmemory-policy allkeys-lru
EOF
systemctl enable --now redis-server
systemctl restart redis-server

echo "[4/4] Writing 0600 connection config to ${ENV_FILE}..."
mkdir -p "${ENV_DIR}"
chmod 700 "${ENV_DIR}"
cat > "${ENV_FILE}" <<EOF
DB_DRIVER=postgres
DATABASE_URL=host=127.0.0.1 user=${DB_USER} password=${PG_PASS} dbname=${DB_NAME} port=5432 sslmode=disable
REDIS_ADDR=127.0.0.1:6379
REDIS_PASSWORD=${REDIS_PASS}
EOF
chmod 600 "${ENV_FILE}"

echo "[OK] PostgreSQL + Redis provisioned, memory-tuned, and locked to 127.0.0.1!"
