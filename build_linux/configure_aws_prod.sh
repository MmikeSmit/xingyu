#!/usr/bin/env bash
set -euo pipefail

PUBLIC_IP="XXX.XXX.XXX.XXX"
STORE_NIP="store.${PUBLIC_IP}.nip.io"
CDK_NIP="cdk.${PUBLIC_IP}.nip.io"

echo "=== [1/6] Generating strong random production secrets ==="
sudo mkdir -p /etc/shier
sudo chmod 700 /etc/shier

if [ -f /etc/shier/credentials.json ]; then
  echo "Existing /etc/shier/credentials.json found; preserving existing secrets."
  DB_PASS=$(node -e 'console.log(JSON.parse(require("fs").readFileSync("/etc/shier/credentials.json","utf8")).db_pass)')
  REDIS_PASS=$(node -e 'console.log(JSON.parse(require("fs").readFileSync("/etc/shier/credentials.json","utf8")).redis_pass)')
  ADMIN_PASS=$(node -e 'console.log(JSON.parse(require("fs").readFileSync("/etc/shier/credentials.json","utf8")).cdk_admin_pass)')
  PARTNER_SECRET=$(node -e 'console.log(JSON.parse(require("fs").readFileSync("/etc/shier/credentials.json","utf8")).partner_secret)')
  JWT_SECRET=$(node -e 'console.log(JSON.parse(require("fs").readFileSync("/etc/shier/credentials.json","utf8")).jwt_secret)')
  VAULT_KEY=$(node -e 'console.log(JSON.parse(require("fs").readFileSync("/etc/shier/credentials.json","utf8")).vault_aes_key)')
  CDK_HMAC=$(node -e 'console.log(JSON.parse(require("fs").readFileSync("/etc/shier/credentials.json","utf8")).cdk_hmac_secret)')
else
  DB_PASS=$(openssl rand -hex 18)
  REDIS_PASS=$(openssl rand -hex 18)
  ADMIN_PASS="Shier@$(openssl rand -hex 6)!"
  PARTNER_SECRET="sec_$(openssl rand -hex 24)"
  JWT_SECRET=$(openssl rand -hex 32)
  VAULT_KEY=$(openssl rand -hex 32)
  CDK_HMAC=$(openssl rand -hex 32)

  sudo tee /etc/shier/credentials.json >/dev/null <<EOF
{
  "server_ip": "${PUBLIC_IP}",
  "store_temp_url": "http://${PUBLIC_IP}",
  "cdk_temp_url": "http://${CDK_NIP}",
  "cdk_ops_url": "http://${CDK_NIP}/ops",
  "cdk_admin_user": "admin",
  "cdk_admin_pass": "${ADMIN_PASS}",
  "partner_key": "dujiao_mall_primary",
  "partner_secret": "${PARTNER_SECRET}",
  "db_name": "shier_cdk",
  "db_user": "shier_cdk_app",
  "db_pass": "${DB_PASS}",
  "redis_pass": "${REDIS_PASS}",
  "jwt_secret": "${JWT_SECRET}",
  "vault_aes_key": "${VAULT_KEY}",
  "cdk_hmac_secret": "${CDK_HMAC}"
}
EOF
  sudo chmod 600 /etc/shier/credentials.json
fi

echo "=== [2/6] Hardening PostgreSQL 16 (127.0.0.1:5432 only) ==="
PG_CONF="/etc/postgresql/16/main/postgresql.conf"
if [ -f "$PG_CONF" ]; then
  sudo sed -i "s/^#*listen_addresses\s*=.*/listen_addresses = '127.0.0.1'/" "$PG_CONF"
  sudo sed -i "s/^#*shared_buffers\s*=.*/shared_buffers = 256MB/" "$PG_CONF"
  sudo sed -i "s/^#*max_connections\s*=.*/max_connections = 100/" "$PG_CONF"
fi
sudo systemctl enable postgresql
sudo systemctl restart postgresql

sudo -u postgres psql -v ON_ERROR_STOP=1 <<EOSQL
DO \$\$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'shier_cdk_app') THEN
    CREATE ROLE shier_cdk_app LOGIN PASSWORD '${DB_PASS}';
  ELSE
    ALTER ROLE shier_cdk_app WITH LOGIN PASSWORD '${DB_PASS}';
  END IF;
END
\$\$;
SELECT 'CREATE DATABASE shier_cdk OWNER shier_cdk_app'
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'shier_cdk')\gexec
\c shier_cdk
GRANT ALL ON SCHEMA public TO shier_cdk_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON TABLES TO shier_cdk_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT ALL ON SEQUENCES TO shier_cdk_app;
EOSQL

echo "=== [3/6] Hardening Redis 7 (127.0.0.1:6379 + requirepass) ==="
REDIS_CONF="/etc/redis/redis.conf"
sudo sed -i "s/^bind .*/bind 127.0.0.1 ::1/" "$REDIS_CONF"
sudo sed -i "s/^#*protected-mode .*/protected-mode yes/" "$REDIS_CONF"
sudo sed -i "/^#*requirepass /d" "$REDIS_CONF"
echo "requirepass ${REDIS_PASS}" | sudo tee -a "$REDIS_CONF" >/dev/null
sudo sed -i "/^#*maxmemory /d" "$REDIS_CONF"
sudo sed -i "/^#*maxmemory-policy /d" "$REDIS_CONF"
echo "maxmemory 128mb" | sudo tee -a "$REDIS_CONF" >/dev/null
echo "maxmemory-policy volatile-lru" | sudo tee -a "$REDIS_CONF" >/dev/null
sudo systemctl enable redis-server
sudo systemctl restart redis-server

echo "=== [4/6] Unpacking application bundle & creating unprivileged service user ==="
if ! id -u shier >/dev/null 2>&1; then
  sudo useradd --system --home-dir /srv/shier --create-home --shell /usr/sbin/nologin shier
fi

sudo mkdir -p /srv/shier/cdk/data /srv/shier/store /var/lib/shier-store /tmp/shier_unpack
sudo rm -rf /tmp/shier_unpack/*
sudo tar -xzf /tmp/deploy_bundle.tar.gz -C /tmp/shier_unpack

sudo install -m 0750 /tmp/shier_unpack/shier-cdk-server /srv/shier/cdk/shier-cdk-server
sudo rm -rf /srv/shier/cdk/frontend
sudo mkdir -p /srv/shier/cdk/frontend
sudo cp -a /tmp/shier_unpack/frontend/dist /srv/shier/cdk/frontend/dist
sudo cp -a /tmp/shier_unpack/backend/sql /srv/shier/cdk/sql

sudo rm -rf /srv/shier/store/*
sudo cp -a /tmp/shier_unpack/storefront/. /srv/shier/store/
sudo rm -rf /tmp/shier_unpack /tmp/deploy_bundle.tar.gz

sudo chown -R shier:shier /srv/shier /var/lib/shier-store
sudo chmod 700 /srv/shier/cdk/data /var/lib/shier-store

echo "=== [5/6] Writing systemd services & pre-wiring Storefront <-> CDK HMAC bridge ==="
sudo tee /etc/shier/cdk.env >/dev/null <<EOF
APP_ENV=production
PORT=18080
TRUSTED_PROXIES=127.0.0.1,::1
DB_DRIVER=postgres
DATABASE_URL=host=127.0.0.1 user=shier_cdk_app password=${DB_PASS} dbname=shier_cdk port=5432 sslmode=disable TimeZone=Asia/Shanghai
REDIS_ADDR=127.0.0.1:6379
REDIS_PASSWORD=${REDIS_PASS}
KEYSTORE_PATH=/srv/shier/cdk/data/.keystore.json
FRONTEND_DIST_DIR=/srv/shier/cdk/frontend/dist
ADMIN_USERNAME=admin
ADMIN_PASSWORD=${ADMIN_PASS}
JWT_SECRET=${JWT_SECRET}
VAULT_AES_KEY=${VAULT_KEY}
CDK_HMAC_SECRET=${CDK_HMAC}
CDK_DEFAULT_PARTNER_SECRET=${PARTNER_SECRET}
TURNSTILE_ENABLED=false
WORKER_CONCURRENCY=16
EOF
sudo chmod 600 /etc/shier/cdk.env

sudo tee /etc/shier/store.env >/dev/null <<EOF
NODE_ENV=production
STORE_MODE=direct
STATE_DIRECTORY=/var/lib/shier-store
STORE_ALLOWED_HOSTS=${PUBLIC_IP},${STORE_NIP}
CDK_API_URL=http://127.0.0.1:18080
CDK_PUBLIC_URL=http://${CDK_NIP}
CDK_PARTNER_KEY=dujiao_mall_primary
CDK_PARTNER_SECRET=${PARTNER_SECRET}
EOF
sudo chmod 600 /etc/shier/store.env

sudo tee /etc/systemd/system/shier-cdk.service >/dev/null <<'EOF'
[Unit]
Description=Shier Hardened CDK Redemption & Unified Ops Center
After=network-online.target postgresql.service redis-server.service
Requires=postgresql.service redis-server.service

[Service]
Type=simple
User=shier
Group=shier
WorkingDirectory=/srv/shier/cdk
EnvironmentFile=/etc/shier/cdk.env
ExecStart=/srv/shier/cdk/shier-cdk-server
Restart=always
RestartSec=3
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/srv/shier/cdk/data
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF

sudo tee /etc/systemd/system/shier-store.service >/dev/null <<'EOF'
[Unit]
Description=Shier Direct Commerce Storefront (USDT + EPay + Auto CDK)
After=network-online.target shier-cdk.service

[Service]
Type=simple
User=shier
Group=shier
WorkingDirectory=/srv/shier/store
EnvironmentFile=/etc/shier/store.env
ExecStart=/usr/bin/node /srv/shier/store/production.js
Restart=always
RestartSec=3
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/shier-store
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF

sudo systemctl daemon-reload
sudo systemctl enable shier-cdk.service shier-store.service
sudo systemctl restart shier-cdk.service
sleep 2
sudo systemctl restart shier-store.service
sleep 2

echo "=== [6/6] Configuring Caddy reverse proxy, domain-binding helper & UFW firewall ==="
sudo tee /etc/caddy/Caddyfile >/dev/null <<EOF
{
    admin off
    servers {
        trusted_proxies static 127.0.0.1/8 ::1
    }
}

http://${CDK_NIP} {
    encode zstd gzip
    reverse_proxy 127.0.0.1:18080
}

http://${PUBLIC_IP}, http://${STORE_NIP} {
    encode zstd gzip
    reverse_proxy 127.0.0.1:14188 {
        header_up Host 127.0.0.1:14188
        header_up X-Store-Host {host}
        header_up X-Store-Client {remote_host}
    }
}
EOF

# Install 1-command domain switcher for when the user purchases their new domain!
sudo tee /usr/local/bin/shier-bind-domain >/dev/null <<'EOSCRIPT'
#!/usr/bin/env bash
set -euo pipefail
if [ "$#" -lt 2 ]; then
  echo "Usage: sudo shier-bind-domain <store_domain> <cdk_domain> [turnstile_site_key] [turnstile_secret_key]"
  echo "Example: sudo shier-bind-domain myshop.top cdk.myshop.top"
  exit 1
fi
STORE_DOM="$1"
CDK_DOM="$2"
TS_SITE="${3:-}"
TS_SEC="${4:-}"

sudo sed -i "s|^STORE_ALLOWED_HOSTS=.*|STORE_ALLOWED_HOSTS=${STORE_DOM},www.${STORE_DOM}|" /etc/shier/store.env
sudo sed -i "s|^CDK_PUBLIC_URL=.*|CDK_PUBLIC_URL=https://${CDK_DOM}|" /etc/shier/store.env

if [ -n "$TS_SITE" ] && [ -n "$TS_SEC" ]; then
  sudo sed -i "/^TURNSTILE_/d" /etc/shier/cdk.env
  printf "TURNSTILE_ENABLED=true\nTURNSTILE_SITE_KEY=%s\nTURNSTILE_SECRET_KEY=%s\n" "$TS_SITE" "$TS_SEC" | sudo tee -a /etc/shier/cdk.env >/dev/null
  sudo systemctl restart shier-cdk.service
fi

sudo systemctl restart shier-store.service

sudo tee /etc/caddy/Caddyfile >/dev/null <<EOCADDY
{
    admin off
}

${CDK_DOM} {
    encode zstd gzip
    reverse_proxy 127.0.0.1:18080
}

${STORE_DOM}, www.${STORE_DOM} {
    encode zstd gzip
    reverse_proxy 127.0.0.1:14188 {
        header_up Host 127.0.0.1:14188
        header_up X-Store-Host {host}
        header_up X-Store-Client {remote_host}
    }
}
EOCADDY

sudo systemctl reload caddy || sudo systemctl restart caddy
echo "OK! Bound https://${STORE_DOM} (Storefront) and https://${CDK_DOM} (CDK Redemption & Ops)!"
EOSCRIPT
sudo chmod 755 /usr/local/bin/shier-bind-domain

sudo systemctl enable caddy
sudo systemctl restart caddy

# Enable UFW allowing ONLY 22/tcp, 80/tcp, 443/tcp, 443/udp (HTTP/3) and enable fail2ban
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow 22/tcp
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
sudo ufw allow 443/udp
sudo ufw --force enable
sudo systemctl enable --now fail2ban

echo "CONFIGURE_AWS_PROD_DONE"
