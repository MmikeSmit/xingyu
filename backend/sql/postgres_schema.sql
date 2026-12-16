-- Production PostgreSQL 16 Schema for Hardened CDK Redemption & Operations Center
-- Compatible 1:1 with GORM AutoMigrate models in backend/internal/store/models.go

BEGIN;

CREATE TABLE IF NOT EXISTS admin_users (
    id BIGSERIAL PRIMARY KEY,
    username VARCHAR(64) NOT NULL UNIQUE,
    password_hash VARCHAR(255) NOT NULL,
    role VARCHAR(32) NOT NULL DEFAULT 'superadmin',
    last_login_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS cd_keys (
    id BIGSERIAL PRIMARY KEY,
    code VARCHAR(32) NOT NULL UNIQUE,
    product VARCHAR(32) NOT NULL,
    plan_type VARCHAR(48) NOT NULL,
    plan_label VARCHAR(96) NOT NULL,
    plan_flow VARCHAR(32) NOT NULL DEFAULT 'standard',
    region VARCHAR(16) NOT NULL DEFAULT 'PH',
    status VARCHAR(24) NOT NULL DEFAULT 'unused'
        CHECK (status IN ('unused', 'processing', 'used', 'failed', 'disabled', 'swapped')),
    service_fee_cny NUMERIC(10, 2) NOT NULL DEFAULT 0,
    preflight_used INTEGER NOT NULL DEFAULT 0 CHECK (preflight_used >= 0),
    max_preflight INTEGER NOT NULL DEFAULT 3 CHECK (max_preflight >= 1),
    masked_email VARCHAR(128) NOT NULL DEFAULT '',
    email_hash VARCHAR(64) NOT NULL DEFAULT '',
    partner_id BIGINT,
    replaced_by_code VARCHAR(32) NOT NULL DEFAULT '',
    note VARCHAR(255) NOT NULL DEFAULT '',
    used_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_cd_keys_product_status ON cd_keys (product, status);
CREATE INDEX IF NOT EXISTS idx_cd_keys_email_hash ON cd_keys (email_hash) WHERE email_hash <> '';
CREATE INDEX IF NOT EXISTS idx_cd_keys_partner_id ON cd_keys (partner_id) WHERE partner_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS redemption_orders (
    id BIGSERIAL PRIMARY KEY,
    redemption_token VARCHAR(64) NOT NULL UNIQUE,
    client_request_id VARCHAR(96) NOT NULL DEFAULT '',
    cdk_code VARCHAR(32) NOT NULL,
    product VARCHAR(32) NOT NULL,
    plan_type VARCHAR(48) NOT NULL,
    plan_label VARCHAR(96) NOT NULL DEFAULT '',
    plan_flow VARCHAR(32) NOT NULL DEFAULT 'standard',
    region VARCHAR(16) NOT NULL DEFAULT 'PH',
    status VARCHAR(32) NOT NULL DEFAULT 'queued',
    stage VARCHAR(32) NOT NULL DEFAULT 'accept',
    user_message VARCHAR(255) NOT NULL DEFAULT '',
    masked_email VARCHAR(128) NOT NULL DEFAULT '',
    email_hash VARCHAR(64) NOT NULL DEFAULT '',
    device_id VARCHAR(96) NOT NULL DEFAULT '',
    client_ip VARCHAR(64) NOT NULL DEFAULT '',
    card_provider VARCHAR(48) NOT NULL DEFAULT '',
    issuer_slot VARCHAR(16) NOT NULL DEFAULT '',
    card_id VARCHAR(64) NOT NULL DEFAULT '',
    card_bin VARCHAR(16) NOT NULL DEFAULT '',
    card_last_four VARCHAR(8) NOT NULL DEFAULT '',
    amount_usd NUMERIC(10, 2) NOT NULL DEFAULT 0,
    billing_currency VARCHAR(12) NOT NULL DEFAULT '',
    billing_amount_local NUMERIC(12, 2) NOT NULL DEFAULT 0,
    invoice_number VARCHAR(64) NOT NULL DEFAULT '',
    hosted_invoice_url VARCHAR(255) NOT NULL DEFAULT '',
    active_until TIMESTAMPTZ,
    will_renew BOOLEAN NOT NULL DEFAULT FALSE,
    stripe_publishable VARCHAR(128) NOT NULL DEFAULT '',
    stripe_client_secret VARCHAR(192) NOT NULL DEFAULT '',
    stripe_payment_intent VARCHAR(96) NOT NULL DEFAULT '',
    captcha_attempts_left INTEGER NOT NULL DEFAULT 2,
    captcha_expires_at TIMESTAMPTZ,
    credential_purged BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_orders_cdk_code ON redemption_orders (cdk_code, id DESC);
CREATE INDEX IF NOT EXISTS idx_orders_client_req ON redemption_orders (client_request_id) WHERE client_request_id <> '';
CREATE INDEX IF NOT EXISTS idx_orders_status ON redemption_orders (status, id DESC);
CREATE INDEX IF NOT EXISTS idx_orders_client_ip ON redemption_orders (client_ip);

CREATE TABLE IF NOT EXISTS order_events (
    id BIGSERIAL PRIMARY KEY,
    order_id BIGINT NOT NULL REFERENCES redemption_orders(id) ON DELETE CASCADE,
    step VARCHAR(32) NOT NULL,
    category VARCHAR(24) NOT NULL DEFAULT 'info',
    to_status VARCHAR(32) NOT NULL DEFAULT '',
    public_message VARCHAR(255) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_order_events_order_id ON order_events (order_id, id ASC);

CREATE TABLE IF NOT EXISTS card_provider_configs (
    id BIGSERIAL PRIMARY KEY,
    provider_code VARCHAR(48) NOT NULL UNIQUE,
    display_name VARCHAR(64) NOT NULL,
    issuer_slot VARCHAR(16) NOT NULL DEFAULT 'one',
    api_base_url VARCHAR(255) NOT NULL DEFAULT '',
    app_id VARCHAR(96) NOT NULL DEFAULT '',
    api_key_encrypted VARCHAR(512) NOT NULL DEFAULT '',
    api_key_masked VARCHAR(64) NOT NULL DEFAULT '',
    webhook_secret_encrypted VARCHAR(512) NOT NULL DEFAULT '',
    webhook_secret_masked VARCHAR(64) NOT NULL DEFAULT '',
    open_card_fee_usd NUMERIC(10, 2) NOT NULL DEFAULT 1.50,
    topup_fee_rate NUMERIC(8, 4) NOT NULL DEFAULT 0.0000,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    sandbox_mode VARCHAR(32) NOT NULL DEFAULT 'auto_pass',
    priority INTEGER NOT NULL DEFAULT 10,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS card_selection_rules (
    id BIGSERIAL PRIMARY KEY,
    rule_code VARCHAR(48) NOT NULL UNIQUE,
    scene_name VARCHAR(96) NOT NULL,
    product VARCHAR(32) NOT NULL,
    plan_type VARCHAR(48) NOT NULL,
    region VARCHAR(16) NOT NULL,
    provider_code VARCHAR(48) NOT NULL,
    issuer_slot VARCHAR(16) NOT NULL DEFAULT 'one',
    allowed_bins VARCHAR(255) NOT NULL,
    require_3ds BOOLEAN NOT NULL DEFAULT FALSE,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    sort_order INTEGER NOT NULL DEFAULT 10,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS cost_plan_configs (
    id BIGSERIAL PRIMARY KEY,
    sku_code VARCHAR(48) NOT NULL UNIQUE,
    title VARCHAR(96) NOT NULL,
    product VARCHAR(32) NOT NULL,
    plan_type VARCHAR(48) NOT NULL,
    region VARCHAR(16) NOT NULL,
    local_currency VARCHAR(12) NOT NULL,
    official_local_price NUMERIC(12, 2) NOT NULL DEFAULT 0,
    net_billing_local NUMERIC(12, 2) NOT NULL DEFAULT 0,
    local_to_usd_rate NUMERIC(12, 6) NOT NULL DEFAULT 1,
    usd_to_cny_rate NUMERIC(10, 4) NOT NULL DEFAULT 6.68,
    card_open_fee_usd NUMERIC(10, 2) NOT NULL DEFAULT 1.50,
    card_fx_fee_rate NUMERIC(8, 4) NOT NULL DEFAULT 0,
    gateway_fee_rate NUMERIC(8, 4) NOT NULL DEFAULT 0,
    retail_price_cny NUMERIC(10, 2) NOT NULL DEFAULT 0,
    agent_price_cny NUMERIC(10, 2) NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS partner_apps (
    id BIGSERIAL PRIMARY KEY,
    name VARCHAR(64) NOT NULL,
    app_key VARCHAR(48) NOT NULL UNIQUE,
    app_secret_encrypted VARCHAR(512) NOT NULL,
    swap_password_hash VARCHAR(255) NOT NULL DEFAULT '',
    ip_whitelist VARCHAR(255) NOT NULL DEFAULT '127.0.0.1,::1',
    daily_issue_quota INTEGER NOT NULL DEFAULT 500,
    issued_today INTEGER NOT NULL DEFAULT 0,
    quota_date VARCHAR(16) NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS idempotency_records (
    id BIGSERIAL PRIMARY KEY,
    scope VARCHAR(48) NOT NULL,
    idem_key VARCHAR(128) NOT NULL,
    response_code INTEGER NOT NULL,
    response_json TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (scope, idem_key)
);

CREATE TABLE IF NOT EXISTS audit_logs (
    id BIGSERIAL PRIMARY KEY,
    actor_type VARCHAR(24) NOT NULL,
    actor_name VARCHAR(64) NOT NULL,
    action VARCHAR(64) NOT NULL,
    target VARCHAR(128) NOT NULL DEFAULT '',
    client_ip VARCHAR(64) NOT NULL DEFAULT '',
    detail VARCHAR(512) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_audit_logs_action ON audit_logs (action, id DESC);

CREATE TABLE IF NOT EXISTS proxy_pool_configs (
    id BIGSERIAL PRIMARY KEY,
    provider VARCHAR(32) NOT NULL DEFAULT 'xxxproxy',
    protocol VARCHAR(16) NOT NULL DEFAULT 'http',
    gateways_csv VARCHAR(512) NOT NULL DEFAULT '',
    sub_username VARCHAR(64) NOT NULL DEFAULT '',
    password_encrypted VARCHAR(512) NOT NULL DEFAULT '',
    password_masked VARCHAR(64) NOT NULL DEFAULT '',
    username_pattern VARCHAR(160) NOT NULL DEFAULT '{user}-geo-{REGION}-sid-{SESSION}-ttl-{TTL}',
    sticky_ttl_min INTEGER NOT NULL DEFAULT 15,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS card_pool_policies (
    id BIGSERIAL PRIMARY KEY,
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    light_max_uses INTEGER NOT NULL DEFAULT 5,
    pro20_max_uses INTEGER NOT NULL DEFAULT 3,
    count_failures BOOLEAN NOT NULL DEFAULT TRUE,
    cooldown_seconds INTEGER NOT NULL DEFAULT 15,
    max_auto_switches INTEGER NOT NULL DEFAULT 2,
    strict_select BOOLEAN NOT NULL DEFAULT TRUE,
    auto_cancel_renewal BOOLEAN NOT NULL DEFAULT TRUE,
    use_upstream_gpt_direct BOOLEAN NOT NULL DEFAULT FALSE,
    max_idle_sweep_minutes INTEGER NOT NULL DEFAULT 30,
    direct_service_fee_usd NUMERIC(10, 2) NOT NULL DEFAULT 0.15,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS pooled_virtual_cards (
    id BIGSERIAL PRIMARY KEY,
    provider_code VARCHAR(48) NOT NULL,
    card_id VARCHAR(96) NOT NULL UNIQUE,
    local_card_id BIGINT NOT NULL DEFAULT 0,
    bin VARCHAR(16) NOT NULL,
    last_four VARCHAR(8) NOT NULL,
    card_tier VARCHAR(24) NOT NULL DEFAULT 'shared',
    max_uses INTEGER NOT NULL DEFAULT 5,
    used_count INTEGER NOT NULL DEFAULT 0,
    success_count INTEGER NOT NULL DEFAULT 0,
    fail_count INTEGER NOT NULL DEFAULT 0,
    estimated_float_usd NUMERIC(10, 2) NOT NULL DEFAULT 0,
    in_use BOOLEAN NOT NULL DEFAULT FALSE,
    locked_by_order_id BIGINT NOT NULL DEFAULT 0,
    status VARCHAR(24) NOT NULL DEFAULT 'active',
    retired_reason VARCHAR(64) NOT NULL DEFAULT '',
    cooldown_until TIMESTAMPTZ NULL,
    last_used_at TIMESTAMPTZ NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_pooled_cards_active ON pooled_virtual_cards (provider_code, status, in_use, bin);

COMMIT;
