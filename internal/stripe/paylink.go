package stripe

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultStripeAPIBase = "https://api.stripe.com"
	DefaultLocalBaseURL  = "http://127.0.0.1:8080"
	defaultLocalSalt     = "billzero-offline-checkout-v1"
)

// PayLinkRequest defines inputs for creating a Stripe or offline test-mode payment link.
type PayLinkRequest struct {
	InvoiceID     int64
	InvoiceNumber string
	BusinessName  string
	ClientName    string
	AmountCents   int64
	Currency      string
	SuccessURL    string
}

// PayLinkResult describes the generated payment checkout URL and mode.
type PayLinkResult struct {
	URL        string `json:"url"`
	Mode       string `json:"mode"` // "stripe" or "offline_sim"
	ProviderID string `json:"provider_id"`
	Token      string `json:"token"`
}

// PaymentLinkService creates live Stripe Payment Links when STRIPE_API_KEY is configured,
// or deterministic signed local checkout URLs when running 100% offline.
type PaymentLinkService struct {
	APIKey        string
	APIBaseURL    string
	LocalBaseURL  string
	SigningSecret string
	HTTPClient    *http.Client
}

// NewFromEnv builds a PaymentLinkService configured from environment variables.
func NewFromEnv(localBaseURL string) *PaymentLinkService {
	if strings.TrimSpace(localBaseURL) == "" {
		localBaseURL = DefaultLocalBaseURL
	}
	apiBase := strings.TrimSpace(os.Getenv("STRIPE_API_BASE"))
	if apiBase == "" {
		apiBase = DefaultStripeAPIBase
	}
	secret := strings.TrimSpace(os.Getenv("BILLZERO_LOCAL_SECRET"))
	if secret == "" {
		secret = defaultLocalSalt
	}
	return &PaymentLinkService{
		APIKey:        strings.TrimSpace(os.Getenv("STRIPE_API_KEY")),
		APIBaseURL:    strings.TrimRight(apiBase, "/"),
		LocalBaseURL:  strings.TrimRight(localBaseURL, "/"),
		SigningSecret: secret,
		HTTPClient:    &http.Client{Timeout: 15 * time.Second},
	}
}

// Mode returns "stripe" when an API key is configured, otherwise "offline_sim".
func (s *PaymentLinkService) Mode() string {
	if strings.TrimSpace(s.APIKey) != "" {
		return "stripe"
	}
	return "offline_sim"
}

// Generate creates a payment link via Stripe API or the deterministic offline checkout simulator.
func (s *PaymentLinkService) Generate(ctx context.Context, req PayLinkRequest) (PayLinkResult, error) {
	if req.AmountCents <= 0 {
		return PayLinkResult{}, errors.New("payment link amount must be greater than zero")
	}
	if strings.TrimSpace(req.InvoiceNumber) == "" {
		return PayLinkResult{}, errors.New("invoice number is required")
	}
	currency := strings.ToLower(strings.TrimSpace(req.Currency))
	if len(currency) != 3 {
		currency = "usd"
	}
	req.Currency = currency

	if strings.TrimSpace(s.APIKey) == "" {
		return s.generateOffline(req), nil
	}
	return s.generateStripe(ctx, req)
}

func (s *PaymentLinkService) generateOffline(req PayLinkRequest) PayLinkResult {
	token := s.computeOfflineToken(req)
	base := strings.TrimRight(s.LocalBaseURL, "/")
	if base == "" {
		base = DefaultLocalBaseURL
	}
	return PayLinkResult{
		URL:        fmt.Sprintf("%s/pay/%s", base, token),
		Mode:       "offline_sim",
		ProviderID: token,
		Token:      token,
	}
}

// VerifyOfflineToken checks whether a token matches the deterministic HMAC for the invoice payload.
func (s *PaymentLinkService) VerifyOfflineToken(token string, req PayLinkRequest) bool {
	expected := s.computeOfflineToken(req)
	return hmac.Equal([]byte(token), []byte(expected))
}

func (s *PaymentLinkService) computeOfflineToken(req PayLinkRequest) string {
	secret := s.SigningSecret
	if secret == "" {
		secret = defaultLocalSalt
	}
	mac := hmac.New(sha256.New, []byte(secret))
	payload := fmt.Sprintf("v1|%d|%s|%d|%s",
		req.InvoiceID,
		strings.TrimSpace(req.InvoiceNumber),
		req.AmountCents,
		strings.ToLower(strings.TrimSpace(req.Currency)),
	)
	mac.Write([]byte(payload))
	sum := hex.EncodeToString(mac.Sum(nil))
	return "sim_" + sum[:24]
}

type stripePriceResp struct {
	ID string `json:"id"`
}

type stripePayLinkResp struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

type stripeErrorResp struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Code    string `json:"code"`
	} `json:"error"`
}

func (s *PaymentLinkService) generateStripe(ctx context.Context, req PayLinkRequest) (PayLinkResult, error) {
	client := s.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	base := strings.TrimRight(s.APIBaseURL, "/")
	if base == "" {
		base = DefaultStripeAPIBase
	}

	productName := fmt.Sprintf("Invoice %s", req.InvoiceNumber)
	if strings.TrimSpace(req.BusinessName) != "" {
		productName = fmt.Sprintf("Invoice %s - %s", req.InvoiceNumber, strings.TrimSpace(req.BusinessName))
	}

	// Step 1: Create one-time Stripe Price via POST /v1/prices
	priceForm := url.Values{}
	priceForm.Set("currency", req.Currency)
	priceForm.Set("unit_amount", strconv.FormatInt(req.AmountCents, 10))
	priceForm.Set("product_data[name]", productName)
	priceForm.Set("metadata[invoice_number]", req.InvoiceNumber)
	priceForm.Set("metadata[invoice_id]", strconv.FormatInt(req.InvoiceID, 10))

	priceIdem := fmt.Sprintf("billzero-price-%s-%d", sanitizeIdemKey(req.InvoiceNumber), req.AmountCents)
	var priceResp stripePriceResp
	if err := s.postStripeForm(ctx, client, base+"/v1/prices", priceForm, priceIdem, &priceResp); err != nil {
		return PayLinkResult{}, fmt.Errorf("stripe create price failed: %w", err)
	}
	if priceResp.ID == "" {
		return PayLinkResult{}, errors.New("stripe returned empty price id")
	}

	// Step 2: Create Stripe Payment Link via POST /v1/payment_links
	linkForm := url.Values{}
	linkForm.Set("line_items[0][price]", priceResp.ID)
	linkForm.Set("line_items[0][quantity]", "1")
	linkForm.Set("metadata[invoice_number]", req.InvoiceNumber)
	linkForm.Set("metadata[invoice_id]", strconv.FormatInt(req.InvoiceID, 10))
	if strings.TrimSpace(req.SuccessURL) != "" {
		linkForm.Set("after_completion[type]", "redirect")
		linkForm.Set("after_completion[redirect][url]", strings.TrimSpace(req.SuccessURL))
	}

	linkIdem := fmt.Sprintf("billzero-inv-%s", sanitizeIdemKey(req.InvoiceNumber))
	var linkResp stripePayLinkResp
	if err := s.postStripeForm(ctx, client, base+"/v1/payment_links", linkForm, linkIdem, &linkResp); err != nil {
		return PayLinkResult{}, fmt.Errorf("stripe create payment link failed: %w", err)
	}
	if linkResp.URL == "" {
		return PayLinkResult{}, errors.New("stripe returned empty payment link url")
	}

	return PayLinkResult{
		URL:        linkResp.URL,
		Mode:       "stripe",
		ProviderID: linkResp.ID,
		Token:      linkResp.ID,
	}, nil
}

func (s *PaymentLinkService) postStripeForm(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	form url.Values,
	idempotencyKey string,
	out any,
) error {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Authorization", "Bearer "+strings.TrimSpace(s.APIKey))
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpReq.Header.Set("Idempotency-Key", idempotencyKey)

	resp, err := client.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var se stripeErrorResp
		if json.Unmarshal(body, &se) == nil && se.Error.Message != "" {
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, se.Error.Message)
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode stripe response: %w", err)
	}
	return nil
}

func sanitizeIdemKey(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}
