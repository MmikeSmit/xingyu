package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"shier-cdk/internal/crypto"
	"shier-cdk/internal/security"
	"shier-cdk/internal/store"
)

var skuPresetCatalog = map[string]struct {
	Product   string
	PlanType  string
	PlanLabel string
	PlanFlow  string
	Region    string
}{
	"plus-ph":          {"chatgpt", "plus", "ChatGPT Plus｜菲区官方卡充｜30天", "standard", "PH"},
	"pro_20x-ph":       {"chatgpt", "pro_20x", "ChatGPT Pro 200｜菲区官方卡充｜30天", "standard", "PH"},
	"pro_50x-cl":       {"chatgpt", "pro_50x", "ChatGPT Pro 500 (50x)｜智利官方卡充｜30天", "standard", "CL"},
	"pro_50x-ph":       {"chatgpt", "pro_50x", "ChatGPT Pro 500 (50x)｜菲区官方卡充｜30天", "standard", "PH"},
	"pro_20x_renew-ph": {"chatgpt", "pro_20x_renew", "ChatGPT Pro 200｜独卡续费绑定｜30天", "card_attach", "PH"},
	"pro_5x-cl":        {"chatgpt", "pro_5x", "ChatGPT Pro 100｜智利官方卡充｜30天", "standard", "CL"},
	"go-eg":            {"chatgpt", "go", "ChatGPT GO｜埃及官方卡充｜30天", "standard", "EG"},
	"claude_pro-us":    {"claude", "claude_pro", "Claude Pro｜美区官方直充｜30天", "standard", "US"},
	"claude_max_5x-us": {"claude", "claude_max_5x", "Claude Max 5x｜美区官方直充｜30天", "standard", "US"},
	"claude_max_20x-us":{"claude", "claude_max_20x", "Claude Max 20x｜美区官方直充｜30天", "standard", "US"},
	"grok_plus-us":     {"grok", "grok_plus", "Grok Plus (含X推特蓝标3合1)｜30天", "standard", "US"},
	"grok_super-us":    {"grok", "supergrok", "SuperGrok｜xAI 官方直充｜30天", "standard", "US"},
	"gemini-pro":       {"gemini", "ai_pro_monthly", "Google Gemini AI Pro｜30天", "standard", "US"},
}

// HandlePartnerIssueCDK is the HMAC-SHA256 authenticated + Idempotency-Key deduplicated endpoint
// for Dujiao-Next storefront or authorized reseller platforms to issue real-time CDKs upon order payment.
func (s *ServerDeps) HandlePartnerIssueCDK(c *gin.Context) {
	partnerVal, _ := c.Get("partner_app")
	partner := partnerVal.(*store.PartnerApp)
	idemKey := c.GetString("idempotency_key")

	// 1. Check IdempotencyRecord first so webhook retries never double-issue CDKs!
	scope := "partner_issue:" + partner.AppKey
	var existingIdem store.IdempotencyRecord
	if err := s.DB.Where("scope = ? AND idem_key = ?", scope, idemKey).First(&existingIdem).Error; err == nil {
		c.Header("Idempotency-Key", idemKey)
		c.Header("X-CDK-Issue-Outcome", "replayed")
		c.Data(existingIdem.ResponseCode, "application/json; charset=utf-8", []byte(existingIdem.ResponseJSON))
		return
	}

	var req struct {
		SKUCode  string `json:"sku_code"`
		Quantity int    `json:"quantity"`
		OrderNo  string `json:"order_no"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.SKUCode == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请提供有效的 sku_code (如 plus-ph, pro_20x-ph, pro_5x-cl, go-eg)"})
		return
	}
	spec, ok := skuPresetCatalog[req.SKUCode]
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"message": "未知的 sku_code: " + req.SKUCode})
		return
	}
	if req.Quantity <= 0 {
		req.Quantity = 1
	}
	if req.Quantity > 20 {
		c.JSON(http.StatusBadRequest, gin.H{"message": "单次幂等实时发卡上限为 20 张"})
		return
	}
	today := time.Now().Format("2006-01-02")
	var errQuota = errors.New("PARTNER_QUOTA_EXCEEDED")

	var issuedCodes []string
	err := s.DB.Transaction(func(tx *gorm.DB) error {
		// Reset daily counter automatically when date rolls over
		tx.Model(&store.PartnerApp{}).
			Where("id = ? AND (quota_date IS NULL OR quota_date != ?)", partner.ID, today).
			Updates(map[string]interface{}{"issued_today": 0, "quota_date": today})

		// Atomic quota enforcement against concurrent bursts
		qRes := tx.Model(&store.PartnerApp{}).
			Where("id = ? AND quota_date = ? AND issued_today + ? <= daily_issue_quota", partner.ID, today, req.Quantity).
			UpdateColumn("issued_today", gorm.Expr("issued_today + ?", req.Quantity))
		if qRes.Error != nil {
			return qRes.Error
		}
		if qRes.RowsAffected == 0 {
			return errQuota
		}

		for i := 0; i < req.Quantity; i++ {
			code, err := crypto.GenerateCDK(s.Cfg.CDKHMACSecret)
			if err != nil {
				return err
			}
			cdk := store.CDKey{
				Code:         code,
				Product:      spec.Product,
				PlanType:     spec.PlanType,
				PlanLabel:    spec.PlanLabel,
				PlanFlow:     spec.PlanFlow,
				Region:       spec.Region,
				Status:       "unused",
				MaxPreflight: s.Cfg.MaxPreflightPerCDK,
				PartnerID:    &partner.ID,
				Note:         "商城订单自动签发 #" + req.OrderNo,
			}
			if err := tx.Create(&cdk).Error; err != nil {
				return err
			}
			issuedCodes = append(issuedCodes, code)
		}

		respPayload := gin.H{
			"order_no":        req.OrderNo,
			"sku_code":        req.SKUCode,
			"plan_label":      spec.PlanLabel,
			"codes":           issuedCodes,
			"idempotency_key": idemKey,
		}
		respBytes, _ := json.Marshal(respPayload)
		if err := tx.Create(&store.IdempotencyRecord{
			Scope:        scope,
			IdemKey:      idemKey,
			ResponseCode: http.StatusCreated,
			ResponseJSON: string(respBytes),
		}).Error; err != nil {
			return err
		}

		tx.Create(&store.AuditLog{
			ActorType: "partner",
			ActorName: partner.AppKey,
			Action:    "PARTNER_ISSUE_CDK",
			Target:    req.SKUCode,
			ClientIP:  c.ClientIP(),
			Detail:    "自动签发卡密 " + strings.Join(issuedCodes, ","),
		})
		return nil
	})
	if err != nil {
		if errors.Is(err, errQuota) {
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error_code": "PARTNER_QUOTA_EXCEEDED",
				"message":    "已超过该代理通道今日最大制卡配额",
			})
			return
		}
		// Handle concurrent duplicate Idempotency-Key race gracefully by replaying committed record
		var raced store.IdempotencyRecord
		if s.DB.Where("scope = ? AND idem_key = ?", scope, idemKey).First(&raced).Error == nil {
			c.Header("Idempotency-Key", idemKey)
			c.Header("X-CDK-Issue-Outcome", "replayed")
			c.Data(raced.ResponseCode, "application/json; charset=utf-8", []byte(raced.ResponseJSON))
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"message": "自动制卡事务失败"})
		return
	}

	c.Header("Idempotency-Key", idemKey)
	c.Header("X-CDK-Issue-Outcome", "created")
	c.JSON(http.StatusCreated, gin.H{
		"order_no":        req.OrderNo,
		"sku_code":        req.SKUCode,
		"plan_label":      spec.PlanLabel,
		"codes":           issuedCodes,
		"idempotency_key": idemKey,
	})
}

// HandlePartnerExchangeCDK lets authorized resellers swap an unused or failed CDK for a fresh one
// using their dedicated AppKey + SwapPassword (hardened with bcrypt + audit logging + rate limiting).
func (s *ServerDeps) HandlePartnerExchangeCDK(c *gin.Context) {
	var req struct {
		AppKey   string `json:"app_key"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Password == "" || req.Code == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请填写代理标识、换卡密码及原卡密"})
		return
	}

	appKey := strings.TrimSpace(req.AppKey)
	if appKey == "" {
		appKey = "dujiao_mall_primary"
	}

	var partner store.PartnerApp
	if err := s.DB.Where("app_key = ? AND enabled = ?", appKey, true).First(&partner).Error; err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "代理账号或换卡密码错误"})
		return
	}
	if !security.MatchIPWhitelist(c.ClientIP(), partner.IPWhitelist) {
		c.JSON(http.StatusForbidden, gin.H{"error_code": "PARTNER_IP_DENIED", "message": "请求来源 IP 不在允许名单内"})
		return
	}
	if partner.SwapPasswordHash == "" || bcrypt.CompareHashAndPassword([]byte(partner.SwapPasswordHash), []byte(req.Password)) != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "代理账号或换卡密码错误"})
		return
	}

	oldCode := crypto.NormalizeCDK(req.Code)
	if !crypto.VerifyCDKFormatAndChecksum(oldCode, s.Cfg.CDKHMACSecret) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "原卡密格式或校验位无效"})
		return
	}

	var oldCDK store.CDKey
	if err := s.DB.Where("code = ?", oldCode).First(&oldCDK).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "未找到该卡密"})
		return
	}
	if oldCDK.PartnerID == nil || *oldCDK.PartnerID != partner.ID {
		c.JSON(http.StatusForbidden, gin.H{"message": "仅允许置换本代理通道签发的卡密"})
		return
	}
	if oldCDK.Status != "unused" && oldCDK.Status != "failed" {
		c.JSON(http.StatusConflict, gin.H{
			"message": "仅允许置换【未使用】或【未开卡失败】状态的卡密，当前状态: " + oldCDK.Status,
		})
		return
	}
	// FINANCIAL GUARD #5: Block automated reseller swap if a real virtual card open fee ($1.50) was already spent on this CDK!
	if oldCDK.CardOpenCount > 0 {
		c.JSON(http.StatusConflict, gin.H{
			"error_code": "CARD_FEE_ALREADY_SPENT",
			"message":    "该卡密在充值时已实际开卡并触发上游支付拒付（已消耗一次开卡成本），不支持自助无限换卡，请联系总后台人工核实目标账号状态",
		})
		return
	}

	newCode, err := crypto.GenerateCDK(s.Cfg.CDKHMACSecret)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "生成新卡密失败"})
		return
	}

	err = s.DB.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&store.CDKey{}).
			Where("id = ? AND partner_id = ? AND status IN ? AND card_open_count = 0", oldCDK.ID, partner.ID, []string{"unused", "failed"}).
			Updates(map[string]interface{}{
				"status":           "swapped",
				"replaced_by_code": newCode,
			})
		if res.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		newCDK := store.CDKey{
			Code:         newCode,
			Product:      oldCDK.Product,
			PlanType:     oldCDK.PlanType,
			PlanLabel:    oldCDK.PlanLabel,
			PlanFlow:     oldCDK.PlanFlow,
			Region:       oldCDK.Region,
			Status:       "unused",
			MaxPreflight: s.Cfg.MaxPreflightPerCDK,
			PartnerID:    &partner.ID,
			Note:         "代理自助售后换卡 (原卡 " + oldCode[:10] + "...)",
		}
		if err := tx.Create(&newCDK).Error; err != nil {
			return err
		}
		tx.Create(&store.AuditLog{
			ActorType: "partner",
			ActorName: partner.AppKey,
			Action:    "PARTNER_SWAP_CDK",
			Target:    oldCode,
			ClientIP:  c.ClientIP(),
			Detail:    "置换出新卡密 " + newCode,
		})
		return nil
	})
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"message": "换卡冲突，请刷新状态后重试"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message":         "售后换卡成功，原卡密已立即作废",
		"old_code_prefix": oldCode[:12] + "****",
		"new_code":        newCode,
		"plan":            oldCDK.PlanLabel,
		"region":          oldCDK.Region,
	})
}
