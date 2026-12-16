package engine

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func makeFakeJWT(claims map[string]interface{}) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	b, _ := json.Marshal(claims)
	pay := base64.RawURLEncoding.EncodeToString(b)
	return hdr + "." + pay + ".fakesig"
}

func TestParseChatGPTSessionRejectsExpiredJWTAndAcceptsFresh(t *testing.T) {
	expiredTok := makeFakeJWT(map[string]interface{}{
		"email": "expired@example.com",
		"exp":   time.Now().Add(-10 * time.Minute).Unix(),
	})
	expiredJSON := fmt.Sprintf(`{"accessToken":%q,"sessionToken":"s1"}`, expiredTok)
	if _, err := ParseAndValidateCredential("chatgpt", expiredJSON, false); err == nil || !strings.Contains(err.Error(), "已过期") {
		t.Fatalf("expected expired accessToken JWT to be rejected, got err=%v", err)
	}

	freshTok := makeFakeJWT(map[string]interface{}{
		"https://api.openai.com/profile": map[string]interface{}{
			"phone_number": "+34603575341",
			"name":         "Tristan",
		},
		"exp": time.Now().Add(2 * time.Hour).Unix(),
	})
	freshJSON := fmt.Sprintf(`{"accessToken":%q,"sessionToken":"s2","expires":%q}`, freshTok, time.Now().Add(24*time.Hour).UTC().Format(time.RFC3339))
	parsed, err := ParseAndValidateCredential("chatgpt", freshJSON, false)
	if err != nil {
		t.Fatalf("expected fresh session JSON to succeed, got %v", err)
	}
	if parsed.AccountEmail != "+34603575341 (Tristan)" {
		t.Fatalf("unexpected account identity: %q", parsed.AccountEmail)
	}

	// Ensure structure:"personal" without planType normalizes to "free" (not active)
	structOnlyJSON := fmt.Sprintf(`{"accessToken":%q,"account":{"structure":"personal"}}`, freshTok)
	p2, err := ParseAndValidateCredential("chatgpt", structOnlyJSON, false)
	if err != nil || p2.CurrentPlan != "free" || p2.HasActiveSub {
		t.Fatalf("expected personal structure without planType to normalize to free, got plan=%q active=%v err=%v", p2.CurrentPlan, p2.HasActiveSub, err)
	}

	for _, paid := range []string{"plus", "pro", "go", "grok_plus", "grok_plus_monthly", "supergrok", "premium", "ultra"} {
		if !IsActivePaidPlan(paid) {
			t.Fatalf("expected %q to be recognized as active paid plan", paid)
		}
	}
	for _, free := range []string{"", "free", "none", "personal"} {
		if IsActivePaidPlan(free) {
			t.Fatalf("expected %q to be recognized as free plan", free)
		}
	}

	// Grok bare sso value, DevTools tab-copied row, Cookie-Editor JSON, and sso-rw typo guard (XXXCard §6.18.0 mode="session")
	if got := buildZovoCredentialPayload("grok", "eyJ_bare_sso_token_12345"); got["mode"] != "session" || got["session"] != "sso=eyJ_bare_sso_token_12345" {
		t.Fatalf("expected bare grok token to use mode=session with sso=..., got %v", got)
	}
	if got := buildZovoCredentialPayload("grok", "sso=abc1234567890; sso-rw=def1234567890")["session"]; got != "sso=abc1234567890; sso-rw=def1234567890" {
		t.Fatalf("expected full grok cookie string to remain intact, got %q", got)
	}
	if got := buildZovoCredentialPayload("grok", "sso\teyJ_devtools_row_token_999\t.grok.com\t/\t2027-05-01")["session"]; got != "sso=eyJ_devtools_row_token_999" {
		t.Fatalf("expected DevTools tab row to extract sso=, got %q", got)
	}
	if got := buildZovoCredentialPayload("grok", `[{"name":"sso","value":"eyJ_cookie_editor_token_888"}]`)["session"]; got != "sso=eyJ_cookie_editor_token_888" {
		t.Fatalf("expected Cookie-Editor JSON to extract sso=, got %q", got)
	}
	if _, err := ParseAndValidateCredential("grok", "sso-rw\teyJ_wrong_row_token_777\t.grok.com", false); err == nil || !strings.Contains(err.Error(), "sso-rw") {
		t.Fatalf("expected sso-rw-only paste to give clear error, got %v", err)
	}
	if normalizeZovoPlan("grok_plus") != "plus_monthly" || normalizeZovoPlan("supergrok") != "premium_monthly" || normalizeZovoPlan("claude_max_5x") != "max_5x" {
		t.Fatalf("expected XXXCard registry bare keys for Grok/Claude plans")
	}
}
