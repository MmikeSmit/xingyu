package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"shier-cdk/internal/api"
	"shier-cdk/internal/config"
	"shier-cdk/internal/crypto"
	"shier-cdk/internal/engine"
	"shier-cdk/internal/security"
	"shier-cdk/internal/store"
)

func setupTestServer(t *testing.T) (*api.ServerDeps, http.Handler) {
	t.Helper()
	cfg := config.Load()
	cfg.Env = "test"
	cfg.DBDriver = "sqlite"
	cfg.DatabaseURL = filepath.Join(t.TempDir(), "test_cdk.db")
	cfg.RedisAddr = ""
	cfg.TurnstileEnabled = false
	cfg.MaxPreflightPerCDK = 3
	cfg.CircuitBreakerWindow = 10
	cfg.CircuitBreakerMinTx = 3
	cfg.CircuitBreakerMaxRatio = 0.30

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
	turnstile := security.NewTurnstileVerifier(cfg, state)
	pipeline := engine.NewFulfillmentPipeline(cfg, db, state, vault, breaker)

	deps := &api.ServerDeps{
		Cfg:       cfg,
		DB:        db,
		State:     state,
		Vault:     vault,
		Breaker:   breaker,
		Turnstile: turnstile,
		Pipeline:  pipeline,
	}
	return deps, api.BuildRouter(deps)
}

func doJSON(t *testing.T, router http.Handler, method, path string, body interface{}, headers map[string]string) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Redemption-Device", "test-device-001")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var out map[string]interface{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

func TestFullRedemptionAndEphemeralPurge(t *testing.T) {
	deps, router := setupTestServer(t)

	// 1. Admin login + CSRF check
	w, loginRes := doJSON(t, router, http.MethodPost, "/api/v1/admin/login", map[string]string{
		"username": deps.Cfg.AdminUsername,
		"password": deps.Cfg.AdminPassword,
	}, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("admin login failed: %d %v", w.Code, loginRes)
	}
	jwtTok := loginRes["token"].(string)
	csrfTok := loginRes["csrf_token"].(string)

	// Guard #3 test: Admin POST without X-CSRF-Token MUST be rejected with 403!
	wNoCSRF, _ := doJSON(t, router, http.MethodPost, "/api/v1/admin/cdkeys/generate", map[string]interface{}{
		"sku_code": "plus-ph",
		"quantity": 1,
	}, map[string]string{"Authorization": "Bearer " + jwtTok})
	if wNoCSRF.Code != http.StatusForbidden {
		t.Fatalf("expected 403 CSRF rejection without X-CSRF-Token, got %d", wNoCSRF.Code)
	}

	// Admin generate 2 CDKs with valid JWT + CSRF
	wGen, genRes := doJSON(t, router, http.MethodPost, "/api/v1/admin/cdkeys/generate", map[string]interface{}{
		"sku_code": "plus-ph",
		"quantity": 2,
	}, map[string]string{
		"Authorization": "Bearer " + jwtTok,
		"X-CSRF-Token":  csrfTok,
	})
	if wGen.Code != http.StatusCreated {
		t.Fatalf("generate cdk failed: %d %v", wGen.Code, genRes)
	}
	codes := genRes["codes"].([]interface{})
	code1 := codes[0].(string)
	code2 := codes[1].(string)

	// Guard #2 test: Forged CDK with bad HMAC checksum rejected in O(1)
	wBad, _ := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/preview", map[string]string{
		"code": "SE-AAAA-BBBB-CCCC-DDDD",
	}, nil)
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("expected forged checksum CDK to be rejected, got %d", wBad.Code)
	}

	// Guard #2 test: Per-CDK preflight quota cap (max 3 attempts on code2)
	_, prev2 := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/preview", map[string]string{"code": code2}, nil)
	rtk2 := prev2["redemption_token"].(string)
	for i := 1; i <= 3; i++ {
		wPF, _ := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/preflight", map[string]interface{}{
			"code":             code2,
			"redemption_token": rtk2,
			"credential":       map[string]string{"mode": "session", "session": "invalid_json"},
		}, nil)
		if wPF.Code != http.StatusBadRequest {
			t.Fatalf("attempt %d expected 400, got %d", i, wPF.Code)
		}
	}
	wQuota, quotaRes := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/preflight", map[string]interface{}{
		"code":             code2,
		"redemption_token": rtk2,
		"credential":       map[string]string{"mode": "session", "session": `{"accessToken":"tok"}`},
	}, nil)
	if wQuota.Code != http.StatusTooManyRequests || quotaRes["error_code"] != "PREFLIGHT_QUOTA_EXCEEDED" {
		t.Fatalf("expected 429 PREFLIGHT_QUOTA_EXCEEDED on 4th preflight, got %d %v", wQuota.Code, quotaRes)
	}

	// Full 3DS Passthrough + Ephemeral Credential Purge flow on code1
	_, prev1 := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/preview", map[string]string{"code": code1}, nil)
	rtk1 := prev1["redemption_token"].(string)

	sessionJSON := `{"accessToken":"secret_live_token_do_not_leak","sessionToken":"sess_1","user":{"email":"realcustomer@gmail.com"},"simulate_3ds":true}`
	wPF1, pf1 := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/preflight", map[string]interface{}{
		"code":             code1,
		"redemption_token": rtk1,
		"credential":       map[string]string{"mode": "session", "session": sessionJSON},
	}, nil)
	if wPF1.Code != http.StatusOK {
		t.Fatalf("preflight1 failed: %d %v", wPF1.Code, pf1)
	}
	// Full email must be displayed clearly so customer confirms exact target account!
	if pf1["account_email"] != "realcustomer@gmail.com" {
		t.Fatalf("expected full target email in preflight response, got: %v", pf1["account_email"])
	}

	pfk1 := pf1["preflight_token"].(string)
	wRed, _ := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/redeem", map[string]string{
		"redemption_token":  rtk1,
		"preflight_token":   pfk1,
		"client_request_id": "test-req-1",
	}, nil)
	if wRed.Code != http.StatusAccepted {
		t.Fatalf("redeem expected 202, got %d", wRed.Code)
	}

	// Wait for worker to enter stage == "native_captcha"
	var stage string
	for i := 0; i < 25; i++ {
		time.Sleep(150 * time.Millisecond)
		_, res := doJSON(t, router, http.MethodGet, "/api/v1/public/cdk/result?token="+rtk1, nil, nil)
		if ord, ok := res["order"].(map[string]interface{}); ok {
			stage, _ = ord["stage"].(string)
			if stage == "native_captcha" {
				break
			}
		}
	}
	if stage != "native_captcha" {
		t.Fatalf("expected order to pause at stage=native_captcha, got %s", stage)
	}

	// Red-Team Audit Test #4: Snooper device querying /result-by-code MUST NOT get redemption_token,
	// and snooper device calling /native-captcha/complete MUST be blocked with 403 DEVICE_MISMATCH!
	_, snoopRes := doJSON(t, router, http.MethodGet, "/api/v1/public/cdk/result-by-code?code="+code1, nil, map[string]string{
		"X-Redemption-Device": "attacker-snooper-device",
	})
	if snoopRes["redemption_token"] != "" {
		t.Fatalf("SECURITY FAILURE: result-by-code leaked live redemption_token to foreign device!")
	}
	wHijack, _ := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/native-captcha/complete", map[string]interface{}{
		"redemption_token": rtk1,
		"approved":         false,
	}, map[string]string{"X-Redemption-Device": "attacker-snooper-device"})
	if wHijack.Code != http.StatusForbidden {
		t.Fatalf("SECURITY FAILURE: foreign device was not blocked from hijacking 3DS callback, got %d", wHijack.Code)
	}

	// Complete 3DS verification from legitimate originating device
	wCap, _ := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/native-captcha/complete", map[string]interface{}{
		"redemption_token": rtk1,
		"approved":         true,
	}, nil)
	if wCap.Code != http.StatusOK {
		t.Fatalf("complete 3ds failed: %d", wCap.Code)
	}

	// Wait for completion and verify ephemeral credential is PURGED!
	var finalStatus string
	var purged bool
	for i := 0; i < 25; i++ {
		time.Sleep(150 * time.Millisecond)
		_, res := doJSON(t, router, http.MethodGet, "/api/v1/public/cdk/result?token="+rtk1, nil, nil)
		if ord, ok := res["order"].(map[string]interface{}); ok {
			finalStatus, _ = ord["status"].(string)
			purged, _ = ord["credential_purged"].(bool)
			if finalStatus == "completed" {
				break
			}
		}
	}
	if finalStatus != "completed" || !purged {
		t.Fatalf("expected completed & credential_purged=true, got status=%s purged=%v", finalStatus, purged)
	}
	if _, err := deps.Pipeline.LoadEphemeralCredential(httptest.NewRequest("GET", "/", nil).Context(), rtk1); err == nil {
		t.Fatalf("SECURITY FAILURE: ephemeral credential should have been destroyed after completion!")
	}
}

func TestPartnerHMACIdempotencyAndCircuitBreaker(t *testing.T) {
	deps, router := setupTestServer(t)

	// Guard #3 test: Partner HMAC + Idempotency-Key issuance (replay returns exact same CDK without double-issuing!)
	var partner store.PartnerApp
	deps.DB.Where("app_key = ?", "dujiao_mall_primary").First(&partner)
	secret, _ := deps.Vault.Open(partner.AppSecretEncrypted, "partner:"+partner.AppKey)

	bodyStr := `{"sku_code":"go-eg","quantity":1,"order_no":"DJ-ORDER-9001"}`
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	idemKey := "idem-dj-9001"
	sig := crypto.ComputeHMACSHA256(secret, ts+"\n"+idemKey+"\n"+bodyStr)

	headers := map[string]string{
		"X-Partner-Key":       partner.AppKey,
		"X-Partner-Timestamp": ts,
		"Idempotency-Key":     idemKey,
		"X-Partner-Signature": sig,
	}

	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/partner/cdk/issue", bytes.NewBufferString(bodyStr))
	req1.RemoteAddr = "127.0.0.1:50001"
	for k, v := range headers {
		req1.Header.Set(k, v)
	}
	w1 := httptest.NewRecorder()
	router.ServeHTTP(w1, req1)
	if w1.Code != http.StatusCreated || w1.Header().Get("X-CDK-Issue-Outcome") != "created" {
		t.Fatalf("partner issue 1 failed: %d %s", w1.Code, w1.Body.String())
	}

	// Replay same request -> must return X-CDK-Issue-Outcome: replayed and exact same CDK!
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/partner/cdk/issue", bytes.NewBufferString(bodyStr))
	req2.RemoteAddr = "127.0.0.1:50002"
	for k, v := range headers {
		req2.Header.Set(k, v)
	}
	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)
	if w2.Header().Get("X-CDK-Issue-Outcome") != "replayed" || w1.Body.String() != w2.Body.String() {
		t.Fatalf("idempotency replay failed: outcome=%s", w2.Header().Get("X-CDK-Issue-Outcome"))
	}

	// Red-Team Audit Test #1: X-Forwarded-For IP Spoofing MUST be defeated!
	// External attacker (198.51.100.77) spoofing X-Forwarded-For: 127.0.0.1 MUST get 403 PARTNER_IP_DENIED!
	spoofReq := httptest.NewRequest(http.MethodPost, "/api/v1/partner/cdk/issue", bytes.NewBufferString(bodyStr))
	spoofReq.RemoteAddr = "198.51.100.77:44123"
	for k, v := range headers {
		spoofReq.Header.Set(k, v)
	}
	spoofReq.Header.Set("X-Forwarded-For", "127.0.0.1")
	spoofReq.Header.Set("X-Real-IP", "127.0.0.1")
	wSpoof := httptest.NewRecorder()
	router.ServeHTTP(wSpoof, spoofReq)
	if wSpoof.Code != http.StatusForbidden {
		t.Fatalf("SECURITY FAILURE: X-Forwarded-For spoofing bypassed Partner IP whitelist! got %d", wSpoof.Code)
	}

	// Red-Team Audit Test #2: Concurrent TOCTOU race on Per-CDK Preflight Quota (15 goroutines, cap=3)
	raceCode, _ := crypto.GenerateCDK(deps.Cfg.CDKHMACSecret)
	deps.DB.Create(&store.CDKey{
		Code:         raceCode,
		Product:      "chatgpt",
		PlanType:     "plus",
		PlanLabel:    "Race Test",
		Region:       "PH",
		Status:       "unused",
		MaxPreflight: 3,
	})
	_, prevRace := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/preview", map[string]string{"code": raceCode}, nil)
	rtkRace := prevRace["redemption_token"].(string)

	var acceptedCount int32
	var wg sync.WaitGroup
	for g := 0; g < 15; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wR, _ := doJSON(t, router, http.MethodPost, "/api/v1/public/cdk/preflight", map[string]interface{}{
				"code":             raceCode,
				"redemption_token": rtkRace,
				"credential":       map[string]string{"mode": "session", "session": "bad_json"},
			}, nil)
			if wR.Code == http.StatusBadRequest { // 400 means it passed quota gate and executed parser
				atomic.AddInt32(&acceptedCount, 1)
			}
		}()
	}
	wg.Wait()
	if acceptedCount > 3 {
		t.Fatalf("SECURITY FAILURE: TOCTOU race allowed %d concurrent preflights (cap is 3)!", acceptedCount)
	}

	// Red-Team Audit Test #3: Oversized HTTP body (>512 KB) MUST be cut off before OOM
	hugePayload := `{"code":"` + strings.Repeat("A", 600*1024) + `"}`
	reqHuge := httptest.NewRequest(http.MethodPost, "/api/v1/public/cdk/preview", strings.NewReader(hugePayload))
	reqHuge.RemoteAddr = "127.0.0.1:50009"
	reqHuge.Header.Set("Content-Type", "application/json")
	wHuge := httptest.NewRecorder()
	router.ServeHTTP(wHuge, reqHuge)
	if wHuge.Code == http.StatusOK {
		t.Fatalf("oversized body should not succeed")
	}

	// Guard #1 test: Decline-Rate Circuit Breaker trips after simulated declines and protects VCC API!
	ctx := httptest.NewRequest("GET", "/", nil).Context()
	deps.Breaker.RecordOutcome(ctx, "436120", "203.0.113.10", "attacker-dev-1", false)
	deps.Breaker.RecordOutcome(ctx, "436120", "203.0.113.10", "attacker-dev-1", false)
	tripped, reason := deps.Breaker.RecordOutcome(ctx, "436120", "203.0.113.10", "attacker-dev-1", false)
	if !tripped {
		t.Fatalf("expected circuit breaker to trip after 3/3 declines")
	}
	if allowed, _ := deps.Breaker.CheckActorAllowed(ctx, "203.0.113.10", "attacker-dev-1"); allowed {
		t.Fatalf("expected attacker IP/device to be placed in cooldown after 3 declines! (%s)", fmt.Sprint(reason))
	}
}

func TestAdminThreeStrikeLockoutAndCustomerOrderIsolation(t *testing.T) {
	deps, router := setupTestServer(t)

	loginFromIP := func(ip, username, password string) int {
		b, _ := json.Marshal(map[string]string{"username": username, "password": password})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/login", bytes.NewReader(b))
		req.RemoteAddr = ip + ":54321"
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code
	}

	// 1. Random scanner guesses wrong username "root_scanner" 3 times from 198.51.100.88:
	// locks ONLY 198.51.100.88 (401 -> 401 -> 423), while real owner from 203.0.113.5 still logs in 200 OK!
	if c := loginFromIP("198.51.100.88", "root_scanner", "wrong1"); c != http.StatusUnauthorized {
		t.Fatalf("expected 401 on 1st scanner try, got %d", c)
	}
	if c := loginFromIP("198.51.100.88", "root_scanner", "wrong2"); c != http.StatusUnauthorized {
		t.Fatalf("expected 401 on 2nd scanner try, got %d", c)
	}
	if c := loginFromIP("198.51.100.88", "root_scanner", "wrong3"); c != http.StatusLocked {
		t.Fatalf("expected 423 Locked on 3rd scanner try, got %d", c)
	}
	if c := loginFromIP("198.51.100.88", deps.Cfg.AdminUsername, deps.Cfg.AdminPassword); c != http.StatusLocked {
		t.Fatalf("expected banned IP 198.51.100.88 to stay 423 Locked even with right creds, got %d", c)
	}
	if c := loginFromIP("203.0.113.5", deps.Cfg.AdminUsername, deps.Cfg.AdminPassword); c != http.StatusOK {
		t.Fatalf("expected real owner IP 203.0.113.5 to remain unaffected by scanner IP ban, got %d", c)
	}

	// 2. Targeted brute-force against real admin username (even rotating IPs): 3 wrong passwords -> permanent account lock!
	if c := loginFromIP("198.51.100.91", deps.Cfg.AdminUsername, "badpass1"); c != http.StatusUnauthorized {
		t.Fatalf("expected 401 on 1st targeted wrong pass, got %d", c)
	}
	if c := loginFromIP("198.51.100.92", deps.Cfg.AdminUsername, "badpass2"); c != http.StatusUnauthorized {
		t.Fatalf("expected 401 on 2nd targeted wrong pass, got %d", c)
	}
	if c := loginFromIP("198.51.100.93", deps.Cfg.AdminUsername, "badpass3"); c != http.StatusLocked {
		t.Fatalf("expected 423 Locked on 3rd targeted wrong pass, got %d", c)
	}
	if c := loginFromIP("203.0.113.5", deps.Cfg.AdminUsername, deps.Cfg.AdminPassword); c != http.StatusLocked {
		t.Fatalf("expected admin account to stay 423 Locked until owner runs SSH unlock, got %d", c)
	}

	// 3. CRITICAL: Customer public site & CDK lookup/redemption endpoints remain 100% unaffected while admin is locked!
	wSite, _ := doJSON(t, router, http.MethodGet, "/api/v1/public/site", nil, nil)
	if wSite.Code != http.StatusOK {
		t.Fatalf("public site endpoint affected by admin lockout: %d", wSite.Code)
	}

	// 4. Simulate owner SSH unlock script resetting admin_users & admin_login_bans -> owner logs in 200 OK again!
	deps.DB.Model(&store.AdminUser{}).Where("username = ?", deps.Cfg.AdminUsername).Updates(map[string]interface{}{
		"failed_attempts": 0,
		"locked_at":       nil,
	})
	deps.DB.Where("1 = 1").Delete(&store.AdminLoginBan{})
	if c := loginFromIP("203.0.113.5", deps.Cfg.AdminUsername, deps.Cfg.AdminPassword); c != http.StatusOK {
		t.Fatalf("expected 200 OK after SSH unlock reset, got %d", c)
	}
}
