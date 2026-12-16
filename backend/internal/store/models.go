package store

import "time"

type AdminUser struct {
	ID             uint       `gorm:"primaryKey" json:"id"`
	Username       string     `gorm:"uniqueIndex;size:64;not null" json:"username"`
	PasswordHash   string     `gorm:"size:255;not null" json:"-"`
	Role           string     `gorm:"size:32;default:superadmin" json:"role"`
	FailedAttempts int        `gorm:"default:0" json:"failed_attempts"`
	LockedAt       *time.Time `json:"locked_at,omitempty"`
	LastLoginAt    *time.Time `json:"last_login_at"`
	CreatedAt      time.Time  `json:"created_at"`
}

type AdminLoginBan struct {
	ID             uint       `gorm:"primaryKey" json:"id"`
	ClientIP       string     `gorm:"uniqueIndex;size:64;not null" json:"client_ip"`
	FailedAttempts int        `gorm:"default:0" json:"failed_attempts"`
	LockedAt       *time.Time `json:"locked_at,omitempty"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type CDKey struct {
	ID               uint       `gorm:"primaryKey" json:"id"`
	Code             string     `gorm:"uniqueIndex;size:32;not null" json:"code"`
	Product          string     `gorm:"index;size:32;not null" json:"product"`      // chatgpt, gemini, grok, x, claude
	PlanType         string     `gorm:"size:48;not null" json:"plan_type"`          // plus, pro_20x, pro_5x, go, ai_pro_monthly...
	PlanLabel        string     `gorm:"size:96;not null" json:"plan_label"`         // ChatGPT Plus (菲区 30天)
	PlanFlow         string     `gorm:"size:32;default:standard" json:"plan_flow"`  // standard, card_attach
	Region           string     `gorm:"size:16;default:PH" json:"region"`           // PH, CL, EG, JP, US
	Status           string     `gorm:"index;size:24;default:unused" json:"status"` // unused, processing, used, failed, disabled, swapped
	ServiceFeeCNY    float64    `gorm:"default:0" json:"service_fee_cny"`
	PreflightUsed    int        `gorm:"default:0" json:"preflight_used"` // Hard cap per CDK to block residential proxy drain
	MaxPreflight     int        `gorm:"default:3" json:"max_preflight"`
	CardOpenCount    int        `gorm:"default:0" json:"card_open_count"` // Tracks real VCC opens ($1.50 fee each) to block infinite open-fee drain!
	MaxCardOpens     int        `gorm:"default:1" json:"max_card_opens"`
	MaskedEmail      string     `gorm:"size:128" json:"account_email"` // Desensitized only! Never raw email in public lookup
	EmailHash        string     `gorm:"index;size:64" json:"-"`
	PartnerID        *uint      `gorm:"index" json:"partner_id,omitempty"`
	ReplacedByCode   string     `gorm:"size:32" json:"replaced_by_code,omitempty"`
	Note             string     `gorm:"size:255" json:"note"`
	UsedAt           *time.Time `json:"used_at,omitempty"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type RedemptionOrder struct {
	ID                  uint       `gorm:"primaryKey" json:"id"`
	RedemptionToken     string     `gorm:"uniqueIndex;size:64;not null" json:"redemption_token"`
	ClientRequestID     string     `gorm:"index;size:96" json:"client_request_id"`
	CDKCode             string     `gorm:"index;size:32;not null" json:"cdk_code"`
	Product             string     `gorm:"size:32;not null" json:"product"`
	PlanType            string     `gorm:"size:48;not null" json:"plan_type"`
	PlanLabel           string     `gorm:"size:96" json:"plan_label"`
	PlanFlow            string     `gorm:"size:32" json:"plan_flow"`
	Region              string     `gorm:"size:16" json:"region"`
	Status              string     `gorm:"index;size:32;default:queued" json:"status"` // queued, processing, review, card_open_review, card_recharge_review, completed, declined, failed, cancelled
	Stage               string     `gorm:"size:32;default:accept" json:"stage"`        // accept, card, pay, native_captcha, done
	UserMessage         string     `gorm:"size:255" json:"message"`
	MaskedEmail         string     `gorm:"size:128" json:"account_email"`
	EmailHash           string     `gorm:"index;size:64" json:"-"`
	DeviceID            string     `gorm:"index;size:96" json:"device_id"`
	ClientIP            string     `gorm:"index;size:64" json:"client_ip"`
	CardProvider        string     `gorm:"size:48" json:"card_provider"`
	IssuerSlot          string     `gorm:"size:16" json:"issuer_slot"`
	CardID                string     `gorm:"size:64" json:"-"`
	CardBIN               string     `gorm:"size:16" json:"card_bin"`
	CardLastFour          string     `gorm:"size:8" json:"card_last_four"`
	CardReuseSeq          int        `gorm:"default:1" json:"card_reuse_seq"`          // 1..5 for light plans, 1..3 for Pro 20x
	CardMaxUses           int        `gorm:"default:5" json:"card_max_uses"`           // 5 (light), 3 (pro_20x), 1 (renew exclusive)
	AmortizedOpenFeeUSD   float64    `gorm:"default:0.30" json:"amortized_open_fee"`   // $1.50 / 5 = $0.30 or $1.50 / 3 = $0.50
	DirectServiceFeeUSD   float64    `gorm:"default:0.15" json:"direct_service_fee"`   // XXXCard §6.18.1 $0.15/order service fee
	UpstreamDirectOrderID int64      `gorm:"index;default:0" json:"upstream_order_id"` // XXXCard /xxx-direct/orders ID when enabled
	AmountUSD             float64    `json:"amount_usd"`
	BillingCurrency       string     `gorm:"size:12" json:"billing_currency"`
	BillingAmountLocal    float64    `json:"billing_amount_local"`
	InvoiceNumber         string     `gorm:"size:64" json:"invoice_number"`
	HostedInvoiceURL      string     `gorm:"size:255" json:"hosted_invoice_url"`
	ActiveUntil           *time.Time `json:"active_until,omitempty"`
	WillRenew             bool       `json:"will_renew"`
	RenewalStatus         string     `gorm:"size:32;default:not_requested" json:"renewal_status"` // success (auto-cancelled!), pending, warning, kept_for_attach, not_requested
	StripePublishable   string     `gorm:"size:128" json:"-"`
	StripeClientSecret  string     `gorm:"size:192" json:"-"`
	StripePaymentIntent string     `gorm:"size:96" json:"-"`
	CaptchaAttemptsLeft int        `gorm:"default:2" json:"captcha_attempts_left"`
	CaptchaExpiresAt    *time.Time `json:"captcha_expires_at,omitempty"`
	CredentialPurged    bool       `gorm:"default:false" json:"credential_purged"` // Proof that ephemeral credential was wiped
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

type OrderEvent struct {
	ID            uint      `gorm:"primaryKey" json:"id"`
	OrderID       uint      `gorm:"index;not null" json:"order_id"`
	Step          string    `gorm:"size:32;not null" json:"step"` // queued, credential_check, pricing, checkout, payment, subscription, invoice, renewal, reconcile, completed
	Category      string    `gorm:"size:24;default:info" json:"category"`
	ToStatus      string    `gorm:"size:32" json:"to_status"`
	PublicMessage string    `gorm:"size:255" json:"public_message"`
	CreatedAt     time.Time `json:"created_at"`
}

type CardProviderConfig struct {
	ID                     uint      `gorm:"primaryKey" json:"id"`
	ProviderCode           string    `gorm:"uniqueIndex;size:48;not null" json:"provider_code"` // mock_sandbox, xxxcard_openapi, xxxcard2_openapi
	DisplayName            string    `gorm:"size:64;not null" json:"display_name"`
	IssuerSlot             string    `gorm:"size:16;default:one" json:"issuer_slot"` // one, two, three, four
	APIBaseURL             string    `gorm:"size:255" json:"api_base_url"`
	AppID                  string    `gorm:"size:96" json:"app_id"` // XXXCard ak_... (X-App-Id)
	APIKeyEncrypted        string    `gorm:"size:512" json:"-"`
	APIKeyMasked           string    `gorm:"size:64" json:"api_key_masked"`
	WebhookSecretEncrypted string    `gorm:"size:512" json:"-"`
	WebhookSecretMasked    string    `gorm:"size:64" json:"webhook_secret_masked"`
	OpenCardFeeUSD         float64   `gorm:"default:1.50" json:"open_card_fee_usd"`
	TopupFeeRate           float64   `gorm:"default:0.00" json:"topup_fee_rate"`
	Enabled                bool      `gorm:"default:true" json:"enabled"`
	SandboxMode            string    `gorm:"size:32;default:auto_pass" json:"sandbox_mode"` // auto_pass, require_3ds, simulate_decline, low_balance
	Priority               int       `gorm:"default:10" json:"priority"`
	UpdatedAt              time.Time `json:"updated_at"`
}

type CardSelectionRule struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	RuleCode     string    `gorm:"uniqueIndex;size:48;not null" json:"rule_code"`
	SceneName    string    `gorm:"size:96;not null" json:"scene_name"`
	Product      string    `gorm:"size:32;not null" json:"product"`
	PlanType     string    `gorm:"size:48;not null" json:"plan_type"` // "*" matches any plan for product+region
	Region       string    `gorm:"size:16;not null" json:"region"`
	ProviderCode string    `gorm:"size:48;not null" json:"provider_code"`
	IssuerSlot   string    `gorm:"size:16;default:one" json:"issuer_slot"`
	AllowedBINs  string    `gorm:"size:255;not null" json:"allowed_bins"` // Comma-separated BINs e.g. "436120,441357,537100"
	Require3DS   bool      `gorm:"default:true" json:"require_3ds"`
	Enabled      bool      `gorm:"default:true" json:"enabled"`
	SortOrder    int       `gorm:"default:10" json:"sort_order"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type CostPlanConfig struct {
	ID                  uint      `gorm:"primaryKey" json:"id"`
	SKUCode             string    `gorm:"uniqueIndex;size:48;not null" json:"sku_code"`
	Title               string    `gorm:"size:96;not null" json:"title"`
	Product             string    `gorm:"size:32;not null" json:"product"`
	PlanType            string    `gorm:"size:48;not null" json:"plan_type"`
	Region              string    `gorm:"size:16;not null" json:"region"`
	LocalCurrency       string    `gorm:"size:12;not null" json:"local_currency"`
	OfficialLocalPrice  float64   `json:"official_local_price"`                      // e.g. 9990 PHP
	NetBillingLocal     float64   `json:"net_billing_local"`                         // Actual settled local bill (VAT-exempt)
	LocalToUSDRate      float64   `json:"local_to_usd_rate"`                         // e.g. 1/64.15 = 0.015588
	USDToCNYRate        float64   `json:"usd_to_cny_rate"`                           // e.g. 6.68
	RawCardOpenFeeUSD   float64   `gorm:"default:1.50" json:"raw_card_open_fee_usd"` // XXXCard single card open fee ($1.50)
	CardMaxUses         int       `gorm:"default:5" json:"card_max_uses"`            // §6.18.5a: 5 for Plus/5x/Go, 3 for Pro 20x
	CardOpenFeeUSD      float64   `json:"card_open_fee_usd"`                         // Amortized open fee ($0.30 or $0.50)
	DirectServiceFeeUSD float64   `gorm:"default:0.15" json:"direct_service_fee_usd"`// §6.18.1: XXXCard $0.15/order service fee
	CardFXFeeRate       float64   `json:"card_fx_fee_rate"`                          // e.g. 0.012~0.015 BIN FX spread (0% recharge fee)
	GatewayFeeRate      float64   `json:"gateway_fee_rate"`                          // e.g. 0.00 for USDT, 0.015 for CNY gateway
	RetailPriceCNY      float64   `json:"retail_price_cny"`
	AgentPriceCNY       float64   `json:"agent_price_cny"`
	UpdatedAt           time.Time `json:"updated_at"`
}

type PartnerApp struct {
	ID                 uint      `gorm:"primaryKey" json:"id"`
	Name               string    `gorm:"size:64;not null" json:"name"`
	AppKey             string    `gorm:"uniqueIndex;size:48;not null" json:"app_key"`
	AppSecretEncrypted string    `gorm:"size:512;not null" json:"-"`
	SwapPasswordHash   string    `gorm:"size:255" json:"-"`
	IPWhitelist        string    `gorm:"size:255" json:"ip_whitelist"` // Comma-separated CIDR/IPs, "*" for dev
	DailyIssueQuota    int       `gorm:"default:500" json:"daily_issue_quota"`
	IssuedToday        int       `gorm:"default:0" json:"issued_today"`
	QuotaDate          string    `gorm:"size:16" json:"quota_date"`
	Enabled            bool      `gorm:"default:true" json:"enabled"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type IdempotencyRecord struct {
	ID           uint      `gorm:"primaryKey"`
	Scope        string    `gorm:"uniqueIndex:idx_scope_idem;size:48;not null"`
	IdemKey      string    `gorm:"uniqueIndex:idx_scope_idem;size:128;not null"`
	ResponseCode int       `gorm:"not null"`
	ResponseJSON string    `gorm:"type:text;not null"`
	CreatedAt    time.Time
}

type AuditLog struct {
	ID        uint      `gorm:"primaryKey" json:"id"`
	ActorType string    `gorm:"size:24;not null" json:"actor_type"` // admin, partner, system, security
	ActorName string    `gorm:"size:64;not null" json:"actor_name"`
	Action    string    `gorm:"index;size:64;not null" json:"action"`
	Target    string    `gorm:"size:128" json:"target"`
	ClientIP  string    `gorm:"size:64" json:"client_ip"`
	Detail    string    `gorm:"size:512" json:"detail"`
	CreatedAt time.Time `json:"created_at"`
}

type ProxyPoolConfig struct {
	ID                uint      `gorm:"primaryKey" json:"id"`
	Provider          string    `gorm:"size:32;default:xxxproxy" json:"provider"`
	Protocol          string    `gorm:"size:16;default:http" json:"protocol"` // http or socks5
	GatewaysCSV       string    `gorm:"size:512" json:"gateways_csv"`         // 203.0.113.11:9091,203.0.113.12:9091,203.0.113.13:9091,103.237.103.85:9091
	SubUsername       string    `gorm:"size:64" json:"sub_username"`          // XXX_PROXY_USER
	PasswordEncrypted string    `gorm:"size:512" json:"-"`
	PasswordMasked    string    `gorm:"size:64" json:"password_masked"`
	UsernamePattern   string    `gorm:"size:160" json:"username_pattern"` // {user}-geo-{REGION}-sid-{SESSION}-ttl-{TTL}
	StickyTTLMin      int       `gorm:"default:15" json:"sticky_ttl_min"`
	Enabled           bool      `gorm:"default:false" json:"enabled"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// CardPoolPolicy configures XXXCard's §6.18.5a & §6.18.5 dual-insurance strategy:
// 1. Controlled limited-capacity reuse (5 uses for Plus/5x/Go, 3 uses for Pro 20x, 1 exclusive use for renew_attach)
//    with 0% recharge fee and automatic DELETE /xxx-cards/{id} balance sweep on retirement.
// 2. Immediate automatic cancel-renewal (renewal_status=success) upon payment completion to eliminate 30-day DTF penalties.
type CardPoolPolicy struct {
	ID                   uint      `gorm:"primaryKey" json:"id"`
	Enabled              bool      `gorm:"default:true" json:"enabled"`
	LightMaxUses         int       `gorm:"default:5" json:"light_max_uses"`           // §6.18.5a default: 5 uses per card ($1.50/5 = $0.30)
	Pro20MaxUses         int       `gorm:"default:3" json:"pro20_max_uses"`           // §6.18.5a default: 3 uses per card ($1.50/3 = $0.50)
	CountFailures        bool      `gorm:"default:true" json:"count_failures"`        // §6.18.5a default: true
	CooldownSeconds      int       `gorm:"default:15" json:"cooldown_seconds"`        // Per-card anti-burst cooldown between orders
	MaxAutoSwitches      int       `gorm:"default:2" json:"max_auto_switches"`        // §6.18.5a default: max 2 auto card switches on fail
	StrictSelect         bool      `gorm:"default:true" json:"strict_select"`         // Never fall back to unapproved cascade BINs
	AutoCancelRenewal    bool      `gorm:"default:true" json:"auto_cancel_renewal"`   // §6.18.5: immediately cancel auto-renewal after payment!
	UseUpstreamGPTDirect bool      `gorm:"default:false" json:"use_upstream_direct"`  // Delegate checkout directly to XXXCard /openapi/v1/xxx-direct/orders
	MaxIdleSweepMinutes  int       `gorm:"default:30" json:"max_idle_sweep_minutes"`  // Auto-retire & sweep residual FX buffer after idle timeout
	DirectServiceFeeUSD  float64   `gorm:"default:0.15" json:"direct_service_fee_usd"`// §6.18.1: $0.15/order
	UpdatedAt            time.Time `json:"updated_at"`
}

// PooledVirtualCard tracks each active/retired virtual card in the controlled 3/5-use pool.
type PooledVirtualCard struct {
	ID                uint       `gorm:"primaryKey" json:"id"`
	ProviderCode      string     `gorm:"index;size:48;not null" json:"provider_code"`
	CardID            string     `gorm:"uniqueIndex;size:96;not null" json:"-"` // Never expose raw upstream composite ID publicly
	LocalCardID       int64      `gorm:"index;default:0" json:"local_card_id"`  // XXXCard integer card_id for /xxx-direct/orders
	BIN               string     `gorm:"index;size:16;not null" json:"bin"`
	LastFour          string     `gorm:"size:8;not null" json:"last_four"`
	Region            string     `gorm:"index;size:16" json:"region"`                   // Country/region isolation (e.g. PH, CL, EG) to prevent cross-region radar blocks
	CardTier          string     `gorm:"index;size:24;default:shared" json:"card_tier"` // shared, pro_fresh, renew_exclusive
	MaxUses           int        `gorm:"default:5" json:"max_uses"`                     // 5 (light), tightened to 3 if used for Pro 20x, 1 for renew
	UsedCount         int        `gorm:"default:0" json:"used_count"`
	SuccessCount      int        `gorm:"default:0" json:"success_count"`
	FailCount         int        `gorm:"default:0" json:"fail_count"`
	EstimatedFloatUSD float64    `gorm:"default:0" json:"estimated_float_usd"` // Remaining FX buffer on card (swept 100% back via DELETE)
	InUse             bool       `gorm:"index;default:false" json:"in_use"`    // Atomic checkout mutex (prevents concurrent collision)
	LockedByOrderID   uint       `gorm:"default:0" json:"locked_by_order_id"`
	Status            string     `gorm:"index;size:24;default:active" json:"status"` // active, deleted, renewal_bound
	RetiredReason     string     `gorm:"size:64" json:"retired_reason"`
	CooldownUntil     *time.Time `json:"cooldown_until,omitempty"`
	LastUsedAt        *time.Time `json:"last_used_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}
