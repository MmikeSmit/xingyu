package cardplatform

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"time"
)

var (
	ErrInsufficientBalance = errors.New("CARD_PLATFORM_LOW_BALANCE")
	ErrProviderAPIKey      = errors.New("CARD_PLATFORM_AUTH_ERROR")
)

type CreateCardRequest struct {
	OrderToken string  `json:"order_token"`
	BIN        string  `json:"bin"`
	AmountUSD  float64 `json:"amount_usd"`
	Currency   string  `json:"currency"` // Always USD for VCC funding
	Region     string  `json:"region"`
	Require3DS bool    `json:"require_3ds"`
}

type VirtualCard struct {
	CardID          string  `json:"card_id"`
	BIN             string  `json:"bin"`
	CardNumber      string  `json:"-"` // Never serialized to JSON responses
	LastFour        string  `json:"last_four"`
	ExpMonth        string  `json:"-"`
	ExpYear         string  `json:"-"`
	CVV             string  `json:"-"`
	LoadedAmountUSD float64 `json:"loaded_amount_usd"`
}

type CheckoutOutcome struct {
	Status              string // "paid", "requires_3ds", "declined"
	Message             string
	InvoiceNumber       string
	HostedInvoiceURL    string
	StripePublishable   string
	StripeClientSecret  string
	StripePaymentIntent string
}

// Provider defines the standard OpenAPI contract for any upstream Virtual Credit Card (VCC) platform
// (e.g. XXXCard OpenAPI, XXXCard2 OpenAPI, or built-in Mock Sandbox).
type Provider interface {
	Code() string
	GetBalanceUSD(ctx context.Context) (float64, error)
	CreateAndFundCard(ctx context.Context, req CreateCardRequest) (*VirtualCard, error)
	RechargeCard(ctx context.Context, cardID string, amountUSD float64, orderToken string) error
	FreezeOrCloseCard(ctx context.Context, cardID string) error
}

// MockSandboxProvider simulates an upstream VCC platform out of the box with 4 switchable modes:
// - "auto_pass": normal card issuance + successful checkout
// - "require_3ds": triggers stage="native_captcha" (3DS challenge passthrough in browser)
// - "simulate_decline": simulates payment decline (lets you test the Decline-Rate Circuit Breaker!)
// - "low_balance": simulates upstream card platform insufficient balance -> parks order in card_open_review
type MockSandboxProvider struct {
	mode string
}

func NewMockSandboxProvider(mode string) *MockSandboxProvider {
	if mode == "" {
		mode = "auto_pass"
	}
	return &MockSandboxProvider{mode: mode}
}

func (m *MockSandboxProvider) Code() string { return "mock_sandbox" }

func (m *MockSandboxProvider) GetBalanceUSD(ctx context.Context) (float64, error) {
	if m.mode == "low_balance" {
		return 3.50, nil
	}
	return 5280.00, nil
}

func (m *MockSandboxProvider) CreateAndFundCard(ctx context.Context, req CreateCardRequest) (*VirtualCard, error) {
	if m.mode == "low_balance" {
		return nil, ErrInsufficientBalance
	}
	bin := strings.TrimSpace(req.BIN)
	if len(bin) < 6 {
		bin = "436120"
	} else {
		bin = bin[:6]
	}
	mid := randomDigits(6)
	last4 := randomDigits(4)
	return &VirtualCard{
		CardID:          "vcc_sbx_" + randomDigits(10),
		BIN:             bin,
		CardNumber:      bin + mid + last4,
		LastFour:        last4,
		ExpMonth:        "08",
		ExpYear:         "2029",
		CVV:             randomDigits(3),
		LoadedAmountUSD: req.AmountUSD,
	}, nil
}

func (m *MockSandboxProvider) RechargeCard(ctx context.Context, cardID string, amountUSD float64, orderToken string) error {
	if m.mode == "low_balance" {
		return ErrInsufficientBalance
	}
	return nil
}

func (m *MockSandboxProvider) FreezeOrCloseCard(ctx context.Context, cardID string) error {
	return nil
}

func (m *MockSandboxProvider) Mode() string {
	return m.mode
}

// HTTPOpenAPIProvider is a clean REST driver template for connecting real VCC platforms (XXXCard / XXXCard2).
// Replace endpoint paths/field mappings once you obtain your merchant OpenAPI docs & API Key.
type HTTPOpenAPIProvider struct {
	code       string
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

func NewHTTPOpenAPIProvider(code, baseURL, apiKey string) *HTTPOpenAPIProvider {
	return &HTTPOpenAPIProvider{
		code:       code,
		baseURL:    strings.TrimRight(baseURL, "/"),
		apiKey:     apiKey,
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
}

func (h *HTTPOpenAPIProvider) Code() string { return h.code }

func (h *HTTPOpenAPIProvider) GetBalanceUSD(ctx context.Context) (float64, error) {
	if strings.TrimSpace(h.apiKey) == "" {
		return 0, ErrProviderAPIKey
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.baseURL+"/account/balance", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+h.apiKey)
	req.Header.Set("X-API-Key", h.apiKey)

	resp, err := h.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return 0, ErrProviderAPIKey
	}
	var out struct {
		Balance float64 `json:"balance"`
		Data    struct {
			Balance float64 `json:"balance"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return 0, err
	}
	if out.Data.Balance > 0 {
		return out.Data.Balance, nil
	}
	return out.Balance, nil
}

func (h *HTTPOpenAPIProvider) CreateAndFundCard(ctx context.Context, req CreateCardRequest) (*VirtualCard, error) {
	if strings.TrimSpace(h.apiKey) == "" {
		return nil, ErrProviderAPIKey
	}
	body, _ := json.Marshal(map[string]interface{}{
		"bin":            req.BIN,
		"amount":         req.AmountUSD,
		"currency":       "USD",
		"client_order":   req.OrderToken,
		"single_use":     true,
		"enable_3ds":     req.Require3DS,
	})
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, h.baseURL+"/cards/create", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+h.apiKey)
	httpReq.Header.Set("X-API-Key", h.apiKey)

	resp, err := h.httpClient.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrProviderAPIKey
	}
	if resp.StatusCode == http.StatusPaymentRequired {
		return nil, ErrInsufficientBalance
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("upstream card platform HTTP %d", resp.StatusCode)
	}

	var parsed struct {
		Data struct {
			CardID     string `json:"card_id"`
			CardNumber string `json:"card_number"`
			ExpMonth   string `json:"exp_month"`
			ExpYear    string `json:"exp_year"`
			CVV        string `json:"cvv"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	num := parsed.Data.CardNumber
	if len(num) < 12 {
		return nil, errors.New("upstream returned invalid card number")
	}
	return &VirtualCard{
		CardID:          parsed.Data.CardID,
		BIN:             num[:6],
		CardNumber:      num,
		LastFour:        num[len(num)-4:],
		ExpMonth:        parsed.Data.ExpMonth,
		ExpYear:         parsed.Data.ExpYear,
		CVV:             parsed.Data.CVV,
		LoadedAmountUSD: req.AmountUSD,
	}, nil
}

func (h *HTTPOpenAPIProvider) RechargeCard(ctx context.Context, cardID string, amountUSD float64, orderToken string) error {
	if strings.TrimSpace(h.apiKey) == "" {
		return ErrProviderAPIKey
	}
	if cardID == "" || amountUSD <= 0 {
		return nil
	}
	body, _ := json.Marshal(map[string]interface{}{
		"card_id":      cardID,
		"amount":       amountUSD,
		"currency":     "USD",
		"client_order": orderToken,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.baseURL+"/xxx-cards/recharge", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+h.apiKey)
	req.Header.Set("X-API-Key", h.apiKey)
	if orderToken != "" {
		req.Header.Set("Idempotency-Key", "topup-"+orderToken)
	}
	resp, err := h.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrProviderAPIKey
	}
	if resp.StatusCode == http.StatusPaymentRequired {
		return ErrInsufficientBalance
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("upstream card recharge HTTP %d", resp.StatusCode)
	}
	return nil
}

func (h *HTTPOpenAPIProvider) FreezeOrCloseCard(ctx context.Context, cardID string) error {
	if strings.TrimSpace(h.apiKey) == "" || cardID == "" {
		return nil
	}
	body, _ := json.Marshal(map[string]string{"card_id": cardID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.baseURL+"/cards/close", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+h.apiKey)
	req.Header.Set("X-API-Key", h.apiKey)
	resp, err := h.httpClient.Do(req)
	if err == nil {
		resp.Body.Close()
	}
	return err
}

func randomDigits(n int) string {
	b := make([]byte, n)
	for i := 0; i < n; i++ {
		v, _ := rand.Int(rand.Reader, big.NewInt(10))
		b[i] = byte('0' + v.Int64())
	}
	return string(b)
}
