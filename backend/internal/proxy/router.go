package proxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var nonAlphaNum = regexp.MustCompile(`[^A-Za-z0-9]`)

// Config holds the decrypted runtime configuration for the residential proxy pool.
type Config struct {
	Enabled         bool
	Provider        string   // "xxxproxy" or "custom_template"
	Protocol        string   // "http" (supports HTTPS CONNECT tunneling for all TLS targets)
	Gateways        []string // Ordered failover gateways e.g. ["203.0.113.11:9091", "203.0.113.12:9091", "203.0.113.13:9091"]
	SubUsername     string   // e.g. "XXX_PROXY_USER"
	SubPassword     string   // Decrypted in memory only
	UsernamePattern string   // e.g. "{user}-geo-{REGION}-sid-{SESSION}-ttl-{TTL}"
	StickyTTLMin    int      // Default 15 mins (without -pre-1 so IP never silently swaps mid-Stripe-checkout!)
}

type ProbeResult struct {
	Gateway     string `json:"gateway"`
	FormattedID string `json:"formatted_username"`
	ExitIP      string `json:"exit_ip"`
	Country     string `json:"country"`
	RegionName  string `json:"region"`
	City        string `json:"city"`
	OrgASN      string `json:"org"`
	LatencyMs   int64  `json:"latency_ms"`
}

// BuildProxyURL constructs a sticky-session regional proxy URL tailored to XXXProxy's exact parameter spec:
// <user>-geo-<CC>-sid-<alnum_session_id>-ttl-<minutes>
func BuildProxyURL(cfg Config, regionCode string, orderSeed string, retryAttempt int) (*url.URL, string, string, error) {
	if len(cfg.Gateways) == 0 {
		return nil, "", "", errors.New("未配置代理网关节点地址")
	}
	if strings.TrimSpace(cfg.SubUsername) == "" || strings.TrimSpace(cfg.SubPassword) == "" {
		return nil, "", "", errors.New("代理子账号用户名或密码未配置")
	}

	gw := strings.TrimSpace(cfg.Gateways[retryAttempt%len(cfg.Gateways)])
	gwHost := gw
	if h, _, splitErr := net.SplitHostPort(gw); splitErr == nil {
		gwHost = h
	}
	gwHostLower := strings.ToLower(strings.Trim(gwHost, "[]"))
	if gwHostLower == "" || gwHostLower == "localhost" || strings.HasSuffix(gwHostLower, ".local") || strings.HasSuffix(gwHostLower, ".internal") {
		return nil, "", "", errors.New("代理网关禁止指向本地或内网保留地址")
	}
	if ip := net.ParseIP(gwHostLower); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
			return nil, "", "", errors.New("代理网关禁止指向内网或元数据 IP")
		}
	}
	cc := strings.ToUpper(strings.TrimSpace(regionCode))
	if cc == "" || cc == "*" {
		cc = "US"
	}

	// Deterministic 10-char alphanumeric sticky session ID per (orderSeed + retryAttempt)
	// Ensures Preflight -> CreateCheckout -> ConfirmPayment all lock the EXACT same household residential IP!
	sid := deriveAlnumSessionID(orderSeed, retryAttempt)

	ttl := cfg.StickyTTLMin
	if ttl < 5 || ttl > 180 {
		ttl = 15
	}

	pattern := strings.TrimSpace(cfg.UsernamePattern)
	if pattern == "" {
		pattern = "{user}-geo-{REGION}-sid-{SESSION}-ttl-{TTL}"
	}

	formattedUser := pattern
	formattedUser = strings.ReplaceAll(formattedUser, "{user}", strings.TrimSpace(cfg.SubUsername))
	formattedUser = strings.ReplaceAll(formattedUser, "{REGION}", cc)
	formattedUser = strings.ReplaceAll(formattedUser, "{region}", strings.ToLower(cc))
	formattedUser = strings.ReplaceAll(formattedUser, "{SESSION}", sid)
	formattedUser = strings.ReplaceAll(formattedUser, "{TTL}", fmt.Sprintf("%d", ttl))

	scheme := strings.ToLower(strings.TrimSpace(cfg.Protocol))
	if scheme != "socks5" && scheme != "http" {
		scheme = "http"
	}

	u := &url.URL{
		Scheme: scheme,
		User:   url.UserPassword(formattedUser, cfg.SubPassword),
		Host:   gw,
	}
	return u, gw, formattedUser, nil
}

// NewStickyHTTPClient returns an *http.Client routed through the regional sticky residential proxy.
func NewStickyHTTPClient(cfg Config, regionCode, orderSeed string, retryAttempt int, timeout time.Duration) (*http.Client, string, string, error) {
	proxyURL, gw, formattedUser, err := BuildProxyURL(cfg, regionCode, orderSeed, retryAttempt)
	if err != nil {
		return nil, "", "", err
	}
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyURL(proxyURL),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
	}, gw, formattedUser, nil
}

// ProbeRegionalExit verifies live residential proxy connectivity & geo-location across failover gateways.
func ProbeRegionalExit(ctx context.Context, cfg Config, regionCode string) (*ProbeResult, error) {
	maxTries := len(cfg.Gateways)
	if maxTries == 0 {
		return nil, errors.New("请至少配置一个 XXXProxy 网关地址")
	}
	if maxTries > 3 {
		maxTries = 3
	}

	probeSeed := fmt.Sprintf("probe-%s-%d", regionCode, time.Now().UnixNano())
	var lastErr error

	for attempt := 0; attempt < maxTries; attempt++ {
		client, gw, formattedUser, err := NewStickyHTTPClient(cfg, regionCode, probeSeed, attempt, 12*time.Second)
		if err != nil {
			return nil, err
		}

		start := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.xxx-geoip.example/json", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "curl/8.7.1")

		resp, err := client.Do(req)
		if err != nil {
			client.CloseIdleConnections()
			lastErr = fmt.Errorf("网关 %s 连接超时或受阻 (%v)", gw, err)
			continue
		}

		bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
		resp.Body.Close()
		client.CloseIdleConnections()
		if readErr != nil || resp.StatusCode >= 400 {
			lastErr = fmt.Errorf("网关 %s 返回状态 HTTP %d", gw, resp.StatusCode)
			continue
		}

		var info struct {
			IP      string `json:"ip"`
			City    string `json:"city"`
			Region  string `json:"region"`
			Country string `json:"country"`
			Org     string `json:"org"`
		}
		if err := json.Unmarshal(bodyBytes, &info); err != nil || info.IP == "" {
			lastErr = fmt.Errorf("解析出口 IP 响应失败")
			continue
		}

		return &ProbeResult{
			Gateway:     gw,
			FormattedID: formattedUser,
			ExitIP:      info.IP,
			Country:     info.Country,
			RegionName:  info.Region,
			City:        info.City,
			OrgASN:      info.Org,
			LatencyMs:   time.Since(start).Milliseconds(),
		}, nil
	}

	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("住宅代理探测未成功")
}

func deriveAlnumSessionID(seed string, attempt int) string {
	clean := nonAlphaNum.ReplaceAllString(seed, "")
	raw := fmt.Sprintf("%s:%d", clean, attempt)
	sum := sha256.Sum256([]byte(raw))
	// 10-char mixed hex string (strictly alphanumeric, 100% compatible with XXXProxy -sid-<alnum>)
	return hex.EncodeToString(sum[:])[:10]
}
