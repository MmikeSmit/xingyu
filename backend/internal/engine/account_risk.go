package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"shier-cdk/internal/store"
)

const (
	// AccountRiskDisplayPrefix is the canonical user-facing prefix shown whenever OpenAI/Stripe risk-controls an account.
	AccountRiskDisplayPrefix = "该账户已被风控"
)

// upstreamDirectOrderError carries structured upstream status/error details from XXXCard /xxx-direct/orders/{id}
// so audit logs preserve the real decline/precharge reason and user messaging can accurately surface account risk controls.
type upstreamDirectOrderError struct {
	Status           string
	LastErrorCode    string
	UpstreamMessage  string
	NoCharge         bool
	TriggeredCaptcha bool
}

func (e *upstreamDirectOrderError) Error() string {
	if e == nil {
		return "UPSTREAM_DIRECT_ORDER_FAILED"
	}
	parts := []string{}
	if e.Is(errUpstreamNoChargeFailed) {
		parts = append(parts, errUpstreamNoChargeFailed.Error())
	}
	if s := strings.TrimSpace(e.Status); s != "" {
		parts = append(parts, "status="+s)
	}
	if c := strings.TrimSpace(e.LastErrorCode); c != "" {
		parts = append(parts, "code="+c)
	}
	if m := strings.TrimSpace(e.UpstreamMessage); m != "" {
		parts = append(parts, "msg="+m)
	}
	if len(parts) == 0 {
		return "订单状态 failed"
	}
	return strings.Join(parts, " | ")
}

func (e *upstreamDirectOrderError) Is(target error) bool {
	if e == nil {
		return false
	}
	if target == errUpstreamNoChargeFailed {
		st := strings.ToLower(strings.TrimSpace(e.Status))
		return e.NoCharge && (st == "failed_precharge" || st == "cancelled")
	}
	return false
}

func isCardOrChannelErrorText(code, msg string) bool {
	combined := strings.ToLower(strings.TrimSpace(code + " " + msg))
	if combined == "" {
		return false
	}
	channelHints := []string{
		"insufficient_funds",
		"insufficient_balance",
		"not_enough_balance",
		"card's balance",
		"credit limit",
		"transaction amount limit",
		"card_velocity_exceeded",
		"processing_error",
		"card_frozen",
		"card_closed",
		"card_deleted",
		"invalid_card",
		"expired_card",
		"card_not_found",
		"card_inactive",
		"余额不足",
		"超过卡片剩余可用额度",
		"可用额度",
		"卡内余额",
		"消费限额",
		"卡已冻结",
		"卡已注销",
		"通道维护",
		"deadline exceeded",
		"context canceled",
		"temporarily_unavailable",
		"service_unavailable",
		"bad_gateway",
	}
	for _, h := range channelHints {
		if strings.Contains(combined, h) {
			return true
		}
	}
	return false
}

func isCaptchaTimeoutText(code, msg string) bool {
	combined := strings.ToLower(strings.TrimSpace(code + " " + msg))
	if combined == "" {
		return false
	}
	hints := []string{
		"captcha_timeout",
		"challenge_timeout",
		"3ds_timeout",
		"verification_timeout",
		"timed_out",
		"expired",
		"超时",
	}
	for _, h := range hints {
		if strings.Contains(combined, h) {
			return true
		}
	}
	return false
}

// IsAccountRiskText returns true when upstream error code or message indicates OpenAI/Stripe risk control or payment refusal on the target account.
func IsAccountRiskText(code, msg string) bool {
	if isCardOrChannelErrorText(code, msg) {
		return false
	}
	combined := strings.ToLower(strings.TrimSpace(code + " " + msg))
	if combined == "" {
		return false
	}
	riskHints := []string{
		"fraud",
		"risk",
		"radar",
		"high_risk",
		"highest_risk",
		"account_blocked",
		"account_risk",
		"account_suspended",
		"account_banned",
		"payment_blocked",
		"cannot_pay",
		"restricted",
		"do_not_honor",
		"generic_decline",
		"card_declined",
		"stripe_decline",
		"payment_declined",
		"charge_declined",
		"transaction_not_allowed",
		"captcha_failed",
		"captcha_rejected",
		"verification_failed",
		"abuse",
		"suspicious",
		"not_eligible",
		"ineligible",
		"blocked_by_stripe",
		"风控",
		"高危",
		"风险",
		"欺诈",
		"黑号",
		"拉黑",
		"支付受限",
		"账号受限",
		"账户受限",
		"账号异常",
		"账户异常",
		"拒绝交易",
		"拒绝扣款",
		"拒付",
		"禁止支付",
		"安全校验未通过",
		"验证未通过",
	}
	for _, h := range riskHints {
		if strings.Contains(combined, h) {
			return true
		}
	}
	return false
}

func (p *FulfillmentPipeline) markAccountRiskFlagged(ctx context.Context, emailHash string, ttl time.Duration) {
	if emailHash == "" || p.state == nil {
		return
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	_ = p.state.Set(ctx, "risk:acct:"+emailHash, "1", ttl)
}

func (p *FulfillmentPipeline) hasPriorRecentAccountRisk(emailHash string, excludeOrderID uint) bool {
	if emailHash == "" || p.db == nil {
		return false
	}
	since := time.Now().Add(-24 * time.Hour)
	var recent []store.RedemptionOrder
	q := p.db.Where("email_hash = ? AND created_at >= ?", emailHash, since)
	if excludeOrderID > 0 {
		q = q.Where("id <> ?", excludeOrderID)
	}
	q.Order("id desc").Limit(10).Find(&recent)
	for _, o := range recent {
		if o.Status == "completed" {
			return false
		}
		if strings.Contains(o.UserMessage, AccountRiskDisplayPrefix) {
			return true
		}
		if o.Status == "declined" && !strings.Contains(o.UserMessage, "未产生任何扣款") && !strings.Contains(o.UserMessage, "通道扣款未通过") {
			return true
		}
	}
	return false
}

// CheckAccountRiskBlocked returns (true, userMessage) during Step-2 preflight if this account
// has already been confirmed risk-controlled by OpenAI/Stripe (either explicitly flagged on a fresh-card/hard risk rejection
// or hit >= 2 declined/risk-rejected orders within 24h without a subsequent completion), preventing wasted card-open fees.
func (p *FulfillmentPipeline) CheckAccountRiskBlocked(ctx context.Context, emailHash string) (bool, string) {
	if emailHash == "" {
		return false, ""
	}
	riskMsg := fmt.Sprintf("%s，无法通过官方支付审核，请更换其他正常账号再兑换（您的卡密额度未消耗）", AccountRiskDisplayPrefix)
	if p.state != nil {
		if val, ok := p.state.Get(ctx, "risk:acct:"+emailHash); ok && val != "" {
			return true, riskMsg
		}
	}
	if p.db == nil {
		return false, ""
	}
	since := time.Now().Add(-24 * time.Hour)
	var recent []store.RedemptionOrder
	p.db.Where("email_hash = ? AND created_at >= ?", emailHash, since).Order("id desc").Limit(10).Find(&recent)
	riskHits := 0
	for _, o := range recent {
		if o.Status == "completed" {
			return false, ""
		}
		if o.UpstreamDirectOrderID > 0 && strings.Contains(o.UserMessage, AccountRiskDisplayPrefix) {
			riskHits++
			continue
		}
		if o.Status == "declined" && !strings.Contains(o.UserMessage, "未产生任何扣款") && !strings.Contains(o.UserMessage, "通道扣款未通过") {
			riskHits++
		}
	}
	if riskHits >= 2 {
		return true, riskMsg
	}
	return false, ""
}

// classifyUpstreamOrderFailure inspects upstream error details + account history to return a clear user-facing message.
// Accounts rejected by OpenAI/Stripe risk control explicitly display "该账户已被风控...".
func (p *FulfillmentPipeline) classifyUpstreamOrderFailure(
	ctx context.Context,
	order *store.RedemptionOrder,
	upErr *upstreamDirectOrderError,
	cardWasFresh bool,
) (bool, string) {
	var code, msg string
	var noCharge, triggeredCaptcha bool
	if upErr != nil {
		code = upErr.LastErrorCode
		msg = upErr.UpstreamMessage
		noCharge = upErr.Is(errUpstreamNoChargeFailed)
		triggeredCaptcha = upErr.TriggeredCaptcha
	}

	var emailHash string
	var orderID uint
	if order != nil {
		emailHash = order.EmailHash
		orderID = order.ID
	}

	explicitRisk := IsAccountRiskText(code, msg)
	priorRisk := p.hasPriorRecentAccountRisk(emailHash, orderID)

	if noCharge {
		if isCardOrChannelErrorText(code, msg) {
			return false, "官方支付通道暂时异常（未产生扣款，卡密额度已自动恢复为可用），请稍后重新提交兑换"
		}
		if explicitRisk || priorRisk {
			p.markAccountRiskFlagged(ctx, emailHash, 24*time.Hour)
			return true, fmt.Sprintf("%s，官方拦截了本次订阅开通（未产生扣款，卡密额度已自动恢复为可用），请更换其他正常账号重新兑换", AccountRiskDisplayPrefix)
		}
		if !triggeredCaptcha {
			return true, fmt.Sprintf("%s，官方拦截了本次订阅开通（未产生扣款，卡密额度已自动恢复为可用），请更换其他正常账号重新兑换", AccountRiskDisplayPrefix)
		}
		if isCaptchaTimeoutText(code, msg) {
			return false, "该账号本次触发官方安全验证超时未产生任何扣款，卡密额度已自动恢复为可用；请先开启科学上网后重新获取最新 Session 再试（若多次失败说明该账户已被风控，请更换账号）"
		}
		// Triggered captcha and upstream rejected/aborted it without a simple timeout
		return true, fmt.Sprintf("%s，官方安全验证未通过（未产生扣款，卡密额度已自动恢复为可用），请更换其他正常账号重新兑换", AccountRiskDisplayPrefix)
	}

	// Declined / failed charge path
	if isCardOrChannelErrorText(code, msg) {
		return false, "官方支付通道扣款未通过，临时凭证已安全销毁，请联系客服协助复核处理"
	}
	if cardWasFresh || explicitRisk || priorRisk {
		p.markAccountRiskFlagged(ctx, emailHash, 24*time.Hour)
	}
	return true, fmt.Sprintf("%s，官方支付系统拒绝了本次订阅扣款，请更换其他正常账号重试（临时凭证已安全销毁，请联系客服协助处理）", AccountRiskDisplayPrefix)
}
