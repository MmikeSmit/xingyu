package cardplatform

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// RedactUpstreamDomains scrubs upstream VCC domain/brand names from error strings before returning to public clients (white-label safety).
func RedactUpstreamDomains(s string) string {
	for _, d := range []string{
		"https://sandbox.xxx-card.example", "https://api.xxx-card.example",
		"http://sandbox.xxx-card.example", "http://api.xxx-card.example",
		"sandbox.xxx-card.example", "api.xxx-card.example",
		"XXXCard", "xxxcard", "XXXCARD",
	} {
		s = strings.ReplaceAll(s, d, "官方直充服务")
	}
	return s
}

// ZovoDirectCardRule models XXXCard §6.18.5a PUT /openapi/v1/xxx-direct/card-rules.
type ZovoDirectCardRule struct {
	Product          string   `json:"product"`                      // "gpt", "claude", "grok"
	CountFailures    bool     `json:"count_failures"`               // §6.18.5a default true
	LightMaxUses     int      `json:"light_max_uses"`               // §6.18.5a default 5 (Plus / Go / Pro 5x)
	Pro20MaxUses     int      `json:"pro20_max_uses"`               // §6.18.5a default 3 (Pro 20x / 50x)
	SelectMode       string   `json:"select_mode"`                  // "default" / "lowest_usage" / "newest"
	AutoSwitchOnFail bool     `json:"auto_switch_on_fail"`          // §6.18.5a default true
	MaxAutoSwitches  int      `json:"max_auto_switches"`            // §6.18.5a default 2
	SelectPriority   []string `json:"select_priority,omitempty"`    // Ordered product_code / BIN priority
	StrictSelect     bool     `json:"strict_select"`                // Do not fall back to unapproved cascade BINs
}

type ZovoDirectPreflightReq struct {
	Product         string            `json:"product,omitempty"`
	Plan            string            `json:"plan,omitempty"`
	Credential      map[string]string `json:"credential"`
	PaymentCountry  string            `json:"payment_country,omitempty"`
	PaymentCurrency string            `json:"payment_currency,omitempty"`
}

type ZovoDirectPreflightResp struct {
	Email              string `json:"email"`
	CurrentPlan        string `json:"currentPlan"`
	PreflightToken     string `json:"preflight_token"`
	PreflightExpiresAt string `json:"preflight_expires_at"`
	PaymentCountry     string `json:"payment_country"`
	PaymentCurrency    string `json:"payment_currency"`
	BlockingReason     string `json:"blocking_reason"`
	QuoteError         string `json:"quote_error"`
	XSubscriptionType  string `json:"x_subscription_type"`
}

type ZovoDirectOrderReq struct {
	CardID          int64             `json:"card_id"`
	Product         string            `json:"product,omitempty"`
	Plan            string            `json:"plan"`
	PaymentCountry  string            `json:"payment_country,omitempty"`
	PaymentCurrency string            `json:"payment_currency,omitempty"`
	Credential      map[string]string `json:"credential"`
	PreflightToken  string            `json:"preflight_token,omitempty"`
	ClientRequestID string            `json:"client_request_id"`
	PricingVersion  int64             `json:"pricing_version,omitempty"`
	NoAutoSwitch    bool              `json:"no_auto_card_switch,omitempty"`
}

type ZovoDirectOrderData struct {
	ID                 int64  `json:"id"`
	OrderID            int64  `json:"order_id"`
	Plan               string `json:"plan"`
	Status             string `json:"status"`
	Stage              string `json:"stage"`
	PaymentState       string `json:"payment_state"`
	ServiceFeeStatus   string `json:"service_fee_status"`
	RenewalStatus      string `json:"renewal_status"` // "success", "pending", "warning", "not_requested"
	ServiceFeeMinor    int64  `json:"service_fee_minor"`
	QuotedMinor        int64  `json:"quoted_amount_minor"`
	FinalAmountMinor   int64  `json:"final_amount_minor"`
	ChargedAmountMinor int64  `json:"charged_amount_minor"`
	Currency           string `json:"currency"`
	CardID             int64  `json:"card_id"`
	CardLastFour       string `json:"card_last_four"`
	ClientRequestID    string `json:"client_request_id"`
	LastErrorCode          string `json:"last_error_code"`
	UserMessage            string `json:"user_message"`
	CaptchaState           string `json:"captcha_state"`
	CaptchaKind            string `json:"captcha_kind"`
	CaptchaRequestedAt     string `json:"captcha_requested_at"`
	CaptchaPaymentIntentID string `json:"captcha_payment_intent_id"`
	HostedInvoiceURL       string `json:"hosted_invoice_url,omitempty"`
	InvoiceURL             string `json:"invoice_url,omitempty"`
}

type ZovoCancelRenewalResp struct {
	OrderID       int64  `json:"order_id"`
	RenewalStatus string `json:"renewal_status"`
}

// Known live XXXCard product catalog mapping (from /open-card & /fx-rates)
type ZovoProductMeta struct {
	ProductCode string
	BIN         string
	MinLoadUSD  float64
	OpenFeeUSD  float64
}

var zovoBINToProduct = map[string]ZovoProductMeta{
	"537872":     {ProductCode: "XXX-PROD-01", BIN: "537872", MinLoadUSD: 10.0, OpenFeeUSD: 1.50},
	"XXX-PROD-01":  {ProductCode: "XXX-PROD-01", BIN: "537872", MinLoadUSD: 10.0, OpenFeeUSD: 1.50},
	"555659":     {ProductCode: "XXX-PROD-03", BIN: "555659", MinLoadUSD: 20.0, OpenFeeUSD: 1.50},
	"XXX-PROD-03":    {ProductCode: "XXX-PROD-03", BIN: "555659", MinLoadUSD: 20.0, OpenFeeUSD: 1.50},
	"537882":     {ProductCode: "XXX-PROD-02", BIN: "537882", MinLoadUSD: 10.0, OpenFeeUSD: 1.50},
	"XXX-PROD-02": {ProductCode: "XXX-PROD-02", BIN: "537882", MinLoadUSD: 10.0, OpenFeeUSD: 1.50},
	"441370":     {ProductCode: "XXX-PROD-04", BIN: "441370", MinLoadUSD: 10.0, OpenFeeUSD: 2.00},
	"XXX-PROD-04":      {ProductCode: "XXX-PROD-04", BIN: "441370", MinLoadUSD: 10.0, OpenFeeUSD: 2.00},
	"545020":     {ProductCode: "XXX-PROD-05", BIN: "545020", MinLoadUSD: 21.0, OpenFeeUSD: 1.50},
	"XXX-PROD-05":   {ProductCode: "XXX-PROD-05", BIN: "545020", MinLoadUSD: 21.0, OpenFeeUSD: 1.50},
	"558325":     {ProductCode: "XXX-PROD-06", BIN: "558325", MinLoadUSD: 20.0, OpenFeeUSD: 1.50},
	"XXX-PROD-06":   {ProductCode: "XXX-PROD-06", BIN: "558325", MinLoadUSD: 20.0, OpenFeeUSD: 1.50},
	"532959":     {ProductCode: "XXX-PROD-07", BIN: "532959", MinLoadUSD: 10.0, OpenFeeUSD: 1.50},
	"XXX-PROD-07":     {ProductCode: "XXX-PROD-07", BIN: "532959", MinLoadUSD: 10.0, OpenFeeUSD: 1.50},
}

type ZovoBalanceInfo struct {
	Balance              float64 `json:"balance"`
	SpendableBalance     float64 `json:"spendable_balance"`
	AccountReserveAmount float64 `json:"account_reserve_amount"`
	Currency             string  `json:"currency"`
	CumulativeRecharge   float64 `json:"cumulative_recharge,omitempty"`
	TierName             string  `json:"tier_name,omitempty"`
}

type ZovoVIPInfo struct {
	Tier               string  `json:"tier"`
	TierName           string  `json:"tier_name"`
	ActiveCards        int     `json:"active_cards"`
	CumulativeRecharge float64 `json:"cumulative_recharge"`
	RechargeFeeRate    float64 `json:"recharge_fee_rate"`
}

type ZovoLiveCardStatus struct {
	ID                   int64   `json:"id"`
	Status               string  `json:"status"`
	AvailableAmount      float64 `json:"available_amount"`
	MinRecharge          float64 `json:"min_recharge"`
	ChannelPayable       bool    `json:"channel_payable"`
	GoogleChatGPTBlocked bool    `json:"google_chatgpt_blocked"`
}

type XXXCardAddress struct {
	AddressLineOne string `json:"address_line_one"`
	AddressLineTwo string `json:"address_line_two"`
	City           string `json:"city"`
	State          string `json:"state"`
	Country        string `json:"country"`
	PostCode       string `json:"post_code"`
}

// XXXCardProvider implements XXXCard's official OpenAPI v1 specification:
// Base URL: https://api.xxx-card.example/openapi/v1 (or https://sandbox.xxx-card.example/openapi/v1)
// Auth: X-API-Key: sk_... (and optional X-App-Id: ak_...)
type XXXCardProvider struct {
	baseURL    string
	appID      string // ak_... (optional dual-check header X-App-Id)
	appSecret  string // sk_... (X-API-Key / Bearer)
	httpClient *http.Client
}

var zovoSharedIPv4Transport *http.Transport

func init() {
	base := http.DefaultTransport.(*http.Transport).Clone()
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	base.DialContext = func(ctx context.Context, _ string, addr string) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp4", addr)
	}
	base.MaxIdleConns = 32
	base.MaxIdleConnsPerHost = 16
	base.IdleConnTimeout = 60 * time.Second
	zovoSharedIPv4Transport = base
}

func NewXXXCardProvider(baseURL, appID, appSecret string) *XXXCardProvider {
	cleanURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if cleanURL == "" {
		cleanURL = "https://api.xxx-card.example/openapi/v1"
	}
	// Reuse shared IPv4 (tcp4) pooled transport for remote XXXCard API calls so dual-stack cloud servers
	// always match XXXCard's Static IPv4 Whitelist without leaking a cloned Transport per order!
	var transport http.RoundTripper = zovoSharedIPv4Transport
	if strings.Contains(cleanURL, "[::1]") {
		transport = http.DefaultTransport
	}
	return &XXXCardProvider{
		baseURL:    cleanURL,
		appID:      strings.TrimSpace(appID),
		appSecret:  strings.TrimSpace(appSecret),
		httpClient: &http.Client{Timeout: 45 * time.Second, Transport: transport},
	}
}

func (z *XXXCardProvider) Code() string { return "xxxcard_openapi" }

func (z *XXXCardProvider) doRequest(ctx context.Context, method, path, idemKey string, reqBody interface{}) (int, []byte, error) {
	if z.appSecret == "" {
		return 0, nil, ErrProviderAPIKey
	}
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return 0, nil, err
		}
		bodyReader = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, z.baseURL+path, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-API-Key", z.appSecret)
	req.Header.Set("Authorization", "Bearer "+z.appSecret)
	if z.appID != "" {
		req.Header.Set("X-App-Id", z.appID)
	}
	if idemKey != "" {
		if len(idemKey) > 80 {
			idemKey = idemKey[:80]
		}
		req.Header.Set("Idempotency-Key", idemKey)
	}

	resp, err := z.httpClient.Do(req)
	if err != nil {
		return 0, nil, errors.New(RedactUpstreamDomains(err.Error()))
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		var env struct {
			ErrorCode string `json:"error_code"`
			Msg       string `json:"msg"`
		}
		_ = json.Unmarshal(raw, &env)
		if env.ErrorCode == "DELETE_DISABLED" {
			return resp.StatusCode, raw, errors.New("DELETE_DISABLED")
		}
		return resp.StatusCode, raw, fmt.Errorf("%w: %s (%s)", ErrProviderAPIKey, env.Msg, env.ErrorCode)
	}
	return resp.StatusCode, raw, nil
}

// GetDetailedBalance calls GET /balance and returns both total balance and spendable_balance (accounting for XXXCard's 20U risk reserve!).
func (z *XXXCardProvider) GetDetailedBalance(ctx context.Context) (*ZovoBalanceInfo, error) {
	status, raw, err := z.doRequest(ctx, http.MethodGet, "/xxx-balance", "", nil)
	if err != nil {
		return nil, err
	}
	var env struct {
		Code      int             `json:"code"`
		ErrorCode string          `json:"error_code"`
		Msg       string          `json:"msg"`
		Data      ZovoBalanceInfo `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("xxxcard /balance parse error (HTTP %d)", status)
	}
	if status >= 400 || env.Code != 0 {
		return nil, fmt.Errorf("xxxcard /balance error: %s (%s)", env.Msg, env.ErrorCode)
	}
	env.Data.Balance = math.Round(env.Data.Balance*100) / 100
	env.Data.SpendableBalance = math.Round(env.Data.SpendableBalance*100) / 100
	env.Data.AccountReserveAmount = math.Round(env.Data.AccountReserveAmount*100) / 100
	return &env.Data, nil
}

func (z *XXXCardProvider) GetBalanceUSD(ctx context.Context) (float64, error) {
	info, err := z.GetDetailedBalance(ctx)
	if err != nil {
		return 0, err
	}
	return info.SpendableBalance, nil
}

// GetVIPInfo calls GET /vip (§6.17) and returns cumulative recharge (total deposited USDT) and tier info.
func (z *XXXCardProvider) GetVIPInfo(ctx context.Context) (*ZovoVIPInfo, error) {
	status, raw, err := z.doRequest(ctx, http.MethodGet, "/xxx-vip", "", nil)
	if err != nil {
		return nil, err
	}
	var env struct {
		Code      int         `json:"code"`
		ErrorCode string      `json:"error_code"`
		Msg       string      `json:"msg"`
		Data      ZovoVIPInfo `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("xxxcard /vip parse error (HTTP %d)", status)
	}
	if status >= 400 || env.Code != 0 {
		return nil, fmt.Errorf("xxxcard /vip error: %s (%s)", env.Msg, env.ErrorCode)
	}
	env.Data.CumulativeRecharge = math.Round(env.Data.CumulativeRecharge*100) / 100
	return &env.Data, nil
}

// GetActiveCardsFloatUSD calls GET /xxx-cards?sync=1 (§6.4) and sums live available_amount across ACTIVE cards.
func (z *XXXCardProvider) GetActiveCardsFloatUSD(ctx context.Context) (float64, int, error) {
	status, raw, err := z.doRequest(ctx, http.MethodGet, "/xxx-cards?sync=1&page=1&page_size=100", "", nil)
	if err != nil {
		return 0, 0, err
	}
	var env struct {
		Code      int    `json:"code"`
		ErrorCode string `json:"error_code"`
		Msg       string `json:"msg"`
		Data      struct {
			List []struct {
				Status          string  `json:"status"`
				AvailableAmount float64 `json:"available_amount"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return 0, 0, fmt.Errorf("xxxcard /cards parse error (HTTP %d)", status)
	}
	if status >= 400 || env.Code != 0 {
		return 0, 0, fmt.Errorf("xxxcard /cards error: %s (%s)", env.Msg, env.ErrorCode)
	}
	totalFloat := 0.0
	activeCount := 0
	for _, c := range env.Data.List {
		if strings.EqualFold(c.Status, "ACTIVE") {
			activeCount++
			if c.AvailableAmount > 0 {
				totalFloat += c.AvailableAmount
			}
		}
	}
	return math.Round(totalFloat*100) / 100, activeCount, nil
}

// GetLiveCardStatus calls GET /xxx-cards/{id}?sync=1 so pooled card reuse always syncs the card's exact live
// available_amount, min_recharge granularity, and payability flags directly from the issuer before topping up.
func (z *XXXCardProvider) GetLiveCardStatus(ctx context.Context, compositeCardID string) (*ZovoLiveCardStatus, error) {
	localID := ParseLocalCardID(compositeCardID)
	if localID <= 0 {
		return nil, errors.New("missing integer xxxcard local_card_id")
	}
	status, raw, err := z.doRequest(ctx, http.MethodGet, fmt.Sprintf("/xxx-cards/%d?sync=1", localID), "", nil)
	if err != nil {
		return nil, err
	}
	var env struct {
		Code      int                `json:"code"`
		ErrorCode string             `json:"error_code"`
		Msg       string             `json:"msg"`
		Data      ZovoLiveCardStatus `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("xxxcard /cards/%d parse error (HTTP %d)", localID, status)
	}
	if status >= 400 || env.Code != 0 {
		return nil, fmt.Errorf("xxxcard /cards/%d error: %s (%s)", localID, env.Msg, env.ErrorCode)
	}
	env.Data.AvailableAmount = math.Round(env.Data.AvailableAmount*100) / 100
	return &env.Data, nil
}

// CreateAndFundCard calls POST /xxx-cards/open with Idempotency-Key, respecting each BIN's min_amount,
// and fetches GET /xxx-cards/{id} if needed to populate complete card details.
func (z *XXXCardProvider) CreateAndFundCard(ctx context.Context, req CreateCardRequest) (*VirtualCard, error) {
	productCode, expectedBIN, minLoad, openFee := resolveZovoProduct(req.BIN)
	initAmount := math.Max(req.AmountUSD, minLoad)
	initAmount = math.Round(initAmount*100) / 100

	// Pre-check spendable balance (accounting for 20U reserve + open_fee)
	if bal, err := z.GetDetailedBalance(ctx); err == nil {
		if bal.SpendableBalance < initAmount+openFee {
			return nil, ErrInsufficientBalance
		}
	}

	openPayload := map[string]interface{}{
		"product_code": productCode,
		"first_name":   "Alex",
		"last_name":    "Mercer",
		"init_amount":  initAmount,
	}

	status, raw, err := z.doRequest(ctx, http.MethodPost, "/xxx-cards/open", "open-"+req.OrderToken, openPayload)
	if err != nil {
		return nil, err
	}

	var env struct {
		Code      int    `json:"code"`
		ErrorCode string `json:"error_code"`
		Msg       string `json:"msg"`
		Data      struct {
			ID          int64   `json:"id"`
			VMCardID    string  `json:"vm_card_id"`
			CardNumber  string  `json:"card_number"`
			CVV         string  `json:"cvv"`
			Expire      string  `json:"expire"` // "MM/YY"
			ProductCode string  `json:"product_code"`
			Status      string  `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("xxxcard /cards/open parse error (HTTP %d)", status)
	}
	if status >= 400 || env.Code != 0 {
		lowMsg := strings.ToLower(env.Msg + " " + env.ErrorCode)
		if strings.Contains(lowMsg, "balance") || strings.Contains(lowMsg, "insufficient") || strings.Contains(env.Msg, "余额") {
			return nil, ErrInsufficientBalance
		}
		return nil, fmt.Errorf("xxxcard open card failed: %s (%s)", env.Msg, env.ErrorCode)
	}

	pan := strings.TrimSpace(env.Data.CardNumber)
	cvv := strings.TrimSpace(env.Data.CVV)
	expStr := strings.TrimSpace(env.Data.Expire)
	vmID := strings.TrimSpace(env.Data.VMCardID)
	localID := env.Data.ID

	// If full PAN/CVV was omitted in open response, query GET /xxx-cards/{id}
	if (len(pan) < 12 || cvv == "") && localID > 0 {
		if dStatus, dRaw, dErr := z.doRequest(ctx, http.MethodGet, fmt.Sprintf("/xxx-cards/%d", localID), "", nil); dErr == nil && dStatus == http.StatusOK {
			var detailEnv struct {
				Code int `json:"code"`
				Data struct {
					CardID     string `json:"card_id"`
					CardNumber string `json:"card_number"`
					CVV        string `json:"cvv"`
					Expire     string `json:"expire"`
				} `json:"data"`
			}
			if json.Unmarshal(dRaw, &detailEnv) == nil && detailEnv.Code == 0 {
				if len(detailEnv.Data.CardNumber) >= 12 {
					pan = detailEnv.Data.CardNumber
				}
				if detailEnv.Data.CVV != "" {
					cvv = detailEnv.Data.CVV
				}
				if detailEnv.Data.Expire != "" {
					expStr = detailEnv.Data.Expire
				}
				if vmID == "" {
					vmID = detailEnv.Data.CardID
				}
			}
		}
	}

	if len(pan) < 12 {
		return nil, errors.New("xxxcard returned incomplete card PAN")
	}

	expMonth, expYear := parseMMYY(expStr)
	bin := pan[:6]
	if bin == "" {
		bin = expectedBIN
	}

	// Store composite "localID|vmCardID" in CardID so DELETE /xxx-cards/{id} AND POST /xxx-cards/freeze {card_id} both have exact identifiers!
	compositeID := fmt.Sprintf("%d|%s", localID, vmID)

	return &VirtualCard{
		CardID:          compositeID,
		BIN:             bin,
		CardNumber:      pan,
		LastFour:        pan[len(pan)-4:],
		ExpMonth:        expMonth,
		ExpYear:         expYear,
		CVV:             cvv,
		LoadedAmountUSD: initAmount,
	}, nil
}

// RechargeCard calls POST /xxx-cards/recharge with 0% recharge fee on XXXCard so a controlled 3/5-use pooled card
// can be topped up dynamically for its subsequent orders without paying another $1.50 open-card fee!
func (z *XXXCardProvider) RechargeCard(ctx context.Context, compositeCardID string, amountUSD float64, orderToken string) error {
	amountUSD = math.Round(amountUSD*100) / 100
	if compositeCardID == "" || amountUSD <= 0 {
		return nil
	}
	if bal, err := z.GetDetailedBalance(ctx); err == nil {
		if bal.SpendableBalance < amountUSD {
			return ErrInsufficientBalance
		}
	}

	localIDStr, vmCardID := splitCompositeCardID(compositeCardID)
	var cardIdentifier interface{} = vmCardID
	if localID, err := strconv.ParseInt(localIDStr, 10, 64); err == nil && localID > 0 {
		cardIdentifier = localID
	} else if localIDStr != "" {
		cardIdentifier = localIDStr
	}

	payload := map[string]interface{}{
		"card_id": cardIdentifier,
		"amount":  amountUSD,
	}
	status, raw, err := z.doRequest(ctx, http.MethodPost, "/xxx-cards/recharge", "topup-"+orderToken, payload)
	if err != nil {
		return err
	}
	var env struct {
		Code      int    `json:"code"`
		ErrorCode string `json:"error_code"`
		Msg       string `json:"msg"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("xxxcard /cards/recharge parse error (HTTP %d)", status)
	}
	if status >= 400 || env.Code != 0 {
		lowMsg := strings.ToLower(env.Msg + " " + env.ErrorCode)
		if strings.Contains(lowMsg, "balance") || strings.Contains(lowMsg, "insufficient") || strings.Contains(env.Msg, "余额") {
			return ErrInsufficientBalance
		}
		return fmt.Errorf("xxxcard recharge card failed: %s (%s)", RedactUpstreamDomains(env.Msg), env.ErrorCode)
	}
	return nil
}

// SyncDirectCardRule pushes our controlled limited-capacity card pool rules (§6.18.5a: 5 uses light / 3 uses Pro 20x + strict BIN priority)
// directly to XXXCard's PUT /openapi/v1/xxx-direct/card-rules!
func (z *XXXCardProvider) SyncDirectCardRule(ctx context.Context, rule ZovoDirectCardRule) error {
	if rule.Product == "" {
		rule.Product = "gpt"
	}
	if rule.LightMaxUses <= 0 {
		rule.LightMaxUses = 5
	}
	if rule.Pro20MaxUses <= 0 {
		rule.Pro20MaxUses = 3
	}
	if rule.SelectMode == "" {
		rule.SelectMode = "lowest_usage"
	}
	if rule.MaxAutoSwitches <= 0 {
		rule.MaxAutoSwitches = 2
	}
	status, raw, err := z.doRequest(ctx, http.MethodPut, "/xxx-direct/card-rules", "", rule)
	if err != nil {
		return err
	}
	var env struct {
		Code      int    `json:"code"`
		ErrorCode string `json:"error_code"`
		Msg       string `json:"msg"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("xxxcard PUT /xxx-direct/card-rules parse error (HTTP %d)", status)
	}
	if status >= 400 || env.Code != 0 {
		return fmt.Errorf("xxxcard sync card-rules error: %s (%s)", RedactUpstreamDomains(env.Msg), env.ErrorCode)
	}
	return nil
}

// DirectPreflight calls POST /openapi/v1/xxx-direct/preflight (§6.18.3).
func (z *XXXCardProvider) DirectPreflight(ctx context.Context, req ZovoDirectPreflightReq) (*ZovoDirectPreflightResp, error) {
	status, raw, err := z.doRequest(ctx, http.MethodPost, "/xxx-direct/preflight", "", req)
	if err != nil {
		return nil, err
	}
	var env struct {
		Code      int                     `json:"code"`
		ErrorCode string                  `json:"error_code"`
		Msg       string                  `json:"msg"`
		Data      ZovoDirectPreflightResp `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("直充预检响应解析异常 (HTTP %d)", status)
	}
	if status >= 400 || env.Code != 0 {
		msg := strings.TrimSpace(RedactUpstreamDomains(env.Msg))
		if msg == "" {
			msg = "登录凭证校验未通过，请重新获取最新凭证"
		}
		return nil, errors.New(msg)
	}
	return &env.Data, nil
}

// CreateDirectOrder calls POST /openapi/v1/xxx-direct/orders (§6.18.4) binding a specific pooled card_id.
func (z *XXXCardProvider) CreateDirectOrder(ctx context.Context, req ZovoDirectOrderReq) (*ZovoDirectOrderData, error) {
	idem := req.ClientRequestID
	if idem == "" {
		idem = fmt.Sprintf("direct-%d-%d", req.CardID, time.Now().UnixNano())
	}
	status, raw, err := z.doRequest(ctx, http.MethodPost, "/xxx-direct/orders", idem, req)
	if err != nil {
		return nil, err
	}
	var env struct {
		Code      int                 `json:"code"`
		ErrorCode string              `json:"error_code"`
		Msg       string              `json:"msg"`
		Data      ZovoDirectOrderData `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("xxxcard /xxx-direct/orders parse error (HTTP %d)", status)
	}
	if status >= 400 || env.Code != 0 {
		lowMsg := strings.ToLower(env.Msg + " " + env.ErrorCode)
		if strings.Contains(lowMsg, "balance") || strings.Contains(lowMsg, "insufficient") || strings.Contains(env.Msg, "余额") {
			return nil, ErrInsufficientBalance
		}
		return nil, fmt.Errorf("xxxcard create direct order error: %s (%s)", RedactUpstreamDomains(env.Msg), env.ErrorCode)
	}
	if env.Data.ID == 0 && env.Data.OrderID > 0 {
		env.Data.ID = env.Data.OrderID
	}
	return &env.Data, nil
}

// GetDirectOrder calls GET /openapi/v1/xxx-direct/orders/{id} (§6.18.5).
func (z *XXXCardProvider) GetDirectOrder(ctx context.Context, orderID int64) (*ZovoDirectOrderData, error) {
	status, raw, err := z.doRequest(ctx, http.MethodGet, fmt.Sprintf("/xxx-direct/orders/%d", orderID), "", nil)
	if err != nil {
		return nil, err
	}
	var env struct {
		Code      int    `json:"code"`
		ErrorCode string `json:"error_code"`
		Msg       string `json:"msg"`
		Data      struct {
			Order ZovoDirectOrderData `json:"order"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("xxxcard GET /xxx-direct/orders/%d parse error (HTTP %d)", orderID, status)
	}
	if status >= 400 || env.Code != 0 {
		return nil, fmt.Errorf("xxxcard get direct order error: %s (%s)", RedactUpstreamDomains(env.Msg), env.ErrorCode)
	}
	if env.Data.Order.ID == 0 && env.Data.Order.OrderID > 0 {
		env.Data.Order.ID = env.Data.Order.OrderID
	}
	if env.Data.Order.HostedInvoiceURL == "" && env.Data.Order.InvoiceURL != "" {
		env.Data.Order.HostedInvoiceURL = env.Data.Order.InvoiceURL
	}
	return &env.Data.Order, nil
}

// GetDirectOrderCaptchaParams calls GET /openapi/v1/xxx-direct/orders/{id}/native-captcha/params
// to retrieve transient Stripe handleNextAction parameters for the redeeming customer's browser (NEVER logged or stored in DB).
func (z *XXXCardProvider) GetDirectOrderCaptchaParams(ctx context.Context, orderID int64) (map[string]interface{}, error) {
	if orderID <= 0 {
		return nil, errors.New("invalid upstream order id")
	}
	status, raw, err := z.doRequest(ctx, http.MethodGet, fmt.Sprintf("/xxx-direct/orders/%d/native-captcha/params", orderID), "", nil)
	if err != nil {
		return nil, err
	}
	var env struct {
		Code      int                    `json:"code"`
		ErrorCode string                 `json:"error_code"`
		Msg       string                 `json:"msg"`
		Data      map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("解析安全验证参数失败 (HTTP %d)", status)
	}
	if status >= 400 || env.Code != 0 {
		msg := strings.TrimSpace(RedactUpstreamDomains(env.Msg))
		if msg == "" {
			msg = "当前订单暂无需验证或验证已过期，请刷新查看最新状态"
		}
		return nil, errors.New(msg)
	}
	if env.Data == nil {
		env.Data = map[string]interface{}{}
	}
	return env.Data, nil
}

// CompleteDirectOrderCaptcha calls POST /openapi/v1/xxx-direct/orders/{id}/native-captcha/complete
// after the customer finishes Stripe.js handleNextAction in their browser.
func (z *XXXCardProvider) CompleteDirectOrderCaptcha(ctx context.Context, orderID int64) (map[string]interface{}, error) {
	if orderID <= 0 {
		return nil, errors.New("invalid upstream order id")
	}
	status, raw, err := z.doRequest(ctx, http.MethodPost, fmt.Sprintf("/xxx-direct/orders/%d/native-captcha/complete", orderID), "", map[string]interface{}{})
	if err != nil {
		return nil, err
	}
	var env struct {
		Code      int                    `json:"code"`
		ErrorCode string                 `json:"error_code"`
		Msg       string                 `json:"msg"`
		Data      map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("验证确认响应解析异常 (HTTP %d)", status)
	}
	if status >= 400 || env.Code != 0 {
		msg := strings.TrimSpace(RedactUpstreamDomains(env.Msg))
		if msg == "" {
			msg = "安全验证确认未通过，请重试"
		}
		return nil, errors.New(msg)
	}
	if env.Data == nil {
		env.Data = map[string]interface{}{}
	}
	return env.Data, nil
}

// CancelDirectOrderRenewal calls POST /openapi/v1/xxx-direct/orders/{id}/cancel-renewal (§6.18.5)
// to guarantee ChatGPT auto-renewal is immediately shut off while keeping the current 30-day cycle intact!
func (z *XXXCardProvider) CancelDirectOrderRenewal(ctx context.Context, orderID int64) (*ZovoCancelRenewalResp, error) {
	if orderID <= 0 {
		return nil, errors.New("invalid upstream direct order id")
	}
	status, raw, err := z.doRequest(ctx, http.MethodPost, fmt.Sprintf("/xxx-direct/orders/%d/cancel-renewal", orderID), "", map[string]interface{}{})
	if err != nil {
		return nil, err
	}
	var env struct {
		Code      int                   `json:"code"`
		ErrorCode string                `json:"error_code"`
		Msg       string                `json:"msg"`
		Data      ZovoCancelRenewalResp `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("xxxcard cancel-renewal parse error (HTTP %d)", status)
	}
	if status >= 400 || env.Code != 0 {
		return nil, fmt.Errorf("xxxcard cancel-renewal error: %s (%s)", RedactUpstreamDomains(env.Msg), env.ErrorCode)
	}
	if env.Data.RenewalStatus == "" {
		env.Data.RenewalStatus = "success"
	}
	return &env.Data, nil
}

// ParseLocalCardID extracts XXXCard's integer local card_id from our composite "localID|vmCardID" identifier.
func ParseLocalCardID(compositeCardID string) int64 {
	localStr, _ := splitCompositeCardID(compositeCardID)
	id, _ := strconv.ParseInt(strings.TrimSpace(localStr), 10, 64)
	return id
}

// FreezeOrCloseCard deletes the XXXCard virtual card via DELETE /xxx-cards/{id} (which automatically sweeps 100% of
// any unused balance back to the XXXCard platform wallet with 0% fee and prevents next-month auto-renewal!),
// falling back to POST /xxx-cards/freeze if DELETE_DISABLED is set on the merchant account.
func (z *XXXCardProvider) FreezeOrCloseCard(ctx context.Context, compositeCardID string) error {
	if compositeCardID == "" {
		return nil
	}
	localIDStr, vmCardID := splitCompositeCardID(compositeCardID)

	if localID, err := strconv.ParseInt(localIDStr, 10, 64); err == nil && localID > 0 {
		status, _, delErr := z.doRequest(ctx, http.MethodDelete, fmt.Sprintf("/xxx-cards/%d", localID), "del-"+localIDStr, nil)
		// Both 200 OK and 202 Accepted (data: {pending: true}) indicate card close + balance refund accepted!
		if delErr == nil && (status == http.StatusOK || status == http.StatusAccepted) {
			return nil
		}
	}

	// Fallback: Freeze card via POST /xxx-cards/freeze
	targetID := vmCardID
	if targetID == "" {
		targetID = localIDStr
	}
	if targetID == "" {
		return nil
	}
	_, _, err := z.doRequest(ctx, http.MethodPost, "/xxx-cards/freeze", "frz-"+targetID, map[string]interface{}{
		"card_id": targetID,
		"freeze":  true,
	})
	return err
}

// VerifyZovoWebhook validates XXXCard's X-Signature header: lowercase hex HMAC-SHA256(webhook_secret, rawBody).
func VerifyZovoWebhook(webhookSecret string, rawBody []byte, signatureHeader string) bool {
	webhookSecret = strings.TrimSpace(webhookSecret)
	sig := strings.ToLower(strings.TrimSpace(signatureHeader))
	if webhookSecret == "" || sig == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(webhookSecret))
	mac.Write(rawBody)
	expected := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(sig), []byte(expected))
}

func resolveZovoProduct(binOrCode string) (productCode, bin string, minLoad, openFee float64) {
	key := strings.TrimSpace(binOrCode)
	// Allow "XXX-PROD-01:537872" or "537872" or "XXX-PROD-01"
	if idx := strings.IndexByte(key, ':'); idx > 0 {
		codePart := strings.TrimSpace(key[:idx])
		binPart := strings.TrimSpace(key[idx+1:])
		if m, ok := zovoBINToProduct[codePart]; ok {
			return m.ProductCode, m.BIN, m.MinLoadUSD, m.OpenFeeUSD
		}
		if m, ok := zovoBINToProduct[binPart]; ok {
			return m.ProductCode, m.BIN, m.MinLoadUSD, m.OpenFeeUSD
		}
		return codePart, binPart, 10.0, 1.50
	}
	if m, ok := zovoBINToProduct[key]; ok {
		return m.ProductCode, m.BIN, m.MinLoadUSD, m.OpenFeeUSD
	}
	if len(key) >= 6 {
		if m, ok := zovoBINToProduct[key[:6]]; ok {
			return m.ProductCode, m.BIN, m.MinLoadUSD, m.OpenFeeUSD
		}
	}
	// Default to XXXCard's top OpenAI/Google Pay compatible US MasterCard BIN 537872 (XXX-PROD-01)
	return "XXX-PROD-01", "537872", 10.0, 1.50
}

func parseMMYY(expire string) (month, year string) {
	parts := strings.Split(strings.TrimSpace(expire), "/")
	if len(parts) == 2 {
		m := strings.TrimSpace(parts[0])
		y := strings.TrimSpace(parts[1])
		if len(m) == 1 {
			m = "0" + m
		}
		if len(y) == 2 {
			y = "20" + y
		}
		return m, y
	}
	return "12", "2029"
}

func splitCompositeCardID(composite string) (localID, vmCardID string) {
	if idx := strings.IndexByte(composite, '|'); idx >= 0 {
		return composite[:idx], composite[idx+1:]
	}
	return composite, composite
}
