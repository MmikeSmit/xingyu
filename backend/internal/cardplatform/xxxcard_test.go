package cardplatform_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"shier-cdk/internal/cardplatform"
)

func TestXXXCardOpenAPIv1Protocol(t *testing.T) {
	var openedProduct string
	var openedAmount float64
	var gotIdemKey string
	var deletedCalled bool
	spendable := 45.00

	mockZovo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "sk_live_zovo_test" || r.Header.Get("X-App-Id") != "ak_test_01" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"code": 401, "error_code": "INVALID_API_KEY", "msg": "密钥错误",
			})
			return
		}

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/openapi/v1/xxx-balance":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"code": 0,
				"msg":  "ok",
				"data": map[string]interface{}{
					"balance":                spendable + 20.00,
					"spendable_balance":      spendable,
					"account_reserve_amount": 20.00,
					"currency":               "USD",
				},
			})

		case r.Method == http.MethodPost && r.URL.Path == "/openapi/v1/xxx-cards/open":
			gotIdemKey = r.Header.Get("Idempotency-Key")
			var body struct {
				ProductCode string  `json:"product_code"`
				InitAmount  float64 `json:"init_amount"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			openedProduct = body.ProductCode
			openedAmount = body.InitAmount
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"code": 0,
				"msg":  "ok",
				"data": map[string]interface{}{
					"id":          8801,
					"vm_card_id":  "vm_998877",
					"card_number": "5378721234567890",
					"cvv":         "618",
					"expire":      "09/29",
					"status":      "ACTIVE",
				},
			})

		case r.Method == http.MethodDelete && r.URL.Path == "/openapi/v1/xxx-cards/8801":
			deletedCalled = true
			// Simulate XXXCard's async HTTP 202 pending delete + balance refund response
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"code": 0,
				"data": map[string]interface{}{"pending": true},
			})

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockZovo.Close()

	drv := cardplatform.NewXXXCardProvider(mockZovo.URL+"/openapi/v1", "ak_test_01", "sk_live_zovo_test")
	ctx := context.Background()

	// 1. Balance check respects 20U risk reserve (returns spendable_balance = 45.00, not total 65.00!)
	bal, err := drv.GetBalanceUSD(ctx)
	if err != nil || bal != 45.00 {
		t.Fatalf("expected spendable_balance 45.00, got %v err=%v", bal, err)
	}

	// 2. Egypt GO order needing $4.50 on BIN 537872 -> automatically maps to XXX-PROD-01 and bumps init_amount to $10.00 min_amount!
	card, err := drv.CreateAndFundCard(ctx, cardplatform.CreateCardRequest{
		OrderToken: "rtk_test_egypt_01",
		BIN:        "537872",
		AmountUSD:  4.50,
	})
	if err != nil {
		t.Fatalf("CreateAndFundCard failed: %v", err)
	}
	if openedProduct != "XXX-PROD-01" || openedAmount != 10.00 || gotIdemKey != "open-rtk_test_egypt_01" {
		t.Fatalf("unexpected open params: prod=%s amt=%.2f idem=%s", openedProduct, openedAmount, gotIdemKey)
	}
	if card.BIN != "537872" || card.LastFour != "7890" || card.ExpMonth != "09" || card.ExpYear != "2029" {
		t.Fatalf("unexpected parsed card: %+v", card)
	}

	// 3. Post-payment card close sweeps leftover balance via DELETE /xxx-cards/8801 (accepting HTTP 202 pending)
	if err := drv.FreezeOrCloseCard(ctx, card.CardID); err != nil || !deletedCalled {
		t.Fatalf("expected DELETE /xxx-cards/8801 to succeed on 202, err=%v deleted=%v", err, deletedCalled)
	}

	// 4. Low spendable balance check (e.g. $30.38 total - $20 reserve = $10.38 spendable < $10 min_load + $1.50 open_fee!)
	spendable = 10.38
	_, err = drv.CreateAndFundCard(ctx, cardplatform.CreateCardRequest{
		OrderToken: "rtk_low_bal",
		BIN:        "537872",
		AmountUSD:  10.00,
	})
	if !errors.Is(err, cardplatform.ErrInsufficientBalance) {
		t.Fatalf("expected ErrInsufficientBalance when spendable=$10.38 < $11.50, got %v", err)
	}

	// 5. Webhook X-Signature HMAC-SHA256 verification
	whSecret := "whsec_zovo_secret_99"
	rawPayload := []byte(`{"event":"card_transaction","status":"DECLINED","card_number":"5378721234567890"}`)
	mac := hmac.New(sha256.New, []byte(whSecret))
	mac.Write(rawPayload)
	sig := hex.EncodeToString(mac.Sum(nil))
	if !cardplatform.VerifyZovoWebhook(whSecret, rawPayload, sig) {
		t.Fatalf("expected valid X-Signature to pass")
	}
	if cardplatform.VerifyZovoWebhook(whSecret, rawPayload, "deadbeef") {
		t.Fatalf("expected forged X-Signature to fail")
	}

	// 6. White-label domain redaction scrubs api.xxx-card.example from error strings
	red := cardplatform.RedactUpstreamDomains(`Post "https://api.xxx-card.example/openapi/v1/xxx-direct/orders": timeout`)
	if red == `Post "https://api.xxx-card.example/openapi/v1/xxx-direct/orders": timeout` {
		t.Fatalf("expected api.xxx-card.example to be scrubbed, got %s", red)
	}
}

func TestXXXCardControlledPoolRechargeAndCancelRenewal(t *testing.T) {
	var rechargedCardID int64
	var rechargedAmount float64
	var syncedLightMax, syncedPro20Max int
	var cancelRenewalCalled bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/openapi/v1/xxx-balance":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"code": 0,
				"data": map[string]interface{}{"balance": 320.0, "spendable_balance": 300.0, "account_reserve_amount": 20.0},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/openapi/v1/xxx-cards/recharge":
			var body struct {
				CardID int64   `json:"card_id"`
				Amount float64 `json:"amount"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			rechargedCardID = body.CardID
			rechargedAmount = body.Amount
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": 0, "msg": "充值成功"})
		case r.Method == http.MethodPut && r.URL.Path == "/openapi/v1/xxx-direct/card-rules":
			var rule cardplatform.ZovoDirectCardRule
			_ = json.NewDecoder(r.Body).Decode(&rule)
			syncedLightMax = rule.LightMaxUses
			syncedPro20Max = rule.Pro20MaxUses
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": 0, "msg": "ok"})
		case r.Method == http.MethodPost && r.URL.Path == "/openapi/v1/xxx-direct/orders/981/cancel-renewal":
			cancelRenewalCalled = true
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"code": 0,
				"data": map[string]interface{}{"order_id": 981, "renewal_status": "success"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	drv := cardplatform.NewXXXCardProvider(srv.URL+"/openapi/v1", "ak_01", "sk_01")
	ctx := context.Background()

	if err := drv.RechargeCard(ctx, "8801|vm_998877", 14.15, "ord_reuse_2"); err != nil {
		t.Fatalf("RechargeCard failed: %v", err)
	}
	if rechargedCardID != 8801 || rechargedAmount != 14.15 {
		t.Fatalf("unexpected recharge payload: id=%d amt=%.2f", rechargedCardID, rechargedAmount)
	}

	if err := drv.SyncDirectCardRule(ctx, cardplatform.ZovoDirectCardRule{
		Product:      "gpt",
		LightMaxUses: 5,
		Pro20MaxUses: 3,
		StrictSelect: true,
	}); err != nil || syncedLightMax != 5 || syncedPro20Max != 3 {
		t.Fatalf("SyncDirectCardRule failed: err=%v light=%d pro20=%d", err, syncedLightMax, syncedPro20Max)
	}

	res, err := drv.CancelDirectOrderRenewal(ctx, 981)
	if err != nil || !cancelRenewalCalled || res.RenewalStatus != "success" {
		t.Fatalf("CancelDirectOrderRenewal failed: err=%v called=%v res=%+v", err, cancelRenewalCalled, res)
	}
}
