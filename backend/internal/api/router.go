package api

import (
	"crypto/subtle"
	"html"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"shier-cdk/internal/config"
	"shier-cdk/internal/security"
)

var cfEdgeNetworks []*net.IPNet

func init() {
	for _, cidr := range []string{
		"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22",
		"141.101.64.0/18", "108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20",
		"197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13",
		"104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32",
		"2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32",
	} {
		if _, ipNet, err := net.ParseCIDR(cidr); err == nil {
			cfEdgeNetworks = append(cfEdgeNetworks, ipNet)
		}
	}
}

func isCloudflareEdgeIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	for _, n := range cfEdgeNetworks {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// sanitizeEdgeClientIP resolves the true visitor IP from local Caddy reverse proxy without allowing
// direct-to-origin callers to spoof CF-Connecting-IP or X-Forwarded-For!
func sanitizeEdgeClientIP() gin.HandlerFunc {
	return func(c *gin.Context) {
		edgePeer := strings.TrimSpace(c.GetHeader("X-Edge-Peer"))
		if edgePeer != "" {
			peerIP := net.ParseIP(edgePeer)
			cfIP := net.ParseIP(strings.TrimSpace(c.GetHeader("X-CF-Connecting-IP")))
			if isCloudflareEdgeIP(peerIP) && cfIP != nil {
				c.Request.Header.Set("X-Forwarded-For", cfIP.String())
			} else if peerIP != nil {
				c.Request.Header.Set("X-Forwarded-For", peerIP.String())
			}
		}
		c.Next()
	}
}

func BuildRouter(deps *ServerDeps) *gin.Engine {
	if deps.Cfg.Env == "production" {
		gin.SetMode(gin.ReleaseMode)
	}
	r := gin.New()
	// CRITICAL: Only trust configured local reverse proxies (e.g. 127.0.0.1/::1 Caddy/Nginx)
	// so external clients can NEVER spoof X-Forwarded-For to bypass IP rate limits, IP whitelists, or circuit-breaker bans!
	_ = r.SetTrustedProxies(deps.Cfg.TrustedProxies)
	r.Use(gin.Recovery())
	r.Use(sanitizeEdgeClientIP())
	r.Use(security.MaxBodySize(deps.Cfg.MaxBodyBytes))
	r.Use(security.SecurityHeaders())

	v1 := r.Group("/api/v1")
	v1.Use(security.PayloadEnvelopeMiddleware(deps.Cfg.Env == "production"))
	{
		// Public site metadata
		v1.GET("/public/site", deps.HandlePublicSite)
		v1.GET("/setup/status", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"install_mode": "unified_hardened", "installed": true})
		})

		// Public CDK Redemption Workflow (Rate-limited per IP + Device fingerprint!)
		pubCDK := v1.Group("/public/cdk")
		{
			pubCDK.POST("/batch-ticket", security.RateLimit(deps.State, "batch_ticket", 10, time.Minute), deps.HandleIssueBatchTicket)
			pubCDK.POST("/preview", security.RateLimit(deps.State, "cdk_preview", 45, time.Minute), deps.HandleCDKPreview)
			pubCDK.POST("/preflight", security.RateLimit(deps.State, "cdk_preflight", 25, time.Minute), deps.HandleCDKPreflight)
			pubCDK.POST("/recover-subscription", security.RateLimit(deps.State, "cdk_recover", 10, time.Minute), deps.HandleRecoverSubscription)
			pubCDK.POST("/redeem", security.RateLimit(deps.State, "cdk_redeem", 30, time.Minute), deps.HandleCDKRedeem)
			pubCDK.GET("/result", security.RateLimit(deps.State, "cdk_result", 300, time.Minute), deps.HandleCDKResult)
			pubCDK.GET("/result-by-code", security.RateLimit(deps.State, "cdk_result_code", 90, time.Minute), deps.HandleCDKResultByCode)
			pubCDK.GET("/native-captcha/params", security.RateLimit(deps.State, "captcha_params", 30, time.Minute), deps.HandleNativeCaptchaParams)
			pubCDK.POST("/native-captcha/complete", security.RateLimit(deps.State, "captcha_complete", 15, time.Minute), deps.HandleNativeCaptchaComplete)
			pubCDK.POST("/exchange", security.RateLimit(deps.State, "partner_swap", 10, time.Minute), deps.HandlePartnerExchangeCDK)
		}

		// Public Lookup & Billing Check (Desensitized output + strict rate limit)
		v1.GET("/lookup/cdk", security.RateLimit(deps.State, "lookup_single", 30, time.Minute), deps.HandleLookupSingleCDK)
		v1.POST("/lookup/cdk/batch", security.RateLimit(deps.State, "lookup_batch", 10, time.Minute), deps.HandleLookupBatchCDK)
		v1.POST("/public/billing/check", security.RateLimit(deps.State, "billing_check", 20, time.Minute), deps.HandleBillingCheck)

		// Upstream Card Platform Webhook (XXXCard X-Signature HMAC-SHA256 verified)
		v1.POST("/webhooks/cardplatform", security.RateLimit(deps.State, "vcc_webhook", 300, time.Minute), deps.HandleCardPlatformWebhook)

		// Partner / Dujiao-Next Storefront Automated Issuance API (HMAC-SHA256 + Anti-Replay + IP Whitelist + Idempotency-Key)
		partnerGroup := v1.Group("/partner")
		partnerGroup.Use(security.RateLimit(deps.State, "partner_api", 120, time.Minute))
		partnerGroup.Use(security.RequirePartnerHMAC(deps.DB, deps.Vault))
		{
			partnerGroup.POST("/cdk/issue", deps.HandlePartnerIssueCDK)
		}

		adminBase := config.NormalizeAdminEntryPath(deps.Cfg.AdminEntryPath)
		requireAdminEntryGate := func(c *gin.Context) {
			if adminBase != "/ops" {
				got := strings.TrimSpace(c.GetHeader("X-Admin-Entry"))
				if subtle.ConstantTimeCompare([]byte(got), []byte(adminBase)) != 1 {
					c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"message": "API endpoint not found"})
					return
				}
			}
			c.Next()
		}

		// Admin Auth (Protected by stealth entry gate + 6 attempts/min per IP brute-force guard)
		v1.POST("/admin/login", requireAdminEntryGate, security.RateLimit(deps.State, "admin_login", 6, time.Minute), deps.HandleAdminLogin)
		v1.POST("/admin/logout", requireAdminEntryGate, deps.HandleAdminLogout)

		// Unified Admin Operations Kernel (Stealth entry gate + Single JWT + X-CSRF-Token Guard)
		admin := v1.Group("/admin")
		admin.Use(requireAdminEntryGate)
		admin.Use(security.RequireAdminAuth(deps.Cfg, deps.State))
		{
			admin.GET("/me", deps.HandleAdminMe)
			admin.GET("/dashboard", deps.HandleAdminDashboard)
			admin.POST("/breaker/reset", deps.HandleAdminBreakerReset)

			admin.GET("/cdkeys", deps.HandleAdminListCDKeys)
			admin.POST("/cdkeys/generate", deps.HandleAdminGenerateCDKeys)
			admin.PATCH("/cdkeys/:id/status", deps.HandleAdminUpdateCDKStatus)

			admin.GET("/orders", deps.HandleAdminListOrders)
			admin.GET("/orders/:id/events", deps.HandleAdminOrderEvents)
			admin.POST("/orders/:id/review", deps.HandleAdminReviewOrder)

			admin.GET("/cardplatform/providers", deps.HandleAdminListCardProviders)
			admin.PUT("/cardplatform/providers/:id", deps.HandleAdminUpdateCardProvider)
			admin.POST("/cardplatform/providers/:id/probe", deps.HandleAdminProbeCardProvider)
			admin.GET("/cardplatform/rules", deps.HandleAdminListCardRules)
			admin.POST("/cardplatform/rules", deps.HandleAdminSaveCardRule)
			admin.GET("/cardplatform/pool", deps.HandleAdminGetCardPool)
			admin.PUT("/cardplatform/pool/policy", deps.HandleAdminUpdateCardPoolPolicy)
			admin.POST("/cardplatform/pool/retire", deps.HandleAdminRetirePooledCards)

			admin.GET("/network/proxy", deps.HandleAdminGetProxyConfig)
			admin.PUT("/network/proxy", deps.HandleAdminSaveProxyConfig)
			admin.POST("/network/proxy/probe", deps.HandleAdminProbeProxy)

			admin.GET("/costs", deps.HandleAdminListCosts)
			admin.PUT("/costs/:id", deps.HandleAdminUpdateCost)

			admin.GET("/partners", deps.HandleAdminListPartners)
			admin.POST("/partners", deps.HandleAdminCreatePartner)
			admin.POST("/partners/:id/rotate-secret", deps.HandleAdminRotatePartnerSecret)

			admin.GET("/store/products", deps.HandleAdminListStoreProducts)
			admin.GET("/store/sku-presets", deps.HandleAdminStoreSKUPresets)
			admin.POST("/store/products/update", deps.HandleAdminUpdateStoreProduct)
			admin.POST("/store/products/upsert", deps.HandleAdminUpsertStoreProduct)
			admin.POST("/store/products/delete", deps.HandleAdminDeleteStoreProduct)

			admin.GET("/audit-logs", deps.HandleAdminAuditLogs)
		}
	}

	// Serve clean single-build Vue 3 SPA if dist exists (zero monkey-patch or stale chunk residue)
	distDir := deps.Cfg.FrontendDistDir
	if info, err := os.Stat(distDir); err == nil && info.IsDir() {
		assetsDir := filepath.Join(distDir, "assets")
		if _, err := os.Stat(assetsDir); err == nil {
			assetsGroup := r.Group("/assets")
			assetsGroup.Use(func(c *gin.Context) {
				c.Header("Cache-Control", "public, max-age=31536000, immutable")
				c.Next()
			})
			assetsGroup.StaticFS("/", gin.Dir(assetsDir, false))
		}
		adminBase := config.NormalizeAdminEntryPath(deps.Cfg.AdminEntryPath)
		publicSPARoutes := map[string]bool{
			"/":              true,
			"/billing":       true,
			"/session-guide": true,
			"/recharge":      true,
			"/batch":         true,
			"/history":       true,
			"/partner/swap":  true,
		}
		r.NoRoute(func(c *gin.Context) {
			reqPath := c.Request.URL.Path
			if strings.HasPrefix(reqPath, "/api/") {
				c.JSON(http.StatusNotFound, gin.H{"message": "API endpoint not found"})
				return
			}
			// Never return HTML for missing hashed JS/CSS chunks (prevents MIME-mismatch white-screens across deploys)
			if strings.HasPrefix(reqPath, "/assets/") {
				c.Status(http.StatusNotFound)
				return
			}
			cleanPath := strings.TrimRight(reqPath, "/")
			if cleanPath == "" {
				cleanPath = "/"
			}
			isAdminRoute := cleanPath == adminBase || strings.HasPrefix(cleanPath, adminBase+"/")
			if !isAdminRoute && !publicSPARoutes[cleanPath] {
				// Return true HTTP 404 on /ops, /admin, /login, and all guessed scanner paths!
				c.Header("Cache-Control", "no-store")
				c.String(http.StatusNotFound, "404 page not found")
				return
			}

			indexBytes, err := os.ReadFile(filepath.Join(distDir, "index.html"))
			if err != nil {
				c.Status(http.StatusNotFound)
				return
			}
			c.Header("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
			c.Header("Pragma", "no-cache")
			if isAdminRoute {
				metaTag := `<meta name="xl-adm-base" content="` + html.EscapeString(adminBase) + `">`
				injected := strings.Replace(string(indexBytes), "</head>", metaTag+"</head>", 1)
				c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(injected))
				return
			}
			c.Data(http.StatusOK, "text/html; charset=utf-8", indexBytes)
		})
	}

	return r
}
