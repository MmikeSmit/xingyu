package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"shier-cdk/internal/cardplatform"
	"shier-cdk/internal/crypto"
	"shier-cdk/internal/proxy"
	"shier-cdk/internal/security"
	"shier-cdk/internal/store"
)

const adminMaxFailedAttempts = 3

var (
	adminLoginMu       sync.Mutex
	adminDummyHashOnce sync.Once
	adminDummyHash     []byte
)

func getAdminDummyHash() []byte {
	adminDummyHashOnce.Do(func() {
		h, _ := bcrypt.GenerateFromPassword([]byte("dummy_timing_guard_password_2026"), bcrypt.DefaultCost)
		adminDummyHash = h
	})
	return adminDummyHash
}

func sendAdminLockoutAlert(username, clientIP, reason string) {
	apiKey := strings.TrimSpace(os.Getenv("RESEND_API_KEY"))
	alertTo := strings.TrimSpace(os.Getenv("ADMIN_ALERT_EMAIL"))
	sender := strings.TrimSpace(os.Getenv("ADMIN_ALERT_FROM"))
	if apiKey == "" || alertTo == "" {
		return
	}
	if sender == "" {
		sender = "XXX AI <noreply@xxx.example.com>"
	}
	payload := map[string]interface{}{
		"from":    sender,
		"to":      []string{alertTo},
		"subject": "【XXX AI 安全告警】后台控制台登录已触发 3 次错密锁定",
		"html": fmt.Sprintf(
			"<div style=\"font-family:system-ui,sans-serif;padding:20px;border:1px solid #fecaca;border-radius:12px;max-width:520px\">"+
				"<h3 style=\"margin:0 0 10px;color:#dc2626\">后台管理控制台已自动锁死</h3>"+
				"<p style=\"color:#334155;font-size:14px;line-height:1.6\">检测到针对管理员后台的连续 3 次密码错误，系统已自动锁死后台登录（前台商城买家下单与核销站自动充值完全不受影响）。</p>"+
				"<ul style=\"color:#334155;font-size:13px;line-height:1.8\">"+
				"<li><strong>触发原因：</strong>%s</li>"+
				"<li><strong>目标账号：</strong>%s</li>"+
				"<li><strong>来源 IP：</strong>%s</li>"+
				"<li><strong>触发时间：</strong>%s</li>"+
				"</ul>"+
				"<p style=\"color:#64748b;font-size:12px;margin-top:12px\">如需解封，请在您的本地管理电脑运行 <code>unlock-admin.ps1</code> 一键解锁脚本。</p></div>",
			html.EscapeString(reason), html.EscapeString(username), html.EscapeString(clientIP), time.Now().Format("2006-01-02 15:04:05 MST"),
		),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	client := &http.Client{Timeout: 6 * time.Second}
	req, err := http.NewRequest(http.MethodPost, "https://api.xxx-mail.example/emails", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}

func recordAdminIPFailure(s *ServerDeps, clientIP string, now time.Time) store.AdminLoginBan {
	var ban store.AdminLoginBan
	if err := s.DB.Where("client_ip = ?", clientIP).First(&ban).Error; err != nil {
		ban = store.AdminLoginBan{
			ClientIP:       clientIP,
			FailedAttempts: 1,
		}
		if ban.FailedAttempts >= adminMaxFailedAttempts {
			ban.LockedAt = &now
		}
		s.DB.Create(&ban)
		return ban
	}
	ban.FailedAttempts++
	if ban.FailedAttempts >= adminMaxFailedAttempts && ban.LockedAt == nil {
		ban.LockedAt = &now
	}
	s.DB.Save(&ban)
	return ban
}

func (s *ServerDeps) HandleAdminLogin(c *gin.Context) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Username) == "" || req.Password == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请输入管理员账号与密码"})
		return
	}

	username := strings.TrimSpace(req.Username)
	clientIP := c.ClientIP()

	adminLoginMu.Lock()
	// 1. Check permanent IP ban first (blocks scanners after 3 failed tries from same IP)
	var ipBan store.AdminLoginBan
	if err := s.DB.Where("client_ip = ?", clientIP).First(&ipBan).Error; err == nil {
		if ipBan.LockedAt != nil || ipBan.FailedAttempts >= adminMaxFailedAttempts {
			adminLoginMu.Unlock()
			s.DB.Create(&store.AuditLog{
				ActorType: "security",
				ActorName: username,
				Action:    "ADMIN_LOGIN_BLOCKED_IP",
				Target:    "admin_auth",
				ClientIP:  clientIP,
				Detail:    "已锁定的 IP 尝试登录后台被拦截",
			})
			c.JSON(http.StatusLocked, gin.H{"message": "密码连续错误已达 3 次，当前 IP 已被永久禁止登录后台，请由服务器持有人运行解锁脚本恢复"})
			return
		}
	}

	var admin store.AdminUser
	adminErr := s.DB.Where("username = ?", username).First(&admin).Error
	if adminErr == nil && (admin.LockedAt != nil || admin.FailedAttempts >= adminMaxFailedAttempts) {
		adminLoginMu.Unlock()
		s.DB.Create(&store.AuditLog{
			ActorType: "security",
			ActorName: admin.Username,
			Action:    "ADMIN_LOGIN_BLOCKED_LOCKED",
			Target:    "admin_auth",
			ClientIP:  clientIP,
			Detail:    "管理员账号处于 3 次错密永久锁定状态，拒绝登录",
		})
		c.JSON(http.StatusLocked, gin.H{"message": "密码连续错误已达 3 次，管理员后台已安全锁死，请由服务器持有人运行解锁脚本恢复"})
		return
	}
	adminLoginMu.Unlock()

	// 2. Unknown username: run constant-time dummy bcrypt so timing never reveals valid usernames,
	// and count strictly against caller IP (never lets random bots guessing 'admin' lock out real owner account!).
	if adminErr != nil {
		_ = bcrypt.CompareHashAndPassword(getAdminDummyHash(), []byte(req.Password))
		now := time.Now()
		adminLoginMu.Lock()
		ban := recordAdminIPFailure(s, clientIP, now)
		adminLoginMu.Unlock()

		s.DB.Create(&store.AuditLog{
			ActorType: "security",
			ActorName: username,
			Action:    "ADMIN_LOGIN_FAILED",
			Target:    "admin_auth",
			ClientIP:  clientIP,
			Detail:    fmt.Sprintf("未知管理员账号尝试失败 (IP 累计 %d/%d)", ban.FailedAttempts, adminMaxFailedAttempts),
		})
		if ban.LockedAt != nil || ban.FailedAttempts >= adminMaxFailedAttempts {
			c.JSON(http.StatusLocked, gin.H{"message": "密码连续错误已达 3 次，当前 IP 已被永久禁止登录后台，请由服务器持有人运行解锁脚本恢复"})
			return
		}
		c.JSON(http.StatusUnauthorized, gin.H{"message": "账号或密码错误"})
		return
	}

	// 3. Real admin username: verify password
	if bcrypt.CompareHashAndPassword([]byte(admin.PasswordHash), []byte(req.Password)) != nil {
		now := time.Now()
		adminLoginMu.Lock()
		s.DB.Where("id = ?", admin.ID).First(&admin)
		admin.FailedAttempts++
		justLockedAccount := false
		if admin.FailedAttempts >= adminMaxFailedAttempts && admin.LockedAt == nil {
			admin.LockedAt = &now
			justLockedAccount = true
		}
		s.DB.Model(&admin).Updates(map[string]interface{}{
			"failed_attempts": admin.FailedAttempts,
			"locked_at":       admin.LockedAt,
		})
		ban := recordAdminIPFailure(s, clientIP, now)
		adminLoginMu.Unlock()

		s.DB.Create(&store.AuditLog{
			ActorType: "security",
			ActorName: admin.Username,
			Action:    "ADMIN_LOGIN_FAILED",
			Target:    "admin_auth",
			ClientIP:  clientIP,
			Detail:    fmt.Sprintf("管理员密码校验失败 (账号累计 %d/%d, IP 累计 %d/%d)", admin.FailedAttempts, adminMaxFailedAttempts, ban.FailedAttempts, adminMaxFailedAttempts),
		})
		if justLockedAccount {
			go sendAdminLockoutAlert(admin.Username, clientIP, "管理员账号连续 3 次密码错误触发全局安全锁死")
		}
		if admin.LockedAt != nil || admin.FailedAttempts >= adminMaxFailedAttempts || ban.LockedAt != nil {
			c.JSON(http.StatusLocked, gin.H{"message": "密码连续错误已达 3 次，管理员后台已安全锁死，请由服务器持有人运行解锁脚本恢复"})
			return
		}
		remaining := adminMaxFailedAttempts - admin.FailedAttempts
		c.JSON(http.StatusUnauthorized, gin.H{"message": fmt.Sprintf("账号或密码错误（再错 %d 次将永久锁死后台）", remaining)})
		return
	}

	tokenStr, csrfToken, err := security.IssueAdminJWT(s.Cfg, admin.ID, admin.Username, admin.Role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "签发管理会话失败"})
		return
	}

	now := time.Now()
	adminLoginMu.Lock()
	s.DB.Model(&admin).Updates(map[string]interface{}{
		"last_login_at":   &now,
		"failed_attempts": 0,
		"locked_at":       nil,
	})
	s.DB.Where("client_ip = ?", clientIP).Delete(&store.AdminLoginBan{})
	adminLoginMu.Unlock()
	s.DB.Create(&store.AuditLog{
		ActorType: "admin",
		ActorName: admin.Username,
		Action:    "ADMIN_LOGIN_SUCCESS",
		Target:    "admin_auth",
		ClientIP:  c.ClientIP(),
		Detail:    "登录统一管理后台",
	})

	secureCookie := s.Cfg.Env == "production"
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie("admin_session", tokenStr, 12*3600, "/", "", secureCookie, true)

	c.JSON(http.StatusOK, gin.H{
		"token":      tokenStr,
		"csrf_token": csrfToken,
		"username":   admin.Username,
		"role":       admin.Role,
	})
}

func (s *ServerDeps) HandleAdminLogout(c *gin.Context) {
	var rawToken string
	authHeader := c.GetHeader("Authorization")
	if strings.HasPrefix(authHeader, "Bearer ") {
		rawToken = strings.TrimPrefix(authHeader, "Bearer ")
	} else if cookieTok, err := c.Cookie("admin_session"); err == nil {
		rawToken = cookieTok
	}
	if rawToken != "" && s.State != nil {
		claims := &security.AdminClaims{}
		tok, err := jwt.ParseWithClaims(rawToken, claims, func(token *jwt.Token) (interface{}, error) {
			if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("unexpected signing method")
			}
			return []byte(s.Cfg.JWTSecret), nil
		})
		csrfHeader := c.GetHeader("X-CSRF-Token")
		if err == nil && tok.Valid && csrfHeader != "" && hmac.Equal([]byte(csrfHeader), []byte(claims.CSRF)) {
			_ = s.State.Set(c.Request.Context(), security.AdminTokenRevokeKey(rawToken), "1", 13*time.Hour)
		}
	}
	secureCookie := s.Cfg.Env == "production"
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie("admin_session", "", -1, "/", "", secureCookie, true)
	c.JSON(http.StatusOK, gin.H{"message": "已安全退出"})
}

func (s *ServerDeps) HandleAdminMe(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"username": c.GetString("admin_username"),
		"role":     c.GetString("admin_role"),
	})
}

func (s *ServerDeps) HandleAdminDashboard(c *gin.Context) {
	var totalCDKs, unusedCDKs, usedCDKs int64
	s.DB.Model(&store.CDKey{}).Count(&totalCDKs)
	s.DB.Model(&store.CDKey{}).Where("status = ?", "unused").Count(&unusedCDKs)
	s.DB.Model(&store.CDKey{}).Where("status = ?", "used").Count(&usedCDKs)

	var totalOrders, completedOrders, reviewOrders, declinedOrders, purgedOrders int64
	s.DB.Model(&store.RedemptionOrder{}).Count(&totalOrders)
	s.DB.Model(&store.RedemptionOrder{}).Where("status = ?", "completed").Count(&completedOrders)
	s.DB.Model(&store.RedemptionOrder{}).Where("status IN ?", []string{"review", "card_open_review", "card_recharge_review", "upstream_confirm_review"}).Count(&reviewOrders)
	s.DB.Model(&store.RedemptionOrder{}).Where("status = ?", "declined").Count(&declinedOrders)
	s.DB.Model(&store.RedemptionOrder{}).Where("credential_purged = ?", true).Count(&purgedOrders)

	bins := s.collectConfiguredBINs()
	breakerSnap := s.Breaker.Snapshot(c.Request.Context(), bins)

	var recentOrders []store.RedemptionOrder
	s.DB.Order("id desc").Limit(8).Find(&recentOrders)

	financials := s.buildDashboardFinancials(c.Request.Context())

	c.JSON(http.StatusOK, gin.H{
		"metrics": gin.H{
			"total_cdks":       totalCDKs,
			"unused_cdks":      unusedCDKs,
			"used_cdks":        usedCDKs,
			"total_orders":     totalOrders,
			"completed_orders": completedOrders,
			"review_orders":    reviewOrders,
			"declined_orders":  declinedOrders,
			"purged_orders":    purgedOrders,
		},
		"financials":      financials,
		"circuit_breaker": breakerSnap,
		"recent_orders":   recentOrders,
	})
}

func (s *ServerDeps) buildDashboardFinancials(parentCtx context.Context) gin.H {
	usdToCNY := 6.68
	retailByPlan := map[string]float64{
		"plus":    105.0,
		"pro_5x":  585.0,
		"pro_20x": 970.0,
		"pro_50x": 3100.0,
		"go":      38.0,
	}
	var costRows []store.CostPlanConfig
	s.DB.Find(&costRows)
	for _, r := range costRows {
		if r.USDToCNYRate > 0 {
			usdToCNY = r.USDToCNYRate
		}
		if r.PlanType != "" && r.RetailPriceCNY > 0 {
			retailByPlan[strings.ToLower(r.PlanType)] = r.RetailPriceCNY
		}
	}

	// 1. Completed CDK redemptions (across ALL channels: catfk, 16688, direct website, manual)
	var completedRows []store.RedemptionOrder
	s.DB.Where("status = ?", "completed").Find(&completedRows)
	cstLoc := time.FixedZone("CST", 8*3600)
	todayStr := time.Now().In(cstLoc).Format("2006-01-02")

	redeemedCount := len(completedRows)
	redeemedTodayCount := 0
	redeemedRetailCNY := 0.0
	redeemedTodayRetailCNY := 0.0
	redeemedEstCostUSD := 0.0
	for _, ord := range completedRows {
		valCNY := retailByPlan[strings.ToLower(strings.TrimSpace(ord.PlanType))]
		if valCNY <= 0 && ord.AmountUSD > 0 {
			valCNY = ord.AmountUSD * usdToCNY
		}
		redeemedRetailCNY += valCNY
		redeemedEstCostUSD += ord.AmountUSD + ord.AmortizedOpenFeeUSD + ord.DirectServiceFeeUSD
		ts := ord.UpdatedAt
		if ts.IsZero() {
			ts = ord.CreatedAt
		}
		if ts.In(cstLoc).Format("2006-01-02") == todayStr {
			redeemedTodayCount++
			redeemedTodayRetailCNY += valCNY
		}
	}

	// 2. Direct storefront paid orders (USDT / EPay on xxx.example.com)
	storePaidCount := 0
	storePaidCNY := 0.0
	storePaidUSDT := 0.0
	if stCode, rawOrders, err := callStoreAdminAPI(http.MethodGet, "/api/admin/orders", nil); err == nil && stCode == http.StatusOK {
		var ordEnv struct {
			Orders []struct {
				State       string `json:"state"`
				Total       int    `json:"total"`
				UsdtDisplay string `json:"usdtDisplay"`
				UsdtAmount  string `json:"usdt_display"`
			} `json:"orders"`
		}
		if json.Unmarshal(rawOrders, &ordEnv) == nil {
			for _, do := range ordEnv.Orders {
				st := strings.ToLower(strings.TrimSpace(do.State))
				if st == "paid" || st == "fulfilled" {
					storePaidCount++
					storePaidCNY += float64(do.Total) / 100.0
					uStr := strings.TrimSpace(do.UsdtDisplay)
					if uStr == "" {
						uStr = strings.TrimSpace(do.UsdtAmount)
					}
					if uVal, pErr := strconv.ParseFloat(uStr, 64); pErr == nil && uVal > 0 {
						storePaidUSDT += uVal
					}
				}
			}
		}
	}

	// 3. Upstream card platform live cumulative recharge, wallet balance, active cards float & net consumed
	upstreamOnline := false
	upstreamCumulativeRechargeUSD := 0.0
	upstreamWalletBalanceUSD := 0.0
	upstreamCardsFloatUSD := 0.0
	upstreamActiveCards := 0
	upstreamTotalRemainingUSD := 0.0
	upstreamNetConsumedUSD := 0.0
	upstreamTierName := ""

	var pCfg store.CardProviderConfig
	if s.DB.Where("provider_code = ? AND enabled = ?", "xxxcard_openapi", true).First(&pCfg).Error == nil {
		if apiKey, err := s.Vault.Open(pCfg.APIKeyEncrypted, "provider:"+pCfg.ProviderCode); err == nil && strings.TrimSpace(apiKey) != "" {
			zDrv := cardplatform.NewXXXCardProvider(pCfg.APIBaseURL, pCfg.AppID, apiKey)
			upCtx, cancel := context.WithTimeout(parentCtx, 4*time.Second)
			defer cancel()

			type balRes struct {
				info *cardplatform.ZovoBalanceInfo
				err  error
			}
			type vipRes struct {
				info *cardplatform.ZovoVIPInfo
				err  error
			}
			type cardRes struct {
				flt float64
				cnt int
				err error
			}
			bCh := make(chan balRes, 1)
			vCh := make(chan vipRes, 1)
			cCh := make(chan cardRes, 1)
			go func() {
				b, e := zDrv.GetDetailedBalance(upCtx)
				bCh <- balRes{b, e}
			}()
			go func() {
				v, e := zDrv.GetVIPInfo(upCtx)
				vCh <- vipRes{v, e}
			}()
			go func() {
				f, n, e := zDrv.GetActiveCardsFloatUSD(upCtx)
				cCh <- cardRes{f, n, e}
			}()
			br := <-bCh
			vr := <-vCh
			cr := <-cCh

			if br.err == nil && br.info != nil {
				upstreamOnline = true
				upstreamWalletBalanceUSD = br.info.SpendableBalance
			}
			if vr.err == nil && vr.info != nil {
				upstreamOnline = true
				upstreamCumulativeRechargeUSD = vr.info.CumulativeRecharge
				upstreamTierName = vr.info.TierName
			}
			if cr.err == nil {
				upstreamCardsFloatUSD = cr.flt
				upstreamActiveCards = cr.cnt
			} else {
				// Fallback to local active pooled card estimate
				var localCards []store.PooledVirtualCard
				s.DB.Where("status = ?", "active").Find(&localCards)
				upstreamActiveCards = len(localCards)
				for _, lc := range localCards {
					upstreamCardsFloatUSD += lc.EstimatedFloatUSD
				}
			}
			upstreamTotalRemainingUSD = roundTwo(upstreamWalletBalanceUSD + upstreamCardsFloatUSD)
			if upstreamCumulativeRechargeUSD > upstreamTotalRemainingUSD {
				upstreamNetConsumedUSD = roundTwo(upstreamCumulativeRechargeUSD - upstreamTotalRemainingUSD)
			}
		}
	}

	return gin.H{
		"usd_to_cny_rate":                    usdToCNY,
		"upstream_online":                    upstreamOnline,
		"upstream_cumulative_recharge_usd":   roundTwo(upstreamCumulativeRechargeUSD),
		"upstream_cumulative_recharge_cny":   roundTwo(upstreamCumulativeRechargeUSD * usdToCNY),
		"upstream_wallet_balance_usd":        roundTwo(upstreamWalletBalanceUSD),
		"upstream_cards_float_usd":           roundTwo(upstreamCardsFloatUSD),
		"upstream_active_cards":              upstreamActiveCards,
		"upstream_total_remaining_usd":       upstreamTotalRemainingUSD,
		"upstream_total_remaining_cny":       roundTwo(upstreamTotalRemainingUSD * usdToCNY),
		"upstream_net_consumed_usd":          upstreamNetConsumedUSD,
		"upstream_net_consumed_cny":          roundTwo(upstreamNetConsumedUSD * usdToCNY),
		"upstream_tier_name":                 upstreamTierName,
		"redeemed_orders_count":              redeemedCount,
		"redeemed_orders_today_count":        redeemedTodayCount,
		"redeemed_retail_value_cny":          roundTwo(redeemedRetailCNY),
		"redeemed_today_retail_cny":          roundTwo(redeemedTodayRetailCNY),
		"redeemed_est_cost_usd":              roundTwo(redeemedEstCostUSD),
		"store_paid_orders_count":            storePaidCount,
		"store_paid_total_cny":               roundTwo(storePaidCNY),
		"store_paid_usdt":                    math.Round(storePaidUSDT*10000) / 10000,
	}
}

func (s *ServerDeps) HandleAdminBreakerReset(c *gin.Context) {
	bins := s.collectConfiguredBINs()
	s.Breaker.Reset(c.Request.Context(), bins)
	s.DB.Create(&store.AuditLog{
		ActorType: "admin",
		ActorName: c.GetString("admin_username"),
		Action:    "BREAKER_MANUAL_RESET",
		Target:    "circuit_breaker",
		ClientIP:  c.ClientIP(),
		Detail:    "管理员手动复位卡台拒付率保护熔断器",
	})
	c.JSON(http.StatusOK, gin.H{"message": "卡台拒付率熔断器已复位，恢复正常自动开卡"})
}

func (s *ServerDeps) HandleAdminListCDKeys(c *gin.Context) {
	status := strings.TrimSpace(c.Query("status"))
	product := strings.TrimSpace(c.Query("product"))
	q := s.DB.Model(&store.CDKey{})
	if status != "" {
		q = q.Where("status = ?", status)
	}
	if product != "" {
		q = q.Where("product = ?", product)
	}
	var list []store.CDKey
	q.Order("id desc").Limit(200).Find(&list)
	c.JSON(http.StatusOK, gin.H{"items": list})
}

func (s *ServerDeps) HandleAdminGenerateCDKeys(c *gin.Context) {
	var req struct {
		SKUCode       string  `json:"sku_code"`
		Product       string  `json:"product"`
		PlanType      string  `json:"plan_type"`
		PlanLabel     string  `json:"plan_label"`
		PlanFlow      string  `json:"plan_flow"`
		Region        string  `json:"region"`
		Quantity      int     `json:"quantity"`
		ServiceFeeCNY float64 `json:"service_fee_cny"`
		Note          string  `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "参数错误"})
		return
	}

	if preset, ok := skuPresetCatalog[req.SKUCode]; ok {
		req.Product = preset.Product
		req.PlanType = preset.PlanType
		req.PlanLabel = preset.PlanLabel
		req.PlanFlow = preset.PlanFlow
		req.Region = preset.Region
	}
	if req.Product == "" || req.PlanType == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请选择套餐预设或填写 product / plan_type"})
		return
	}
	if req.PlanLabel == "" {
		req.PlanLabel = strings.ToUpper(req.Product) + " - " + req.PlanType
	}
	if req.PlanFlow == "" {
		req.PlanFlow = "standard"
	}
	if req.Region == "" {
		req.Region = "PH"
	}
	if req.Quantity <= 0 {
		req.Quantity = 1
	}
	if req.Quantity > 500 {
		req.Quantity = 500
	}

	codes := make([]string, 0, req.Quantity)
	rows := make([]store.CDKey, 0, req.Quantity)
	for i := 0; i < req.Quantity; i++ {
		code, err := crypto.GenerateCDK(s.Cfg.CDKHMACSecret)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"message": "随机数生成器异常"})
			return
		}
		codes = append(codes, code)
		rows = append(rows, store.CDKey{
			Code:          code,
			Product:       req.Product,
			PlanType:      req.PlanType,
			PlanLabel:     req.PlanLabel,
			PlanFlow:      req.PlanFlow,
			Region:        req.Region,
			Status:        "unused",
			ServiceFeeCNY: req.ServiceFeeCNY,
			MaxPreflight:  s.Cfg.MaxPreflightPerCDK,
			Note:          req.Note,
		})
	}

	if err := s.DB.CreateInBatches(&rows, 100).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": "批量写入卡密失败"})
		return
	}

	s.DB.Create(&store.AuditLog{
		ActorType: "admin",
		ActorName: c.GetString("admin_username"),
		Action:    "ADMIN_BATCH_GENERATE_CDK",
		Target:    req.PlanLabel,
		ClientIP:  c.ClientIP(),
		Detail:    "批量生成带 HMAC 校验位卡密数量: " + string(rune('0'))[:0] + formatInt(len(codes)),
	})

	c.JSON(http.StatusCreated, gin.H{
		"count": len(codes),
		"codes": codes,
		"items": rows,
	})
}

func (s *ServerDeps) HandleAdminUpdateCDKStatus(c *gin.Context) {
	id := c.Param("id")
	var req struct {
		Status string `json:"status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.Status != "disabled" && req.Status != "unused") {
		c.JSON(http.StatusBadRequest, gin.H{"message": "仅支持切换为 disabled 或 unused"})
		return
	}
	var cur store.CDKey
	if err := s.DB.First(&cur, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "卡密不存在"})
		return
	}
	if cur.Status == "used" || cur.Status == "processing" || cur.Status == "swapped" {
		c.JSON(http.StatusConflict, gin.H{"message": "已核销、执行中或已置换的卡密禁止修改状态，防止重复充值风险"})
		return
	}
	updates := map[string]interface{}{"status": req.Status}
	if req.Status == "unused" {
		updates["preflight_used"] = 0
		updates["card_open_count"] = 0
	}
	s.DB.Model(&cur).Updates(updates)
	s.DB.Create(&store.AuditLog{
		ActorType: "admin",
		ActorName: c.GetString("admin_username"),
		Action:    "ADMIN_UPDATE_CDK_STATUS",
		Target:    "cdk#" + id,
		ClientIP:  c.ClientIP(),
		Detail:    "状态更新为 " + req.Status,
	})
	c.JSON(http.StatusOK, gin.H{"message": "卡密状态已更新"})
}

func (s *ServerDeps) HandleAdminListOrders(c *gin.Context) {
	status := strings.TrimSpace(c.Query("status"))
	q := s.DB.Model(&store.RedemptionOrder{})
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var orders []store.RedemptionOrder
	q.Order("id desc").Limit(150).Find(&orders)
	c.JSON(http.StatusOK, gin.H{"items": orders})
}

func (s *ServerDeps) HandleAdminOrderEvents(c *gin.Context) {
	id := c.Param("id")
	var events []store.OrderEvent
	s.DB.Where("order_id = ?", id).Order("id asc").Find(&events)
	c.JSON(http.StatusOK, gin.H{"events": events})
}

func (s *ServerDeps) HandleAdminReviewOrder(c *gin.Context) {
	id := c.Param("id")
	var req struct {
		Action string `json:"action"` // "retry" or "cancel_refund"
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "参数无效"})
		return
	}

	var order store.RedemptionOrder
	if err := s.DB.First(&order, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "订单不存在"})
		return
	}
	if order.Status == "completed" || order.Status == "cancelled" || order.Status == "finalizing" || order.Status == "processing" || order.Status == "queued" {
		c.JSON(http.StatusConflict, gin.H{"message": "已完成、已取消或正在执行中的订单不可执行人工重试或退卡操作"})
		return
	}

	// FINANCIAL SAFETY GUARD: If an upstream XXXCard direct order was already submitted, check its live status first
	// so we NEVER double-charge or refund/re-enable a CDK whose upstream charge actually succeeded!
	if order.UpstreamDirectOrderID > 0 && order.CardProvider == "xxxcard_openapi" {
		upSt, upErr := s.Pipeline.ReconcileUpstreamDirectOrder(c.Request.Context(), &order)
		if upErr == nil {
			switch upSt {
			case "completed":
				c.JSON(http.StatusOK, gin.H{
					"message": "检测到上游卡台该笔订单已实际扣款开通成功！系统已自动为您同步为【已完成】状态、关闭下期自动续费并完成卡密核销，避免重复充值损失",
				})
				return
			case "pending", "processing", "queued":
				c.JSON(http.StatusConflict, gin.H{
					"message": "上游卡台该笔订单仍在扣款执行中 (状态: " + upSt + ")，请稍候再试，切勿中途重发或退卡",
				})
				return
			}
		}
	}

	switch req.Action {
	case "retry":
		if _, credErr := s.Pipeline.LoadEphemeralCredential(c.Request.Context(), order.RedemptionToken); credErr != nil {
			c.JSON(http.StatusConflict, gin.H{
				"message": "该订单的临时加密会话已按阅后即焚/超时策略销毁，无法后台无感重放；请点击「取消并恢复卡密」让买家重新提交最新凭证",
			})
			return
		}
		s.DB.Model(&store.CDKey{}).Where("code = ? AND status NOT IN ?", order.CDKCode, []string{"used", "swapped", "disabled"}).Updates(map[string]interface{}{
			"status":          "processing",
			"card_open_count": 0,
		})
		s.DB.Model(&order).Updates(map[string]interface{}{
			"status":       "queued",
			"user_message": "管理员已审核放行，重新进入自动核销队列...",
		})
		s.Pipeline.Enqueue(order.ID)
		c.JSON(http.StatusOK, gin.H{"message": "已放行并重置开卡配额，订单已重新进入自动核销队列"})
	case "cancel_refund":
		// Sweep/close any opened virtual card before cancelling so card funds return to XXXCard wallet!
		s.Pipeline.CancelAndSweepCard(c.Request.Context(), &order)
		s.DB.Model(&store.CDKey{}).Where("code = ? AND status NOT IN ?", order.CDKCode, []string{"used", "swapped"}).Updates(map[string]interface{}{
			"status":          "unused",
			"card_open_count": 0, // Admin explicitly approved full reset
			"preflight_used":  0,
			"masked_email":    "",
			"email_hash":      "",
		})
		c.JSON(http.StatusOK, gin.H{"message": "订单已取消，虚拟卡余额已回收，临时凭证已销毁，卡密已完整重置为未使用状态"})
	default:
		c.JSON(http.StatusBadRequest, gin.H{"message": "未知操作"})
	}
}

func (s *ServerDeps) HandleAdminListCardProviders(c *gin.Context) {
	var providers []store.CardProviderConfig
	s.DB.Order("priority asc").Find(&providers)
	c.JSON(http.StatusOK, gin.H{
		"egress_ip_hint": c.ClientIP(),
		"webhook_path":   "/api/v1/webhooks/cardplatform",
		"providers":      providers,
	})
}

func (s *ServerDeps) HandleAdminUpdateCardProvider(c *gin.Context) {
	id := c.Param("id")
	var provider store.CardProviderConfig
	if err := s.DB.First(&provider, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "卡台通道不存在"})
		return
	}

	var req struct {
		DisplayName        string  `json:"display_name"`
		IssuerSlot         string  `json:"issuer_slot"`
		APIBaseURL         string  `json:"api_base_url"`
		AppID              string  `json:"app_id"`
		APIKeyPlain        string  `json:"api_key_plain"`
		WebhookSecretPlain string  `json:"webhook_secret_plain"`
		OpenCardFeeUSD     float64 `json:"open_card_fee_usd"`
		TopupFeeRate       float64 `json:"topup_fee_rate"`
		Enabled            bool    `json:"enabled"`
		SandboxMode        string  `json:"sandbox_mode"`
		Priority           int     `json:"priority"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "参数格式错误"})
		return
	}

	if s.Cfg.Env == "production" && provider.ProviderCode == "mock_sandbox" && req.Enabled {
		c.JSON(http.StatusBadRequest, gin.H{"message": "生产环境已锁定禁用内置沙盒虚拟卡通道，请仅启用真实卡台"})
		return
	}

	cleanBaseURL := strings.TrimSpace(req.APIBaseURL)
	if cleanBaseURL != "" {
		parsedU, uErr := url.Parse(cleanBaseURL)
		if uErr != nil || parsedU.Hostname() == "" {
			c.JSON(http.StatusBadRequest, gin.H{"message": "卡台 API 地址格式无效"})
			return
		}
		hostLow := strings.ToLower(parsedU.Hostname())
		isLocalDevHost := (hostLow == "127.0.0.1" || hostLow == "localhost" || hostLow == "::1") && s.Cfg.Env != "production"
		isSandboxPlaceholder := provider.ProviderCode == "mock_sandbox" && hostLow == "sandbox.vcc.local"
		if parsedU.Scheme != "https" && !isLocalDevHost {
			c.JSON(http.StatusBadRequest, gin.H{"message": "卡台 API 地址必须使用 https:// 加密协议"})
			return
		}
		if !isLocalDevHost && !isSandboxPlaceholder {
			if hostLow == "localhost" || strings.HasSuffix(hostLow, ".local") || strings.HasSuffix(hostLow, ".internal") {
				c.JSON(http.StatusBadRequest, gin.H{"message": "卡台 API 地址禁止指向本地或内网保留域名"})
				return
			}
			if ip := net.ParseIP(hostLow); ip != nil {
				if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
					c.JSON(http.StatusBadRequest, gin.H{"message": "卡台 API 地址禁止指向内网或元数据 IP"})
					return
				}
			}
		}
	}

	updates := map[string]interface{}{
		"display_name":      req.DisplayName,
		"issuer_slot":       req.IssuerSlot,
		"api_base_url":      cleanBaseURL,
		"app_id":            strings.TrimSpace(req.AppID),
		"open_card_fee_usd": req.OpenCardFeeUSD,
		"topup_fee_rate":    req.TopupFeeRate,
		"enabled":           req.Enabled,
		"sandbox_mode":      req.SandboxMode,
		"priority":          req.Priority,
	}

	if strings.TrimSpace(req.APIKeyPlain) != "" {
		k := strings.TrimSpace(req.APIKeyPlain)
		sealed, err := s.Vault.Seal(k, "provider:"+provider.ProviderCode)
		if err == nil {
			updates["api_key_encrypted"] = sealed
			if len(k) > 8 {
				updates["api_key_masked"] = k[:4] + "***" + k[len(k)-4:]
			} else {
				updates["api_key_masked"] = "已加密配置"
			}
		}
	}

	if strings.TrimSpace(req.WebhookSecretPlain) != "" {
		wh := strings.TrimSpace(req.WebhookSecretPlain)
		sealed, err := s.Vault.Seal(wh, "whsec:"+provider.ProviderCode)
		if err == nil {
			updates["webhook_secret_encrypted"] = sealed
			if len(wh) > 8 {
				updates["webhook_secret_masked"] = wh[:6] + "***" + wh[len(wh)-3:]
			} else {
				updates["webhook_secret_masked"] = "已加密配置"
			}
		}
	}

	s.DB.Model(&provider).Updates(updates)
	s.DB.Create(&store.AuditLog{
		ActorType: "admin",
		ActorName: c.GetString("admin_username"),
		Action:    "ADMIN_UPDATE_CARD_PROVIDER",
		Target:    provider.ProviderCode,
		ClientIP:  c.ClientIP(),
		Detail:    "更新卡台配置 (sandbox_mode=" + req.SandboxMode + ")",
	})
	c.JSON(http.StatusOK, gin.H{"message": "卡台通道配置已加密保存"})
}

func (s *ServerDeps) HandleAdminProbeCardProvider(c *gin.Context) {
	id := c.Param("id")
	var provider store.CardProviderConfig
	if err := s.DB.First(&provider, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "卡台通道不存在"})
		return
	}

	if provider.ProviderCode == "mock_sandbox" {
		drv := cardplatform.NewMockSandboxProvider(provider.SandboxMode)
		bal, _ := drv.GetBalanceUSD(c.Request.Context())
		c.JSON(http.StatusOK, gin.H{
			"message": "内置沙盒卡台就绪",
			"balance": gin.H{
				"balance":                bal,
				"spendable_balance":      bal,
				"account_reserve_amount": 0,
				"currency":               "USD",
			},
		})
		return
	}

	apiKey, err := s.Vault.Open(provider.APIKeyEncrypted, "provider:"+provider.ProviderCode)
	if err != nil || strings.TrimSpace(apiKey) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "请先填入并保存该卡台通道的 sk_... 密钥后再测试连通性"})
		return
	}

	if provider.ProviderCode == "xxxcard_openapi" {
		zDrv := cardplatform.NewXXXCardProvider(provider.APIBaseURL, provider.AppID, apiKey)
		info, err := zDrv.GetDetailedBalance(c.Request.Context())
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"message": "XXXCard OpenAPI 连通失败: " + err.Error()})
			return
		}
		if vip, vErr := zDrv.GetVIPInfo(c.Request.Context()); vErr == nil && vip != nil {
			info.CumulativeRecharge = vip.CumulativeRecharge
			info.TierName = vip.TierName
		}
		c.JSON(http.StatusOK, gin.H{
			"message": "XXXCard OpenAPI 连通成功",
			"balance": info,
		})
		return
	}

	hDrv := cardplatform.NewHTTPOpenAPIProvider(provider.ProviderCode, provider.APIBaseURL, apiKey)
	bal, err := hDrv.GetBalanceUSD(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"message": "卡台连通失败: " + err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"message": "卡台连通成功",
		"balance": gin.H{"balance": bal, "spendable_balance": bal, "currency": "USD"},
	})
}

func (s *ServerDeps) HandleAdminListCardRules(c *gin.Context) {
	var rules []store.CardSelectionRule
	s.DB.Order("sort_order asc").Find(&rules)
	c.JSON(http.StatusOK, gin.H{"items": rules})
}

func (s *ServerDeps) HandleAdminSaveCardRule(c *gin.Context) {
	var req store.CardSelectionRule
	if err := c.ShouldBindJSON(&req); err != nil || req.RuleCode == "" || req.AllowedBINs == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "规则编码与 BIN 列表不能为空"})
		return
	}
	if req.ID == 0 {
		if err := s.DB.Create(&req).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"message": "创建选卡规则失败 (编码可能重复)"})
			return
		}
	} else {
		s.DB.Save(&req)
	}
	c.JSON(http.StatusOK, gin.H{"message": "选卡路由规则已保存", "item": req})
}

func (s *ServerDeps) HandleAdminGetCardPool(c *gin.Context) {
	policy := s.Pipeline.LoadPoolPolicy()
	var cards []store.PooledVirtualCard
	s.DB.Order("id desc").Limit(60).Find(&cards)

	activeCount := 0
	totalFloat := 0.0
	for _, card := range cards {
		if card.Status == "active" {
			activeCount++
			totalFloat += card.EstimatedFloatUSD
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"policy":          policy,
		"cards":           cards,
		"active_cards":    activeCount,
		"total_float_usd": roundTwo(totalFloat),
	})
}

func (s *ServerDeps) HandleAdminUpdateCardPoolPolicy(c *gin.Context) {
	var req struct {
		Enabled              bool    `json:"enabled"`
		LightMaxUses         int     `json:"light_max_uses"`
		Pro20MaxUses         int     `json:"pro20_max_uses"`
		CountFailures        bool    `json:"count_failures"`
		CooldownSeconds      int     `json:"cooldown_seconds"`
		MaxAutoSwitches      int     `json:"max_auto_switches"`
		StrictSelect         bool    `json:"strict_select"`
		AutoCancelRenewal    bool    `json:"auto_cancel_renewal"`
		UseUpstreamGPTDirect bool    `json:"use_upstream_direct"`
		MaxIdleSweepMinutes  int     `json:"max_idle_sweep_minutes"`
		DirectServiceFeeUSD  float64 `json:"direct_service_fee_usd"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "策略参数格式无效"})
		return
	}
	if req.LightMaxUses < 1 || req.LightMaxUses > 20 {
		req.LightMaxUses = 5
	}
	if req.Pro20MaxUses < 1 || req.Pro20MaxUses > 10 {
		req.Pro20MaxUses = 3
	}
	if req.CooldownSeconds < 0 || req.CooldownSeconds > 3600 {
		req.CooldownSeconds = 15
	}
	if req.MaxAutoSwitches < 0 || req.MaxAutoSwitches > 5 {
		req.MaxAutoSwitches = 2
	}
	if req.MaxIdleSweepMinutes < 0 || req.MaxIdleSweepMinutes > 1440 {
		req.MaxIdleSweepMinutes = 30
	}
	if req.DirectServiceFeeUSD < 0 || req.DirectServiceFeeUSD > 10 {
		req.DirectServiceFeeUSD = 0.15
	}

	var pol store.CardPoolPolicy
	if err := s.DB.First(&pol).Error; err != nil {
		pol = store.CardPoolPolicy{}
		s.DB.Create(&pol)
	}
	s.DB.Model(&pol).Updates(map[string]interface{}{
		"enabled":                req.Enabled,
		"light_max_uses":         req.LightMaxUses,
		"pro20_max_uses":         req.Pro20MaxUses,
		"count_failures":         req.CountFailures,
		"cooldown_seconds":       req.CooldownSeconds,
		"max_auto_switches":      req.MaxAutoSwitches,
		"strict_select":          req.StrictSelect,
		"auto_cancel_renewal":    req.AutoCancelRenewal,
		"use_upstream_gpt_direct": req.UseUpstreamGPTDirect,
		"max_idle_sweep_minutes": req.MaxIdleSweepMinutes,
		"direct_service_fee_usd": req.DirectServiceFeeUSD,
	})

	syncNote := "本地受控限次卡池与秒关续费策略已生效"
	if syncErr := s.Pipeline.SyncPolicyToXXXCard(c.Request.Context()); syncErr == nil {
		syncNote += "，并已同步写入 XXXCard 上游 /xxx-direct/card-rules"
	}

	s.DB.Create(&store.AuditLog{
		ActorType: "admin",
		ActorName: c.GetString("admin_username"),
		Action:    "ADMIN_UPDATE_CARD_POOL_POLICY",
		Target:    "card_pool_policy",
		ClientIP:  c.ClientIP(),
		Detail:    syncNote,
	})
	c.JSON(http.StatusOK, gin.H{"message": syncNote, "policy": s.Pipeline.LoadPoolPolicy()})
}

func (s *ServerDeps) HandleAdminRetirePooledCards(c *gin.Context) {
	var req struct {
		ID  uint `json:"id"`
		All bool `json:"all"`
	}
	_ = c.ShouldBindJSON(&req)
	if req.ID > 0 {
		if err := s.Pipeline.RetirePooledCardByID(c.Request.Context(), req.ID, "admin_manual_retire"); err != nil {
			c.JSON(http.StatusConflict, gin.H{"message": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "已执行 DELETE 销卡并将卡内残余美金退回卡台钱包", "swept": 1})
		return
	}
	swept, err := s.Pipeline.RetireAllIdlePooledCards(c.Request.Context(), "admin_sweep_all_idle")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"message": err.Error()})
		return
	}
	s.DB.Create(&store.AuditLog{
		ActorType: "admin",
		ActorName: c.GetString("admin_username"),
		Action:    "ADMIN_SWEEP_POOLED_CARDS",
		Target:    "pooled_virtual_cards",
		ClientIP:  c.ClientIP(),
		Detail:    "一键退役回收闲置虚拟卡数量: " + formatInt(swept),
	})
	c.JSON(http.StatusOK, gin.H{
		"message": "已回收全部闲置卡并退回残余美金至卡台钱包",
		"swept":   swept,
	})
}

// HandleAdminListCosts serves the native Cost & Profit Margin module inside the SAME unified JWT+CSRF kernel
// (eliminating the original site's Nginx + iframe split-auth risk!).
func (s *ServerDeps) HandleAdminListCosts(c *gin.Context) {
	var list []store.CostPlanConfig
	s.DB.Order("id asc").Find(&list)

	type computedRow struct {
		store.CostPlanConfig
		BillUSD             float64 `json:"bill_usd"`
		AmortizedOpenFeeUSD float64 `json:"amortized_open_fee_usd"`
		CardTotalCostUSD    float64 `json:"card_total_cost_usd"`
		HardCostCNY         float64 `json:"hard_cost_cny"`
		TotalCostCNY        float64 `json:"total_cost_cny"`
		RetailProfitCNY     float64 `json:"retail_profit_cny"`
		AgentProfitCNY      float64 `json:"agent_profit_cny"`
		MarginPercent       float64 `json:"margin_percent"`
	}

	rows := make([]computedRow, 0, len(list))
	for _, item := range list {
		rawOpen := item.RawCardOpenFeeUSD
		if rawOpen <= 0 {
			rawOpen = 1.50
			item.RawCardOpenFeeUSD = 1.50
		}
		maxUses := item.CardMaxUses
		if maxUses <= 0 {
			if item.PlanType == "pro_20x" || item.PlanType == "pro_50x" {
				maxUses = 3
			} else {
				maxUses = 5
			}
			item.CardMaxUses = maxUses
		}
		amortizedOpen := roundTwo(rawOpen / float64(maxUses))
		item.CardOpenFeeUSD = amortizedOpen
		directFee := item.DirectServiceFeeUSD
		if directFee < 0 {
			directFee = 0.15
		}

		billUSD := item.NetBillingLocal * item.LocalToUSDRate
		cardUSD := billUSD*(1.0+item.CardFXFeeRate) + amortizedOpen + directFee
		hardCNY := cardUSD * item.USDToCNYRate
		gatewayFeeCNY := item.RetailPriceCNY * item.GatewayFeeRate
		totalCNY := hardCNY + gatewayFeeCNY
		retailProfit := item.RetailPriceCNY - totalCNY
		agentProfit := item.AgentPriceCNY - hardCNY
		margin := 0.0
		if item.RetailPriceCNY > 0 {
			margin = (retailProfit / item.RetailPriceCNY) * 100
		}
		rows = append(rows, computedRow{
			CostPlanConfig:      item,
			BillUSD:             roundTwo(billUSD),
			AmortizedOpenFeeUSD: amortizedOpen,
			CardTotalCostUSD:    roundTwo(cardUSD),
			HardCostCNY:         roundTwo(hardCNY),
			TotalCostCNY:        roundTwo(totalCNY),
			RetailProfitCNY:     roundTwo(retailProfit),
			AgentProfitCNY:      roundTwo(agentProfit),
			MarginPercent:       roundTwo(margin),
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": rows})
}

func (s *ServerDeps) HandleAdminUpdateCost(c *gin.Context) {
	id := c.Param("id")
	var item store.CostPlanConfig
	if err := s.DB.First(&item, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "成本项不存在"})
		return
	}
	// Explicit whitelist DTO prevents GORM mass-assignment overwrites of ID / SKUCode
	var req struct {
		NetBillingLocal     float64 `json:"net_billing_local"`
		LocalToUSDRate      float64 `json:"local_to_usd_rate"`
		USDToCNYRate        float64 `json:"usd_to_cny_rate"`
		RawCardOpenFeeUSD   float64 `json:"raw_card_open_fee_usd"`
		CardMaxUses         int     `json:"card_max_uses"`
		CardOpenFeeUSD      float64 `json:"card_open_fee_usd"`
		DirectServiceFeeUSD float64 `json:"direct_service_fee_usd"`
		CardFXFeeRate       float64 `json:"card_fx_fee_rate"`
		GatewayFeeRate      float64 `json:"gateway_fee_rate"`
		RetailPriceCNY      float64 `json:"retail_price_cny"`
		AgentPriceCNY       float64 `json:"agent_price_cny"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "参数格式无效"})
		return
	}
	if req.NetBillingLocal < 0 || req.LocalToUSDRate <= 0 || req.USDToCNYRate <= 0 || req.CardOpenFeeUSD < 0 || req.CardFXFeeRate < 0 || req.DirectServiceFeeUSD < 0 {
		c.JSON(http.StatusBadRequest, gin.H{"message": "汇率与费用参数必须为合法非负数"})
		return
	}
	if req.RawCardOpenFeeUSD <= 0 {
		req.RawCardOpenFeeUSD = 1.50
	}
	if req.CardMaxUses <= 0 {
		if item.PlanType == "pro_20x" || item.PlanType == "pro_50x" {
			req.CardMaxUses = 3
		} else {
			req.CardMaxUses = 5
		}
	}
	amortizedOpen := roundTwo(req.RawCardOpenFeeUSD / float64(req.CardMaxUses))

	s.DB.Model(&item).Updates(map[string]interface{}{
		"net_billing_local":      req.NetBillingLocal,
		"local_to_usd_rate":      req.LocalToUSDRate,
		"usd_to_cny_rate":        req.USDToCNYRate,
		"raw_card_open_fee_usd":  req.RawCardOpenFeeUSD,
		"card_max_uses":          req.CardMaxUses,
		"card_open_fee_usd":      amortizedOpen,
		"direct_service_fee_usd": req.DirectServiceFeeUSD,
		"card_fx_fee_rate":       req.CardFXFeeRate,
		"gateway_fee_rate":       req.GatewayFeeRate,
		"retail_price_cny":       req.RetailPriceCNY,
		"agent_price_cny":        req.AgentPriceCNY,
	})
	billUSD := req.NetBillingLocal * req.LocalToUSDRate
	cardUSD := billUSD*(1.0+req.CardFXFeeRate) + amortizedOpen + req.DirectServiceFeeUSD
	hardCNY := roundTwo(cardUSD * req.USDToCNYRate)
	refCNY := req.AgentPriceCNY
	if refCNY <= 0 || refCNY > req.RetailPriceCNY {
		refCNY = hardCNY
	}
	syncedToStore := syncStoreRetailPriceBySKUCode(item.SKUCode, req.RetailPriceCNY, refCNY)
	s.DB.Create(&store.AuditLog{
		ActorType: "admin",
		ActorName: c.GetString("admin_username"),
		Action:    "ADMIN_UPDATE_COST_CONFIG",
		Target:    item.SKUCode,
		ClientIP:  c.ClientIP(),
		Detail:    "更新汇率与成本核算参数",
	})
	msgText := "成本与利润配置已保存"
	if syncedToStore {
		msgText = fmt.Sprintf("成本配置已保存，且已自动同步商城前台售价为 ¥%.2f", req.RetailPriceCNY)
	}
	c.JSON(http.StatusOK, gin.H{"message": msgText})
}

func (s *ServerDeps) HandleAdminListPartners(c *gin.Context) {
	var partners []store.PartnerApp
	s.DB.Order("id asc").Find(&partners)
	c.JSON(http.StatusOK, gin.H{"items": partners})
}

func (s *ServerDeps) HandleAdminCreatePartner(c *gin.Context) {
	var req struct {
		Name            string `json:"name"`
		AppKey          string `json:"app_key"`
		SwapPassword    string `json:"swap_password"`
		IPWhitelist     string `json:"ip_whitelist"`
		DailyIssueQuota int    `json:"daily_issue_quota"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Name == "" || req.AppKey == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "名称与 AppKey 不能为空"})
		return
	}
	if req.SwapPassword == "" {
		req.SwapPassword = "Swap@" + crypto.RandomToken("", 6)
	}
	if req.IPWhitelist == "" {
		req.IPWhitelist = "127.0.0.1"
	}
	if req.DailyIssueQuota <= 0 {
		req.DailyIssueQuota = 500
	}

	secretPlain := crypto.RandomToken("sec_", 24)
	secretEnc, _ := s.Vault.Seal(secretPlain, "partner:"+req.AppKey)
	swapHash, _ := bcrypt.GenerateFromPassword([]byte(req.SwapPassword), bcrypt.DefaultCost)

	partner := store.PartnerApp{
		Name:               req.Name,
		AppKey:             strings.TrimSpace(req.AppKey),
		AppSecretEncrypted: secretEnc,
		SwapPasswordHash:   string(swapHash),
		IPWhitelist:        req.IPWhitelist,
		DailyIssueQuota:    req.DailyIssueQuota,
		Enabled:            true,
	}
	if err := s.DB.Create(&partner).Error; err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "创建代理失败 (AppKey 已存在)"})
		return
	}

	s.DB.Create(&store.AuditLog{
		ActorType: "admin",
		ActorName: c.GetString("admin_username"),
		Action:    "ADMIN_CREATE_PARTNER",
		Target:    partner.AppKey,
		ClientIP:  c.ClientIP(),
		Detail:    "创建商城/分销 API 通道，白名单: " + partner.IPWhitelist,
	})

	// Return plaintext secret ONLY ONCE at creation time!
	c.JSON(http.StatusCreated, gin.H{
		"item":               partner,
		"app_secret_once":    secretPlain,
		"swap_password_once": req.SwapPassword,
		"notice":             "请立即妥善保存 AppSecret（仅在创建/轮换时展示一次）",
	})
}

func (s *ServerDeps) HandleAdminRotatePartnerSecret(c *gin.Context) {
	id := c.Param("id")
	var partner store.PartnerApp
	if err := s.DB.First(&partner, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "代理通道不存在"})
		return
	}
	secretPlain := crypto.RandomToken("sec_", 24)
	secretEnc, _ := s.Vault.Seal(secretPlain, "partner:"+partner.AppKey)
	s.DB.Model(&partner).Update("app_secret_encrypted", secretEnc)

	s.DB.Create(&store.AuditLog{
		ActorType: "admin",
		ActorName: c.GetString("admin_username"),
		Action:    "ADMIN_ROTATE_PARTNER_SECRET",
		Target:    partner.AppKey,
		ClientIP:  c.ClientIP(),
		Detail:    "轮换代理通道 HMAC 密钥",
	})

	c.JSON(http.StatusOK, gin.H{
		"app_key":         partner.AppKey,
		"app_secret_once": secretPlain,
		"message":         "HMAC 密钥已轮换生效，旧密钥已立即失效",
	})
}

func (s *ServerDeps) HandleAdminGetProxyConfig(c *gin.Context) {
	var row store.ProxyPoolConfig
	if err := s.DB.First(&row).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "代理配置未初始化"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"config": row})
}

func (s *ServerDeps) HandleAdminSaveProxyConfig(c *gin.Context) {
	var row store.ProxyPoolConfig
	if err := s.DB.First(&row).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "代理配置不存在"})
		return
	}
	var req struct {
		Provider        string `json:"provider"`
		Protocol        string `json:"protocol"`
		GatewaysCSV     string `json:"gateways_csv"`
		SubUsername     string `json:"sub_username"`
		PasswordPlain   string `json:"password_plain"`
		UsernamePattern string `json:"username_pattern"`
		StickyTTLMin    int    `json:"sticky_ttl_min"`
		Enabled         bool   `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "参数格式错误"})
		return
	}
	if req.StickyTTLMin < 5 || req.StickyTTLMin > 180 {
		req.StickyTTLMin = 15
	}
	if req.Protocol != "socks5" {
		req.Protocol = "http"
	}

	updates := map[string]interface{}{
		"provider":         strings.TrimSpace(req.Provider),
		"protocol":         req.Protocol,
		"gateways_csv":     strings.TrimSpace(req.GatewaysCSV),
		"sub_username":     strings.TrimSpace(req.SubUsername),
		"username_pattern": strings.TrimSpace(req.UsernamePattern),
		"sticky_ttl_min":   req.StickyTTLMin,
		"enabled":          req.Enabled,
	}
	if pwd := strings.TrimSpace(req.PasswordPlain); pwd != "" {
		sealed, err := s.Vault.Seal(pwd, "proxy:xxxproxy")
		if err == nil {
			updates["password_encrypted"] = sealed
			if len(pwd) >= 4 {
				updates["password_masked"] = pwd[:2] + "******" + pwd[len(pwd)-2:]
			} else {
				updates["password_masked"] = "已加密保存"
			}
		}
	}

	s.DB.Model(&row).Updates(updates)
	s.DB.Create(&store.AuditLog{
		ActorType: "admin",
		ActorName: c.GetString("admin_username"),
		Action:    "ADMIN_UPDATE_PROXY_POOL",
		Target:    req.SubUsername,
		ClientIP:  c.ClientIP(),
		Detail:    "更新住宅代理池调度器配置",
	})
	c.JSON(http.StatusOK, gin.H{"message": "住宅代理调度器配置已加密保存"})
}

func (s *ServerDeps) HandleAdminProbeProxy(c *gin.Context) {
	var req struct {
		Region        string `json:"region"`
		PasswordPlain string `json:"password_plain"` // Optional transient test before saving
	}
	_ = c.ShouldBindJSON(&req)
	if strings.TrimSpace(req.Region) == "" {
		req.Region = "PH"
	}

	var row store.ProxyPoolConfig
	if err := s.DB.First(&row).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"message": "代理配置不存在"})
		return
	}

	pwd := strings.TrimSpace(req.PasswordPlain)
	if pwd == "" {
		var err error
		pwd, err = s.Vault.Open(row.PasswordEncrypted, "proxy:xxxproxy")
		if err != nil || strings.TrimSpace(pwd) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"message": "请先输入并保存你的 XXXProxy 子账号密码后再执行连通性测试"})
			return
		}
	}

	var gws []string
	for _, g := range strings.Split(row.GatewaysCSV, ",") {
		if t := strings.TrimSpace(g); t != "" {
			gws = append(gws, t)
		}
	}

	pcfg := proxy.Config{
		Enabled:         true,
		Provider:        row.Provider,
		Protocol:        row.Protocol,
		Gateways:        gws,
		SubUsername:     row.SubUsername,
		SubPassword:     pwd,
		UsernamePattern: row.UsernamePattern,
		StickyTTLMin:    row.StickyTTLMin,
	}

	res, err := proxy.ProbeRegionalExit(c.Request.Context(), pcfg, req.Region)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"message": "代理网关连通性测试未通过: " + err.Error() + "（提示：若当前在大陆本地网络运行，海外住宅代理网关可能屏蔽大陆直连，部署到海外服务器或开启全局 TUN 后即可正常连通）",
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"message": "住宅代理出口探测成功",
		"probe":   res,
	})
}

func (s *ServerDeps) HandleAdminAuditLogs(c *gin.Context) {
	var logs []store.AuditLog
	s.DB.Order("id desc").Limit(150).Find(&logs)
	c.JSON(http.StatusOK, gin.H{"items": logs})
}

func (s *ServerDeps) collectConfiguredBINs() []string {
	var rules []store.CardSelectionRule
	s.DB.Find(&rules)
	seen := make(map[string]bool)
	var bins []string
	for _, r := range rules {
		for _, b := range strings.Split(r.AllowedBINs, ",") {
			b = strings.TrimSpace(b)
			if len(b) >= 6 {
				b = b[:6]
				if !seen[b] {
					seen[b] = true
					bins = append(bins, b)
				}
			}
		}
	}
	return bins
}

func roundTwo(v float64) float64 {
	if v >= 0 {
		return float64(int(v*100+0.5)) / 100
	}
	return float64(int(v*100-0.5)) / 100
}

func formatInt(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
