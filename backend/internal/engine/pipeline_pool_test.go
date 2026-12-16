package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"shier-cdk/internal/cardplatform"
	"shier-cdk/internal/config"
	"shier-cdk/internal/crypto"
	"shier-cdk/internal/security"
	"shier-cdk/internal/store"
)

func newTestPipeline(t *testing.T) *FulfillmentPipeline {
	t.Helper()
	cfg := config.Load()
	cfg.Env = "test"
	cfg.DBDriver = "sqlite"
	cfg.DatabaseURL = filepath.Join(t.TempDir(), "pool_test.db")
	cfg.RedisAddr = ""
	vault, err := crypto.NewEphemeralVault(cfg.VaultAESKeyHex)
	if err != nil {
		t.Fatalf("vault init: %v", err)
	}
	db, err := store.InitDB(cfg, vault)
	if err != nil {
		t.Fatalf("db init: %v", err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	state := store.NewStateStore("", "")
	breaker := security.NewDeclineCircuitBreaker(cfg, state)
	return &FulfillmentPipeline{
		cfg:     cfg,
		db:      db,
		state:   state,
		vault:   vault,
		breaker: breaker,
		jobs:    make(chan uint, 16),
	}
}

func TestProNeverReusesUsedCardAndIsolatesRegions(t *testing.T) {
	p := newTestPipeline(t)
	ctx := context.Background()
	pol := p.LoadPoolPolicy()
	pol.CooldownSeconds = 0

	provCfg := &store.CardProviderConfig{ProviderCode: "mock_sandbox"}
	drv := cardplatform.NewMockSandboxProvider("auto_pass")

	// 1. First order: PH Plus opens a fresh shared card in PH
	ord1 := &store.RedemptionOrder{ID: 1, RedemptionToken: "tok-ph-1", Product: "chatgpt", PlanType: "plus", Region: "PH", AmountUSD: 14.20}
	p.db.Create(ord1)
	cap1, tier1 := planCardCapacity(pol, ord1.PlanType, "")
	c1, reused1, err := p.acquireControlledCard(ctx, ord1, provCfg, drv, []string{"537872"}, "537872", false, 14.20, pol, cap1, tier1)
	if err != nil {
		t.Fatalf("acquire c1: %v", err)
	}
	if reused1 || c1.Region != "PH" || c1.CardTier != "shared" {
		t.Fatalf("unexpected c1 state: reused=%v region=%s tier=%s", reused1, c1.Region, c1.CardTier)
	}
	ord1.CardID = c1.CardID
	p.db.Model(ord1).Update("card_id", c1.CardID)
	p.completePooledCardUse(ctx, ord1, pol)

	// 2. Second order: CL Pro 100 MUST NOT reuse the 1x-used PH card (both Pro fresh rule AND CL region isolation!)
	ord2 := &store.RedemptionOrder{ID: 2, RedemptionToken: "tok-cl-pro", Product: "chatgpt", PlanType: "pro_5x", Region: "CL", AmountUSD: 85.45}
	p.db.Create(ord2)
	cap2, tier2 := planCardCapacity(pol, ord2.PlanType, "")
	if cap2 != 1 || tier2 != "pro_fresh" {
		t.Fatalf("expected pro_fresh cap=1, got cap=%d tier=%s", cap2, tier2)
	}
	c2, reused2, err := p.acquireControlledCard(ctx, ord2, provCfg, drv, []string{"537872"}, "537872", false, 85.45, pol, cap2, tier2)
	if err != nil {
		t.Fatalf("acquire c2: %v", err)
	}
	if reused2 || c2.CardID == c1.CardID || c2.Region != "CL" {
		t.Fatalf("expected dedicated fresh CL card for pro_5x, got reused=%v card=%s region=%s", reused2, c2.CardID, c2.Region)
	}
	// Pro card must immediately retire/delete after 1 completion
	ord2.CardID = c2.CardID
	p.db.Model(ord2).Update("card_id", c2.CardID)
	p.completePooledCardUse(ctx, ord2, pol)
	var afterPro store.PooledVirtualCard
	p.db.First(&afterPro, c2.ID)
	if afterPro.Status != "deleted" {
		t.Fatalf("expected Pro card to delete & sweep immediately after completion, got status=%s", afterPro.Status)
	}

	// 3. Third order: EG Go MUST NOT reuse the PH card (region isolation!)
	ord3 := &store.RedemptionOrder{ID: 3, RedemptionToken: "tok-eg-go", Product: "chatgpt", PlanType: "go", Region: "EG", AmountUSD: 4.50}
	p.db.Create(ord3)
	cap3, tier3 := planCardCapacity(pol, ord3.PlanType, "")
	c3, reused3, err := p.acquireControlledCard(ctx, ord3, provCfg, drv, []string{"537872"}, "537872", false, 4.50, pol, cap3, tier3)
	if err != nil {
		t.Fatalf("acquire c3: %v", err)
	}
	if reused3 || c3.CardID == c1.CardID || c3.Region != "EG" {
		t.Fatalf("expected separate EG card, got reused=%v card=%s region=%s", reused3, c3.CardID, c3.Region)
	}

	// 4. Fourth order: PH Plus SHOULD reuse the active 1x-used PH card c1!
	ord4 := &store.RedemptionOrder{ID: 4, RedemptionToken: "tok-ph-2", Product: "chatgpt", PlanType: "plus", Region: "PH", AmountUSD: 14.20}
	p.db.Create(ord4)
	cap4, tier4 := planCardCapacity(pol, ord4.PlanType, "")
	c4, reused4, err := p.acquireControlledCard(ctx, ord4, provCfg, drv, []string{"537872"}, "537872", false, 14.20, pol, cap4, tier4)
	if err != nil {
		t.Fatalf("acquire c4: %v", err)
	}
	if !reused4 || c4.CardID != c1.CardID {
		t.Fatalf("expected PH Plus to reuse c1 (%s), got reused=%v card=%s", c1.CardID, reused4, c4.CardID)
	}
}

func TestUnchargedReleasePreservesCardAndCapsAutoRestore(t *testing.T) {
	p := newTestPipeline(t)
	ctx := context.Background()

	code := "SE-TEST-POOL-REST-0001"
	p.db.Create(&store.CDKey{
		Code:         code,
		Product:      "chatgpt",
		PlanType:     "plus",
		Region:       "PH",
		Status:       "processing",
		MaxCardOpens: 1,
	})

	poolCard := store.PooledVirtualCard{
		ProviderCode:      "mock_sandbox",
		CardID:            "sbx-shared-1",
		BIN:               "537872",
		LastFour:          "8899",
		Region:            "PH",
		CardTier:          "shared",
		MaxUses:           3,
		UsedCount:         0,
		EstimatedFloatUSD: 16.50,
		InUse:             true,
		Status:            "active",
	}
	p.db.Create(&poolCard)

	// Attempts 1..3 (uncharged failed_precharge) should auto-restore CDK to unused and keep shared card active while UsedCount < 3
	for i := 1; i <= 4; i++ {
		p.db.Model(&store.CDKey{}).Where("code = ?", code).Updates(map[string]interface{}{
			"status":          "processing",
			"card_open_count": 1,
		})
		// Re-open card if previous iteration hit 3/3
		var curCard store.PooledVirtualCard
		p.db.First(&curCard, poolCard.ID)
		if curCard.Status != "active" {
			p.db.Model(&poolCard).Updates(map[string]interface{}{
				"status":     "active",
				"used_count": 0,
				"in_use":     true,
			})
		} else {
			p.db.Model(&poolCard).Update("in_use", true)
		}

		ord := &store.RedemptionOrder{
			RedemptionToken: fmt.Sprintf("tok-uncharged-%d", i),
			CDKCode:         code,
			Product:         "chatgpt",
			PlanType:        "plus",
			Region:          "PH",
			Status:          "processing",
			CardProvider:    "mock_sandbox",
			CardID:          poolCard.CardID,
		}
		p.db.Create(ord)

		p.releaseUnchargedOrderAndRestoreCDK(ctx, ord, "uncharged timeout")

		if i == 1 {
			var after1 store.PooledVirtualCard
			p.db.First(&after1, poolCard.ID)
			if after1.Status != "active" || after1.InUse || after1.UsedCount != 1 {
				t.Fatalf("attempt 1 should preserve shared card at 1/3 uses, got status=%s in_use=%v used=%d", after1.Status, after1.InUse, after1.UsedCount)
			}
		}

		var cdk store.CDKey
		p.db.Where("code = ?", code).First(&cdk)
		if i <= 3 {
			if cdk.Status != "unused" || cdk.CardOpenCount != 0 {
				t.Fatalf("attempt %d expected CDK auto-restored to unused, got status=%s opens=%d", i, cdk.Status, cdk.CardOpenCount)
			}
		} else {
			if cdk.Status != "failed" {
				t.Fatalf("attempt 4 expected CDK auto-restore cap to pause at failed, got status=%s", cdk.Status)
			}
		}
	}
}

func TestAccountRiskClassificationAndPreflightBlock(t *testing.T) {
	p := newTestPipeline(t)
	ctx := context.Background()

	// 1. Fresh-card Stripe decline -> explicitly displays "该账户已被风控" and flags account for Step-2 preflight interception
	ord1 := &store.RedemptionOrder{
		RedemptionToken: "tok-risk-1",
		CDKCode:         "SE-TEST-RISK-0001-AAAA",
		EmailHash:       "hash-risk-acct-1",
		Status:          "processing",
	}
	p.db.Create(ord1)
	isRisk, msg := p.classifyUpstreamOrderFailure(ctx, ord1, &upstreamDirectOrderError{
		Status:        "declined",
		LastErrorCode: "card_declined",
	}, true)
	if !isRisk || !containsPrefix(msg, AccountRiskDisplayPrefix) {
		t.Fatalf("expected fresh-card decline to be classified as account risk, got isRisk=%v msg=%q", isRisk, msg)
	}
	if blocked, blockMsg := p.CheckAccountRiskBlocked(ctx, "hash-risk-acct-1"); !blocked || !containsPrefix(blockMsg, AccountRiskDisplayPrefix) {
		t.Fatalf("expected flagged account to be blocked at preflight, got blocked=%v msg=%q", blocked, blockMsg)
	}

	// 2. Card/channel balance error -> MUST NOT be falsely labeled as account risk
	ord2 := &store.RedemptionOrder{
		RedemptionToken: "tok-chan-1",
		CDKCode:         "SE-TEST-CHAN-0001-AAAA",
		EmailHash:       "hash-clean-acct-2",
		Status:          "processing",
	}
	p.db.Create(ord2)
	isRisk2, msg2 := p.classifyUpstreamOrderFailure(ctx, ord2, &upstreamDirectOrderError{
		Status:        "declined",
		LastErrorCode: "insufficient_funds",
	}, true)
	if isRisk2 || containsPrefix(msg2, AccountRiskDisplayPrefix) {
		t.Fatalf("card insufficient_funds must NOT be classified as account risk, got isRisk=%v msg=%q", isRisk2, msg2)
	}
	if blocked, _ := p.CheckAccountRiskBlocked(ctx, "hash-clean-acct-2"); blocked {
		t.Fatalf("clean account hit by card balance error must NOT be risk-blocked")
	}

	// 2b. Exact real-world XXXCard reused-card balance/velocity bank_declined messages (#73 & #78) -> MUST NOT flag account risk!
	for idx, upMsg := range []string{
		"发卡行实际拒付：本次扣款超过卡片剩余可用额度，请核对卡内余额、占用金额及消费限额",
		"银行拒付(card_velocity_exceeded)：Your card's balance, credit limit, or transaction amount limit was exceeded. Contact your card issuer.",
	} {
		h := fmt.Sprintf("hash-clean-real-%d", idx)
		ordReal := &store.RedemptionOrder{
			RedemptionToken: fmt.Sprintf("tok-real-%d", idx),
			CDKCode:         "SE-TEST-CHAN-0002-AAAA",
			EmailHash:       h,
			Status:          "processing",
		}
		p.db.Create(ordReal)
		rFlag, rMsg := p.classifyUpstreamOrderFailure(ctx, ordReal, &upstreamDirectOrderError{
			Status:          "declined",
			LastErrorCode:   "bank_declined",
			UpstreamMessage: upMsg,
			NoCharge:        true,
		}, false)
		if rFlag || containsPrefix(rMsg, AccountRiskDisplayPrefix) {
			t.Fatalf("card balance/velocity decline %q must NOT be labeled account risk, got rFlag=%v msg=%q", upMsg, rFlag, rMsg)
		}
		if blocked, _ := p.CheckAccountRiskBlocked(ctx, h); blocked {
			t.Fatalf("clean account %s must NOT be risk-blocked after card balance/velocity decline", h)
		}
	}

	// 3. failed_precharge on a clean account with true captcha timeout -> guides VPN retry (not hard account risk block)
	ord3 := &store.RedemptionOrder{
		RedemptionToken: "tok-cap-timeout",
		CDKCode:         "SE-TEST-CAPT-0001-AAAA",
		EmailHash:       "hash-clean-acct-3",
		Status:          "processing",
	}
	p.db.Create(ord3)
	isRisk3, msg3 := p.classifyUpstreamOrderFailure(ctx, ord3, &upstreamDirectOrderError{
		Status:           "failed_precharge",
		LastErrorCode:    "captcha_timeout",
		NoCharge:         true,
		TriggeredCaptcha: true,
	}, false)
	if isRisk3 {
		t.Fatalf("first-time captcha timeout should not hard-flag account risk, got msg=%q", msg3)
	}

	// 4. failed_precharge on an account that had a prior decline -> immediately shows "该账户已被风控"
	p.db.Create(&store.RedemptionOrder{
		RedemptionToken:       "tok-prior-dec",
		CDKCode:               "SE-TEST-PRIO-0001-AAAA",
		EmailHash:             "hash-repeat-acct-4",
		Status:                "declined",
		UpstreamDirectOrderID: 9001,
	})
	ord4 := &store.RedemptionOrder{
		RedemptionToken: "tok-precharge-repeat",
		CDKCode:         "SE-TEST-PRIO-0002-AAAA",
		EmailHash:       "hash-repeat-acct-4",
		Status:          "processing",
	}
	p.db.Create(ord4)
	isRisk4, msg4 := p.classifyUpstreamOrderFailure(ctx, ord4, &upstreamDirectOrderError{
		Status:           "failed_precharge",
		LastErrorCode:    "captcha_timeout",
		NoCharge:         true,
		TriggeredCaptcha: true,
	}, false)
	if !isRisk4 || !containsPrefix(msg4, AccountRiskDisplayPrefix) {
		t.Fatalf("repeat failed_precharge after prior decline should classify as account risk, got isRisk=%v msg=%q", isRisk4, msg4)
	}
}

func containsPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}
