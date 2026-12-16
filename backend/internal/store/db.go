package store

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/glebarez/sqlite"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"shier-cdk/internal/config"
	"shier-cdk/internal/crypto"
)

func InitDB(cfg *config.Config, vault *crypto.EphemeralVault) (*gorm.DB, error) {
	var dialector gorm.Dialector

	switch cfg.DBDriver {
	case "postgres":
		dialector = postgres.Open(cfg.DatabaseURL)
	default:
		if dir := filepath.Dir(cfg.DatabaseURL); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0750); err != nil {
				return nil, fmt.Errorf("create sqlite dir: %w", err)
			}
		}
		// Enable WAL mode and busy_timeout for smooth concurrent reads/writes in SQLite
		dsn := fmt.Sprintf("%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)", cfg.DatabaseURL)
		dialector = sqlite.Open(dsn)
	}

	db, err := gorm.Open(dialector, &gorm.Config{
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return nil, err
	}

	if cfg.DBDriver == "postgres" {
		if sqlDB, sqlErr := db.DB(); sqlErr == nil {
			sqlDB.SetMaxOpenConns(32)
			sqlDB.SetMaxIdleConns(8)
			sqlDB.SetConnMaxLifetime(30 * time.Minute)
			sqlDB.SetConnMaxIdleTime(10 * time.Minute)
		}
	}

	if err := db.AutoMigrate(
		&AdminUser{},
		&AdminLoginBan{},
		&CDKey{},
		&RedemptionOrder{},
		&OrderEvent{},
		&CardProviderConfig{},
		&CardSelectionRule{},
		&CostPlanConfig{},
		&PartnerApp{},
		&IdempotencyRecord{},
		&AuditLog{},
		&ProxyPoolConfig{},
		&CardPoolPolicy{},
		&PooledVirtualCard{},
	); err != nil {
		return nil, fmt.Errorf("automigrate: %w", err)
	}

	if err := seedDefaults(db, cfg, vault); err != nil {
		return nil, fmt.Errorf("seed defaults: %w", err)
	}

	return db, nil
}

func seedDefaults(db *gorm.DB, cfg *config.Config, vault *crypto.EphemeralVault) error {
	var adminCount int64
	db.Model(&AdminUser{}).Count(&adminCount)
	if adminCount == 0 {
		hash, err := bcrypt.GenerateFromPassword([]byte(cfg.AdminPassword), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		db.Create(&AdminUser{
			Username:     cfg.AdminUsername,
			PasswordHash: string(hash),
			Role:         "superadmin",
		})
		log.Printf("[INIT] Seeded default admin account '%s'", cfg.AdminUsername)
	}

	var providerCount int64
	db.Model(&CardProviderConfig{}).Count(&providerCount)
	if providerCount == 0 {
		mockEnc, _ := vault.Seal("sk_sandbox_mock_vcc_key_2026", "provider:mock_sandbox")
		zovoEnc, _ := vault.Seal("", "provider:xxxcard_openapi")
		spxEnc, _ := vault.Seal("", "provider:xxxcard2_openapi")

		providers := []CardProviderConfig{
			{
				ProviderCode:    "mock_sandbox",
				DisplayName:     "内置沙盒虚拟卡台 (Mock Sandbox VCC)",
				IssuerSlot:      "one",
				APIBaseURL:      "https://sandbox.vcc.local/openapi/v1",
				APIKeyEncrypted: mockEnc,
				APIKeyMasked:    "sk_sand***2026",
				OpenCardFeeUSD:  0.30,
				TopupFeeRate:    0.015,
				Enabled:         true,
				SandboxMode:     "auto_pass",
				Priority:        1,
			},
			{
				ProviderCode:        "xxxcard_openapi",
				DisplayName:         "XXXCard 官方 OpenAPI v1",
				IssuerSlot:          "one",
				APIBaseURL:          "https://api.xxx-card.example/openapi/v1",
				APIKeyEncrypted:     zovoEnc,
				APIKeyMasked:        "待解锁填入 sk_...",
				WebhookSecretMasked: "待填入 whsec_...",
				OpenCardFeeUSD:      1.50,
				TopupFeeRate:        0.00,
				Enabled:             false,
				SandboxMode:         "auto_pass",
				Priority:            5,
			},
			{
				ProviderCode:    "xxxcard2_openapi",
				DisplayName:     "XXXCard2 OpenAPI (备用通道)",
				IssuerSlot:      "four",
				APIBaseURL:      "https://api.xxx-card2.example/openapi/v1",
				APIKeyEncrypted: spxEnc,
				APIKeyMasked:    "未配置 (待填真实密钥)",
				OpenCardFeeUSD:  0.35,
				TopupFeeRate:    0.016,
				Enabled:         false,
				SandboxMode:     "auto_pass",
				Priority:        20,
			},
		}
		db.Create(&providers)
	}

	var ruleCount int64
	db.Model(&CardSelectionRule{}).Count(&ruleCount)
	if ruleCount == 0 {
		rules := []CardSelectionRule{
			{
				RuleCode:     "RULE-GPT-PH",
				SceneName:    "ChatGPT 菲律宾区 (Plus $15.35 / Pro 200 $140.81)",
				Product:      "chatgpt",
				PlanType:     "*",
				Region:       "PH",
				ProviderCode: "mock_sandbox",
				IssuerSlot:   "one",
				AllowedBINs:  "537872,537882",
				Require3DS:   false,
				Enabled:      true,
				SortOrder:    1,
			},
			{
				RuleCode:     "RULE-GPT-CL",
				SceneName:    "ChatGPT 智利区 (Pro 100 $83.8 / Pro 500 $415.8 · 高通过率卡段)",
				Product:      "chatgpt",
				PlanType:     "*",
				Region:       "CL",
				ProviderCode: "mock_sandbox",
				IssuerSlot:   "one",
				AllowedBINs:  "537872,537882",
				Require3DS:   false,
				Enabled:      true,
				SortOrder:    2,
			},
			{
				RuleCode:     "RULE-GPT-EG",
				SceneName:    "ChatGPT 埃及区 (GO 订阅 · 完单销卡退回多余起充金)",
				Product:      "chatgpt",
				PlanType:     "go",
				Region:       "EG",
				ProviderCode: "mock_sandbox",
				IssuerSlot:   "one",
				AllowedBINs:  "537872,537882",
				Require3DS:   false,
				Enabled:      true,
				SortOrder:    3,
			},
			{
				RuleCode:     "RULE-CLAUDE-US",
				SceneName:    "Claude Pro / Max (XXX-PROD-04 专用卡段)",
				Product:      "claude",
				PlanType:     "*",
				Region:       "*",
				ProviderCode: "mock_sandbox",
				IssuerSlot:   "three",
				AllowedBINs:  "441370",
				Require3DS:   false,
				Enabled:      true,
				SortOrder:    4,
			},
			{
				RuleCode:     "RULE-GROK-US",
				SceneName:    "xAI Grok Plus / SuperGrok (美区官方直充通道)",
				Product:      "grok",
				PlanType:     "*",
				Region:       "*",
				ProviderCode: "mock_sandbox",
				IssuerSlot:   "one",
				AllowedBINs:  "537872,555659,441370",
				Require3DS:   false,
				Enabled:      false,
				SortOrder:    5,
			},
			{
				RuleCode:     "RULE-GEMINI-HK",
				SceneName:    "Google Gemini AI Pro (港卡 Google Pay 通道)",
				Product:      "gemini",
				PlanType:     "*",
				Region:       "*",
				ProviderCode: "mock_sandbox",
				IssuerSlot:   "four",
				AllowedBINs:  "545020,558325,537872",
				Require3DS:   false,
				Enabled:      true,
				SortOrder:    6,
			},
		}
		db.Create(&rules)
	}

	var costCount int64
	db.Model(&CostPlanConfig{}).Count(&costCount)
	if costCount == 0 {
		costs := []CostPlanConfig{
			{
				SKUCode:             "plus-ph",
				Title:               "ChatGPT Plus｜菲区官方卡充｜30天",
				Product:             "chatgpt",
				PlanType:            "plus",
				Region:              "PH",
				LocalCurrency:       "PHP",
				OfficialLocalPrice:  1100,
				NetBillingLocal:     982.14,
				LocalToUSDRate:      0.015588,
				USDToCNYRate:        6.68,
				RawCardOpenFeeUSD:   1.50,
				CardMaxUses:         3,
				CardOpenFeeUSD:      0.50, // $1.50 / 3 uses (XXXCard v707 live cap)
				DirectServiceFeeUSD: 0.15, // XXXCard §6.18.1 $0.15/order
				CardFXFeeRate:       0.015,
				GatewayFeeRate:      0.00,
				RetailPriceCNY:      107.00,
				AgentPriceCNY:       103.50,
			},
			{
				SKUCode:             "pro_20x-ph",
				Title:               "ChatGPT Pro 200｜菲区官方卡充｜30天",
				Product:             "chatgpt",
				PlanType:            "pro_20x",
				Region:              "PH",
				LocalCurrency:       "PHP",
				OfficialLocalPrice:  9990,
				NetBillingLocal:     8919.64,
				LocalToUSDRate:      0.015588,
				USDToCNYRate:        6.68,
				RawCardOpenFeeUSD:   1.50,
				CardMaxUses:         3,
				CardOpenFeeUSD:      0.50, // $1.50 / 3 uses (§6.18.5a Pro 20x limit)
				DirectServiceFeeUSD: 0.15, // XXXCard §6.18.1 $0.15/order
				CardFXFeeRate:       0.012,
				GatewayFeeRate:      0.00,
				RetailPriceCNY:      980.00,
				AgentPriceCNY:       960.00,
			},
			{
				SKUCode:             "pro_5x-cl",
				Title:               "ChatGPT Pro 100｜智利官方卡充｜30天",
				Product:             "chatgpt",
				PlanType:            "pro_5x",
				Region:              "CL",
				LocalCurrency:       "CLP",
				OfficialLocalPrice:  102990,
				NetBillingLocal:     86365,
				LocalToUSDRate:      0.0009702,
				USDToCNYRate:        6.68,
				RawCardOpenFeeUSD:   1.50,
				CardMaxUses:         3,
				CardOpenFeeUSD:      0.50, // $1.50 / 3 uses (XXXCard v707 live cap)
				DirectServiceFeeUSD: 0.15,
				CardFXFeeRate:       0.00,
				GatewayFeeRate:      0.00,
				RetailPriceCNY:      585.00,
				AgentPriceCNY:       573.00,
			},
			{
				SKUCode:             "go-eg",
				Title:               "ChatGPT GO｜埃及官方卡充｜30天",
				Product:             "chatgpt",
				PlanType:            "go",
				Region:              "EG",
				LocalCurrency:       "EGP",
				OfficialLocalPrice:  250,
				NetBillingLocal:     220,
				LocalToUSDRate:      0.0195,
				USDToCNYRate:        6.68,
				RawCardOpenFeeUSD:   1.50,
				CardMaxUses:         3,
				CardOpenFeeUSD:      0.50, // $1.50 / 3 uses (XXXCard v707 live cap)
				DirectServiceFeeUSD: 0.15,
				CardFXFeeRate:       0.015,
				GatewayFeeRate:      0.00,
				RetailPriceCNY:      32.00,
				AgentPriceCNY:       30.50,
			},
			{
				SKUCode:             "pro_50x-cl",
				Title:               "ChatGPT Pro 500 (50x)｜智利官方卡充｜30天",
				Product:             "chatgpt",
				PlanType:            "pro_50x",
				Region:              "CL",
				LocalCurrency:       "CLP",
				OfficialLocalPrice:  509990,
				NetBillingLocal:     428563,
				LocalToUSDRate:      0.0009702,
				USDToCNYRate:        6.68,
				RawCardOpenFeeUSD:   1.50,
				CardMaxUses:         3,
				CardOpenFeeUSD:      0.50,
				DirectServiceFeeUSD: 0.15,
				CardFXFeeRate:       0.00,
				GatewayFeeRate:      0.00,
				RetailPriceCNY:      3100.00,
				AgentPriceCNY:       3000.00,
			},
			{
				SKUCode:             "gemini-pro",
				Title:               "Google Gemini AI Pro｜30天",
				Product:             "gemini",
				PlanType:            "ai_pro_monthly",
				Region:              "US",
				LocalCurrency:       "USD",
				OfficialLocalPrice:  19.99,
				NetBillingLocal:     19.99,
				LocalToUSDRate:      1.0,
				USDToCNYRate:        6.68,
				RawCardOpenFeeUSD:   1.50,
				CardMaxUses:         5,
				CardOpenFeeUSD:      0.30,
				DirectServiceFeeUSD: 0.15,
				CardFXFeeRate:       0.012,
				GatewayFeeRate:      0.00,
				RetailPriceCNY:      95.00,
				AgentPriceCNY:       89.00,
			},
		}
		db.Create(&costs)
	}

	var partnerCount int64
	db.Model(&PartnerApp{}).Count(&partnerCount)
	if partnerCount == 0 {
		appKey := "dujiao_mall_primary"
		secretPlain := os.Getenv("CDK_DEFAULT_PARTNER_SECRET")
		if secretPlain == "" {
			secretPlain = crypto.RandomToken("sec_", 24)
		}
		secretEnc, _ := vault.Seal(secretPlain, "partner:"+appKey)
		swapPwd := "PartnerSwap@2026"
		if cfg.Env == "production" {
			swapPwd = crypto.RandomToken("swp_", 12)
		}
		swapHash, _ := bcrypt.GenerateFromPassword([]byte(swapPwd), bcrypt.DefaultCost)
		db.Create(&PartnerApp{
			Name:               "Dujiao-Next 主商城自动制卡通道",
			AppKey:             appKey,
			AppSecretEncrypted: secretEnc,
			SwapPasswordHash:   string(swapHash),
			IPWhitelist:        "127.0.0.1,::1", // Strict loopback default (NEVER wildcard *)
			DailyIssueQuota:    1000,
			Enabled:            true,
		})
		log.Printf("[INIT] Seeded PartnerApp '%s' (IP whitelist: 127.0.0.1,::1)", appKey)
	}

	var proxyCount int64
	db.Model(&ProxyPoolConfig{}).Count(&proxyCount)
	if proxyCount == 0 {
		emptyEnc, _ := vault.Seal("", "proxy:xxxproxy")
		db.Create(&ProxyPoolConfig{
			Provider:          "xxxproxy",
			Protocol:          "http",
			GatewaysCSV:       "203.0.113.11:9091,203.0.113.12:9091,203.0.113.13:9091,103.237.103.85:9091",
			SubUsername:       "XXX_PROXY_USER",
			PasswordEncrypted: emptyEnc,
			PasswordMasked:    "未配置 (填入子账号密码加密保存)",
			UsernamePattern:   "{user}-geo-{REGION}-sid-{SESSION}-ttl-{TTL}",
			StickyTTLMin:      15,
			Enabled:           false,
		})
	}

	var poolPolicyCount int64
	db.Model(&CardPoolPolicy{}).Count(&poolPolicyCount)
	if poolPolicyCount == 0 {
		db.Create(&CardPoolPolicy{
			Enabled:              true,
			LightMaxUses:         3,
			Pro20MaxUses:         3,
			CountFailures:        true,
			CooldownSeconds:      15,
			MaxAutoSwitches:      2,
			StrictSelect:         true,
			AutoCancelRenewal:    true,
			UseUpstreamGPTDirect: false,
			MaxIdleSweepMinutes:  30,
			DirectServiceFeeUSD:  0.15,
		})
		log.Printf("[INIT] Seeded XXXCard §6.18.5a controlled card-pool policy (Light=5, Pro20x=3, AutoCancelRenewal=true)")
	}

	// Backfill pre-existing CostPlanConfig rows on PostgreSQL schema upgrades
	db.Model(&CostPlanConfig{}).Where("card_max_uses = 0 AND plan_type IN ?", []string{"pro_20x", "pro_50x"}).Updates(map[string]interface{}{
		"raw_card_open_fee_usd":  1.50,
		"card_max_uses":          3,
		"card_open_fee_usd":      0.50,
		"direct_service_fee_usd": 0.15,
	})
	db.Model(&CostPlanConfig{}).Where("card_max_uses = 0").Updates(map[string]interface{}{
		"raw_card_open_fee_usd":  1.50,
		"card_max_uses":          5,
		"card_open_fee_usd":      0.30,
		"direct_service_fee_usd": 0.15,
	})

	// Seed 3 demo CDKs ONLY in non-production dev/test environments (NEVER seed free demo CDKs in live production!)
	var cdkCount int64
	db.Model(&CDKey{}).Count(&cdkCount)
	if cdkCount == 0 && cfg.Env != "production" {
		demoSpecs := []struct {
			product, planType, label, region string
		}{
			{"chatgpt", "plus", "ChatGPT Plus｜菲区官方卡充｜30天", "PH"},
			{"chatgpt", "pro_20x", "ChatGPT Pro 200｜菲区官方卡充｜30天", "PH"},
			{"chatgpt", "go", "ChatGPT GO｜埃及官方卡充｜30天", "EG"},
		}
		for _, sp := range demoSpecs {
			code, err := crypto.GenerateCDK(cfg.CDKHMACSecret)
			if err == nil {
				db.Create(&CDKey{
					Code:         code,
					Product:      sp.product,
					PlanType:     sp.planType,
					PlanLabel:    sp.label,
					PlanFlow:     "standard",
					Region:       sp.region,
					Status:       "unused",
					MaxPreflight: cfg.MaxPreflightPerCDK,
					Note:         "系统初始化体验测试卡密",
				})
				log.Printf("[INIT] Demo CDK ready (%s): %s", sp.planType, code)
			}
		}
	}

	return nil
}
