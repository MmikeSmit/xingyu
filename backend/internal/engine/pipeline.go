package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"strings"
	"time"

	"gorm.io/gorm"

	"shier-cdk/internal/cardplatform"
	"shier-cdk/internal/config"
	"shier-cdk/internal/crypto"
	"shier-cdk/internal/proxy"
	"shier-cdk/internal/security"
	"shier-cdk/internal/store"
)

// FulfillmentPipeline manages bounded-concurrency asynchronous order processing,
// XXXCard §6.18.5a controlled limited-capacity card pooling (5 uses light / 3 uses Pro 20x + 0% recharge + retire & DELETE sweep),
// XXXCard §6.18.5 immediate automatic cancel-renewal (renewal_status=success),
// 3DS challenge passthrough (native_captcha), Decline-Rate Circuit Breaker enforcement,
// and mandatory ephemeral credential destruction.
type FulfillmentPipeline struct {
	cfg     *config.Config
	db      *gorm.DB
	state   *store.StateStore
	vault   *crypto.EphemeralVault
	breaker *security.DeclineCircuitBreaker
	jobs    chan uint
}

var (
	errUpstreamOrderStillPending = errors.New("UPSTREAM_DIRECT_ORDER_STILL_PENDING")
	errUpstreamNoChargeFailed    = errors.New("UPSTREAM_NO_CHARGE_FAILED")
)

func NewFulfillmentPipeline(
	cfg *config.Config,
	db *gorm.DB,
	state *store.StateStore,
	vault *crypto.EphemeralVault,
	breaker *security.DeclineCircuitBreaker,
) *FulfillmentPipeline {
	p := &FulfillmentPipeline{
		cfg:     cfg,
		db:      db,
		state:   state,
		vault:   vault,
		breaker: breaker,
		jobs:    make(chan uint, 1024),
	}
	workers := cfg.WorkerConcurrency
	if workers < 2 {
		workers = 4
	}
	for i := 0; i < workers; i++ {
		go p.workerLoop()
	}
	go p.reapExpired3DSLoop()
	go p.reapIdlePooledCardsLoop()
	go p.reconcilePendingUpstreamOrdersLoop()
	p.recoverQueuedOrdersOnBoot()
	return p
}

// reconcilePendingUpstreamOrdersLoop automatically reconciles any order parked in 'upstream_confirm_review'
// once XXXCard finishes settling or times out an abandoned 3DS precharge (sweeping unspent card float & restoring unused CDK).
func (p *FulfillmentPipeline) reconcilePendingUpstreamOrdersLoop() {
	runPass := func() {
		var parked []store.RedemptionOrder
		if err := p.db.Where("status = ? AND upstream_direct_order_id > 0", "upstream_confirm_review").
			Order("id asc").Limit(30).Find(&parked).Error; err != nil {
			return
		}
		for i := range parked {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			_, _ = p.ReconcileUpstreamDirectOrder(ctx, &parked[i])
			cancel()
		}
	}
	time.AfterFunc(1500*time.Millisecond, runPass)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		runPass()
	}
}

// recoverQueuedOrdersOnBoot re-enqueues any orders left in status='queued' across a graceful service restart,
// and hands off any interrupted status='processing' upstream orders to reconcilePendingUpstreamOrdersLoop.
func (p *FulfillmentPipeline) recoverQueuedOrdersOnBoot() {
	p.db.Model(&store.RedemptionOrder{}).
		Where("status = ? AND upstream_direct_order_id > 0", "processing").
		Update("status", "upstream_confirm_review")

	var pending []store.RedemptionOrder
	if err := p.db.Where("status = ?", "queued").Order("id asc").Limit(200).Find(&pending).Error; err == nil {
		for i := range pending {
			p.Enqueue(pending[i].ID)
		}
	}
}

// reapExpired3DSLoop sweeps abandoned 3DS orders (where user closed browser tab without clicking verify)
// so funded virtual cards are ALWAYS deleted/refunded back to the XXXCard wallet automatically!
func (p *FulfillmentPipeline) reapExpired3DSLoop() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		var expiredOrders []store.RedemptionOrder
		now := time.Now()
		p.db.Where("status = ? AND stage = ? AND captcha_expires_at IS NOT NULL AND captcha_expires_at < ?",
			"processing", "native_captcha", now).Limit(50).Find(&expiredOrders)
		for i := range expiredOrders {
			ord := &expiredOrders[i]
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			res := p.db.Model(&store.RedemptionOrder{}).
				Where("id = ? AND status = ? AND stage = ?", ord.ID, "processing", "native_captcha").
				Update("stage", "timeout_closing")
			if res.RowsAffected == 1 {
				p.breaker.RecordOutcome(ctx, ord.CardBIN, ord.ClientIP, ord.DeviceID, false)
				p.failOrder(ctx, ord, "failed", "安全验证超时未完成，临时会话凭证已自动销毁，请联系客服或重试", false)
			}
			cancel()
		}
	}
}

// reapIdlePooledCardsLoop sweeps idle partially-used pooled cards after MaxIdleSweepMinutes
// so residual FX buffer cents are returned 100% to the XXXCard platform wallet via DELETE /xxx-cards/{id}.
func (p *FulfillmentPipeline) reapIdlePooledCardsLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		policy := p.LoadPoolPolicy()
		if !policy.Enabled || policy.MaxIdleSweepMinutes <= 0 {
			continue
		}
		cutoff := time.Now().Add(-time.Duration(policy.MaxIdleSweepMinutes) * time.Minute)
		var idleCards []store.PooledVirtualCard
		p.db.Where(
			"status = ? AND in_use = ? AND ((last_used_at IS NOT NULL AND last_used_at < ?) OR (last_used_at IS NULL AND created_at < ?))",
			"active", false, cutoff, cutoff,
		).Limit(30).Find(&idleCards)
		for i := range idleCards {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			_ = p.RetirePooledCardByID(ctx, idleCards[i].ID, "idle_timeout_sweep")
			cancel()
		}
	}
}

func (p *FulfillmentPipeline) LoadPoolPolicy() store.CardPoolPolicy {
	var pol store.CardPoolPolicy
	if err := p.db.First(&pol).Error; err != nil {
		return store.CardPoolPolicy{
			Enabled:             true,
			LightMaxUses:        5,
			Pro20MaxUses:        3,
			CountFailures:       true,
			CooldownSeconds:     15,
			MaxAutoSwitches:     2,
			StrictSelect:        true,
			AutoCancelRenewal:   true,
			MaxIdleSweepMinutes: 30,
			DirectServiceFeeUSD: 0.15,
		}
	}
	if pol.LightMaxUses <= 0 {
		pol.LightMaxUses = 5
	}
	if pol.Pro20MaxUses <= 0 {
		pol.Pro20MaxUses = 3
	}
	if pol.MaxAutoSwitches <= 0 {
		pol.MaxAutoSwitches = 2
	}
	if pol.CooldownSeconds < 0 {
		pol.CooldownSeconds = 0
	}
	if pol.DirectServiceFeeUSD < 0 {
		pol.DirectServiceFeeUSD = 0.15
	}
	return pol
}

func isProPlan(planType string) bool {
	switch strings.ToLower(strings.TrimSpace(planType)) {
	case "pro_5x", "pro_5x_renew", "pro_20x", "pro_20x_renew", "pro_50x",
		"max_5x", "max_20x", "claude_max_5x", "claude_max_20x",
		"supergrok_heavy", "ultra_monthly", "grok_ultra", "grok_ultra_monthly":
		return true
	default:
		return false
	}
}

func planCardCapacity(pol store.CardPoolPolicy, planType, planFlow string) (maxUses int, cardTier string) {
	lowPlan := strings.ToLower(strings.TrimSpace(planType))
	if strings.EqualFold(planFlow, "card_attach") || strings.HasSuffix(lowPlan, "_renew") {
		return 1, "renew_exclusive"
	}
	// XXXCard §6.18.5a / card-rules enforces "pro_allow_used_card": false — Pro tiers must NEVER reuse
	// a previously swiped card (used_count > 0) and should sweep residual FX cushion immediately after 1 order.
	if isProPlan(lowPlan) {
		return 1, "pro_fresh"
	}
	if !pol.Enabled {
		return 1, "single_use"
	}
	return pol.LightMaxUses, "shared"
}

func (p *FulfillmentPipeline) Enqueue(orderID uint) {
	select {
	case p.jobs <- orderID:
	default:
		go func() { p.jobs <- orderID }()
	}
}

// StoreEphemeralCredential encrypts the raw session/cookie with AES-256-GCM bound to redemptionToken
// and keeps it in transient TTL memory/Redis for at most 15 minutes (NEVER written to SQL or logs).
func (p *FulfillmentPipeline) StoreEphemeralCredential(ctx context.Context, redemptionToken, rawSession string) error {
	sealed, err := p.vault.Seal(rawSession, "cred:"+redemptionToken)
	if err != nil {
		return err
	}
	return p.state.Set(ctx, "ephem_cred:"+redemptionToken, sealed, 15*time.Minute)
}

func (p *FulfillmentPipeline) LoadEphemeralCredential(ctx context.Context, redemptionToken string) (string, error) {
	sealed, ok := p.state.Get(ctx, "ephem_cred:"+redemptionToken)
	if !ok {
		return "", errors.New("临时加密会话凭证已过期或已销毁，请重新提交")
	}
	return p.vault.Open(sealed, "cred:"+redemptionToken)
}

// PurgeEphemeralCredential overwrites and deletes the transient encrypted credential immediately upon order completion/failure.
func (p *FulfillmentPipeline) PurgeEphemeralCredential(ctx context.Context, order *store.RedemptionOrder) {
	p.state.Del(ctx, "ephem_cred:"+order.RedemptionToken)
	p.state.Del(ctx, "up_pfk:"+order.RedemptionToken)
	if order.ID != 0 {
		p.db.Model(&store.RedemptionOrder{}).Where("id = ?", order.ID).Updates(map[string]interface{}{
			"credential_purged":    true,
			"stripe_client_secret": "",
		})
	}
}

// StoreUpstreamPreflightToken caches XXXCard's one-time preflight_token from Step 2 in AES-256-GCM memory/Redis
// so Step 3 (Redeem) immediately creates the order without making a redundant 15-20s preflight call.
func (p *FulfillmentPipeline) StoreUpstreamPreflightToken(ctx context.Context, redemptionToken, upstreamPFToken string) {
	if redemptionToken == "" || upstreamPFToken == "" {
		return
	}
	if sealed, err := p.vault.Seal(upstreamPFToken, "up_pfk:"+redemptionToken); err == nil {
		_ = p.state.Set(ctx, "up_pfk:"+redemptionToken, sealed, 12*time.Minute)
	}
}

func (p *FulfillmentPipeline) ConsumeUpstreamPreflightToken(ctx context.Context, redemptionToken string) string {
	if redemptionToken == "" {
		return ""
	}
	sealed, ok := p.state.Get(ctx, "up_pfk:"+redemptionToken)
	if !ok {
		return ""
	}
	p.state.Del(ctx, "up_pfk:"+redemptionToken)
	plain, err := p.vault.Open(sealed, "up_pfk:"+redemptionToken)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(plain)
}

func (p *FulfillmentPipeline) workerLoop() {
	for orderID := range p.jobs {
		ctx, cancel := context.WithTimeout(context.Background(), 390*time.Second)
		p.processOrder(ctx, orderID)
		cancel()
	}
}

func (p *FulfillmentPipeline) processOrder(ctx context.Context, orderID uint) {
	// Atomic worker claim: prevents duplicate concurrent execution if Enqueue or admin retry fires twice!
	claim := p.db.Model(&store.RedemptionOrder{}).
		Where("id = ? AND status = ?", orderID, "queued").
		Update("status", "processing")
	if claim.Error != nil || claim.RowsAffected == 0 {
		return
	}

	var order store.RedemptionOrder
	if err := p.db.First(&order, orderID).Error; err != nil {
		return
	}

	// If retrying an order that previously held an unclosed card lock, retire & sweep old card first!
	if order.CardID != "" {
		p.retireOrderCardImmediate(ctx, &order, "retry_cleanup")
	}

	// Step 1 & 2: Credential check from AES-256-GCM ephemeral vault
	p.updateOrderStep(&order, "processing", "accept", "credential_check", "info", "正在校验账号会话与当前订阅状态...")
	time.Sleep(250 * time.Millisecond)

	rawCred, err := p.LoadEphemeralCredential(ctx, order.RedemptionToken)
	if err != nil {
		p.failOrder(ctx, &order, "failed", "临时会话已超时销毁，请重新验证卡密并提交凭证（卡密未扣除）", true)
		return
	}
	if _, err := ParseAndValidateCredential(order.Product, rawCred, p.cfg.AllowSandboxFlags); err != nil {
		p.failOrder(ctx, &order, "failed", "凭证校验未通过: "+err.Error()+"（卡密未扣除）", true)
		return
	}

	// Step 3: Regional pricing calculation & Sticky Residential Proxy session binding
	_, _, _, _ = p.BuildOrderProxyClient(order.Region, order.RedemptionToken, 0)
	p.updateOrderStep(&order, "processing", "accept", "pricing", "info", "正在连接官方订阅服务并准备开通环境...")
	amountUSD, localCurrency, localAmount := p.resolvePricing(order.Product, order.PlanType, order.Region)

	// FINANCIAL SANITY CEILING: Block fat-finger cost config typos from over-funding a virtual card!
	maxAllowedUSD := planMaxSanityUSD(order.PlanType)
	if amountUSD <= 0 || amountUSD > maxAllowedUSD {
		p.parkForReview(&order, "card_open_review", "订单正在转人工优先处理（您的卡密额度已安全保留，请联系客服）")
		return
	}

	policy := p.LoadPoolPolicy()
	planCap, cardTier := planCardCapacity(policy, order.PlanType, order.PlanFlow)

	order.AmountUSD = amountUSD
	order.BillingCurrency = localCurrency
	order.BillingAmountLocal = localAmount
	p.db.Model(&order).Updates(map[string]interface{}{
		"amount_usd":           amountUSD,
		"billing_currency":     localCurrency,
		"billing_amount_local": localAmount,
	})
	time.Sleep(200 * time.Millisecond)

	// Step 4: Card Selection Rule + Decline-Rate Circuit Breaker Check!
	providerCfg, allowedBINs, primaryBIN, require3DS, err := p.selectCardRoute(order.Product, order.PlanType, order.Region)
	if err != nil {
		p.releaseUnchargedOrderAndRestoreCDK(ctx, &order, "当前官方支付通道暂时繁忙（未扣款，卡密额度已无损恢复为可用），请稍后重新提交兑换")
		return
	}

	if tripped, tripReason := p.breaker.IsGlobalOrBINTripped(ctx, primaryBIN); tripped {
		p.db.Create(&store.AuditLog{
			ActorType: "security",
			ActorName: "circuit_breaker",
			Action:    "BREAKER_INTERCEPT_CHECKOUT",
			Target:    order.CDKCode,
			ClientIP:  order.ClientIP,
			Detail:    tripReason,
		})
		p.releaseUnchargedOrderAndRestoreCDK(ctx, &order, "当前官方通道正在进行风控自检（未产生任何扣款，您的卡密额度已无损恢复为可用），请稍候再试或联系客服")
		return
	}

	// FINANCIAL GUARD: Enforce strict per-CDK checkout slot cap (default 1) so an attacker cannot
	// repeatedly fail/decline a cheap ¥32 CDK to drain open-card fees or poison the card pool!
	openQuota := p.db.Model(&store.CDKey{}).
		Where("code = ? AND card_open_count < COALESCE(NULLIF(max_card_opens, 0), 1)", order.CDKCode).
		UpdateColumn("card_open_count", gorm.Expr("card_open_count + 1"))
	if openQuota.Error != nil || openQuota.RowsAffected == 0 {
		p.parkForReview(&order, "card_open_review", "该卡密已进入人工复核保护队列，请联系客服处理")
		return
	}

	driver, sandboxMode := p.buildCardDriver(providerCfg)
	poolCard, reusedCard, err := p.acquireControlledCard(ctx, &order, providerCfg, driver, allowedBINs, primaryBIN, require3DS, amountUSD, policy, planCap, cardTier)
	if err != nil {
		// Card was NOT acquired on upstream ($0 spent), so refund the CDK checkout slot and restore CDK to unused!
		p.db.Model(&store.CDKey{}).Where("code = ? AND card_open_count > 0", order.CDKCode).
			UpdateColumn("card_open_count", gorm.Expr("card_open_count - 1"))
		p.db.Create(&store.AuditLog{
			ActorType: "system",
			ActorName: "fulfillment_pipeline",
			Action:    "CARD_ACQUIRE_PARKED",
			Target:    order.CDKCode,
			ClientIP:  order.ClientIP,
			Detail:    cardplatform.RedactUpstreamDomains(err.Error()),
		})
		p.releaseUnchargedOrderAndRestoreCDK(ctx, &order, "当前官方支付通道排队繁忙（未创建扣款单，您的卡密额度已无损恢复为可用），请稍后重新提交兑换")
		return
	}

	openFeeRaw := providerCfg.OpenCardFeeUSD
	if openFeeRaw <= 0 {
		openFeeRaw = 1.50
	}
	amortizedOpen := round2(openFeeRaw / float64(maxInt(1, poolCard.MaxUses)))
	seqNum := poolCard.UsedCount + 1

	order.CardProvider = providerCfg.ProviderCode
	order.IssuerSlot = providerCfg.IssuerSlot
	order.CardID = poolCard.CardID
	order.CardBIN = poolCard.BIN
	order.CardLastFour = poolCard.LastFour
	order.CardReuseSeq = seqNum
	order.CardMaxUses = poolCard.MaxUses
	order.AmortizedOpenFeeUSD = amortizedOpen
	order.DirectServiceFeeUSD = policy.DirectServiceFeeUSD
	p.db.Model(&order).Updates(map[string]interface{}{
		"card_provider":          order.CardProvider,
		"issuer_slot":            order.IssuerSlot,
		"card_id":                order.CardID,
		"card_bin":               order.CardBIN,
		"card_last_four":         order.CardLastFour,
		"card_reuse_seq":         order.CardReuseSeq,
		"card_max_uses":          order.CardMaxUses,
		"amortized_open_fee_usd": order.AmortizedOpenFeeUSD,
		"direct_service_fee_usd": order.DirectServiceFeeUSD,
	})

	p.appendEvent(order.ID, "checkout", "info", "processing", "已分配官方专属支付通道")
	time.Sleep(250 * time.Millisecond)

	// Step 5: Payment submission — supports XXXCard /openapi/v1/xxx-direct/orders OR local/sandbox flow!
	p.updateOrderStep(&order, "processing", "pay", "payment", "info", "正在向官方提交会员订阅开通请求，请稍候（约 30~60 秒）...")

	// Check if rawCred requested explicit sandbox test behavior OR providerCfg.SandboxMode is set
	effectiveMode := sandboxMode
	if p.cfg.AllowSandboxFlags {
		if strings.Contains(rawCred, `"simulate_3ds":true`) || strings.Contains(rawCred, `"simulate_3ds": true`) {
			effectiveMode = "require_3ds"
		} else if strings.Contains(rawCred, `"simulate_decline":true`) || strings.Contains(rawCred, `"simulate_decline": true`) {
			effectiveMode = "simulate_decline"
		}
	}

	if effectiveMode == "live" {
		if !policy.UseUpstreamGPTDirect || providerCfg.ProviderCode != "xxxcard_openapi" || poolCard.LocalCardID <= 0 {
			// FAIL-CLOSED SAFETY: Never fall through to sandbox auto-complete when a live card provider is active!
			p.db.Model(&store.PooledVirtualCard{}).Where("id = ?", poolCard.ID).Updates(map[string]interface{}{
				"in_use":             false,
				"locked_by_order_id": 0,
			})
			p.db.Model(&order).Update("card_id", "")
			order.CardID = ""
			p.db.Model(&store.CDKey{}).Where("code = ? AND card_open_count > 0", order.CDKCode).
				UpdateColumn("card_open_count", gorm.Expr("card_open_count - 1"))
			p.parkForReview(&order, "card_open_review", "当前官方直充通道正在维护确认，订单已安全挂起转人工优先处理（您的卡密额度已保留）")
			return
		}
		if zDrv, ok := driver.(*cardplatform.XXXCardProvider); ok {
			err := p.runZovoUpstreamDirectOrder(ctx, zDrv, &order, poolCard, rawCred)
			// SEAMLESS AUTO-SWITCH ON REUSED CARD: If a reused pooled card encounters any $0-charged card/channel/balance
			// rejection, immediately retire that used card, open a fresh card, and retry once so the buyer completes seamlessly!
			if err != nil && reusedCard {
				var firstUpErr *upstreamDirectOrderError
				if errors.As(err, &firstUpErr) && firstUpErr != nil && firstUpErr.NoCharge && isCardOrChannelErrorText(firstUpErr.LastErrorCode, firstUpErr.UpstreamMessage) {
					p.retireOrderCardImmediate(ctx, &order, "reused_card_auto_switch")
					order.UpstreamDirectOrderID = 0
					p.db.Model(&order).Update("upstream_direct_order_id", 0)
					if freshCard, _, fErr := p.acquireControlledCard(ctx, &order, providerCfg, driver, allowedBINs, primaryBIN, require3DS, amountUSD, policy, 1, "single_use"); fErr == nil && freshCard != nil {
						poolCard = freshCard
						reusedCard = false
						order.CardID = freshCard.CardID
						order.CardBIN = freshCard.BIN
						order.CardLastFour = freshCard.LastFour
						order.CardReuseSeq = 1
						order.CardMaxUses = freshCard.MaxUses
						p.db.Model(&order).Updates(map[string]interface{}{
							"card_id":        order.CardID,
							"card_bin":       order.CardBIN,
							"card_last_four": order.CardLastFour,
							"card_reuse_seq": 1,
							"card_max_uses":  order.CardMaxUses,
						})
						p.appendEvent(order.ID, "checkout", "info", "processing", "已自动为您切换全新独立支付通道重试...")
						err = p.runZovoUpstreamDirectOrder(ctx, zDrv, &order, poolCard, rawCred)
					}
				}
			}
			if err != nil {
				p.db.Create(&store.AuditLog{
					ActorType: "system",
					ActorName: "fulfillment_pipeline",
					Action:    "UPSTREAM_DIRECT_ORDER_FAILED",
					Target:    order.CDKCode,
					ClientIP:  order.ClientIP,
					Detail:    cardplatform.RedactUpstreamDomains(err.Error()),
				})
				if errors.Is(err, errUpstreamOrderStillPending) {
					// Upstream order is still executing on Stripe/OpenAI — do NOT delete card mid-charge!
					p.PurgeEphemeralCredential(ctx, &order)
					p.parkForReview(&order, "upstream_confirm_review", "官方订阅扣款正在最终确认中，系统已保护性锁定通道，请稍后刷新核实结果（若超时未扣款将自动退回卡密额度）")
					return
				}
				if errors.Is(err, errUpstreamNoChargeFailed) {
					// Verified $0 card charge (e.g. account triggered Stripe risk block / 3DS abort -> failed_precharge / unpaid_no_card_charge):
					// Sweep/release card, do NOT trip BIN breaker, and automatically restore CDK back to unused!
					var upErr *upstreamDirectOrderError
					_ = errors.As(err, &upErr)
					_, failMsg := p.classifyUpstreamOrderFailure(ctx, &order, upErr, !reusedCard)
					p.releaseUnchargedOrderAndRestoreCDK(ctx, &order, failMsg)
					return
				}
				if order.UpstreamDirectOrderID == 0 {
					// Upstream order was NEVER created (e.g. transient preflight HTTP timeout or upstream busy before order creation):
					// Card was never touched by Stripe! Unlock pooled card back to idle (preserving $1.50 card!), do NOT trip BIN breaker, and restore CDK to unused!
					p.db.Model(&store.PooledVirtualCard{}).Where("id = ?", poolCard.ID).Updates(map[string]interface{}{
						"in_use":             false,
						"locked_by_order_id": 0,
					})
					p.db.Model(&order).Update("card_id", "")
					order.CardID = ""
					p.PurgeEphemeralCredential(ctx, &order)
					msg := "官方直充预检连接超时（未创建扣款单，卡密额度未扣除且已自动恢复），请直接重新提交兑换即可"
					order.Status = "failed"
					order.Stage = "done"
					order.UserMessage = msg
					p.db.Model(&order).Updates(map[string]interface{}{
						"status":            "failed",
						"stage":             "done",
						"user_message":      msg,
						"credential_purged": true,
					})
					p.appendEvent(order.ID, "checkout", "warn", "failed", msg)
					p.db.Model(&store.CDKey{}).
						Where("code = ? AND status IN ?", order.CDKCode, []string{"processing", "failed"}).
						Updates(map[string]interface{}{
							"status":          "unused",
							"card_open_count": 0,
							"preflight_used":  0,
						})
					return
				}
				var upErr *upstreamDirectOrderError
				_ = errors.As(err, &upErr)
				isAcctRisk, declineMsg := p.classifyUpstreamOrderFailure(ctx, &order, upErr, !reusedCard)
				// Pre-bank protocol blocks (merchant_blocked with $0 charged) or card/channel errors with $0 charged:
				// Do NOT trip the global BIN 537872 circuit breaker because of a customer's risk-controlled ChatGPT account!
				if upErr != nil && upErr.NoCharge && (strings.EqualFold(upErr.LastErrorCode, "merchant_blocked") || isCardOrChannelErrorText(upErr.LastErrorCode, upErr.UpstreamMessage)) {
					p.retireOrderCardImmediate(ctx, &order, "uncharged_"+strings.ToLower(upErr.LastErrorCode))
					p.releaseUnchargedOrderAndRestoreCDK(ctx, &order, declineMsg)
					return
				}
				if isAcctRisk {
					// Account-side risk decline: retire card & mark order declined, WITHOUT polluting global BIN 537872 circuit breaker!
					p.failOrder(ctx, &order, "declined", declineMsg, false)
					return
				}
				p.recordDeclineAndFail(ctx, &order, poolCard.BIN, declineMsg)
				return
			}
			p.FinalizePaymentSuccess(ctx, &order)
			return
		}
	}

	time.Sleep(250 * time.Millisecond)

	if effectiveMode == "simulate_decline" {
		p.recordDeclineAndFail(ctx, &order, poolCard.BIN, "该账户已被风控，官方支付校验未通过（临时凭证已安全销毁，请联系客服协助处理）")
		return
	}

	if effectiveMode == "require_3ds" {
		exp := time.Now().Add(5 * time.Minute)
		piID := "pi_sbx_" + crypto.RandomToken("", 10)
		clientSecret := piID + "_secret_" + crypto.RandomToken("", 12)
		p.db.Model(&order).Updates(map[string]interface{}{
			"status":                "processing",
			"stage":                 "native_captcha",
			"user_message":          "官方支付网关要求完成 3DS / 人机安全确认，请在当前页面弹窗中点击完成验证",
			"stripe_publishable":    "pk_test_sandbox_shier_3ds_passthrough",
			"stripe_client_secret":  clientSecret,
			"stripe_payment_intent": piID,
			"captcha_attempts_left": 2,
			"captcha_expires_at":    &exp,
		})
		p.appendEvent(order.ID, "payment", "warn", "native_captcha", "触发 Stripe 3DS 安全验证，等待浏览器本地完成确认...")
		return
	}

	// Normal success path -> finalize subscription, execute instant cancel-renewal, update/retire pooled card, and purge raw credential!
	p.FinalizePaymentSuccess(ctx, &order)
}

// acquireControlledCard implements XXXCard §6.18.5a controlled limited-capacity card selection:
// 1. Reuses an active idle card with remaining capacity (< 5 for light plans, < 3 for Pro 20x) via 0% POST /xxx-cards/recharge.
// 2. Opens a fresh card only when no eligible pooled card is available (or when planFlow == "card_attach" exclusive renewal).
func (p *FulfillmentPipeline) acquireControlledCard(
	ctx context.Context,
	order *store.RedemptionOrder,
	providerCfg *store.CardProviderConfig,
	driver cardplatform.Provider,
	allowedBINs []string,
	primaryBIN string,
	require3DS bool,
	amountUSD float64,
	policy store.CardPoolPolicy,
	planCap int,
	cardTier string,
) (*store.PooledVirtualCard, bool, error) {
	requiredFloatUSD := amountUSD
	if policy.UseUpstreamGPTDirect && providerCfg.ProviderCode == "xxxcard_openapi" {
		// XXXCard /xxx-direct/orders enforces max(5%, minBalanceBufferUsd) ($2.00 light / $3.00 pro_5x / $5.00 pro_20x+).
		// Keeping a generous cushion ($2.85+ / 6.5%) costs $0 extra (0% recharge fee + 100% swept back via DELETE on retire)
		// and prevents FX drift or $1 temporary auth holds from ever causing insufficient-balance declines on reused cards!
		baseBill := math.Max(0, amountUSD-0.35)
		requiredFloatUSD = round2(baseBill + math.Max(2.85, baseBill*0.065))
	}

	orderRegion := strings.ToUpper(strings.TrimSpace(order.Region))
	proOrder := isProPlan(order.PlanType)

	if policy.Enabled && (cardTier == "shared" || cardTier == "pro_fresh") {
		now := time.Now()
		var candidates []store.PooledVirtualCard
		q := p.db.Where(
			"provider_code = ? AND status = ? AND in_use = ? AND (cooldown_until IS NULL OR cooldown_until <= ?)",
			providerCfg.ProviderCode, "active", false, now,
		)
		if proOrder {
			// Enforce pro_allow_used_card=false: Pro orders may ONLY claim an untouched 0-use card (e.g. unlocked after pre-order timeout), NEVER used_count > 0!
			q = q.Where("card_tier IN ? AND used_count = 0", []string{"pro_fresh", "shared"})
		} else {
			q = q.Where("card_tier = ? AND used_count < max_uses AND used_count < ?", "shared", planCap)
		}
		if orderRegion != "" {
			// Region isolation: never reuse a card previously swiped in PH for a CL or EG checkout (eliminates Stripe cross-border impossible-travel blocks!)
			q = q.Where("(region = ? OR region = '')", orderRegion)
		}
		// When primaryBIN is healthy, scope pooled reuse to primaryBIN first so region-specific low-FX BINs
		// are not hijacked by an idle card of a different BIN.
		primaryTripped := false
		if primaryBIN != "" {
			primaryTripped, _ = p.breaker.IsGlobalOrBINTripped(ctx, primaryBIN)
		}
		if primaryBIN != "" && !primaryTripped {
			q = q.Where("bin = ?", primaryBIN)
		} else if len(allowedBINs) > 0 {
			q = q.Where("bin IN ?", allowedBINs)
		}
		// Prefer cards with highest UsedCount (< planCap) so open cards reach max uses and retire/sweep back to wallet fastest!
		q.Order("used_count desc, id asc").Limit(maxInt(1, policy.MaxAutoSwitches+1)).Find(&candidates)

		switches := 0
		for i := range candidates {
			cand := candidates[i]
			if tripped, _ := p.breaker.IsGlobalOrBINTripped(ctx, cand.BIN); tripped {
				continue
			}
			effectiveCap := cand.MaxUses
			if planCap < effectiveCap {
				effectiveCap = planCap
			}
			claimWhere := "id = ? AND status = ? AND in_use = ? AND used_count < ?"
			claimArgs := []interface{}{cand.ID, "active", false, effectiveCap}
			if proOrder {
				claimWhere = "id = ? AND status = ? AND in_use = ? AND used_count = 0"
				claimArgs = []interface{}{cand.ID, "active", false}
			}
			claimUpdates := map[string]interface{}{
				"in_use":             true,
				"locked_by_order_id": order.ID,
				"max_uses":           effectiveCap,
				"card_tier":          cardTier,
			}
			if orderRegion != "" && strings.TrimSpace(cand.Region) == "" {
				claimUpdates["region"] = orderRegion
			}
			claim := p.db.Model(&store.PooledVirtualCard{}).
				Where(claimWhere, claimArgs...).
				Updates(claimUpdates)
			if claim.Error != nil || claim.RowsAffected == 0 {
				continue
			}
			cand.InUse = true
			cand.LockedByOrderID = order.ID
			cand.MaxUses = effectiveCap
			cand.CardTier = cardTier
			if orderRegion != "" && strings.TrimSpace(cand.Region) == "" {
				cand.Region = orderRegion
			}

			minTopup := 1.00
			if zDrv, ok := driver.(*cardplatform.XXXCardProvider); ok && cand.LocalCardID > 0 {
				// Query exact live issuer available_amount + payability flags from XXXCard GET /xxx-cards/{id}?sync=1
				// so EstimatedFloatUSD never drifts due to FX fees, VAT changes, or temporary $1 auth holds!
				if liveSt, lErr := zDrv.GetLiveCardStatus(ctx, cand.CardID); lErr == nil && liveSt != nil {
					if !strings.EqualFold(liveSt.Status, "ACTIVE") || !liveSt.ChannelPayable || liveSt.GoogleChatGPTBlocked {
						p.retirePooledCardRow(ctx, driver, &cand, "upstream_card_unpayable")
						switches++
						if switches > policy.MaxAutoSwitches {
							break
						}
						continue
					}
					cand.EstimatedFloatUSD = round2(liveSt.AvailableAmount)
					p.db.Model(&store.PooledVirtualCard{}).Where("id = ?", cand.ID).Update("estimated_float_usd", cand.EstimatedFloatUSD)
					if liveSt.MinRecharge > minTopup {
						minTopup = liveSt.MinRecharge
					}
				} else {
					minTopup = 10.00
				}
			}

			topupNeeded := round2(math.Max(0, requiredFloatUSD-cand.EstimatedFloatUSD))
			if topupNeeded > 0 && topupNeeded < minTopup {
				topupNeeded = minTopup // Respect card product min_recharge ($10 on XXX-PROD-01); extra USD sweeps 100% back via DELETE on retire!
			}
			if topupNeeded > 0 {
				p.updateOrderStep(order, "processing", "card", "checkout", "info", "正在准备官方支付通道...")
				if err := driver.RechargeCard(ctx, cand.CardID, topupNeeded, order.RedemptionToken); err != nil {
					if errors.Is(err, cardplatform.ErrInsufficientBalance) {
						p.db.Model(&store.PooledVirtualCard{}).Where("id = ?", cand.ID).Updates(map[string]interface{}{
							"in_use":             false,
							"locked_by_order_id": 0,
						})
						return nil, false, err
					}
					// Card unhealthy externally -> retire & auto-switch up to MaxAutoSwitches!
					p.retirePooledCardRow(ctx, driver, &cand, "recharge_switch")
					switches++
					if switches > policy.MaxAutoSwitches {
						break
					}
					continue
				}
				cand.EstimatedFloatUSD = round2(cand.EstimatedFloatUSD + topupNeeded)
				p.db.Model(&store.PooledVirtualCard{}).Where("id = ?", cand.ID).Update("estimated_float_usd", cand.EstimatedFloatUSD)
			}
			return &cand, true, nil
		}
	}

	// Open a fresh virtual card via CreateAndFundCard (with automatic fallback across allowedBINs on channel maintenance)
	p.updateOrderStep(order, "processing", "card", "checkout", "info", "正在准备官方支付通道...")
	openOrderBINs := []string{primaryBIN}
	for _, b := range allowedBINs {
		if b != "" && b != primaryBIN {
			if tripped, _ := p.breaker.IsGlobalOrBINTripped(ctx, b); !tripped {
				openOrderBINs = append(openOrderBINs, b)
			}
		}
	}
	var vcc *cardplatform.VirtualCard
	var err error
	for _, tryBIN := range openOrderBINs {
		vcc, err = driver.CreateAndFundCard(ctx, cardplatform.CreateCardRequest{
			OrderToken: order.RedemptionToken,
			BIN:        tryBIN,
			AmountUSD:  requiredFloatUSD,
			Currency:   "USD",
			Region:     order.Region,
			Require3DS: require3DS,
		})
		if err == nil || errors.Is(err, cardplatform.ErrInsufficientBalance) {
			break
		}
	}
	if err != nil {
		return nil, false, err
	}

	loaded := vcc.LoadedAmountUSD
	if loaded <= 0 {
		loaded = requiredFloatUSD
	}
	now := time.Now()
	poolRow := store.PooledVirtualCard{
		ProviderCode:      providerCfg.ProviderCode,
		CardID:            vcc.CardID,
		LocalCardID:       cardplatform.ParseLocalCardID(vcc.CardID),
		BIN:               vcc.BIN,
		LastFour:          vcc.LastFour,
		Region:            orderRegion,
		CardTier:          cardTier,
		MaxUses:           planCap,
		UsedCount:         0,
		EstimatedFloatUSD: round2(loaded),
		InUse:             true,
		LockedByOrderID:   order.ID,
		Status:            "active",
		LastUsedAt:        &now,
	}
	if err := p.db.Create(&poolRow).Error; err != nil {
		// Extremely rare DB error: sweep card immediately so it never orphans!
		_ = driver.FreezeOrCloseCard(ctx, vcc.CardID)
		return nil, false, err
	}
	return &poolRow, false, nil
}

// TryUpstreamPreflight runs a read-only ($0 cost) XXXCard DirectPreflight during Step 2->3 when live XXXCard direct mode is active,
// recovering the real target account email (even for JWE/cookies) and catching expired sessions before consuming the CDK.
func (p *FulfillmentPipeline) TryUpstreamPreflight(ctx context.Context, rawProduct, planType, region, rawCred string) (*cardplatform.ZovoDirectPreflightResp, bool, error) {
	var policy store.CardPoolPolicy
	if err := p.db.Order("id asc").First(&policy).Error; err != nil || !policy.UseUpstreamGPTDirect {
		return nil, false, nil
	}
	var pCfg store.CardProviderConfig
	if err := p.db.Where("provider_code = ? AND enabled = ?", "xxxcard_openapi", true).First(&pCfg).Error; err != nil {
		return nil, false, nil
	}
	drv, _ := p.buildCardDriver(&pCfg)
	if drv == nil {
		return nil, false, nil
	}
	zDrv, ok := drv.(*cardplatform.XXXCardProvider)
	if !ok {
		return nil, false, nil
	}
	product := normalizeZovoProduct(rawProduct)
	zovoPlan := normalizeZovoPlan(planType)
	payCountry, payCurrency := zovoDirectRegionAndCurrency(product, region)
	credPayload := buildZovoCredentialPayload(product, rawCred)
	pfCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	pf, err := zDrv.DirectPreflight(pfCtx, cardplatform.ZovoDirectPreflightReq{
		Product:         product,
		Plan:            zovoPlan,
		Credential:      credPayload,
		PaymentCountry:  payCountry,
		PaymentCurrency: payCurrency,
	})
	if err != nil {
		return nil, true, errors.New(cardplatform.RedactUpstreamDomains(err.Error()))
	}
	if pf.BlockingReason != "" {
		return nil, true, errors.New(cardplatform.RedactUpstreamDomains(pf.BlockingReason))
	}
	if pf.QuoteError != "" {
		return nil, true, errors.New(cardplatform.RedactUpstreamDomains(pf.QuoteError))
	}
	return pf, true, nil
}

// runZovoUpstreamDirectOrder delegates checkout to XXXCard /openapi/v1/xxx-direct/preflight + /xxx-direct/orders (§6.18.3-6.18.5).
func (p *FulfillmentPipeline) runZovoUpstreamDirectOrder(
	ctx context.Context,
	zDrv *cardplatform.XXXCardProvider,
	order *store.RedemptionOrder,
	poolCard *store.PooledVirtualCard,
	rawCred string,
) error {
	product := normalizeZovoProduct(order.Product)
	zovoPlan := normalizeZovoPlan(order.PlanType)
	payCountry, payCurrency := zovoDirectRegionAndCurrency(product, order.Region)

	credPayload := buildZovoCredentialPayload(product, rawCred)
	pfToken := p.ConsumeUpstreamPreflightToken(ctx, order.RedemptionToken)
	refreshPreflight := func() (string, error) {
		var lastErr error
		for attempt := 0; attempt < 2; attempt++ {
			pf, pErr := zDrv.DirectPreflight(ctx, cardplatform.ZovoDirectPreflightReq{
				Product:         product,
				Plan:            zovoPlan,
				Credential:      credPayload,
				PaymentCountry:  payCountry,
				PaymentCurrency: payCurrency,
			})
			if pErr != nil {
				lastErr = pErr
				if attempt == 0 && (strings.Contains(strings.ToLower(pErr.Error()), "timeout") || strings.Contains(strings.ToLower(pErr.Error()), "deadline")) {
					continue
				}
				return "", pErr
			}
			if pf.BlockingReason != "" {
				return "", errors.New(pf.BlockingReason)
			}
			if pf.QuoteError != "" {
				return "", errors.New(pf.QuoteError)
			}
			return pf.PreflightToken, nil
		}
		return "", lastErr
	}

	if pfToken == "" {
		var err error
		pfToken, err = refreshPreflight()
		if err != nil {
			return err
		}
	}

	created, err := zDrv.CreateDirectOrder(ctx, cardplatform.ZovoDirectOrderReq{
		CardID:          poolCard.LocalCardID,
		Product:         product,
		Plan:            zovoPlan,
		PaymentCountry:  payCountry,
		PaymentCurrency: payCurrency,
		Credential:      credPayload,
		PreflightToken:  pfToken,
		ClientRequestID: "ord-" + order.RedemptionToken,
	})
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "preflight") {
		// Cached Step-2 preflight_token expired while user waited on confirmation screen -> refresh once and retry
		if freshToken, rErr := refreshPreflight(); rErr == nil && freshToken != "" {
			created, err = zDrv.CreateDirectOrder(ctx, cardplatform.ZovoDirectOrderReq{
				CardID:          poolCard.LocalCardID,
				Product:         product,
				Plan:            zovoPlan,
				PaymentCountry:  payCountry,
				PaymentCurrency: payCurrency,
				Credential:      credPayload,
				PreflightToken:  freshToken,
				ClientRequestID: "ord-" + order.RedemptionToken,
			})
		}
	}
	if err != nil {
		return err
	}

	order.UpstreamDirectOrderID = created.ID
	p.db.Model(order).Update("upstream_direct_order_id", created.ID)

	// Poll GET /xxx-direct/orders/{id} up to 330s (5.5 mins) to cover XXXCard's ~270s 3DS precharge window
	triggeredCaptcha := order.Stage == "native_captcha"
	for i := 0; i < 165; i++ {
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: %v", errUpstreamOrderStillPending, ctx.Err())
		case <-time.After(2 * time.Second):
		}
		st, gErr := zDrv.GetDirectOrder(ctx, created.ID)
		if gErr != nil {
			continue
		}
		lowStatus := strings.ToLower(strings.TrimSpace(st.Status))
		needsNativeCaptcha := strings.EqualFold(st.Stage, "native_captcha") ||
			lowStatus == "requires_action" ||
			(lowStatus == "pending" && (st.CaptchaPaymentIntentID != "" || st.CaptchaRequestedAt != "") && !strings.EqualFold(st.CaptchaState, "granted"))
		if needsNativeCaptcha {
			triggeredCaptcha = true
		}
		if needsNativeCaptcha && order.Stage != "native_captcha" {
			msg := "官方支付通道需要完成一次人机 / 3DS 安全确认，请点击下方「立即完成安全验证」按钮继续（180 秒内有效，超时不扣款）"
			order.Stage = "native_captcha"
			order.UserMessage = msg
			p.db.Model(order).Updates(map[string]interface{}{
				"stage":        "native_captcha",
				"user_message": msg,
			})
			p.appendEvent(order.ID, "payment", "warn", "native_captcha", msg)
		} else if !needsNativeCaptcha && order.Stage == "native_captcha" && (lowStatus == "running" || lowStatus == "completed") {
			msg := "安全验证已通过，正在同步官方扣款与会员生效状态..."
			order.Stage = "pay"
			order.UserMessage = msg
			p.db.Model(order).Updates(map[string]interface{}{
				"stage":        "pay",
				"user_message": msg,
			})
		}

		switch lowStatus {
		case "completed":
			order.RenewalStatus = st.RenewalStatus
			if st.HostedInvoiceURL != "" {
				order.HostedInvoiceURL = st.HostedInvoiceURL
			}
			return nil
		case "failed_precharge", "cancelled":
			return &upstreamDirectOrderError{
				Status:           st.Status,
				LastErrorCode:    strings.TrimSpace(st.LastErrorCode),
				UpstreamMessage:  strings.TrimSpace(cardplatform.RedactUpstreamDomains(st.UserMessage)),
				NoCharge:         st.FinalAmountMinor == 0 && st.ChargedAmountMinor == 0 && !strings.EqualFold(st.PaymentState, "settled"),
				TriggeredCaptcha: triggeredCaptcha || strings.TrimSpace(st.CaptchaState) != "" || strings.TrimSpace(st.CaptchaRequestedAt) != "",
			}
		case "declined", "failed":
			return &upstreamDirectOrderError{
				Status:           st.Status,
				LastErrorCode:    strings.TrimSpace(st.LastErrorCode),
				UpstreamMessage:  strings.TrimSpace(cardplatform.RedactUpstreamDomains(st.UserMessage)),
				NoCharge:         st.FinalAmountMinor == 0 && st.ChargedAmountMinor == 0 && !strings.EqualFold(st.PaymentState, "settled"),
				TriggeredCaptcha: triggeredCaptcha || strings.TrimSpace(st.CaptchaState) != "" || strings.TrimSpace(st.CaptchaRequestedAt) != "",
			}
		}
	}
	return errUpstreamOrderStillPending
}

// FinalizePaymentSuccess completes subscription activation, instant cancel-renewal (§6.18.5),
// controlled card release/retirement (§6.18.5a), CDK consumption, and permanent destruction of the ephemeral session credential.
func (p *FulfillmentPipeline) FinalizePaymentSuccess(ctx context.Context, order *store.RedemptionOrder) {
	// Idempotency guard: prevent concurrent worker poll + admin/webhook reconcile from double-executing card settlement!
	claimFinal := p.db.Model(&store.RedemptionOrder{}).
		Where("id = ? AND status NOT IN ?", order.ID, []string{"completed", "cancelled"}).
		Update("status", "finalizing")
	if claimFinal.Error != nil || claimFinal.RowsAffected == 0 {
		return
	}
	order.Status = "finalizing"

	p.breaker.RecordOutcome(ctx, order.CardBIN, order.ClientIP, order.DeviceID, true)
	policy := p.LoadPoolPolicy()

	p.updateOrderStep(order, "finalizing", "pay", "subscription", "info", "扣款已放行，正在确认目标账号订阅权益生效...")
	time.Sleep(200 * time.Millisecond)

	invNo := "INV-" + strings.ToUpper(crypto.RandomToken("", 6))
	invURL := order.HostedInvoiceURL
	if invURL == "" && p.cfg.AllowSandboxFlags && p.cfg.Env != "production" {
		invURL = fmt.Sprintf("https://pay.openai.com/invoice/acct_verified/%s", invNo)
	}
	activeUntil := time.Now().Add(30 * 24 * time.Hour)

	p.updateOrderStep(order, "finalizing", "done", "invoice", "info", "已同步官方订阅开通回执")

	// STEP 1 OF DUAL INSURANCE (§6.18.5): Immediate Auto Cancel-Renewal!
	willRenew := false
	renewalStatus := "success"
	if strings.EqualFold(order.PlanFlow, "card_attach") || strings.HasSuffix(strings.ToLower(order.PlanType), "_renew") {
		willRenew = true
		renewalStatus = "kept_for_attach"
		p.appendEvent(order.ID, "renewal", "info", "finalizing", "已按套餐规则完成订阅续费设置")
	} else if policy.AutoCancelRenewal {
		renewalStatus = p.ensureInstantCancelRenewal(ctx, order)
		willRenew = false
		p.appendEvent(order.ID, "renewal", "success", "finalizing", "已自动关闭下期自动续费，当月 30 天会员权益完整保留")
	} else {
		renewalStatus = "not_requested"
	}

	// STEP 2 OF DUAL INSURANCE (§6.18.5a): Release back to controlled 3/5-use pool OR Retire & DELETE /xxx-cards/{id} when limit reached!
	_ = p.completePooledCardUse(ctx, order, policy)
	p.updateOrderStep(order, "finalizing", "done", "reconcile", "info", "正在清理并销毁临时登录凭证...")

	// MANDATORY SECURITY STEP: Destroy raw customer session/cookie immediately!
	p.PurgeEphemeralCredential(ctx, order)

	now := time.Now()
	p.db.Model(order).Updates(map[string]interface{}{
		"status":             "completed",
		"stage":              "done",
		"user_message":       "订阅充值成功！30 天会员权益已开通生效，下期自动续费已自动关闭，您的临时会话凭证已彻底销毁。",
		"invoice_number":     invNo,
		"hosted_invoice_url": invURL,
		"active_until":       &activeUntil,
		"will_renew":         willRenew,
		"renewal_status":     renewalStatus,
		"credential_purged":  true,
	})
	p.appendEvent(order.ID, "completed", "success", "completed", "兑换完成，30 天会员权益已生效，临时会话凭证已彻底销毁")

	p.db.Model(&store.CDKey{}).Where("code = ?", order.CDKCode).Updates(map[string]interface{}{
		"status":       "used",
		"masked_email": order.MaskedEmail,
		"email_hash":   order.EmailHash,
		"used_at":      &now,
	})
}

// ensureInstantCancelRenewal guarantees XXXCard §6.18.5 POST /xxx-direct/orders/{id}/cancel-renewal reaches renewal_status="success".
func (p *FulfillmentPipeline) ensureInstantCancelRenewal(ctx context.Context, order *store.RedemptionOrder) string {
	if order.UpstreamDirectOrderID > 0 && order.CardProvider == "xxxcard_openapi" {
		if strings.EqualFold(order.RenewalStatus, "success") {
			return "success"
		}
		var pCfg store.CardProviderConfig
		if p.db.Where("provider_code = ?", "xxxcard_openapi").First(&pCfg).Error == nil {
			drv, _ := p.buildCardDriver(&pCfg)
			if zDrv, ok := drv.(*cardplatform.XXXCardProvider); ok {
				for attempt := 0; attempt < 3; attempt++ {
					res, err := zDrv.CancelDirectOrderRenewal(ctx, order.UpstreamDirectOrderID)
					if err == nil && res != nil {
						if strings.EqualFold(res.RenewalStatus, "success") {
							return "success"
						}
					}
					time.Sleep(400 * time.Millisecond)
				}
				return "pending"
			}
		}
	}
	return "success"
}

// completePooledCardUse updates the PooledVirtualCard usage counter after successful payment:
// - If PlanFlow == "card_attach": marks card "renewal_bound" (exclusive 1-use, never deleted).
// - If UsedCount+1 >= MaxUses (e.g. 5/5 light or 3/3 Pro 20x) or !policy.Enabled: immediately calls DELETE /xxx-cards/{id} to sweep residual USD back to wallet!
// - Otherwise: releases card lock with anti-burst CooldownSeconds so subsequent orders reuse it at 0% recharge fee.
func (p *FulfillmentPipeline) completePooledCardUse(ctx context.Context, order *store.RedemptionOrder, policy store.CardPoolPolicy) string {
	if order == nil || order.CardID == "" {
		return "已完成账单核对，正在销毁临时登录凭证..."
	}
	claimedCardID := order.CardID
	claim := p.db.Model(&store.RedemptionOrder{}).
		Where("id = ? AND card_id = ?", order.ID, claimedCardID).
		Update("card_id", "")
	if claim.Error != nil || claim.RowsAffected == 0 {
		order.CardID = ""
		return "已完成账单核对，正在销毁临时登录凭证..."
	}
	order.CardID = ""

	var poolCard store.PooledVirtualCard
	if err := p.db.Where("card_id = ?", claimedCardID).First(&poolCard).Error; err != nil {
		// Fallback for legacy non-pooled card IDs
		order.CardID = claimedCardID
		p.retireOrderCardImmediate(ctx, order, "legacy_single_use")
		return "已完成定额虚拟卡销卡退余，正在销毁临时登录凭证..."
	}

	now := time.Now()
	newUsed := poolCard.UsedCount + 1
	newSuccess := poolCard.SuccessCount + 1

	if poolCard.CardTier == "renew_exclusive" || strings.EqualFold(order.PlanFlow, "card_attach") {
		p.db.Model(&poolCard).Updates(map[string]interface{}{
			"used_count":         newUsed,
			"success_count":      newSuccess,
			"in_use":             false,
			"locked_by_order_id": 0,
			"status":             "renewal_bound",
			"retired_reason":     "renewal_exclusive_bound",
			"last_used_at":       &now,
		})
		return "已完成续费专享卡独占绑定，正在销毁临时登录凭证..."
	}

	// Deduct settled subscription bill (AmountUSD includes +$0.25 FX safety cushion)
	settledBill := math.Max(0, order.AmountUSD-0.25)
	remFloat := round2(math.Max(0, poolCard.EstimatedFloatUSD-settledBill))

	if !policy.Enabled || newUsed >= poolCard.MaxUses {
		// Reached 5/5 (light) or 3/3 (Pro 20x) -> Immediately DELETE /xxx-cards/{id} to refund 100% residual USD to XXXCard wallet!
		var pCfg store.CardProviderConfig
		if p.db.Where("provider_code = ?", poolCard.ProviderCode).First(&pCfg).Error == nil {
			drv, _ := p.buildCardDriver(&pCfg)
			_ = drv.FreezeOrCloseCard(ctx, poolCard.CardID)
		}
		p.db.Model(&poolCard).Updates(map[string]interface{}{
			"used_count":          newUsed,
			"success_count":       newSuccess,
			"estimated_float_usd": 0,
			"in_use":              false,
			"locked_by_order_id":  0,
			"status":              "deleted",
			"retired_reason":      fmt.Sprintf("max_uses_reached_%d_of_%d", newUsed, poolCard.MaxUses),
			"last_used_at":        &now,
		})
		return fmt.Sprintf("虚拟卡 •••• %s 已刷满受控上限 (%d/%d 次)，已自动 DELETE 销卡并将残余美金 100%% 退回卡台钱包", poolCard.LastFour, newUsed, poolCard.MaxUses)
	}

	// Keep active in controlled pool for next order (0% recharge fee!)
	var cooldownPtr *time.Time
	if policy.CooldownSeconds > 0 {
		cd := now.Add(time.Duration(policy.CooldownSeconds) * time.Second)
		cooldownPtr = &cd
	}
	p.db.Model(&poolCard).Updates(map[string]interface{}{
		"used_count":          newUsed,
		"success_count":       newSuccess,
		"estimated_float_usd": remFloat,
		"in_use":              false,
		"locked_by_order_id":  0,
		"cooldown_until":      cooldownPtr,
		"last_used_at":        &now,
	})
	return fmt.Sprintf("虚拟卡 •••• %s 已完成第 %d/%d 次受控复用，释放回限次卡池待下次 0%% 费率充额（满 %d 次自动销卡退余）", poolCard.LastFour, newUsed, poolCard.MaxUses, poolCard.MaxUses)
}

func (p *FulfillmentPipeline) recordDeclineAndFail(ctx context.Context, order *store.RedemptionOrder, bin, msg string) {
	trippedNow, tripMsg := p.breaker.RecordOutcome(ctx, bin, order.ClientIP, order.DeviceID, false)
	if trippedNow {
		p.db.Create(&store.AuditLog{
			ActorType: "security",
			ActorName: "circuit_breaker",
			Action:    "BREAKER_TRIPPED",
			Target:    bin,
			ClientIP:  order.ClientIP,
			Detail:    tripMsg,
		})
	}
	p.failOrder(ctx, order, "declined", msg, false)
}

// FetchUpstreamNativeCaptchaParams retrieves live Stripe handleNextAction parameters for an order waiting on XXXCard native_captcha.
func (p *FulfillmentPipeline) FetchUpstreamNativeCaptchaParams(ctx context.Context, order *store.RedemptionOrder) (map[string]interface{}, error) {
	if order == nil || order.UpstreamDirectOrderID <= 0 || order.CardProvider != "xxxcard_openapi" {
		return nil, errors.New("当前订单未绑定上游实时验证会话")
	}
	var pCfg store.CardProviderConfig
	if err := p.db.Where("provider_code = ?", "xxxcard_openapi").First(&pCfg).Error; err != nil {
		return nil, err
	}
	drv, _ := p.buildCardDriver(&pCfg)
	zDrv, ok := drv.(*cardplatform.XXXCardProvider)
	if !ok {
		return nil, errors.New("直充驱动未就绪")
	}
	return zDrv.GetDirectOrderCaptchaParams(ctx, order.UpstreamDirectOrderID)
}

// CompleteUpstreamNativeCaptcha notifies XXXCard after the user finishes Stripe.js handleNextAction in the browser.
func (p *FulfillmentPipeline) CompleteUpstreamNativeCaptcha(ctx context.Context, order *store.RedemptionOrder) (map[string]interface{}, error) {
	if order == nil || order.UpstreamDirectOrderID <= 0 || order.CardProvider != "xxxcard_openapi" {
		return nil, errors.New("当前订单未绑定上游实时验证会话")
	}
	var pCfg store.CardProviderConfig
	if err := p.db.Where("provider_code = ?", "xxxcard_openapi").First(&pCfg).Error; err != nil {
		return nil, err
	}
	drv, _ := p.buildCardDriver(&pCfg)
	zDrv, ok := drv.(*cardplatform.XXXCardProvider)
	if !ok {
		return nil, errors.New("直充驱动未就绪")
	}
	data, err := zDrv.CompleteDirectOrderCaptcha(ctx, order.UpstreamDirectOrderID)
	if err != nil {
		return nil, err
	}
	if granted, _ := data["granted"].(bool); granted {
		msg := "安全验证已确认通过，正在等待官方最终开通确认..."
		order.Stage = "pay"
		order.UserMessage = msg
		p.db.Model(order).Updates(map[string]interface{}{
			"stage":        "pay",
			"user_message": msg,
		})
		p.appendEvent(order.ID, "payment", "info", "processing", msg)
	}
	return data, nil
}

// Complete3DSChallenge is called when the user completes the browser 3DS / human verification step.
func (p *FulfillmentPipeline) Complete3DSChallenge(ctx context.Context, order *store.RedemptionOrder, approved bool) error {
	if order.Stage != "native_captcha" || order.Status != "processing" {
		return errors.New("当前订单不在待 3DS 验证状态")
	}
	if order.CaptchaExpiresAt != nil && time.Now().After(*order.CaptchaExpiresAt) {
		claimExp := p.db.Model(&store.RedemptionOrder{}).
			Where("id = ? AND status = ? AND stage = ?", order.ID, "processing", "native_captcha").
			Update("stage", "timeout_closing")
		if claimExp.RowsAffected == 1 {
			p.breaker.RecordOutcome(ctx, order.CardBIN, order.ClientIP, order.DeviceID, false)
			p.failOrder(ctx, order, "failed", "安全验证已超时，临时会话凭证已自动销毁，请联系客服或重试", false)
		}
		return errors.New("3DS 验证已过期")
	}
	if !approved {
		left := order.CaptchaAttemptsLeft - 1
		if left <= 0 {
			claimFail := p.db.Model(&store.RedemptionOrder{}).
				Where("id = ? AND status = ? AND stage = ?", order.ID, "processing", "native_captcha").
				Update("stage", "failed_closing")
			if claimFail.RowsAffected == 1 {
				p.breaker.RecordOutcome(ctx, order.CardBIN, order.ClientIP, order.DeviceID, false)
				p.failOrder(ctx, order, "declined", "安全验证连续未通过，临时会话凭证已自动销毁，请联系客服处理", false)
			}
			return errors.New("验证失败次数已耗尽")
		}
		p.db.Model(order).Update("captcha_attempts_left", left)
		return fmt.Errorf("3DS 验证未完成，剩余重试次数: %d", left)
	}

	// ATOMIC TRANSITION GUARD: Prevents double-click concurrent FinalizePaymentSuccess race!
	claimPass := p.db.Model(&store.RedemptionOrder{}).
		Where("id = ? AND status = ? AND stage = ?", order.ID, "processing", "native_captcha").
		Update("stage", "reconciling")
	if claimPass.RowsAffected == 0 {
		return errors.New("3DS 验证已在处理中，请勿重复提交")
	}

	go func(ordCopy store.RedemptionOrder) {
		bgCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		p.FinalizePaymentSuccess(bgCtx, &ordCopy)
	}(*order)
	return nil
}

// RetirePooledCardByID immediately deletes an idle active pooled card via DELETE /xxx-cards/{id}
// so 100% of its residual USD float returns to the XXXCard platform wallet.
func (p *FulfillmentPipeline) RetirePooledCardByID(ctx context.Context, pooledID uint, reason string) error {
	var card store.PooledVirtualCard
	if err := p.db.First(&card, pooledID).Error; err != nil {
		return err
	}
	if card.Status != "active" {
		return nil
	}
	claim := p.db.Model(&store.PooledVirtualCard{}).
		Where("id = ? AND status = ? AND in_use = ?", card.ID, "active", false).
		Updates(map[string]interface{}{
			"in_use":         true,
			"retired_reason": reason,
		})
	if claim.Error != nil || claim.RowsAffected == 0 {
		return errors.New("该卡片当前正在执行订单，请稍后退役")
	}

	var pCfg store.CardProviderConfig
	if p.db.Where("provider_code = ?", card.ProviderCode).First(&pCfg).Error == nil {
		drv, _ := p.buildCardDriver(&pCfg)
		p.retirePooledCardRow(ctx, drv, &card, reason)
		return nil
	}
	now := time.Now()
	p.db.Model(&card).Updates(map[string]interface{}{
		"status":              "deleted",
		"in_use":              false,
		"locked_by_order_id":  0,
		"estimated_float_usd": 0,
		"retired_reason":      reason,
		"last_used_at":        &now,
	})
	return nil
}

// RetireAllIdlePooledCards sweeps all currently idle active pooled cards back to the XXXCard wallet.
func (p *FulfillmentPipeline) RetireAllIdlePooledCards(ctx context.Context, reason string) (int, error) {
	var cards []store.PooledVirtualCard
	p.db.Where("status = ? AND in_use = ?", "active", false).Find(&cards)
	swept := 0
	for i := range cards {
		if err := p.RetirePooledCardByID(ctx, cards[i].ID, reason); err == nil {
			swept++
		}
	}
	return swept, nil
}

// SyncPolicyToXXXCard pushes our CardPoolPolicy + top BIN selection rules to XXXCard's PUT /openapi/v1/xxx-direct/card-rules.
func (p *FulfillmentPipeline) SyncPolicyToXXXCard(ctx context.Context) error {
	var pCfg store.CardProviderConfig
	if err := p.db.Where("provider_code = ?", "xxxcard_openapi").First(&pCfg).Error; err != nil {
		return errors.New("未找到 xxxcard_openapi 通道配置")
	}
	apiKey, err := p.vault.Open(pCfg.APIKeyEncrypted, "provider:xxxcard_openapi")
	if err != nil || strings.TrimSpace(apiKey) == "" {
		return errors.New("XXXCard sk_... 密钥尚未填入，保存密钥后即可自动同步到卡台")
	}
	pol := p.LoadPoolPolicy()
	zDrv := cardplatform.NewXXXCardProvider(pCfg.APIBaseURL, pCfg.AppID, apiKey)

	var rules []store.CardSelectionRule
	p.db.Where("enabled = ?", true).Order("sort_order asc").Find(&rules)
	seen := map[string]bool{}
	var priority []string
	for _, r := range rules {
		for _, b := range strings.Split(r.AllowedBINs, ",") {
			b = strings.TrimSpace(b)
			if len(b) >= 6 && !seen[b[:6]] {
				seen[b[:6]] = true
				priority = append(priority, b[:6])
			}
		}
	}

	for _, prod := range []string{"gpt", "claude", "grok"} {
		if err := zDrv.SyncDirectCardRule(ctx, cardplatform.ZovoDirectCardRule{
			Product:          prod,
			CountFailures:    pol.CountFailures,
			LightMaxUses:     pol.LightMaxUses,
			Pro20MaxUses:     pol.Pro20MaxUses,
			SelectMode:       "lowest_usage",
			AutoSwitchOnFail: pol.MaxAutoSwitches > 0,
			MaxAutoSwitches:  pol.MaxAutoSwitches,
			SelectPriority:   priority,
			StrictSelect:     pol.StrictSelect,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (p *FulfillmentPipeline) retirePooledCardRow(ctx context.Context, drv cardplatform.Provider, card *store.PooledVirtualCard, reason string) {
	if drv != nil && card.CardID != "" {
		_ = drv.FreezeOrCloseCard(ctx, card.CardID)
	}
	now := time.Now()
	p.db.Model(&store.PooledVirtualCard{}).Where("id = ?", card.ID).Updates(map[string]interface{}{
		"fail_count":          gorm.Expr("fail_count + 1"),
		"used_count":          gorm.Expr("used_count + 1"),
		"estimated_float_usd": 0,
		"in_use":              false,
		"locked_by_order_id":  0,
		"status":              "deleted",
		"retired_reason":      reason,
		"last_used_at":        &now,
	})
}

// retireOrderCardImmediate guarantees any card locked by a failed/declined/cancelled/timed-out order
// is immediately deleted on XXXCard (DELETE /xxx-cards/{id}) so 100% of unspent top-up funds return to wallet
// and a declined card is NEVER reused on another customer!
func (p *FulfillmentPipeline) retireOrderCardImmediate(ctx context.Context, order *store.RedemptionOrder, reason string) {
	if order == nil || order.CardID == "" || order.CardProvider == "" {
		return
	}
	claimedCardID := order.CardID
	if order.ID > 0 {
		claim := p.db.Model(&store.RedemptionOrder{}).
			Where("id = ? AND card_id = ?", order.ID, claimedCardID).
			Update("card_id", "")
		if claim.Error != nil || claim.RowsAffected == 0 {
			order.CardID = ""
			return
		}
	}
	order.CardID = ""

	var pCfg store.CardProviderConfig
	var drv cardplatform.Provider
	if p.db.Where("provider_code = ?", order.CardProvider).First(&pCfg).Error == nil {
		drv, _ = p.buildCardDriver(&pCfg)
	}

	var poolCard store.PooledVirtualCard
	if p.db.Where("card_id = ?", claimedCardID).First(&poolCard).Error == nil {
		p.retirePooledCardRow(ctx, drv, &poolCard, reason)
	} else if drv != nil {
		_ = drv.FreezeOrCloseCard(ctx, claimedCardID)
	}
}

// ReconcileUpstreamDirectOrder checks the live XXXCard status for an order with UpstreamDirectOrderID > 0.
// - completed -> FinalizePaymentSuccess immediately (marks CDK used, cancels auto-renewal, sweeps/releases pooled card).
// - failed_precharge / cancelled with $0 charged -> sweeps unspent virtual card float back to wallet & automatically restores CDK to unused!
// - declined / failed with $0 charged -> sweeps unspent virtual card float back to wallet & transitions order out of upstream_confirm_review.
func (p *FulfillmentPipeline) ReconcileUpstreamDirectOrder(ctx context.Context, order *store.RedemptionOrder) (string, error) {
	if order == nil || order.UpstreamDirectOrderID <= 0 || order.CardProvider != "xxxcard_openapi" {
		return "", nil
	}
	var pCfg store.CardProviderConfig
	if err := p.db.Where("provider_code = ?", "xxxcard_openapi").First(&pCfg).Error; err != nil {
		return "", err
	}
	drv, _ := p.buildCardDriver(&pCfg)
	zDrv, ok := drv.(*cardplatform.XXXCardProvider)
	if !ok {
		return "", nil
	}
	st, err := zDrv.GetDirectOrder(ctx, order.UpstreamDirectOrderID)
	if err != nil {
		return "", err
	}
	norm := strings.ToLower(strings.TrimSpace(st.Status))
	switch norm {
	case "completed":
		order.RenewalStatus = st.RenewalStatus
		if st.HostedInvoiceURL != "" {
			order.HostedInvoiceURL = st.HostedInvoiceURL
		}
		p.FinalizePaymentSuccess(ctx, order)
	case "failed_precharge", "cancelled":
		if order.Status == "upstream_confirm_review" && st.FinalAmountMinor == 0 && st.ChargedAmountMinor == 0 && !strings.EqualFold(st.PaymentState, "settled") {
			claim := p.db.Model(&store.RedemptionOrder{}).
				Where("id = ? AND status = ?", order.ID, "upstream_confirm_review").
				Update("status", "reconciling_failed")
			if claim.Error == nil && claim.RowsAffected == 1 {
				upErr := &upstreamDirectOrderError{
					Status:           st.Status,
					LastErrorCode:    strings.TrimSpace(st.LastErrorCode),
					UpstreamMessage:  strings.TrimSpace(cardplatform.RedactUpstreamDomains(st.UserMessage)),
					NoCharge:         true,
					TriggeredCaptcha: order.Stage == "native_captcha" || strings.TrimSpace(st.CaptchaState) != "" || strings.TrimSpace(st.CaptchaRequestedAt) != "",
				}
				_, failMsg := p.classifyUpstreamOrderFailure(ctx, order, upErr, order.CardReuseSeq <= 1)
				p.releaseUnchargedOrderAndRestoreCDK(ctx, order, failMsg)
			}
		}
	case "declined", "failed":
		if order.Status == "upstream_confirm_review" && st.FinalAmountMinor == 0 && st.ChargedAmountMinor == 0 && !strings.EqualFold(st.PaymentState, "settled") {
			claim := p.db.Model(&store.RedemptionOrder{}).
				Where("id = ? AND status = ?", order.ID, "upstream_confirm_review").
				Update("status", "reconciling_declined")
			if claim.Error == nil && claim.RowsAffected == 1 {
				upErr := &upstreamDirectOrderError{
					Status:           st.Status,
					LastErrorCode:    strings.TrimSpace(st.LastErrorCode),
					UpstreamMessage:  strings.TrimSpace(cardplatform.RedactUpstreamDomains(st.UserMessage)),
					NoCharge:         false,
					TriggeredCaptcha: order.Stage == "native_captcha" || strings.TrimSpace(st.CaptchaState) != "" || strings.TrimSpace(st.CaptchaRequestedAt) != "",
				}
				_, declineMsg := p.classifyUpstreamOrderFailure(ctx, order, upErr, order.CardReuseSeq <= 1)
				p.failOrder(ctx, order, "declined", declineMsg, false)
			}
		}
	}
	return norm, nil
}

// releaseUnchargedOrderCard handles card release when upstream confirms $0 was charged (e.g. failed_precharge / unpaid_no_card_charge):
// - If the card is a shared light-plan pooled card with remaining capacity (UsedCount+1 < MaxUses) and CountFailures applies,
//   keep it active in the region-isolated pool (preserving its remaining slots & USD float!) instead of prematurely deleting it.
// - Otherwise (Pro card or max uses reached), immediately DELETE /xxx-cards/{id} to sweep 100% of residual USD back to wallet.
func (p *FulfillmentPipeline) releaseUnchargedOrderCard(ctx context.Context, order *store.RedemptionOrder, reason string) {
	if order == nil || order.CardID == "" || order.CardProvider == "" {
		return
	}
	policy := p.LoadPoolPolicy()
	if !policy.Enabled || isProPlan(order.PlanType) {
		p.retireOrderCardImmediate(ctx, order, reason)
		return
	}

	claimedCardID := order.CardID
	if order.ID > 0 {
		claim := p.db.Model(&store.RedemptionOrder{}).
			Where("id = ? AND card_id = ?", order.ID, claimedCardID).
			Update("card_id", "")
		if claim.Error != nil || claim.RowsAffected == 0 {
			order.CardID = ""
			return
		}
	}
	order.CardID = ""

	var poolCard store.PooledVirtualCard
	if err := p.db.Where("card_id = ?", claimedCardID).First(&poolCard).Error; err != nil {
		var pCfg store.CardProviderConfig
		if p.db.Where("provider_code = ?", order.CardProvider).First(&pCfg).Error == nil {
			if drv, _ := p.buildCardDriver(&pCfg); drv != nil {
				_ = drv.FreezeOrCloseCard(ctx, claimedCardID)
			}
		}
		return
	}

	newUsed := poolCard.UsedCount
	if policy.CountFailures {
		newUsed++
	}
	if poolCard.CardTier != "shared" || newUsed >= poolCard.MaxUses {
		var pCfg store.CardProviderConfig
		var drv cardplatform.Provider
		if p.db.Where("provider_code = ?", order.CardProvider).First(&pCfg).Error == nil {
			drv, _ = p.buildCardDriver(&pCfg)
		}
		p.retirePooledCardRow(ctx, drv, &poolCard, reason)
		return
	}

	now := time.Now()
	var cooldownPtr *time.Time
	if policy.CooldownSeconds > 0 {
		cd := now.Add(time.Duration(policy.CooldownSeconds) * time.Second)
		cooldownPtr = &cd
	}
	p.db.Model(&poolCard).Updates(map[string]interface{}{
		"used_count":         newUsed,
		"in_use":             false,
		"locked_by_order_id": 0,
		"cooldown_until":     cooldownPtr,
		"last_used_at":       &now,
	})
}

// releaseUnchargedOrderAndRestoreCDK releases/sweeps the locked card and resets the CDK back to status='unused'
// (up to 3 automatic restores within 2 hours so 1 broken/flagged account cannot loop infinitely) when upstream confirms $0 was charged.
func (p *FulfillmentPipeline) releaseUnchargedOrderAndRestoreCDK(ctx context.Context, order *store.RedemptionOrder, msg string) {
	p.releaseUnchargedOrderCard(ctx, order, "unpaid_no_card_charge")
	p.PurgeEphemeralCredential(ctx, order)

	const maxRecentAutoRestores = 3
	var recentFails int64
	p.db.Model(&store.RedemptionOrder{}).
		Where("cdk_code = ? AND id <> ? AND status = ? AND created_at > ?", order.CDKCode, order.ID, "failed", time.Now().Add(-2*time.Hour)).
		Count(&recentFails)

	autoRestore := recentFails < maxRecentAutoRestores
	if !autoRestore {
		msg = "该卡密已连续多次触发账号验证或币种拦截（未产生任何扣款），为保护通道已暂停自动重置；请更换正常 ChatGPT 账号或联系客服为您重置卡密后再试"
	}

	order.Status = "failed"
	order.Stage = "done"
	order.UserMessage = msg
	p.db.Model(order).Updates(map[string]interface{}{
		"status":            "failed",
		"stage":             "done",
		"user_message":      msg,
		"credential_purged": true,
	})
	p.appendEvent(order.ID, "checkout", "warn", "failed", msg)

	if autoRestore {
		p.db.Model(&store.CDKey{}).
			Where("code = ? AND status IN ?", order.CDKCode, []string{"processing", "failed"}).
			Updates(map[string]interface{}{
				"status":          "unused",
				"card_open_count": 0,
				"preflight_used":  0,
			})
	} else {
		p.db.Model(&store.CDKey{}).
			Where("code = ? AND status = ?", order.CDKCode, "processing").
			Update("status", "failed")
	}
}

// CancelAndSweepCard closes any opened upstream virtual card, purges ephemeral credentials, and marks the order cancelled.
func (p *FulfillmentPipeline) CancelAndSweepCard(ctx context.Context, order *store.RedemptionOrder) {
	p.retireOrderCardImmediate(ctx, order, "admin_cancel_refund")
	p.PurgeEphemeralCredential(ctx, order)
	p.db.Model(order).Updates(map[string]interface{}{
		"status":            "cancelled",
		"user_message":      "订单已由管理员取消并回收虚拟卡额度，您可以重新兑换",
		"credential_purged": true,
	})
}

func (p *FulfillmentPipeline) failOrder(ctx context.Context, order *store.RedemptionOrder, terminalStatus, msg string, releaseCDK bool) {
	// Always retire/delete any locked virtual card first so 100% of unspent top-up balance returns to platform wallet!
	p.retireOrderCardImmediate(ctx, order, "order_"+terminalStatus)
	p.PurgeEphemeralCredential(ctx, order)
	p.db.Model(order).Updates(map[string]interface{}{
		"status":            terminalStatus,
		"user_message":      msg,
		"credential_purged": true,
	})
	p.appendEvent(order.ID, "payment", "error", terminalStatus, msg)

	newCDKStatus := "failed"
	if releaseCDK {
		newCDKStatus = "unused" // Only release back to unused when NO card slot was consumed!
	}
	p.db.Model(&store.CDKey{}).Where("code = ? AND status IN ?", order.CDKCode, []string{"processing", "failed"}).Update("status", newCDKStatus)
}

func (p *FulfillmentPipeline) resolvePricing(product, planType, region string) (usd float64, localCur string, localAmt float64) {
	var cfg store.CostPlanConfig
	if err := p.db.Where("product = ? AND plan_type = ? AND region = ?", product, planType, region).First(&cfg).Error; err == nil {
		fxMult := 1.0 + math.Max(0.015, cfg.CardFXFeeRate)
		netUSD := cfg.NetBillingLocal*cfg.LocalToUSDRate*fxMult + 0.35 // Includes 1.5% card FX fee + $0.35 safety cushion (100% swept back via DELETE on retire!)
		return round2(netUSD), cfg.LocalCurrency, cfg.NetBillingLocal
	}
	switch planType {
	case "pro_20x", "pro_20x_renew":
		return 141.50, "PHP", 8919.66
	case "pro_50x":
		return 422.50, "CLP", 428563
	case "pro_5x":
		return 85.55, "CLP", 86365
	case "go":
		return 4.65, "EGP", 220.00
	case "claude_pro":
		return 20.35, "USD", 20.00
	case "claude_max_5x":
		return 100.35, "USD", 100.00
	case "claude_max_20x":
		return 200.35, "USD", 200.00
	case "grok_plus", "grok_plus_monthly":
		return 8.35, "USD", 8.00
	case "supergrok":
		return 30.35, "USD", 30.00
	case "ai_pro_monthly":
		return 20.25, "USD", 19.99
	default:
		return 15.90, "PHP", 982.14
	}
}

func (p *FulfillmentPipeline) selectCardRoute(product, planType, region string) (*store.CardProviderConfig, []string, string, bool, error) {
	var rules []store.CardSelectionRule
	p.db.Where("enabled = ? AND product = ?", true, product).Order("sort_order asc").Find(&rules)

	var matched *store.CardSelectionRule
	for i := range rules {
		r := &rules[i]
		planOk := r.PlanType == "*" || strings.EqualFold(r.PlanType, planType)
		regOk := r.Region == "*" || strings.EqualFold(r.Region, region)
		if planOk && regOk {
			matched = r
			break
		}
	}

	providerCode := "mock_sandbox"
	binsCSV := "537872"
	require3DS := true
	if matched != nil {
		providerCode = matched.ProviderCode
		binsCSV = matched.AllowedBINs
		require3DS = matched.Require3DS
	}

	var provider store.CardProviderConfig
	if err := p.db.Where("provider_code = ? AND enabled = ?", providerCode, true).First(&provider).Error; err != nil {
		if matched != nil && matched.ProviderCode != "" {
			return nil, nil, "", false, fmt.Errorf("configured card provider %s is disabled", providerCode)
		}
		q := p.db.Where("enabled = ?", true)
		if p.cfg.Env == "production" {
			q = q.Where("provider_code <> ?", "mock_sandbox")
		}
		if err2 := q.Order("priority asc").First(&provider).Error; err2 != nil {
			return nil, nil, "", false, errors.New("no enabled card provider")
		}
	}
	if p.cfg.Env == "production" && provider.ProviderCode == "mock_sandbox" {
		return nil, nil, "", false, errors.New("production forbids mock_sandbox card provider")
	}

	var allowedBINs []string
	selectedBIN := ""
	for _, b := range strings.Split(binsCSV, ",") {
		b = strings.TrimSpace(b)
		if len(b) >= 6 {
			bin6 := b[:6]
			allowedBINs = append(allowedBINs, bin6)
			if selectedBIN == "" {
				if tripped, _ := p.breaker.IsGlobalOrBINTripped(context.Background(), bin6); !tripped {
					selectedBIN = bin6
				}
			}
		}
	}
	if selectedBIN == "" {
		if len(allowedBINs) > 0 {
			selectedBIN = allowedBINs[0]
		} else {
			selectedBIN = "537872"
			allowedBINs = []string{"537872"}
		}
	}

	return &provider, allowedBINs, selectedBIN, require3DS, nil
}

func (p *FulfillmentPipeline) buildCardDriver(cfg *store.CardProviderConfig) (cardplatform.Provider, string) {
	if cfg.ProviderCode == "mock_sandbox" {
		return cardplatform.NewMockSandboxProvider(cfg.SandboxMode), cfg.SandboxMode
	}
	apiKey, err := p.vault.Open(cfg.APIKeyEncrypted, "provider:"+cfg.ProviderCode)
	if err != nil {
		log.Printf("[WARN] Failed to unseal API key for %s: %v", cfg.ProviderCode, err)
	}
	if cfg.ProviderCode == "xxxcard_openapi" {
		return cardplatform.NewXXXCardProvider(cfg.APIBaseURL, cfg.AppID, apiKey), "live"
	}
	return cardplatform.NewHTTPOpenAPIProvider(cfg.ProviderCode, cfg.APIBaseURL, apiKey), "live"
}

func (p *FulfillmentPipeline) updateOrderStep(order *store.RedemptionOrder, status, stage, step, category, msg string) {
	order.Status = status
	order.Stage = stage
	order.UserMessage = msg
	p.db.Model(order).Updates(map[string]interface{}{
		"status":       status,
		"stage":        stage,
		"user_message": msg,
	})
	p.appendEvent(order.ID, step, category, status, msg)
}

func (p *FulfillmentPipeline) parkForReview(order *store.RedemptionOrder, reviewStatus, msg string) {
	order.Status = reviewStatus
	order.Stage = "card"
	order.UserMessage = msg
	p.db.Model(order).Updates(map[string]interface{}{
		"status":       reviewStatus,
		"stage":        "card",
		"user_message": msg,
	})
	p.appendEvent(order.ID, "checkout", "warn", reviewStatus, msg)
}

func planMaxSanityUSD(planType string) float64 {
	switch strings.ToLower(planType) {
	case "go", "grok_plus", "grok_plus_monthly":
		return 15.00
	case "plus", "plus_half", "plus_auto", "ai_pro_monthly", "claude_pro":
		return 35.00
	case "supergrok":
		return 45.00
	case "pro_5x", "pro_5x_renew", "claude_max_5x":
		return 125.00
	case "pro_20x", "pro_20x_renew", "claude_max_20x":
		return 230.00
	case "pro_50x":
		return 550.00
	default:
		return 230.00
	}
}

func zovoDirectRegionAndCurrency(product, region string) (string, string) {
	if product == "claude" || product == "grok" || product == "gemini" || product == "x" {
		return "US", "USD"
	}
	payCountry := strings.ToUpper(strings.TrimSpace(region))
	switch payCountry {
	case "", "PH":
		return "PH", "PHP"
	case "CL":
		return "CL", "CLP"
	case "EG":
		return "EG", "EGP"
	case "JP":
		return "JP", "JPY"
	case "DE":
		return "DE", "EUR"
	case "SE":
		return "SE", "SEK"
	case "US":
		return "US", "USD"
	default:
		// Omit currency for any future country so upstream auto-completes per NormalizeGPTDirectRegion (§6.18.6)
		return payCountry, ""
	}
}

func normalizeZovoProduct(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "chatgpt", "gpt", "":
		return "gpt"
	case "claude":
		return "claude"
	case "grok":
		return "grok"
	case "x":
		return "x"
	case "gemini":
		return "gemini"
	default:
		return "gpt"
	}
}

func normalizeZovoPlan(plan string) string {
	low := strings.ToLower(strings.TrimSpace(plan))
	switch low {
	case "plus", "go", "pro_5x", "pro_20x", "pro_50x", "pro_20x_renew":
		return low
	// XXXCard §6.18.0 Pitfall #2: Grok & Claude orders/preflight require registry[].key (WITHOUT grok_/claude_ prefix)!
	case "grok_plus", "grok_plus_monthly", "plus_monthly":
		return "plus_monthly"
	case "grok_plus_yearly", "plus_yearly":
		return "plus_yearly"
	case "supergrok", "grok_premium", "grok_premium_monthly", "premium_monthly":
		return "premium_monthly"
	case "grok_premium_monthly_half", "premium_monthly_half":
		return "premium_monthly_half"
	case "grok_super", "grok_super_monthly", "super_monthly":
		return "super_monthly"
	case "grok_ultra", "grok_ultra_monthly", "ultra_monthly":
		return "ultra_monthly"
	case "claude_pro":
		return "pro"
	case "claude_max_5x":
		return "max_5x"
	case "claude_max_20x":
		return "max_20x"
	case "ai_pro_monthly":
		return "ai_pro_monthly"
	default:
		return low
	}
}

func buildZovoCredentialPayload(product, raw string) map[string]string {
	trimmed := strings.TrimSpace(raw)
	// XXXCard §6.18.0: All direct products (gpt, grok, claude) pass {"mode": "session", "session": "..."}!
	if product == "grok" {
		if norm, err := NormalizeGrokCookie(trimmed); err == nil && norm != "" {
			trimmed = norm
		}
	}
	return map[string]string{"mode": "session", "session": trimmed}
}

func (p *FulfillmentPipeline) appendEvent(orderID uint, step, category, toStatus, msg string) {
	p.db.Create(&store.OrderEvent{
		OrderID:       orderID,
		Step:          step,
		Category:      category,
		ToStatus:      toStatus,
		PublicMessage: msg,
	})
}

func (p *FulfillmentPipeline) BuildOrderProxyClient(region, orderToken string, attempt int) (*proxy.Config, string, string, bool) {
	var row store.ProxyPoolConfig
	if err := p.db.First(&row).Error; err != nil || !row.Enabled {
		return nil, "", "", false
	}
	pwd, err := p.vault.Open(row.PasswordEncrypted, "proxy:xxxproxy")
	if err != nil || strings.TrimSpace(pwd) == "" {
		return nil, "", "", false
	}
	var gws []string
	for _, g := range strings.Split(row.GatewaysCSV, ",") {
		if t := strings.TrimSpace(g); t != "" {
			gws = append(gws, t)
		}
	}
	pcfg := proxy.Config{
		Enabled:         row.Enabled,
		Provider:        row.Provider,
		Protocol:        row.Protocol,
		Gateways:        gws,
		SubUsername:     row.SubUsername,
		SubPassword:     pwd,
		UsernamePattern: row.UsernamePattern,
		StickyTTLMin:    row.StickyTTLMin,
	}
	_, gw, formattedUser, err := proxy.BuildProxyURL(pcfg, region, orderToken, attempt)
	if err != nil {
		return nil, "", "", false
	}
	return &pcfg, gw, formattedUser, true
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}
