package engine

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

var jweFiveSegmentRegex = regexp.MustCompile(`^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]*\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$`)

type CredentialWarning struct {
	Code    string   `json:"code"`
	Missing []string `json:"missing"`
	Message string   `json:"message"`
}

type ParsedCredential struct {
	Product       string              `json:"product"`
	AccountEmail  string              `json:"account_email"`
	CurrentPlan   string              `json:"current_plan"`
	HasActiveSub  bool                `json:"has_active_sub"`
	IsDelinquent  bool                `json:"is_delinquent"`
	Format        string              `json:"format"` // session_json, jwe_5part, cookie, token
	Warnings      []CredentialWarning `json:"warnings,omitempty"`
}

// ParseAndValidateCredential validates product-specific session/cookie credentials in memory without logging raw tokens.
func ParseAndValidateCredential(product, rawInput string, allowSandboxFlags bool) (*ParsedCredential, error) {
	trimmed := strings.TrimSpace(rawInput)
	if trimmed == "" {
		return nil, errors.New("凭证内容不能为空")
	}
	if len(trimmed) > 256*1024 {
		return nil, errors.New("凭证内容体积超出安全上限 (256 KB)")
	}

	switch strings.ToLower(product) {
	case "chatgpt":
		return parseChatGPTSession(trimmed, allowSandboxFlags)
	case "gemini":
		return parseGeminiCredential(trimmed)
	case "grok":
		return parseGrokCredential(trimmed)
	case "x":
		return parseXCredential(trimmed)
	case "claude":
		return parseClaudeCredential(trimmed)
	default:
		return parseChatGPTSession(trimmed, allowSandboxFlags)
	}
}

func parseChatGPTSession(raw string, allowSandboxFlags bool) (*ParsedCredential, error) {
	// Reject bare 3-segment JWT access tokens (matching single-redeem security policy)
	if strings.Count(raw, ".") == 2 && !strings.HasPrefix(raw, "{") {
		return nil, errors.New("已禁用纯 3 段式 Access Token，请粘贴完整的 chatgpt.com/api/auth/session JSON 或 5 段式 JWE 会话")
	}

	// Support 5-part encrypted JWE token
	if jweFiveSegmentRegex.MatchString(raw) {
		return &ParsedCredential{
			Product:      "chatgpt",
			AccountEmail: "jwe-user@chatgpt.local",
			CurrentPlan:  "free",
			Format:       "jwe_5part",
		}, nil
	}

	// Lenient trailing comma cleanup before JSON parse
	cleaned := stripTrailingCommas(raw)
	var obj map[string]interface{}
	if err := json.Unmarshal([]byte(cleaned), &obj); err != nil {
		return nil, errors.New("ChatGPT Session JSON 格式无效，请确保完整复制 https://chatgpt.com/api/auth/session 页面内容")
	}

	accessToken := firstNonEmptyString(
		getString(obj, "accessToken"),
		getString(obj, "access_token"),
		getNestedString(obj, "account", "accessToken"),
	)
	sessionToken := firstNonEmptyString(
		getString(obj, "sessionToken"),
		getString(obj, "session_token"),
	)
	if accessToken == "" && sessionToken == "" {
		return nil, errors.New("Session JSON 中缺少有效的 accessToken 或 sessionToken，请确认已在浏览器登录 ChatGPT 后再获取")
	}

	userName := getNestedString(obj, "user", "name")
	userID := getNestedString(obj, "user", "id")
	userEmailCandidate := ""
	if strings.Contains(userName, "@") {
		userEmailCandidate = userName
	}
	jwtEmail, jwtPhone, jwtName, jwtUserID, jwtExp := extractIdentityFromJWT(accessToken)
	if jwtExp > 1000000000 && jwtExp < time.Now().Unix()-60 {
		return nil, errors.New("该 Session 凭证中的登录令牌 (accessToken) 已过期，请在已登录 ChatGPT 的浏览器重新刷新 https://chatgpt.com/api/auth/session 并复制最新内容")
	}
	if expStr := getString(obj, "expires"); expStr != "" {
		if expTime, err := time.Parse(time.RFC3339, expStr); err == nil && expTime.Before(time.Now().Add(-time.Minute)) {
			return nil, errors.New("该 Session 会话已过期，请重新登录 ChatGPT 后打开 https://chatgpt.com/api/auth/session 获取最新凭证")
		}
	}
	displayName := firstNonEmptyString(userName, jwtName)
	if strings.Contains(displayName, "@") {
		displayName = ""
	}
	realEmail := firstNonEmptyString(
		getNestedString(obj, "user", "email"),
		getString(obj, "email"),
		getNestedString(obj, "account", "email"),
		jwtEmail,
		userEmailCandidate,
	)
	phoneIdentity := firstNonEmptyString(
		getNestedString(obj, "user", "phone_number"),
		getNestedString(obj, "user", "phoneNumber"),
		jwtPhone,
	)
	if phoneIdentity != "" && displayName != "" {
		phoneIdentity = phoneIdentity + " (" + displayName + ")"
	}
	idFallback := firstNonEmptyString(userID, jwtUserID)
	if displayName != "" && idFallback != "" {
		idFallback = displayName + " (" + idFallback + ")"
	} else if displayName != "" {
		idFallback = displayName
	}
	email := firstNonEmptyString(
		realEmail,
		phoneIdentity,
		idFallback,
		"unknown-account",
	)
	curPlan := strings.ToLower(firstNonEmptyString(
		getNestedString(obj, "account", "planType"),
		getString(obj, "plan"),
		"free",
	))
	if curPlan == "personal" || curPlan == "none" {
		curPlan = "free"
	}

	// Allow sandbox simulation triggers inside JSON for easy testing:
	// e.g. {"accessToken":"tok_123", "user":{"email":"test@example.com"}, "simulate_delinquent": true}
	var isDelinquent bool
	if allowSandboxFlags {
		isDelinquent, _ = obj["simulate_delinquent"].(bool)
	}
	hasActive := IsActivePaidPlan(curPlan) && !isDelinquent
	if allowSandboxFlags {
		if v, ok := obj["subscription_has_active"].(bool); ok {
			hasActive = v
		}
	}

	// Check 7 recommended completeness fields (matching session-guidance-compat)
	expectedFields := []string{"accessToken", "account", "authProvider", "expires", "sessionToken", "user", "statsigContext"}
	var missing []string
	for _, f := range expectedFields {
		if _, exists := obj[f]; !exists {
			missing = append(missing, f)
		}
	}

	var warnings []CredentialWarning
	if len(missing) > 0 {
		warnings = append(warnings, CredentialWarning{
			Code:    "GPT_SESSION_INCOMPLETE",
			Missing: missing,
			Message: "Session 缺少部分可选指纹字段 (" + strings.Join(missing, ", ") + ")，仍可尝试兑换，但完整会话通过率更高",
		})
	}

	return &ParsedCredential{
		Product:      "chatgpt",
		AccountEmail: email,
		CurrentPlan:  curPlan,
		HasActiveSub: hasActive,
		IsDelinquent: isDelinquent,
		Format:       "session_json",
		Warnings:     warnings,
	}, nil
}

// IsActivePaidPlan returns true when an upstream or session plan string indicates a non-free active paid tier.
func IsActivePaidPlan(plan string) bool {
	switch strings.ToLower(strings.TrimSpace(plan)) {
	case "", "free", "none", "personal", "basic_free", "guest":
		return false
	case "plus", "pro", "go", "pro_lite", "pro_max", "pro_5x", "pro_20x", "pro_50x",
		"team", "business", "enterprise", "edu",
		"grok_plus", "grok_plus_monthly", "grok_plus_yearly",
		"premium", "grok_premium", "grok_premium_monthly", "grok_premium_yearly",
		"super", "supergrok", "grok_super_monthly", "grok_super_yearly",
		"ultra", "grok_ultra_monthly", "grok_ultra_yearly",
		"claude_pro", "claude_max", "claude_max_5x", "claude_max_20x",
		"ai_pro_monthly", "gemini_ai_pro_monthly":
		return true
	default:
		return false
	}
}

func parseGeminiCredential(raw string) (*ParsedCredential, error) {
	if strings.Contains(raw, "__Secure-1PSID") || strings.Contains(raw, "SAPISID") || strings.HasPrefix(raw, "1//") {
		return &ParsedCredential{
			Product:      "gemini",
			AccountEmail: "google-user@gmail.com",
			CurrentPlan:  "free",
			Format:       "cookie",
		}, nil
	}
	return nil, errors.New("Google Gemini 凭证需包含有效的 __Secure-1PSID / SAPISID Cookie 或 1// 刷新令牌")
}

// NormalizeGrokCookie extracts a clean "sso=..." cookie header from any common user paste format:
// 1) Raw sso value copied from DevTools Value cell ("eyJ...")
// 2) Full Chrome/Edge DevTools tab-separated copied row ("sso\teyJ...\t.grok.com\t/...")
// 3) Cookie header ("Cookie: sso=eyJ...; sso-rw=...")
// 4) Cookie-Editor JSON array ([{ "name": "sso", "value": "eyJ..." }]) or object ({ "sso": "eyJ..." })
func NormalizeGrokCookie(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.Trim(trimmed, `"'`)
	if len(trimmed) < 12 {
		return "", errors.New("Grok 凭证长度不足，请在电脑浏览器打开 grok.com 按 F12 → 应用(Application) → Cookies 复制名为 sso 的值")
	}

	// Strip leading "Cookie:" header label if user copied from Network tab
	if strings.HasPrefix(strings.ToLower(trimmed), "cookie:") {
		trimmed = strings.TrimSpace(trimmed[7:])
	}

	// Case A: JSON export (Cookie-Editor array or {"sso": "..."})
	if strings.HasPrefix(trimmed, "[") {
		var arr []map[string]interface{}
		if err := json.Unmarshal([]byte(trimmed), &arr); err == nil {
			var parts []string
			hasSSO := false
			for _, item := range arr {
				n := strings.TrimSpace(getString(item, "name"))
				v := strings.TrimSpace(getString(item, "value"))
				if (n == "sso" || n == "sso-rw") && v != "" {
					parts = append(parts, n+"="+v)
					if n == "sso" {
						hasSSO = true
					}
				}
			}
			if hasSSO {
				return strings.Join(parts, "; "), nil
			}
		}
	} else if strings.HasPrefix(trimmed, "{") {
		var obj map[string]interface{}
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil {
			if v := strings.TrimSpace(getString(obj, "sso")); v != "" {
				if rw := strings.TrimSpace(getString(obj, "sso-rw")); rw != "" {
					return "sso=" + v + "; sso-rw=" + rw, nil
				}
				return "sso=" + v, nil
			}
			if v := strings.TrimSpace(getString(obj, "cookie")); v != "" {
				return NormalizeGrokCookie(v)
			}
		}
	}

	// Case B: Chrome / Edge DevTools copied table row(s) separated by tabs/newlines: "sso\t<value>\t.grok.com\t/..."
	if strings.Contains(trimmed, "\t") || strings.Contains(trimmed, "\n") {
		var ssoVal, ssoRwVal string
		sawOnlyRw := false
		for _, line := range strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if strings.Contains(line, "\t") {
				cols := strings.Split(line, "\t")
				if len(cols) >= 2 {
					cName := strings.TrimSpace(cols[0])
					cVal := strings.TrimSpace(cols[1])
					if cName == "sso" && len(cVal) >= 12 {
						ssoVal = cVal
					} else if cName == "sso-rw" && len(cVal) >= 12 {
						ssoRwVal = cVal
						sawOnlyRw = true
					}
				}
			}
		}
		if ssoVal != "" {
			if ssoRwVal != "" {
				return "sso=" + ssoVal + "; sso-rw=" + ssoRwVal, nil
			}
			return "sso=" + ssoVal, nil
		}
		if sawOnlyRw {
			return "", errors.New("检测到您复制的是 sso-rw 行，请复制名称完全为 sso（不带 -rw）那一行的 Value 值")
		}
	}

	// Case C: Semicolon-separated or key=value cookie string
	if strings.Contains(trimmed, "=") {
		low := strings.ToLower(trimmed)
		if strings.Contains(low, "sso-rw=") && !strings.Contains(low, "sso=") && !strings.HasPrefix(low, "sso=") {
			return "", errors.New("检测到您复制的是 sso-rw，请复制名称完全为 sso（不带 -rw）那一行的 Value 值")
		}
		// Check exact sso= (not just sso-rw=)
		hasExactSSO := false
		for _, seg := range strings.Split(trimmed, ";") {
			kv := strings.SplitN(strings.TrimSpace(seg), "=", 2)
			if len(kv) == 2 && strings.TrimSpace(kv[0]) == "sso" && len(strings.TrimSpace(kv[1])) >= 12 {
				hasExactSSO = true
				break
			}
		}
		if !hasExactSSO && strings.HasPrefix(low, "sso-rw=") {
			return "", errors.New("检测到您复制的是 sso-rw，请复制名称完全为 sso（不带 -rw）那一行的 Value 值")
		}
		return trimmed, nil
	}

	// Case D: Bare sso token value copied directly from Value cell
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return "", errors.New("Grok sso 凭证格式有误（包含多余空格），请重新双击复制 sso 右侧的 Value 值")
	}
	return "sso=" + trimmed, nil
}

func parseGrokCredential(raw string) (*ParsedCredential, error) {
	if _, err := NormalizeGrokCookie(raw); err != nil {
		return nil, err
	}
	return &ParsedCredential{
		Product:      "grok",
		AccountEmail: "当前已验证的 Grok 登录账号",
		CurrentPlan:  "free",
		Format:       "cookie",
	}, nil
}

func parseXCredential(raw string) (*ParsedCredential, error) {
	if !strings.Contains(raw, "auth_token") && len(raw) < 16 {
		return nil, errors.New("X Premium 凭证需包含有效的 auth_token")
	}
	return &ParsedCredential{
		Product:      "x",
		AccountEmail: "x-user@x.com",
		CurrentPlan:  "free",
		Format:       "cookie",
	}, nil
}

func parseClaudeCredential(raw string) (*ParsedCredential, error) {
	if !strings.Contains(raw, "sk-ant") {
		return nil, errors.New("Claude 凭证需包含有效的 sessionKey (sk-ant...)")
	}
	return &ParsedCredential{
		Product:      "claude",
		AccountEmail: "claude-user@anthropic.example",
		CurrentPlan:  "free",
		Format:       "cookie",
	}, nil
}

var trailingCommaRe = regexp.MustCompile(`,(\s*[}\]])`)

func stripTrailingCommas(s string) string {
	return trailingCommaRe.ReplaceAllString(s, "$1")
}

func getString(m map[string]interface{}, k string) string {
	if v, ok := m[k].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func getNestedString(m map[string]interface{}, k1, k2 string) string {
	if sub, ok := m[k1].(map[string]interface{}); ok {
		return getString(sub, k2)
	}
	return ""
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// extractIdentityFromJWT inspects the unencrypted middle payload of a 3-part JWT (such as OpenAI Auth0 accessToken)
// to recover the target account's real email, phone_number, name, and user_id when /api/auth/session omits top-level user.email.
func extractIdentityFromJWT(token string) (email, phone, name, userID string, expUnix int64) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 || parts[1] == "" {
		return "", "", "", "", 0
	}
	decoded, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", "", "", "", 0
	}
	var claims map[string]interface{}
	if json.Unmarshal(decoded, &claims) != nil {
		return "", "", "", "", 0
	}
	if expFloat, ok := claims["exp"].(float64); ok && expFloat > 0 {
		expUnix = int64(expFloat)
	}
	if prof, ok := claims["https://api.openai.com/profile"].(map[string]interface{}); ok {
		if em := getString(prof, "email"); strings.Contains(em, "@") {
			email = em
		}
		phone = getString(prof, "phone_number")
		name = getString(prof, "name")
	}
	if authObj, ok := claims["https://api.openai.com/auth"].(map[string]interface{}); ok {
		userID = firstNonEmptyString(getString(authObj, "user_id"), getString(authObj, "chatgpt_user_id"))
	}
	if email == "" {
		for _, key := range []string{"email", "preferred_username", "upn"} {
			if em := getString(claims, key); strings.Contains(em, "@") {
				email = em
				break
			}
		}
	}
	if phone == "" {
		phone = getString(claims, "phone_number")
	}
	if name == "" {
		name = getString(claims, "name")
	}
	return email, phone, name, userID, expUnix
}
