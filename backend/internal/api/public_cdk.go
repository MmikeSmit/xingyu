package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"shier-cdk/internal/config"
	"shier-cdk/internal/crypto"
	"shier-cdk/internal/engine"
	"shier-cdk/internal/security"
	"shier-cdk/internal/store"
)

type ServerDeps struct {
	Cfg       *config.Config
	DB        *gorm.DB
	State     *store.StateStore
	Vault     *crypto.EphemeralVault
	Breaker   *security.DeclineCircuitBreaker
	Turnstile *security.TurnstileVerifier
	Pipeline  *engine.FulfillmentPipeline
}

type previewSessionMeta struct {
	Code       string `json:"code"`
	Product    string `json:"product"`
	PlanType   string `json:"plan_type"`
	PlanLabel  string `json:"plan_label"`
	PlanFlow   string `json:"plan_flow"`
	Region     string `json:"region"`
	DeviceID   string `json:"device_id"`
	ClientIP   string `json:"client_ip"`
}

type preflightSessionMeta struct {
	RedemptionToken string `json:"redemption_token"`
	Code            string `json:"code"`
	MaskedEmail     string `json:"masked_email"`
	EmailHash       string `json:"email_hash"`
	IsDelinquent    bool   `json:"is_delinquent"`
	HasActiveSub    bool   `json:"has_active_sub"`
}

func (s *ServerDeps) HandlePublicSite(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"brand_name":          "XXX AI 自助兑换站",
		"brand_sub":           "自动核销与进度查询",
		"installed":           true,
		"skin":                "ocean",
		"turnstile_enabled":   s.Cfg.TurnstileEnabled,
		"turnstile_site_key":  s.Cfg.TurnstileSiteKey,
		"allow_sandbox_flags": s.Cfg.AllowSandboxFlags,
	})
}

func (s *ServerDeps) HandleIssueBatchTicket(c *gin.Context) {
	var req struct {
		TurnstileToken string `json:"turnstile_token"`
	}
	_ = c.ShouldBindJSON(&req)
	devID := strings.TrimSpace(c.GetHeader("X-Redemption-Device"))
	if devID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "缺少设备标识请求头 X-Redemption-Device"})
		return
	}
	if !s.Turnstile.VerifyOrBatchTicket(c.Request.Context(), req.TurnstileToken, "", c.ClientIP(), devID) {
		c.JSON(http.StatusForbidden, gin.H{"error_code": "CAPTCHA_REQUIRED", "message": "人机安全校验未通过"})
		return
	}
	ticket := s.Turnstile.IssueBatchTicket(c.Request.Context(), c.ClientIP(), devID)
	c.JSON(http.StatusOK, gin.H{
		"batch_ticket": ticket,
		"expires_in":   1200,
	})
}

// HandleCDKPreview validates CDK format + HMAC checksum in O(1) before DB lookup.
func (s *ServerDeps) HandleCDKPreview(c *gin.Context) {
	var req struct {
		Code           string `json:"code"`
		TurnstileToken string `json:"turnstile_token"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请求参数格式错误"})
		return
	}

	devID := strings.TrimSpace(c.GetHeader("X-Redemption-Device"))
	batchTicket := strings.TrimSpace(c.GetHeader("X-Batch-Ticket"))
	if allowed, reason := s.Breaker.CheckActorAllowed(c.Request.Context(), c.ClientIP(), devID); !allowed {
		c.JSON(http.StatusTooManyRequests, gin.H{"error_code": "ACTOR_COOLDOWN", "message": reason})
		return
	}
	if !s.Turnstile.VerifyOrBatchTicket(c.Request.Context(), req.TurnstileToken, batchTicket, c.ClientIP(), devID) {
		c.JSON(http.StatusForbidden, gin.H{"error_code": "CAPTCHA_REQUIRED", "message": "请先完成人机安全验证"})
		return
	}

	code := crypto.NormalizeCDK(req.Code)
	if !crypto.VerifyCDKFormatAndChecksum(code, s.Cfg.CDKHMACSecret) {
		c.JSON(http.StatusBadRequest, gin.H{
			"error_code": "CDK_FORMAT_INVALID",
			"message":    "卡密格式或校验位无效，请核对 SE-XXXX-XXXX-XXXX-XXXX",
		})
		return
	}

	var cdk store.CDKey
	if err := s.DB.Where("code = ?", code).First(&cdk).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error_code": "CDK_NOT_FOUND", "message": "卡密不存在，请核对是否输入有误"})
		return
	}

	if cdk.Status == "disabled" || cdk.Status == "swapped" {
		c.JSON(http.StatusBadRequest, gin.H{"error_code": "CDK_DISABLED", "message": "该卡密已作废或已售后置换"})
		return
	}
	if cdk.ExpiresAt != nil && time.Now().After(*cdk.ExpiresAt) {
		c.JSON(http.StatusBadRequest, gin.H{"error_code": "CDK_EXPIRED", "message": "该卡密已超过有效期"})
		return
	}
	if cdk.Status == "failed" {
		c.JSON(http.StatusConflict, gin.H{
			"error_code":   "CDK_FAILED_REVIEW",
			"already_used": true,
			"status":       cdk.Status,
			"message":      "该卡密上次充值触发上游支付拒付（已自动回收卡额并锁定防重复扣费），正在为您跳转查看记录，请联系客服复核处理",
		})
		return
	}
	if cdk.Status == "used" || cdk.Status == "processing" {
		c.JSON(http.StatusConflict, gin.H{
			"error_code":   "CDK_ALREADY_USED",
			"already_used": true,
			"status":       cdk.Status,
			"message":      "该卡密已进入兑换或已完成核销，正在为您跳转查看结果",
		})
		return
	}

	redemptionToken := crypto.RandomToken("rtk_", 20)
	meta := previewSessionMeta{
		Code:      cdk.Code,
		Product:   cdk.Product,
		PlanType:  cdk.PlanType,
		PlanLabel: cdk.PlanLabel,
		PlanFlow:  cdk.PlanFlow,
		Region:    cdk.Region,
		DeviceID:  devID,
		ClientIP:  c.ClientIP(),
	}
	metaBytes, _ := json.Marshal(meta)
	_ = s.State.Set(c.Request.Context(), "preview:"+redemptionToken, string(metaBytes), 15*time.Minute)

	c.JSON(http.StatusOK, gin.H{
		"redemption_token":    redemptionToken,
		"code":                cdk.Code,
		"product":             cdk.Product,
		"plan_type":           cdk.PlanType,
		"plan_label":          cdk.PlanLabel,
		"plan_flow":           cdk.PlanFlow,
		"region":              cdk.Region,
		"preflight_remaining": maxInt(0, cdk.MaxPreflight-cdk.PreflightUsed),
	})
}

// HandleCDKPreflight validates user session/cookie, enforces per-CDK preflight quota,
// and stores raw session ONLY inside the 15-minute AES-256-GCM ephemeral vault.
func (s *ServerDeps) HandleCDKPreflight(c *gin.Context) {
	var req struct {
		Code            string `json:"code"`
		RedemptionToken string `json:"redemption_token"`
		Credential      struct {
			Mode    string `json:"mode"`
			Session string `json:"session"`
		} `json:"credential"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.RedemptionToken == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "参数不完整"})
		return
	}

	rawMeta, ok := s.State.Get(c.Request.Context(), "preview:"+req.RedemptionToken)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error_code": "SESSION_EXPIRED", "message": "兑换会话已失效，请重新验证卡密"})
		return
	}
	var pMeta previewSessionMeta
	_ = json.Unmarshal([]byte(rawMeta), &pMeta)

	devID := strings.TrimSpace(c.GetHeader("X-Redemption-Device"))
	if pMeta.DeviceID != "" && devID != pMeta.DeviceID {
		c.JSON(http.StatusForbidden, gin.H{"error_code": "DEVICE_MISMATCH", "message": "安全校验未通过：兑换设备与验证卡密时的设备不一致"})
		return
	}

	// ATOMIC SQL QUOTA GUARD (TOCTOU-immune even under 1,000 concurrent threads!)
	qRes := s.DB.Model(&store.CDKey{}).
		Where("code = ? AND status = ? AND preflight_used < max_preflight", pMeta.Code, "unused").
		UpdateColumn("preflight_used", gorm.Expr("preflight_used + 1"))
	if qRes.Error != nil || qRes.RowsAffected == 0 {
		var checkCDK store.CDKey
		if err := s.DB.Where("code = ?", pMeta.Code).First(&checkCDK).Error; err != nil || checkCDK.Status != "unused" {
			c.JSON(http.StatusBadRequest, gin.H{"message": "当前卡密状态不可执行预检"})
			return
		}
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error_code": "PREFLIGHT_QUOTA_EXCEEDED",
			"message":    "该卡密预检次数已达安全上限，为防止恶意刷接口已锁定预检；如需重置请联系客服",
		})
		return
	}

	var cdk store.CDKey
	_ = s.DB.Where("code = ?", pMeta.Code).First(&cdk)

	parsed, err := engine.ParseAndValidateCredential(pMeta.Product, req.Credential.Session, s.Cfg.AllowSandboxFlags)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error_code":          "CREDENTIAL_INVALID",
			"message":             err.Error(),
			"preflight_remaining": maxInt(0, cdk.MaxPreflight-cdk.PreflightUsed),
		})
		return
	}

	if earlyEmail := strings.TrimSpace(parsed.AccountEmail); strings.Contains(earlyEmail, "@") {
		earlyHash := crypto.HashIdentifier(earlyEmail, s.Cfg.CDKHMACSecret)
		if blocked, blockMsg := s.Pipeline.CheckAccountRiskBlocked(c.Request.Context(), earlyHash); blocked {
			// Refund the preflight slot since we intercepted locally without calling upstream
			s.DB.Model(&store.CDKey{}).Where("code = ? AND preflight_used > 0", pMeta.Code).
				UpdateColumn("preflight_used", gorm.Expr("preflight_used - 1"))
			c.JSON(http.StatusBadRequest, gin.H{
				"error_code":          "ACCOUNT_RISK_BLOCKED",
				"message":             blockMsg,
				"preflight_remaining": maxInt(0, cdk.MaxPreflight-maxInt(0, cdk.PreflightUsed-1)),
			})
			return
		}
	}

	if upPF, ran, upErr := s.Pipeline.TryUpstreamPreflight(c.Request.Context(), pMeta.Product, pMeta.PlanType, pMeta.Region, req.Credential.Session); ran {
		if upErr != nil {
			errCode := "UPSTREAM_PREFLIGHT_FAILED"
			errMsg := upErr.Error()
			if engine.IsAccountRiskText("", errMsg) {
				errCode = "ACCOUNT_RISK_BLOCKED"
				errMsg = engine.AccountRiskDisplayPrefix + "，无法通过官方支付审核，请更换其他正常账号再兑换"
			}
			c.JSON(http.StatusBadRequest, gin.H{
				"error_code":          errCode,
				"message":             errMsg,
				"preflight_remaining": maxInt(0, cdk.MaxPreflight-cdk.PreflightUsed),
			})
			return
		}
		if upPF != nil {
			if strings.TrimSpace(upPF.PreflightToken) != "" {
				s.Pipeline.StoreUpstreamPreflightToken(c.Request.Context(), req.RedemptionToken, strings.TrimSpace(upPF.PreflightToken))
			}
			upIdentity := strings.TrimSpace(upPF.Email)
			if upIdentity != "" {
				isPlaceholder := parsed.AccountEmail == "" ||
					parsed.AccountEmail == "unknown-account" ||
					parsed.AccountEmail == "grok-user@x.ai" ||
					parsed.AccountEmail == "当前已验证的 Grok 登录账号" ||
					parsed.AccountEmail == "x-user@x.com" ||
					strings.HasSuffix(parsed.AccountEmail, ".local") ||
					strings.HasSuffix(parsed.AccountEmail, ".example")
				// Always prefer a real '@' email from upstream; for phone-only accounts (where upstream returns user-... ID), keep phone + nickname if resolved from JWT
				if strings.Contains(upIdentity, "@") || isPlaceholder {
					parsed.AccountEmail = upIdentity
				}
			}
			if cp := strings.ToLower(strings.TrimSpace(upPF.CurrentPlan)); cp != "" {
				if cp == "personal" || cp == "none" {
					cp = "free"
				}
				parsed.CurrentPlan = cp
				parsed.HasActiveSub = engine.IsActivePaidPlan(cp) && !parsed.IsDelinquent
			}
		}
	}

	if parsed.HasActiveSub && pMeta.PlanFlow != "card_attach" {
		c.JSON(http.StatusConflict, gin.H{
			"error_code":              "SUBSCRIPTION_ALREADY_ACTIVE",
			"subscription_has_active": true,
			"message":                 "检测到该账号 (" + parsed.AccountEmail + ") 当前已有生效中的订阅 (" + parsed.CurrentPlan + ")，无需重复开通，请更换免费状态账号",
		})
		return
	}

	// Store raw session in AES-256-GCM ephemeral vault (auto-expires in 15 mins, wiped on terminal status)
	if err := s.Pipeline.StoreEphemeralCredential(c.Request.Context(), req.RedemptionToken, req.Credential.Session); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "加密暂存凭证失败"})
		return
	}

	fullEmail := strings.TrimSpace(parsed.AccountEmail)
	emailHash := crypto.HashIdentifier(fullEmail, s.Cfg.CDKHMACSecret)
	if blocked, blockMsg := s.Pipeline.CheckAccountRiskBlocked(c.Request.Context(), emailHash); blocked {
		c.JSON(http.StatusBadRequest, gin.H{
			"error_code":          "ACCOUNT_RISK_BLOCKED",
			"message":             blockMsg,
			"preflight_remaining": maxInt(0, cdk.MaxPreflight-cdk.PreflightUsed),
		})
		return
	}

	preflightToken := crypto.RandomToken("pfk_", 20)
	pfMeta := preflightSessionMeta{
		RedemptionToken: req.RedemptionToken,
		Code:            pMeta.Code,
		MaskedEmail:     fullEmail,
		EmailHash:       emailHash,
		IsDelinquent:    parsed.IsDelinquent,
		HasActiveSub:    parsed.HasActiveSub,
	}
	pfBytes, _ := json.Marshal(pfMeta)
	_ = s.State.Set(c.Request.Context(), "preflight:"+preflightToken, string(pfBytes), 15*time.Minute)

	c.JSON(http.StatusOK, gin.H{
		"preflight_token":                preflightToken,
		"account_email":                  fullEmail,
		"current_plan":                   parsed.CurrentPlan,
		"subscription_has_active":        parsed.HasActiveSub,
		"subscription_is_delinquent":     parsed.IsDelinquent,
		"subscription_recovery_required": parsed.IsDelinquent,
		"warnings":                       parsed.Warnings,
		"preflight_remaining":            maxInt(0, cdk.MaxPreflight-cdk.PreflightUsed),
		"vault_notice":                   "凭证已采用 AES-256-GCM 内存态加密保护，充值完成后立即自动销毁",
	})
}

// HandleRecoverSubscription clears delinquent / grace-period subscription state before starting new checkout.
func (s *ServerDeps) HandleRecoverSubscription(c *gin.Context) {
	var req struct {
		RedemptionToken string `json:"redemption_token"`
		PreflightToken  string `json:"preflight_token"`
		Confirmed       bool   `json:"confirmed"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || !req.Confirmed {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请确认清理异常续费状态"})
		return
	}

	rawPF, ok := s.State.Get(c.Request.Context(), "preflight:"+req.PreflightToken)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "预检令牌已过期，请重新预检"})
		return
	}
	var pfMeta preflightSessionMeta
	_ = json.Unmarshal([]byte(rawPF), &pfMeta)
	if pfMeta.RedemptionToken != req.RedemptionToken {
		c.JSON(http.StatusForbidden, gin.H{"message": "会话令牌不匹配"})
		return
	}

	pfMeta.IsDelinquent = false
	newPFToken := crypto.RandomToken("pfk_", 20)
	pfBytes, _ := json.Marshal(pfMeta)
	s.State.Del(c.Request.Context(), "preflight:"+req.PreflightToken)
	_ = s.State.Set(c.Request.Context(), "preflight:"+newPFToken, string(pfBytes), 15*time.Minute)

	c.JSON(http.StatusOK, gin.H{
		"status": "cleared",
		"preflight": gin.H{
			"preflight_token":                newPFToken,
			"account_email":                  pfMeta.MaskedEmail,
			"current_plan":                   "free",
			"subscription_has_active":        false,
			"subscription_is_delinquent":     false,
			"subscription_recovery_required": false,
		},
		"message": "已成功清理旧卡欠费宽限期状态，现在可以点击确认兑换",
	})
}

// HandleCDKRedeem atomically locks the CDK (optimistic status='unused' check) and enqueues the async fulfillment job.
func (s *ServerDeps) HandleCDKRedeem(c *gin.Context) {
	var req struct {
		RedemptionToken string `json:"redemption_token"`
		PreflightToken  string `json:"preflight_token"`
		ClientRequestID string `json:"client_request_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.RedemptionToken == "" || req.PreflightToken == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "缺少兑换令牌或预检令牌"})
		return
	}

	devID := strings.TrimSpace(c.GetHeader("X-Redemption-Device"))
	if allowed, reason := s.Breaker.CheckActorAllowed(c.Request.Context(), c.ClientIP(), devID); !allowed {
		c.JSON(http.StatusTooManyRequests, gin.H{"error_code": "ACTOR_COOLDOWN", "message": reason})
		return
	}

	rawPreview, ok1 := s.State.Get(c.Request.Context(), "preview:"+req.RedemptionToken)
	rawPF, ok2 := s.State.Get(c.Request.Context(), "preflight:"+req.PreflightToken)
	if !ok1 || !ok2 {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "兑换会话已超时，请重新验证卡密"})
		return
	}

	var pMeta previewSessionMeta
	var pfMeta preflightSessionMeta
	_ = json.Unmarshal([]byte(rawPreview), &pMeta)
	_ = json.Unmarshal([]byte(rawPF), &pfMeta)

	if pfMeta.RedemptionToken != req.RedemptionToken || pfMeta.Code != pMeta.Code {
		c.JSON(http.StatusForbidden, gin.H{"message": "预检令牌与当前卡密会话不匹配"})
		return
	}
	if pMeta.DeviceID != "" && devID != pMeta.DeviceID {
		c.JSON(http.StatusForbidden, gin.H{"error_code": "DEVICE_MISMATCH", "message": "安全校验未通过：提交设备与预检设备不一致"})
		return
	}
	if pfMeta.IsDelinquent {
		c.JSON(http.StatusConflict, gin.H{"error_code": "RECOVERY_REQUIRED", "message": "请先点击清理旧订阅欠费状态后再提交兑换"})
		return
	}

	// Idempotent replay check on client_request_id (strictly scoped to the same CDK + redemption_token to prevent cross-order IDOR!)
	if req.ClientRequestID != "" {
		var existing store.RedemptionOrder
		if err := s.DB.Where("client_request_id = ? AND cdk_code = ? AND redemption_token = ?", req.ClientRequestID, pMeta.Code, req.RedemptionToken).First(&existing).Error; err == nil {
			c.JSON(http.StatusAccepted, s.formatOrderResponse(&existing))
			return
		}
	}

	// Atomic optimistic lock: transition CDK from unused -> processing
	res := s.DB.Model(&store.CDKey{}).Where("code = ? AND status = ?", pMeta.Code, "unused").Updates(map[string]interface{}{
		"status":       "processing",
		"masked_email": pfMeta.MaskedEmail,
		"email_hash":   pfMeta.EmailHash,
	})
	if res.Error != nil || res.RowsAffected == 0 {
		c.JSON(http.StatusConflict, gin.H{"error_code": "CDK_LOCKED", "message": "该卡密正在处理中或已被使用，请勿重复提交"})
		return
	}

	// Consume one-time preflight token
	s.State.Del(c.Request.Context(), "preflight:"+req.PreflightToken)

	order := store.RedemptionOrder{
		RedemptionToken: req.RedemptionToken,
		ClientRequestID: req.ClientRequestID,
		CDKCode:         pMeta.Code,
		Product:         pMeta.Product,
		PlanType:        pMeta.PlanType,
		PlanLabel:       pMeta.PlanLabel,
		PlanFlow:        pMeta.PlanFlow,
		Region:          pMeta.Region,
		Status:          "queued",
		Stage:           "accept",
		UserMessage:     "订单已进入加密核销队列，正在分配工作节点...",
		MaskedEmail:     pfMeta.MaskedEmail,
		EmailHash:       pfMeta.EmailHash,
		DeviceID:        devID,
		ClientIP:        c.ClientIP(),
	}
	if err := s.DB.Create(&order).Error; err != nil {
		s.DB.Model(&store.CDKey{}).Where("code = ?", pMeta.Code).Update("status", "unused")
		c.JSON(http.StatusInternalServerError, gin.H{"message": "创建核销任务失败"})
		return
	}

	s.DB.Create(&store.OrderEvent{
		OrderID:       order.ID,
		Step:          "queued",
		Category:      "info",
		ToStatus:      "queued",
		PublicMessage: "排队受理成功，凭证已进入内存加密保险箱",
	})

	s.Pipeline.Enqueue(order.ID)
	c.JSON(http.StatusAccepted, s.formatOrderResponse(&order))
}

func (s *ServerDeps) HandleCDKResult(c *gin.Context) {
	token := strings.TrimSpace(c.Query("token"))
	if token == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "缺少 token 参数"})
		return
	}
	var order store.RedemptionOrder
	if err := s.DB.Where("redemption_token = ?", token).Order("id desc").First(&order).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "未找到对应的兑换进度"})
		return
	}
	if order.Status == "upstream_confirm_review" && order.UpstreamDirectOrderID > 0 {
		recCtx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
		_, _ = s.Pipeline.ReconcileUpstreamDirectOrder(recCtx, &order)
		cancel()
		_ = s.DB.First(&order, order.ID).Error
	}
	c.JSON(http.StatusOK, s.formatOrderResponse(&order))
}

func (s *ServerDeps) HandleCDKResultByCode(c *gin.Context) {
	code := crypto.NormalizeCDK(c.Query("code"))
	if !crypto.VerifyCDKFormatAndChecksum(code, s.Cfg.CDKHMACSecret) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "卡密格式无效"})
		return
	}
	var order store.RedemptionOrder
	if err := s.DB.Where("cdk_code = ?", code).Order("id desc").First(&order).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "暂无该卡密的核销订单记录"})
		return
	}
	if order.Status == "upstream_confirm_review" && order.UpstreamDirectOrderID > 0 {
		recCtx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
		_, _ = s.Pipeline.ReconcileUpstreamDirectOrder(recCtx, &order)
		cancel()
		_ = s.DB.First(&order, order.ID).Error
	}
	devID := strings.TrimSpace(c.GetHeader("X-Redemption-Device"))
	resp := s.formatOrderResponse(&order)
	// SECURITY & PRIVACY: Never expose live redemption_token or unmasked customer email/phone to third parties querying by CDK code alone!
	if order.DeviceID == "" || devID != order.DeviceID {
		resp["redemption_token"] = ""
		if pubOrd, ok := resp["order"].(gin.H); ok {
			pubOrd["redemption_token"] = ""
			pubOrd["account_email"] = crypto.MaskEmail(order.MaskedEmail)
		}
	}
	c.JSON(http.StatusOK, resp)
}

func (s *ServerDeps) HandleNativeCaptchaParams(c *gin.Context) {
	token := strings.TrimSpace(c.GetHeader("X-Redemption-Token"))
	if token == "" {
		token = strings.TrimSpace(c.Query("token"))
	}
	var order store.RedemptionOrder
	if err := s.DB.Where("redemption_token = ?", token).Order("id desc").First(&order).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "未找到订单"})
		return
	}
	devID := strings.TrimSpace(c.GetHeader("X-Redemption-Device"))
	if order.DeviceID != "" && devID != order.DeviceID {
		c.JSON(http.StatusForbidden, gin.H{"error_code": "DEVICE_MISMATCH", "message": "仅发起兑换的原始浏览器设备可拉取安全验证参数"})
		return
	}
	if order.Stage != "native_captcha" && order.UpstreamDirectOrderID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"message": "当前订单无需额外安全验证"})
		return
	}
	if order.UpstreamDirectOrderID > 0 && order.CardProvider == "xxxcard_openapi" {
		data, err := s.Pipeline.FetchUpstreamNativeCaptchaParams(c.Request.Context(), &order)
		if err != nil {
			c.JSON(http.StatusConflict, gin.H{"message": err.Error()})
			return
		}
		// Normalize both camelCase and snake_case keys so frontend Stripe.js works seamlessly
		out := gin.H{}
		for k, v := range data {
			out[k] = v
		}
		if out["publishable_key"] == nil && out["publishableKey"] != nil {
			out["publishable_key"] = out["publishableKey"]
		}
		if out["client_secret"] == nil && out["clientSecret"] != nil {
			out["client_secret"] = out["clientSecret"]
		}
		if out["payment_intent_id"] == nil && out["paymentIntentId"] != nil {
			out["payment_intent_id"] = out["paymentIntentId"]
		}
		if out["expires_at"] == nil && out["expiresAt"] != nil {
			out["expires_at"] = out["expiresAt"]
		}
		c.JSON(http.StatusOK, out)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"publishable_key":   order.StripePublishable,
		"client_secret":     order.StripeClientSecret,
		"payment_intent_id": order.StripePaymentIntent,
		"expires_at":        order.CaptchaExpiresAt,
		"attempts_left":     order.CaptchaAttemptsLeft,
	})
}

func (s *ServerDeps) HandleNativeCaptchaComplete(c *gin.Context) {
	var req struct {
		RedemptionToken string `json:"redemption_token"`
		Token           string `json:"token"`
		Approved        *bool  `json:"approved"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "参数错误"})
		return
	}
	tok := strings.TrimSpace(req.RedemptionToken)
	if tok == "" {
		tok = strings.TrimSpace(req.Token)
	}
	if tok == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "参数错误"})
		return
	}
	var order store.RedemptionOrder
	if err := s.DB.Where("redemption_token = ?", tok).Order("id desc").First(&order).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "订单不存在"})
		return
	}
	devID := strings.TrimSpace(c.GetHeader("X-Redemption-Device"))
	if order.DeviceID != "" && devID != order.DeviceID {
		c.JSON(http.StatusForbidden, gin.H{"error_code": "DEVICE_MISMATCH", "message": "仅发起兑换的原始设备可提交 3DS 验证回调"})
		return
	}
	if order.UpstreamDirectOrderID > 0 && order.CardProvider == "xxxcard_openapi" {
		data, err := s.Pipeline.CompleteUpstreamNativeCaptcha(c.Request.Context(), &order)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"granted": false, "message": err.Error()})
			return
		}
		c.JSON(http.StatusOK, data)
		return
	}
	approved := true
	// Only accept client-supplied failure simulation boolean when AllowSandboxFlags is enabled (non-production)
	if s.Cfg.AllowSandboxFlags && req.Approved != nil {
		approved = *req.Approved
	}
	if err := s.Pipeline.Complete3DSChallenge(c.Request.Context(), &order, approved); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"granted":       false,
			"attempts_left": order.CaptchaAttemptsLeft,
			"message":       err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"granted": true,
		"message": "3DS 验证已确认，正在同步官方账单与订阅状态...",
	})
}

func (s *ServerDeps) HandleLookupSingleCDK(c *gin.Context) {
	code := crypto.NormalizeCDK(c.Query("code"))
	if !crypto.VerifyCDKFormatAndChecksum(code, s.Cfg.CDKHMACSecret) {
		c.JSON(http.StatusOK, gin.H{
			"cdk_code": code,
			"status":   "invalid_format",
			"used":     false,
			"message":  "卡密格式或校验位无效",
		})
		return
	}
	var cdk store.CDKey
	if err := s.DB.Where("code = ?", code).First(&cdk).Error; err != nil {
		c.JSON(http.StatusOK, gin.H{
			"cdk_code": code,
			"status":   "unknown",
			"used":     false,
			"message":  "未查询到该卡密",
		})
		return
	}
	c.JSON(http.StatusOK, formatCDKLookupItem(&cdk))
}

func (s *ServerDeps) HandleLookupBatchCDK(c *gin.Context) {
	var req struct {
		Codes          []string `json:"codes"`
		TurnstileToken string   `json:"turnstile_token"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请求格式无效"})
		return
	}
	if len(req.Codes) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请输入至少一个卡密"})
		return
	}
	// Cap batch lookup size to 50 (down from 100) + O(1) HMAC checksum filter before DB query!
	if len(req.Codes) > 50 {
		req.Codes = req.Codes[:50]
	}

	devID := strings.TrimSpace(c.GetHeader("X-Redemption-Device"))
	batchTicket := strings.TrimSpace(c.GetHeader("X-Batch-Ticket"))
	if !s.Turnstile.VerifyOrBatchTicket(c.Request.Context(), req.TurnstileToken, batchTicket, c.ClientIP(), devID) {
		c.JSON(http.StatusForbidden, gin.H{"error_code": "CAPTCHA_REQUIRED", "message": "请先完成人机安全验证"})
		return
	}

	var validCodes []string
	invalidMap := make(map[string]bool)
	for _, raw := range req.Codes {
		norm := crypto.NormalizeCDK(raw)
		if norm == "" {
			continue
		}
		if crypto.VerifyCDKFormatAndChecksum(norm, s.Cfg.CDKHMACSecret) {
			validCodes = append(validCodes, norm)
		} else {
			invalidMap[norm] = true
		}
	}

	foundMap := make(map[string]store.CDKey)
	if len(validCodes) > 0 {
		var rows []store.CDKey
		s.DB.Where("code IN ?", validCodes).Find(&rows)
		for _, r := range rows {
			foundMap[r.Code] = r
		}
	}

	results := make([]gin.H, 0, len(req.Codes))
	seen := make(map[string]bool)
	for _, raw := range req.Codes {
		norm := crypto.NormalizeCDK(raw)
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		if invalidMap[norm] {
			results = append(results, gin.H{
				"cdk_code": norm,
				"status":   "invalid_format",
				"used":     false,
				"message":  "校验位无效",
			})
			continue
		}
		if row, ok := foundMap[norm]; ok {
			results = append(results, formatCDKLookupItem(&row))
		} else {
			results = append(results, gin.H{
				"cdk_code": norm,
				"status":   "unknown",
				"used":     false,
				"message":  "不存在",
			})
		}
	}
	c.JSON(http.StatusOK, gin.H{"results": results})
}

func (s *ServerDeps) HandleBillingCheck(c *gin.Context) {
	var req struct {
		CDKCode string `json:"cdk_code"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.CDKCode) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请输入卡密进行账单查询（为保护隐私，本系统不持久化存储客户 Session）"})
		return
	}
	code := crypto.NormalizeCDK(req.CDKCode)
	if !crypto.VerifyCDKFormatAndChecksum(code, s.Cfg.CDKHMACSecret) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "卡密格式或校验位无效"})
		return
	}

	var cdk store.CDKey
	hasCDK := s.DB.Where("code = ?", code).First(&cdk).Error == nil

	var order store.RedemptionOrder
	hasOrder := s.DB.Where("cdk_code = ?", code).Order("id desc").First(&order).Error == nil
	if !hasOrder && !hasCDK {
		c.JSON(http.StatusNotFound, gin.H{"message": "未找到该卡密记录，请核对卡密输入是否正确"})
		return
	}

	if hasOrder && order.Status == "upstream_confirm_review" && order.UpstreamDirectOrderID > 0 {
		recCtx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
		_, _ = s.Pipeline.ReconcileUpstreamDirectOrder(recCtx, &order)
		cancel()
		_ = s.DB.First(&order, order.ID).Error
		if hasCDK {
			_ = s.DB.First(&cdk, cdk.ID).Error
		}
	}

	if !hasOrder && hasCDK {
		msg := "该卡密当前未使用，可前往「卡密兑换」页立即充值开通。"
		if cdk.Status == "disabled" {
			msg = "该卡密已被停用，如有疑问请联系客服。"
		}
		c.JSON(http.StatusOK, gin.H{
			"auth_source":       "cdk_stock",
			"billing_available": false,
			"summary": gin.H{
				"cdk_code":                cdk.Code,
				"cdk_status":              cdk.Status,
				"email":                   "",
				"redemption_status":       cdk.Status,
				"plan_type":               cdk.PlanType,
				"plan_label":              cdk.PlanLabel,
				"has_active_subscription": false,
				"will_renew":              false,
				"active_until":            nil,
				"credential_purged":       false,
				"status_message":          msg,
			},
			"invoices": []gin.H{},
			"notice":   "隐私安全声明：原始登录凭证在充值完成瞬间即彻底销毁。",
		})
		return
	}

	cdkStatus := order.Status
	if hasCDK && cdk.Status != "" {
		cdkStatus = cdk.Status
	}

	invoices := []gin.H{}
	if order.InvoiceNumber != "" && order.Status == "completed" {
		invoices = append(invoices, gin.H{
			"id":          order.InvoiceNumber,
			"number":      order.InvoiceNumber,
			"paid":        true,
			"status":      order.Status,
			"created_at":  order.UpdatedAt,
			"description": order.PlanLabel,
		})
	}

	devID := strings.TrimSpace(c.GetHeader("X-Redemption-Device"))
	displayEmail := order.MaskedEmail
	if order.DeviceID == "" || devID != order.DeviceID {
		displayEmail = crypto.MaskEmail(order.MaskedEmail)
	}

	statusMsg := strings.TrimSpace(order.UserMessage)
	if cdkStatus == "unused" && order.Status != "completed" {
		if statusMsg == "" {
			statusMsg = "上次提交未产生扣款，卡密额度已自动恢复为「未使用」，请直接前往卡密兑换页重新提交。"
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"auth_source":       "upstream_order",
		"billing_available": order.Status == "completed",
		"summary": gin.H{
			"cdk_code":                code,
			"cdk_status":              cdkStatus,
			"email":                   displayEmail,
			"redemption_status":       order.Status,
			"plan_type":               order.PlanType,
			"plan_label":              order.PlanLabel,
			"has_active_subscription": order.Status == "completed",
			"will_renew":              order.WillRenew,
			"active_until":            order.ActiveUntil,
			"credential_purged":       order.CredentialPurged,
			"status_message":          statusMsg,
		},
		"invoices": invoices,
		"notice":   "隐私安全声明：原始登录凭证已在充值完成瞬间销毁。",
	})
}

func (s *ServerDeps) formatOrderResponse(order *store.RedemptionOrder) gin.H {
	publicOrder := gin.H{
		"redemption_token":     order.RedemptionToken,
		"cdk_code":             order.CDKCode,
		"product":              order.Product,
		"plan_type":            order.PlanType,
		"plan_label":           order.PlanLabel,
		"status":               order.Status,
		"stage":                order.Stage,
		"message":              order.UserMessage,
		"account_risk_blocked": strings.Contains(order.UserMessage, engine.AccountRiskDisplayPrefix),
		"account_email":        order.MaskedEmail,
		"active_until":         order.ActiveUntil,
		"will_renew":           order.WillRenew,
		"credential_purged":    order.CredentialPurged,
		"created_at":           order.CreatedAt,
		"updated_at":           order.UpdatedAt,
	}
	return gin.H{
		"redemption_token": order.RedemptionToken,
		"order":            publicOrder,
		"events":           []gin.H{},
	}
}

func formatCDKLookupItem(cdk *store.CDKey) gin.H {
	msg := "卡密未使用，可正常兑换"
	canResubmit := cdk.Status == "unused"
	switch cdk.Status {
	case "used":
		msg = "已完成充值核销"
	case "processing":
		msg = "正在异步充值处理中"
	case "failed":
		if cdk.CardOpenCount > 0 {
			msg = "上次充值触发上游支付拒付，已锁定防重复扣费，请联系客服复核处理"
		} else {
			msg = "上次充值未成功（未消耗开卡额度），支持代理自助换卡或联系客服重置"
		}
	case "disabled":
		msg = "已被管理员停用"
	case "swapped":
		msg = "已通过代理售后置换为新卡密"
	}
	return gin.H{
		"cdk_code":      cdk.Code,
		"status":        cdk.Status,
		"used":          cdk.Status == "used",
		"can_resubmit":  canResubmit,
		"account_email": crypto.MaskEmail(cdk.MaskedEmail),
		"product":       cdk.Product,
		"plan":          cdk.PlanLabel,
		"region":        cdk.Region,
		"used_at":       cdk.UsedAt,
		"message":       msg,
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
