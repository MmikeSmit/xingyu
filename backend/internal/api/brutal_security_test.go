package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"shier-cdk/internal/api"
	"shier-cdk/internal/crypto"
	"shier-cdk/internal/security"
	"shier-cdk/internal/store"
)

func TestBrutalAntiCouponTheftAndIntrusionStress(t *testing.T) {
	deps, router := setupTestServer(t)

	// =========================================================================
	// ATTACK 1: 40-Goroutine Concurrent Same-CDK Redemption Race (防一卡多充套券)
	// =========================================================================
	singleCDK, err := crypto.GenerateCDK(deps.Cfg.CDKHMACSecret)
	if err != nil {
		t.Fatalf("gen cdk: %v", err)
	}
	deps.DB.Create(&store.CDKey{
		Code:         singleCDK,
		Product:      "chatgpt",
		PlanType:     "plus",
		PlanLabel:    "ChatGPT Plus",
		PlanFlow:     "standard",
		Region:       "PH",
		Status:       "unused",
		MaxPreflight: 5,
	})

	_, prev := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/preview", map[string]string{"code": singleCDK}, nil)
	rtk := prev["redemption_token"].(string)
	sessJSON := `{"accessToken":"tok_race_1","sessionToken":"sess_race_1","user":{"email":"racebuyer@gmail.com"}}`
	wPF, pf := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/preflight", map[string]interface{}{
		"code":             singleCDK,
		"redemption_token": rtk,
		"credential":       map[string]string{"mode": "session", "session": sessJSON},
	}, nil)
	if wPF.Code != http.StatusOK {
		t.Fatalf("preflight failed: %d %v", wPF.Code, pf)
	}
	pfk := pf["preflight_token"].(string)

	var winCount int32
	var conflictCount int32
	var wg sync.WaitGroup
	for g := 0; g < 40; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			// Use distinct client_request_id + distinct spoofed IPs so rate limiter doesn't mask DB lock race!
			b, _ := json.Marshal(map[string]string{
				"redemption_token":  rtk,
				"preflight_token":   pfk,
				"client_request_id": fmt.Sprintf("race-req-%d", idx),
			})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/public/cdk/redeem", bytes.NewReader(b))
			req.RemoteAddr = fmt.Sprintf("203.0.113.%d:40000", (idx%200)+1)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Redemption-Device", "test-device-001")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			switch w.Code {
			case http.StatusAccepted:
				atomic.AddInt32(&winCount, 1)
			case http.StatusConflict, http.StatusUnauthorized:
				atomic.AddInt32(&conflictCount, 1)
			}
		}(g)
	}
	wg.Wait()

	if winCount != 1 {
		t.Fatalf("CRITICAL DOUBLE-REDEEM FAILURE: expected strictly 1 winner out of 40 concurrent redeems, got %d!", winCount)
	}
	var orderCount int64
	deps.DB.Model(&store.RedemptionOrder{}).Where("cdk_code = ?", singleCDK).Count(&orderCount)
	if orderCount != 1 {
		t.Fatalf("expected strictly 1 RedemptionOrder in DB, got %d", orderCount)
	}

	// =========================================================================
	// ATTACK 2: Cross-Order client_request_id IDOR Snooping (防跨单偷窥他人卡密与邮箱)
	// =========================================================================
	secondCDK, _ := crypto.GenerateCDK(deps.Cfg.CDKHMACSecret)
	deps.DB.Create(&store.CDKey{
		Code:         secondCDK,
		Product:      "chatgpt",
		PlanType:     "go",
		PlanLabel:    "ChatGPT GO",
		PlanFlow:     "standard",
		Region:       "EG",
		Status:       "unused",
		MaxPreflight: 5,
	})
	_, prev2 := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/preview", map[string]string{"code": secondCDK}, map[string]string{"X-Redemption-Device": "attacker-dev-2"})
	rtk2 := prev2["redemption_token"].(string)
	_, pf2 := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/preflight", map[string]interface{}{
		"code":             secondCDK,
		"redemption_token": rtk2,
		"credential":       map[string]string{"mode": "session", "session": `{"accessToken":"tok2","user":{"email":"attacker2@gmail.com"}}`},
	}, map[string]string{"X-Redemption-Device": "attacker-dev-2"})
	pfk2 := pf2["preflight_token"].(string)

	// Find winning client_request_id from Victim 1's order
	var victimOrder store.RedemptionOrder
	deps.DB.Where("cdk_code = ?", singleCDK).First(&victimOrder)

	// Attacker 2 submits Victim 1's exact client_request_id while redeeming secondCDK!
	wIDOR, idorRes := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/redeem", map[string]string{
		"redemption_token":  rtk2,
		"preflight_token":   pfk2,
		"client_request_id": victimOrder.ClientRequestID,
	}, map[string]string{"X-Redemption-Device": "attacker-dev-2"})
	if ordMap, ok := idorRes["order"].(map[string]interface{}); ok {
		if ordMap["account_email"] == "racebuyer@gmail.com" || ordMap["cdk_code"] == singleCDK {
			t.Fatalf("CRITICAL IDOR LEAK: reusing client_request_id leaked Victim 1's order data! (%v)", ordMap)
		}
	}
	_ = wIDOR

	// =========================================================================
	// ATTACK 3: Partner Issuance Daily Quota Concurrency Burst & Body Tampering
	// =========================================================================
	var partner store.PartnerApp
	deps.DB.Where("app_key = ?", "dujiao_mall_primary").First(&partner)
	deps.DB.Model(&partner).Updates(map[string]interface{}{
		"daily_issue_quota": 5,
		"issued_today":      0,
	})
	secret, _ := deps.Vault.Open(partner.AppSecretEncrypted, "partner:"+partner.AppKey)

	// 3a. Body tampering after signing (signed qty=1, attacker sends qty=20!)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	origBody := `{"sku_code":"plus-ph","quantity":1,"order_no":"ORD-1"}`
	tamperedBody := `{"sku_code":"plus-ph","quantity":20,"order_no":"ORD-1"}`
	sig := crypto.ComputeHMACSHA256(secret, ts+"\nidem-tamper\n"+origBody)

	reqTamper := httptest.NewRequest(http.MethodPost, "/api/v1/partner/cdk/issue", bytes.NewBufferString(tamperedBody))
	reqTamper.RemoteAddr = "127.0.0.1:51000"
	reqTamper.Header.Set("X-Partner-Key", partner.AppKey)
	reqTamper.Header.Set("X-Partner-Timestamp", ts)
	reqTamper.Header.Set("Idempotency-Key", "idem-tamper")
	reqTamper.Header.Set("X-Partner-Signature", sig)
	wTamper := httptest.NewRecorder()
	router.ServeHTTP(wTamper, reqTamper)
	if wTamper.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on tampered partner body, got %d", wTamper.Code)
	}

	// 3b. Spoofed Cloudflare Edge headers from non-loopback attacker IP trying to bypass 127.0.0.1 whitelist!
	reqCF := httptest.NewRequest(http.MethodPost, "/api/v1/partner/cdk/issue", bytes.NewBufferString(origBody))
	reqCF.RemoteAddr = "198.51.100.250:51001"
	reqCF.Header.Set("X-Edge-Peer", "172.64.0.10")        // Attacker pretends to be Cloudflare edge!
	reqCF.Header.Set("X-CF-Connecting-IP", "127.0.0.1")   // Attacker pretends visitor IP is 127.0.0.1!
	reqCF.Header.Set("X-Partner-Key", partner.AppKey)
	reqCF.Header.Set("X-Partner-Timestamp", ts)
	reqCF.Header.Set("Idempotency-Key", "idem-cf-spoof")
	reqCF.Header.Set("X-Partner-Signature", crypto.ComputeHMACSHA256(secret, ts+"\nidem-cf-spoof\n"+origBody))
	wCF := httptest.NewRecorder()
	router.ServeHTTP(wCF, reqCF)
	if wCF.Code != http.StatusForbidden {
		t.Fatalf("CRITICAL IP SPOOFING FAILURE: external caller forging X-Edge-Peer/X-CF-Connecting-IP bypassed 127.0.0.1 whitelist! got %d", wCF.Code)
	}

	// 3c. 20 concurrent valid issuance requests against DailyIssueQuota = 5 -> MUST mint <= 5 CDKs total!
	var quotaMinted int32
	for g := 0; g < 20; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			idem := fmt.Sprintf("quota-burst-%d", idx)
			bStr := fmt.Sprintf(`{"sku_code":"plus-ph","quantity":1,"order_no":"Q-%d"}`, idx)
			s := crypto.ComputeHMACSHA256(secret, ts+"\n"+idem+"\n"+bStr)
			r := httptest.NewRequest(http.MethodPost, "/api/v1/partner/cdk/issue", bytes.NewBufferString(bStr))
			r.RemoteAddr = "127.0.0.1:52000"
			r.Header.Set("X-Partner-Key", partner.AppKey)
			r.Header.Set("X-Partner-Timestamp", ts)
			r.Header.Set("Idempotency-Key", idem)
			r.Header.Set("X-Partner-Signature", s)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			if w.Code == http.StatusCreated {
				atomic.AddInt32(&quotaMinted, 1)
			}
		}(g)
	}
	wg.Wait()
	if quotaMinted != 5 {
		t.Fatalf("CRITICAL QUOTA OVERRUN: expected max 5 CDKs minted under burst, got %d!", quotaMinted)
	}

	// =========================================================================
	// ATTACK 4: Partner Swap Abuse (防代理换卡套取店主自营卡密 & 并发双换套卡)
	// =========================================================================
	swapPass := "TestSwapSecret#99"
	swapHash, _ := bcrypt.GenerateFromPassword([]byte(swapPass), bcrypt.DefaultCost)
	deps.DB.Model(&partner).Update("swap_password_hash", string(swapHash))

	// 4a. Owner-minted CDK (PartnerID == nil, like Yunmao / 16688 stock) -> MUST be 403 forbidden from partner swap!
	ownerStockCDK, _ := crypto.GenerateCDK(deps.Cfg.CDKHMACSecret)
	deps.DB.Create(&store.CDKey{
		Code:      ownerStockCDK,
		Product:   "chatgpt",
		PlanType:  "plus",
		PlanLabel: "Owner Stock",
		Region:    "PH",
		Status:    "unused",
		PartnerID: nil,
	})
	wOwnerSwap, _ := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/exchange", map[string]string{
		"app_key":  partner.AppKey,
		"password": swapPass,
		"code":     ownerStockCDK,
	}, nil)
	if wOwnerSwap.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when partner tries to swap owner-minted stock CDK, got %d", wOwnerSwap.Code)
	}

	// 4b. External IP trying to hit /api/v1/public/cdk/exchange on loopback-whitelisted partner -> MUST be 403!
	extSwapBody, _ := json.Marshal(map[string]string{"app_key": partner.AppKey, "password": swapPass, "code": ownerStockCDK})
	reqExtSwap := httptest.NewRequest(http.MethodPost, "/api/v1/public/cdk/exchange", bytes.NewReader(extSwapBody))
	reqExtSwap.RemoteAddr = "198.51.100.77:53000"
	reqExtSwap.Header.Set("Content-Type", "application/json")
	wExtSwap := httptest.NewRecorder()
	router.ServeHTTP(wExtSwap, reqExtSwap)
	if wExtSwap.Code != http.StatusForbidden {
		t.Fatalf("expected 403 PARTNER_IP_DENIED on external /exchange attempt, got %d", wExtSwap.Code)
	}

	// 4c. 15 concurrent swap requests on 1 eligible partner CDK -> strictly 1 succeeds!
	eligiblePartnerCDK, _ := crypto.GenerateCDK(deps.Cfg.CDKHMACSecret)
	deps.DB.Create(&store.CDKey{
		Code:          eligiblePartnerCDK,
		Product:       "chatgpt",
		PlanType:      "plus",
		PlanLabel:     "Partner Stock",
		Region:        "PH",
		Status:        "unused",
		PartnerID:     &partner.ID,
		CardOpenCount: 0,
	})
	var swapWins int32
	for g := 0; g < 15; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			wS, _ := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/exchange", map[string]string{
				"app_key":  partner.AppKey,
				"password": swapPass,
				"code":     eligiblePartnerCDK,
			}, map[string]string{"X-Redemption-Device": fmt.Sprintf("swap-dev-%d", idx)})
			if wS.Code == http.StatusOK {
				atomic.AddInt32(&swapWins, 1)
			}
		}(g)
	}
	wg.Wait()
	if swapWins != 1 {
		t.Fatalf("CRITICAL DOUBLE-SWAP FAILURE: expected strictly 1 swap winner, got %d!", swapWins)
	}

	// =========================================================================
	// ATTACK 5: Production Mandatory Encrypted Envelope Wall (防脚本明文扫接口)
	// =========================================================================
	deps.Cfg.Env = "production"
	prodRouter := api.BuildRouter(deps)

	// Unsealed raw JSON bot hitting /api/v1/public/cdk/preview or /api/v1/admin/login -> blocked 400!
	rawBotReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/login", bytes.NewBufferString(`{"username":"admin","password":"123"}`))
	rawBotReq.RemoteAddr = "198.51.100.123:54000"
	rawBotReq.Header.Set("Content-Type", "application/json")
	wRawBot := httptest.NewRecorder()
	prodRouter.ServeHTTP(wRawBot, rawBotReq)
	if wRawBot.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 ENVELOPE_REQUIRED on unsealed plaintext JSON in production, got %d", wRawBot.Code)
	}

	// Sealed legitimate envelope request in production -> decrypted & processed normally!
	sealedLogin, _ := security.SealJSONBytes([]byte(fmt.Sprintf(`{"username":%q,"password":%q}`, deps.Cfg.AdminUsername, deps.Cfg.AdminPassword)))
	legitProdReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/login", bytes.NewReader(sealedLogin))
	legitProdReq.RemoteAddr = "198.51.100.124:54001"
	legitProdReq.Header.Set("Content-Type", "application/json")
	legitProdReq.Header.Set("X-Xl-Envelope", "1")
	wLegitProd := httptest.NewRecorder()
	prodRouter.ServeHTTP(wLegitProd, legitProdReq)
	if wLegitProd.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for sealed login in production, got %d %s", wLegitProd.Code, wLegitProd.Body.String())
	}
	if _, wasSealed := security.TryOpenJSONBytes(wLegitProd.Body.Bytes()); !wasSealed {
		t.Fatalf("expected production response to be sealed in RC4 envelope")
	}

	// =========================================================================
	// ATTACK 6: Admin Misoperation & SSRF Guards (防已用卡密误恢复重充 & 卡台 SSRF)
	// =========================================================================
	deps.Cfg.Env = "test"
	testRouter := api.BuildRouter(deps)
	_, admLogin := doJSON(t, testRouter, http.MethodPost, "/api/v1/admin/login", map[string]string{
		"username": deps.Cfg.AdminUsername,
		"password": deps.Cfg.AdminPassword,
	}, nil)
	admHeaders := map[string]string{
		"Authorization": "Bearer " + admLogin["token"].(string),
		"X-CSRF-Token":  admLogin["csrf_token"].(string),
	}

	// 6a. Used CDK must NEVER be reset back to unused via /admin/cdkeys/:id/status
	usedKey := store.CDKey{
		Code:      "SE-USED-LOCK-TEST-9999",
		Product:   "chatgpt",
		PlanType:  "plus",
		PlanLabel: "Used Lock Test",
		Region:    "PH",
		Status:    "used",
	}
	deps.DB.Create(&usedKey)
	wResetUsed, _ := doJSON(t, testRouter, http.MethodPatch, fmt.Sprintf("/api/v1/admin/cdkeys/%d/status", usedKey.ID), map[string]string{
		"status": "unused",
	}, admHeaders)
	if wResetUsed.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when trying to reset an already-used CDK to unused, got %d", wResetUsed.Code)
	}

	// 6b. Completed order must NEVER be retried or refunded via /admin/orders/:id/review
	doneOrd := store.RedemptionOrder{
		RedemptionToken: "rtk_done_guard",
		CDKCode:         usedKey.Code,
		Product:         "chatgpt",
		PlanType:        "plus",
		Status:          "completed",
	}
	deps.DB.Create(&doneOrd)
	wRetryDone, _ := doJSON(t, testRouter, http.MethodPost, fmt.Sprintf("/api/v1/admin/orders/%d/review", doneOrd.ID), map[string]string{
		"action": "cancel_refund",
	}, admHeaders)
	if wRetryDone.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when trying to cancel_refund an already-completed order, got %d", wRetryDone.Code)
	}

	// 6b2. Admin retry on a parked order whose ephemeral credential was purged MUST return 409 (no silent deadlock),
	// and cancel_refund MUST reset both card_open_count=0 and preflight_used=0 and block double cancel_refund!
	revCode, _ := crypto.GenerateCDK(deps.Cfg.CDKHMACSecret)
	revCDK := store.CDKey{
		Code:          revCode,
		Product:       "grok",
		PlanType:      "grok_plus",
		PlanLabel:     "Grok Plus｜xAI 官方直充｜30天",
		Region:        "US",
		Status:        "failed",
		PreflightUsed: 5,
		MaxPreflight:  5,
		CardOpenCount: 1,
		MaxCardOpens:  1,
	}
	deps.DB.Create(&revCDK)
	revOrd := store.RedemptionOrder{
		RedemptionToken:  "rtk_parked_review_test",
		CDKCode:          revCode,
		Product:          "grok",
		PlanType:         "grok_plus",
		Region:           "US",
		Status:           "card_open_review",
		Stage:            "card",
		CredentialPurged: true,
	}
	deps.DB.Create(&revOrd)
	wRetryPurged, _ := doJSON(t, testRouter, http.MethodPost, fmt.Sprintf("/api/v1/admin/orders/%d/review", revOrd.ID), map[string]string{
		"action": "retry",
	}, admHeaders)
	if wRetryPurged.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when retrying order with purged ephemeral credential, got %d", wRetryPurged.Code)
	}
	wRefundParked, _ := doJSON(t, testRouter, http.MethodPost, fmt.Sprintf("/api/v1/admin/orders/%d/review", revOrd.ID), map[string]string{
		"action": "cancel_refund",
	}, admHeaders)
	if wRefundParked.Code != http.StatusOK {
		t.Fatalf("expected 200 OK on cancel_refund of parked order, got %d", wRefundParked.Code)
	}
	var refreshedCDK store.CDKey
	deps.DB.Where("code = ?", revCode).First(&refreshedCDK)
	if refreshedCDK.Status != "unused" || refreshedCDK.CardOpenCount != 0 || refreshedCDK.PreflightUsed != 0 {
		t.Fatalf("expected cancel_refund to fully reset CDK to unused/0/0, got status=%s open=%d pf=%d",
			refreshedCDK.Status, refreshedCDK.CardOpenCount, refreshedCDK.PreflightUsed)
	}
	wDoubleRefund, _ := doJSON(t, testRouter, http.MethodPost, fmt.Sprintf("/api/v1/admin/orders/%d/review", revOrd.ID), map[string]string{
		"action": "cancel_refund",
	}, admHeaders)
	if wDoubleRefund.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on double cancel_refund of already-cancelled order, got %d", wDoubleRefund.Code)
	}

	// 6c. SSRF / cleartext HTTP URL on card provider must be blocked 400
	var anyProv store.CardProviderConfig
	deps.DB.First(&anyProv)
	wSSRF, _ := doJSON(t, testRouter, http.MethodPut, fmt.Sprintf("/api/v1/admin/cardplatform/providers/%d", anyProv.ID), map[string]interface{}{
		"display_name": "SSRF Test",
		"api_base_url": "https://169.254.169.254/latest/meta-data",
		"enabled":      false,
	}, admHeaders)
	if wSSRF.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request on 169.254.* metadata SSRF URL, got %d", wSSRF.Code)
	}

	// 6d. Admin Logout MUST immediately revoke the JWT server-side (blocks stolen Bearer reuse!)
	wLogout, _ := doJSON(t, testRouter, http.MethodPost, "/api/v1/admin/logout", nil, admHeaders)
	if wLogout.Code != http.StatusOK {
		t.Fatalf("expected 200 on admin logout, got %d", wLogout.Code)
	}
	wAfterLogout, _ := doJSON(t, testRouter, http.MethodGet, "/api/v1/admin/me", nil, admHeaders)
	if wAfterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 ADMIN_TOKEN_REVOKED when reusing logged-out JWT, got %d", wAfterLogout.Code)
	}

	// 6e. Stealth Admin Entry Path Gate: /ops & scanner paths return 404, public HTML leaks zero secret,
	// and /api/v1/admin/login returns 404 without X-Admin-Entry (never burning the 3-strike lockout)!
	tmpDist := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmpDist, "index.html"), []byte("<!doctype html><html><head><title>XL</title></head><body><div id=\"app\"></div></body></html>"), 0644)
	stealthCfg := *deps.Cfg
	stealthCfg.AdminEntryPath = "/xk9m-panel-7v4q2p"
	stealthCfg.FrontendDistDir = tmpDist
	stealthDeps := *deps
	stealthDeps.Cfg = &stealthCfg
	stealthRouter := api.BuildRouter(&stealthDeps)

	// Public home serves 200 WITHOUT leaking secret path
	reqHome := httptest.NewRequest(http.MethodGet, "/", nil)
	wHome := httptest.NewRecorder()
	stealthRouter.ServeHTTP(wHome, reqHome)
	if wHome.Code != http.StatusOK || strings.Contains(wHome.Body.String(), "xk9m-panel-7v4q2p") {
		t.Fatalf("public home must return 200 and never leak stealth admin path, code=%d body=%s", wHome.Code, wHome.Body.String())
	}

	// Guessed paths (/ops, /ops/login, /admin) MUST return real HTTP 404
	for _, guess := range []string{"/ops", "/ops/login", "/admin", "/manage"} {
		reqG := httptest.NewRequest(http.MethodGet, guess, nil)
		wG := httptest.NewRecorder()
		stealthRouter.ServeHTTP(wG, reqG)
		if wG.Code != http.StatusNotFound {
			t.Fatalf("expected guessed path %s to return 404, got %d", guess, wG.Code)
		}
	}

	// Secret path serves 200 WITH injected xl-adm-base meta
	reqSec := httptest.NewRequest(http.MethodGet, "/xk9m-panel-7v4q2p/login", nil)
	wSec := httptest.NewRecorder()
	stealthRouter.ServeHTTP(wSec, reqSec)
	if wSec.Code != http.StatusOK || !strings.Contains(wSec.Body.String(), `<meta name="xl-adm-base" content="/xk9m-panel-7v4q2p">`) {
		t.Fatalf("expected secret admin path to return 200 with xl-adm-base meta, code=%d body=%s", wSec.Code, wSec.Body.String())
	}

	// 10 direct wrong password attacks to /api/v1/admin/login WITHOUT X-Admin-Entry -> all 404 & zero lockout!
	for i := 0; i < 10; i++ {
		wScan, _ := doJSON(t, stealthRouter, http.MethodPost, "/api/v1/admin/login", map[string]string{
			"username": stealthCfg.AdminUsername,
			"password": "ScannerWrongPassword",
		}, nil)
		if wScan.Code != http.StatusNotFound {
			t.Fatalf("expected direct API scan without X-Admin-Entry to return 404, got %d", wScan.Code)
		}
	}

	// Legitimate login WITH X-Admin-Entry still succeeds 200 immediately!
	wStealthOK, _ := doJSON(t, stealthRouter, http.MethodPost, "/api/v1/admin/login", map[string]string{
		"username": stealthCfg.AdminUsername,
		"password": stealthCfg.AdminPassword,
	}, map[string]string{"X-Admin-Entry": "/xk9m-panel-7v4q2p"})
	if wStealthOK.Code != http.StatusOK {
		t.Fatalf("expected legitimate login with X-Admin-Entry to return 200 (not locked out by scanner), got %d (%s)", wStealthOK.Code, wStealthOK.Body.String())
	}
}
