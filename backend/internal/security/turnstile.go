package security

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"shier-cdk/internal/config"
	"shier-cdk/internal/crypto"
	"shier-cdk/internal/store"
)

type TurnstileVerifier struct {
	cfg   *config.Config
	state *store.StateStore
	http  *http.Client
}

func NewTurnstileVerifier(cfg *config.Config, state *store.StateStore) *TurnstileVerifier {
	return &TurnstileVerifier{
		cfg:   cfg,
		state: state,
		http:  &http.Client{Timeout: 6 * time.Second},
	}
}

// VerifyOrBatchTicket checks either:
// 1. A valid short-lived X-Batch-Ticket bound to (ClientIP + DeviceID) issued for batch operations, OR
// 2. A Cloudflare Turnstile token (enforced when TURNSTILE_ENABLED=true).
func (t *TurnstileVerifier) VerifyOrBatchTicket(ctx context.Context, turnstileToken, batchTicket, clientIP, deviceID string) bool {
	if batchTicket != "" {
		if t.ValidateBatchTicket(ctx, batchTicket, clientIP, deviceID) {
			return true
		}
	}
	if !t.cfg.TurnstileEnabled {
		return true
	}
	if turnstileToken == "" {
		return false
	}
	return t.verifyCloudflare(ctx, turnstileToken, clientIP)
}

func (t *TurnstileVerifier) IssueBatchTicket(ctx context.Context, clientIP, deviceID string) string {
	ticket := crypto.RandomToken("btk_", 24)
	fingerprint := clientIP + "|" + deviceID
	_ = t.state.Set(ctx, "batch_ticket:"+ticket, fingerprint, 20*time.Minute)
	return ticket
}

func (t *TurnstileVerifier) ValidateBatchTicket(ctx context.Context, ticket, clientIP, deviceID string) bool {
	saved, ok := t.state.Get(ctx, "batch_ticket:"+ticket)
	if !ok {
		return false
	}
	return saved == (clientIP + "|" + deviceID)
}

func (t *TurnstileVerifier) verifyCloudflare(ctx context.Context, token, remoteIP string) bool {
	token = strings.TrimSpace(token)
	if token == "" || len(token) > 2048 {
		return false
	}
	sum := sha256.Sum256([]byte(token))
	replayKey := "turnstile_used:" + hex.EncodeToString(sum[:16])
	if t.state != nil && t.state.IncrWindow(ctx, replayKey, 5*time.Minute) > 1 {
		return false
	}

	form := url.Values{}
	form.Set("secret", t.cfg.TurnstileSecretKey)
	form.Set("response", token)
	if remoteIP != "" {
		form.Set("remoteip", remoteIP)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://challenges.cloudflare.com/turnstile/v0/siteverify", strings.NewReader(form.Encode()))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := t.http.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()

	var result struct {
		Success bool `json:"success"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return false
	}
	return result.Success
}
