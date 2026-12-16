package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"shier-cdk/internal/cardplatform"
	"shier-cdk/internal/store"
)

// HandleCardPlatformWebhook processes XXXCard's official X-Signature (HMAC-SHA256) webhooks:
// - event: "card_transaction" (DECLINED feeds our Decline-Rate Circuit Breaker; COMPLETE reconciles order)
// - event: "card_operation" (open_card / recharge / delete / refund async confirmations)
// - event: "balance_change" & "card_fee" (audit trail for decline_fee / small_tx_fee alerts)
func (s *ServerDeps) HandleCardPlatformWebhook(c *gin.Context) {
	sigHeader := strings.TrimSpace(c.GetHeader("X-Signature"))
	if sigHeader == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "missing X-Signature header"})
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(c.Request.Body, 256*1024))
	if err != nil || len(rawBody) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"message": "invalid body"})
		return
	}

	var provider store.CardProviderConfig
	if err := s.DB.Where("provider_code = ?", "xxxcard_openapi").First(&provider).Error; err != nil || provider.WebhookSecretEncrypted == "" {
		c.JSON(http.StatusServiceUnavailable, gin.H{"message": "webhook secret not configured"})
		return
	}

	whSecret, err := s.Vault.Open(provider.WebhookSecretEncrypted, "whsec:xxxcard_openapi")
	if err != nil || !cardplatform.VerifyZovoWebhook(whSecret, rawBody, sigHeader) {
		s.DB.Create(&store.AuditLog{
			ActorType: "security",
			ActorName: "xxxcard_webhook",
			Action:    "WEBHOOK_SIGNATURE_REJECTED",
			Target:    "cardplatform_webhook",
			ClientIP:  c.ClientIP(),
			Detail:    "X-Signature HMAC-SHA256 校验未通过",
		})
		c.JSON(http.StatusUnauthorized, gin.H{"message": "invalid X-Signature"})
		return
	}

	var payload struct {
		Event            string  `json:"event"`
		OrderID          int64   `json:"order_id"`
		ClientRequestID  string  `json:"client_request_id"`
		AuthID           string  `json:"auth_id"`
		VMCardID         string  `json:"vm_card_id"`
		CardNumber       string  `json:"card_number"`
		Status           string  `json:"status"` // PENDING, COMPLETE, DECLINED
		Type             string  `json:"type"`
		Operation        string  `json:"operation"`
		FeeType          string  `json:"fee_type"`
		Amount           float64 `json:"amount"`
		AuthAmount       float64 `json:"auth_amount"`
		AuthCurrency     string  `json:"auth_currency"`
		MerchantName     string  `json:"merchant_name"`
		Description      string  `json:"description"`
		FailedReason     string  `json:"failed_reason"`
		BalanceAfter     float64 `json:"balance_after"`
	}
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "invalid json"})
		return
	}

	switch payload.Event {
	case "card_transaction":
		bin := ""
		if len(payload.CardNumber) >= 6 {
			bin = payload.CardNumber[:6]
		}
		upperStatus := strings.ToUpper(payload.Status)
		if payload.AuthID != "" && s.State != nil && (upperStatus == "DECLINED" || upperStatus == "COMPLETE") {
			dedupKey := "zovo_wh_tx:" + strings.TrimSpace(payload.AuthID) + ":" + upperStatus
			if s.State.IncrWindow(c.Request.Context(), dedupKey, 24*time.Hour) > 1 {
				c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "duplicate_ignored"})
				return
			}
		}
		if upperStatus == "DECLINED" {
			// Feed live upstream decline straight into our Decline-Rate Circuit Breaker!
			// Remember XXXCard charges $0.30 DTF after 3 declines — tripping early saves real money & API access!
			tripped, reason := s.Breaker.RecordOutcome(c.Request.Context(), bin, "", "", false)
			detail := fmt.Sprintf("上游卡台推送拒付: BIN=%s 商户=%s 原因=%s", bin, payload.MerchantName, payload.FailedReason)
			if tripped {
				detail += " -> 已触发熔断器: " + reason
			}
			s.DB.Create(&store.AuditLog{
				ActorType: "security",
				ActorName: "xxxcard_webhook",
				Action:    "CARD_TX_DECLINED",
				Target:    payload.VMCardID,
				ClientIP:  c.ClientIP(),
				Detail:    detail,
			})
		} else if upperStatus == "COMPLETE" {
			s.Breaker.RecordOutcome(c.Request.Context(), bin, "", "", true)
		}

	case "card_fee":
		s.DB.Create(&store.AuditLog{
			ActorType: "system",
			ActorName: "xxxcard_webhook",
			Action:    "XXXCARD_FEE_CHARGED",
			Target:    payload.FeeType,
			ClientIP:  c.ClientIP(),
			Detail:    fmt.Sprintf("卡台扣取附加费类型=%s 金额=$%.2f", payload.FeeType, payload.Amount),
		})

	case "card_operation":
		s.DB.Create(&store.AuditLog{
			ActorType: "system",
			ActorName: "xxxcard_webhook",
			Action:    "XXXCARD_CARD_OP_" + strings.ToUpper(payload.Operation),
			Target:    payload.VMCardID,
			ClientIP:  c.ClientIP(),
			Detail:    fmt.Sprintf("状态=%s 余额=$%.2f", payload.Status, payload.BalanceAfter),
		})

	case "gpt_direct.completed", "gpt_direct.failed", "gpt_direct.cancelled":
		if payload.OrderID > 0 && s.Pipeline != nil {
			var ord store.RedemptionOrder
			if s.DB.Where("upstream_direct_order_id = ?", payload.OrderID).Order("id desc").First(&ord).Error == nil {
				_, _ = s.Pipeline.ReconcileUpstreamDirectOrder(c.Request.Context(), &ord)
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "ok"})
}
