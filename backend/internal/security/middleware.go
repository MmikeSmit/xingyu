package security

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"

	"shier-cdk/internal/config"
	"shier-cdk/internal/crypto"
	"shier-cdk/internal/store"
)

type AdminClaims struct {
	UserID   uint   `json:"uid"`
	Username string `json:"sub"`
	Role     string `json:"role"`
	CSRF     string `json:"csrf"`
	jwt.RegisteredClaims
}

// MaxBodySize enforces a hard ceiling on incoming HTTP request bodies to prevent OOM / JSON bomb DoS attacks.
func MaxBodySize(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		}
		c.Next()
	}
}

// SecurityHeaders applies strict anti-XSS, anti-clickjacking, and anti-Referer-leak headers.
// Referrer-Policy: no-referrer prevents leaking ?cdk=SE-XXXX or ?token=... in URLs to external sites.
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin-allow-popups")
		if gin.Mode() == gin.ReleaseMode {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		h.Set("Content-Security-Policy", "default-src 'self'; worker-src 'self' blob:; child-src 'self' blob: https://*.stripe.com https://*.stripe.network https://*.hcaptcha.com; connect-src 'self' https://api.stripe.com https://*.stripe.com https://*.stripe.network https://*.hcaptcha.com https://cloudflareinsights.com; script-src 'self' https://js.stripe.com https://*.stripe.com https://*.hcaptcha.com https://challenges.cloudflare.com https://static.cloudflareinsights.com; style-src 'self' 'unsafe-inline' https://*.stripe.com https://*.hcaptcha.com; font-src 'self' data: https://*.stripe.com; img-src 'self' data: blob: https://*.stripe.com https://*.hcaptcha.com; frame-src https://*.stripe.com https://*.stripe.network https://*.hcaptcha.com https://challenges.cloudflare.com https:; frame-ancestors 'none'; base-uri 'self'; object-src 'none'")
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
			h.Set("X-Robots-Tag", "noindex")
		}
		c.Next()
	}
}

// RateLimit enforces sliding/fixed-window rate limiting across both ClientIP and X-Redemption-Device.
func RateLimit(state *store.StateStore, scope string, maxReq int64, window time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		ipKey := fmt.Sprintf("rl:%s:ip:%s", scope, ip)
		if count := state.IncrWindow(c.Request.Context(), ipKey, window); count > maxReq {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"error_code": "RATE_LIMIT_EXCEEDED",
				"message":    "请求过于频繁，请稍后再试",
			})
			return
		}

		dev := strings.TrimSpace(c.GetHeader("X-Redemption-Device"))
		if dev != "" {
			if len(dev) > 96 {
				dev = dev[:96]
			}
			devKey := fmt.Sprintf("rl:%s:dev:%s", scope, dev)
			if count := state.IncrWindow(c.Request.Context(), devKey, window); count > maxReq {
				c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
					"error_code": "DEVICE_RATE_LIMIT_EXCEEDED",
					"message":    "当前设备请求过于频繁，请稍后再试",
				})
				return
			}
		}
		c.Next()
	}
}

// IssueAdminJWT creates a unified Admin JWT + bound CSRF token (eliminating multi-service auth drift).
func IssueAdminJWT(cfg *config.Config, uid uint, username, role string) (tokenStr string, csrfToken string, err error) {
	csrfToken = crypto.RandomToken("csrf_", 18)
	now := time.Now()
	claims := AdminClaims{
		UserID:   uid,
		Username: username,
		Role:     role,
		CSRF:     csrfToken,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(12 * time.Hour)),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenStr, err = tok.SignedString([]byte(cfg.JWTSecret))
	return tokenStr, csrfToken, err
}

// AdminTokenRevokeKey derives a collision-free StateStore key for server-side JWT logout revocation.
func AdminTokenRevokeKey(rawToken string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(rawToken)))
	return "admin_revoked_jwt:" + hex.EncodeToString(sum[:16])
}

// RequireAdminAuth enforces unified JWT + state-changing X-CSRF-Token verification across ALL /api/v1/admin/* endpoints
// (including Cost/Profit and Partner API management — zero iframe/reverse-proxy auth split!).
func RequireAdminAuth(cfg *config.Config, stateOpt ...*store.StateStore) gin.HandlerFunc {
	var state *store.StateStore
	if len(stateOpt) > 0 {
		state = stateOpt[0]
	}
	return func(c *gin.Context) {
		var rawToken string
		authHeader := c.GetHeader("Authorization")
		if strings.HasPrefix(authHeader, "Bearer ") {
			rawToken = strings.TrimPrefix(authHeader, "Bearer ")
		} else if cookieTok, err := c.Cookie("admin_session"); err == nil {
			rawToken = cookieTok
		}

		if rawToken == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error_code": "ADMIN_UNAUTHORIZED",
				"message":    "请先登录管理后台",
			})
			return
		}

		if state != nil {
			if _, revoked := state.Get(c.Request.Context(), AdminTokenRevokeKey(rawToken)); revoked {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
					"error_code": "ADMIN_TOKEN_REVOKED",
					"message":    "管理会话已退出，请重新登录",
				})
				return
			}
		}

		claims := &AdminClaims{}
		tok, err := jwt.ParseWithClaims(rawToken, claims, func(token *jwt.Token) (interface{}, error) {
			if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("unexpected signing method")
			}
			return []byte(cfg.JWTSecret), nil
		})
		if err != nil || !tok.Valid {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error_code": "ADMIN_TOKEN_INVALID",
				"message":    "管理会话已过期，请重新登录",
			})
			return
		}

		// Require matching X-CSRF-Token on all state-mutating methods
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead && c.Request.Method != http.MethodOptions {
			csrfHeader := c.GetHeader("X-CSRF-Token")
			if csrfHeader == "" || !hmac.Equal([]byte(csrfHeader), []byte(claims.CSRF)) {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
					"error_code": "CSRF_MISMATCH",
					"message":    "安全令牌校验失败 (CSRF)",
				})
				return
			}
		}

		c.Set("admin_username", claims.Username)
		c.Set("admin_role", claims.Role)
		c.Next()
	}
}

// RequirePartnerHMAC verifies HMAC-SHA256 + timestamp replay window (300s) + IP whitelist
// for automated CDK issuance from Dujiao-Next or authorized resellers.
// Headers:
//   X-Partner-Key: <app_key>
//   X-Partner-Timestamp: <unix_seconds>
//   X-Partner-Signature: hex(HMAC_SHA256(app_secret, timestamp + "\n" + idempotency_key + "\n" + raw_body))
//   Idempotency-Key: <unique_order_no>
func RequirePartnerHMAC(db *gorm.DB, vault *crypto.EphemeralVault) gin.HandlerFunc {
	return func(c *gin.Context) {
		appKey := strings.TrimSpace(c.GetHeader("X-Partner-Key"))
		tsStr := strings.TrimSpace(c.GetHeader("X-Partner-Timestamp"))
		sig := strings.TrimSpace(c.GetHeader("X-Partner-Signature"))
		idemKey := strings.TrimSpace(c.GetHeader("Idempotency-Key"))

		if appKey == "" || tsStr == "" || sig == "" || idemKey == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error_code": "PARTNER_AUTH_MISSING",
				"message":    "缺少 X-Partner-Key / X-Partner-Timestamp / X-Partner-Signature / Idempotency-Key 请求头",
			})
			return
		}

		ts, err := strconv.ParseInt(tsStr, 10, 64)
		if err != nil || math.Abs(float64(time.Now().Unix()-ts)) > 300 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error_code": "PARTNER_TIMESTAMP_EXPIRED",
				"message":    "签名时间戳超出 300 秒防重放窗口",
			})
			return
		}

		var partner store.PartnerApp
		if err := db.Where("app_key = ? AND enabled = ?", appKey, true).First(&partner).Error; err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error_code": "PARTNER_INVALID",
				"message":    "代理通道不存在或已停用",
			})
			return
		}

		if !MatchIPWhitelist(c.ClientIP(), partner.IPWhitelist) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error_code": "PARTNER_IP_DENIED",
				"message":    "请求来源 IP 不在白名单内: " + c.ClientIP(),
			})
			return
		}

		secret, err := vault.Open(partner.AppSecretEncrypted, "partner:"+partner.AppKey)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"message": "密钥解密异常"})
			return
		}

		bodyBytes, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
		if err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"message": "读取请求体失败"})
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))

		signingPayload := tsStr + "\n" + idemKey + "\n" + string(bodyBytes)
		expectedSig := crypto.ComputeHMACSHA256(secret, signingPayload)
		if !hmac.Equal([]byte(strings.ToLower(sig)), []byte(strings.ToLower(expectedSig))) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error_code": "PARTNER_SIGNATURE_INVALID",
				"message":    "HMAC-SHA256 签名校验失败",
			})
			return
		}

		c.Set("partner_app", &partner)
		c.Set("idempotency_key", idemKey)
		c.Next()
	}
}

// MatchIPWhitelist checks whether clientIP matches a comma-separated IP/CIDR allowlist.
func MatchIPWhitelist(clientIP, whitelist string) bool {
	whitelist = strings.TrimSpace(whitelist)
	if whitelist == "" || whitelist == "*" {
		return true
	}
	ip := net.ParseIP(clientIP)
	for _, entry := range strings.Split(whitelist, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "*" || entry == clientIP {
			return true
		}
		if ip != nil && strings.Contains(entry, "/") {
			if _, cidr, err := net.ParseCIDR(entry); err == nil && cidr.Contains(ip) {
				return true
			}
		}
	}
	return false
}
