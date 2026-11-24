package stripe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOfflinePaymentLinkDeterministic(t *testing.T) {
	svc := &PaymentLinkService{
		LocalBaseURL:  "http://127.0.0.1:8080",
		SigningSecret: "unit-test-local-salt",
	}
	if svc.Mode() != "offline_sim" {
		t.Fatalf("expected mode offline_sim, got %q", svc.Mode())
	}

	req := PayLinkRequest{
		InvoiceID:     42,
		InvoiceNumber: "INV-2026-0042",
		BusinessName:  "Northstar LLC",
		AmountCents:   125000,
		Currency:      "USD",
	}

	res1, err := svc.Generate(context.Background(), req)
	if err != nil {
		t.Fatalf("Generate offline failed: %v", err)
	}
	res2, err := svc.Generate(context.Background(), req)
	if err != nil {
		t.Fatalf("Generate offline 2 failed: %v", err)
	}

	if res1.URL != res2.URL || res1.Token != res2.Token {
		t.Fatalf("expected deterministic offline link, got %q vs %q", res1.URL, res2.URL)
	}
	if !strings.HasPrefix(res1.URL, "http://127.0.0.1:8080/pay/sim_") {
		t.Fatalf("unexpected offline URL format: %q", res1.URL)
	}
	if !svc.VerifyOfflineToken(res1.Token, req) {
		t.Fatalf("VerifyOfflineToken failed for valid token")
	}

	tampered := req
	tampered.AmountCents = 100
	if svc.VerifyOfflineToken(res1.Token, tampered) {
		t.Fatalf("VerifyOfflineToken unexpectedly accepted tampered amount")
	}
}

func TestStripeAPIPaymentLinkFlow(t *testing.T) {
	var seenPriceReq bool
	var seenPayLinkReq bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer local_sim_key" {
			t.Errorf("unexpected auth header: %q", got)
		}
		if got := r.Header.Get("Content-Type"); !strings.HasPrefix(got, "application/x-www-form-urlencoded") {
			t.Errorf("unexpected content-type: %q", got)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm failed: %v", err)
		}

		switch r.URL.Path {
		case "/v1/prices":
			seenPriceReq = true
			if r.FormValue("currency") != "usd" {
				t.Errorf("expected currency=usd, got %q", r.FormValue("currency"))
			}
			if r.FormValue("unit_amount") != "325000" {
				t.Errorf("expected unit_amount=325000, got %q", r.FormValue("unit_amount"))
			}
			if !strings.Contains(r.FormValue("product_data[name]"), "INV-2026-0007") {
				t.Errorf("unexpected product name: %q", r.FormValue("product_data[name]"))
			}
			if r.Header.Get("Idempotency-Key") != "billzero-price-INV-2026-0007-325000" {
				t.Errorf("unexpected price idempotency key: %q", r.Header.Get("Idempotency-Key"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"price_mock_001"}`))

		case "/v1/payment_links":
			seenPayLinkReq = true
			if r.FormValue("line_items[0][price]") != "price_mock_001" {
				t.Errorf("unexpected price id: %q", r.FormValue("line_items[0][price]"))
			}
			if r.FormValue("line_items[0][quantity]") != "1" {
				t.Errorf("unexpected quantity: %q", r.FormValue("line_items[0][quantity]"))
			}
			if r.Header.Get("Idempotency-Key") != "billzero-inv-INV-2026-0007" {
				t.Errorf("unexpected paylink idempotency key: %q", r.Header.Get("Idempotency-Key"))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"plink_mock_001","url":"https://buy.stripe.com/mock_inv_0007"}`))

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := &PaymentLinkService{
		APIKey:     "local_sim_key",
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
	}
	if svc.Mode() != "stripe" {
		t.Fatalf("expected stripe mode, got %q", svc.Mode())
	}

	res, err := svc.Generate(context.Background(), PayLinkRequest{
		InvoiceID:     7,
		InvoiceNumber: "INV-2026-0007",
		BusinessName:  "Northstar Engineering",
		AmountCents:   325000,
		Currency:      "USD",
	})
	if err != nil {
		t.Fatalf("Generate stripe failed: %v", err)
	}
	if !seenPriceReq || !seenPayLinkReq {
		t.Fatalf("expected both /v1/prices and /v1/payment_links calls")
	}
	if res.Mode != "stripe" {
		t.Fatalf("expected mode stripe, got %q", res.Mode)
	}
	if res.URL != "https://buy.stripe.com/mock_inv_0007" {
		t.Fatalf("unexpected url: %q", res.URL)
	}
	if res.ProviderID != "plink_mock_001" {
		t.Fatalf("unexpected provider id: %q", res.ProviderID)
	}
}

func TestStripeAPIErrorPropagation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Invalid API key provided"}}`))
	}))
	defer srv.Close()

	svc := &PaymentLinkService{
		APIKey:     "invalid_local_key",
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
	}
	_, err := svc.Generate(context.Background(), PayLinkRequest{
		InvoiceID:     1,
		InvoiceNumber: "INV-2026-0001",
		AmountCents:   5000,
		Currency:      "USD",
	})
	if err == nil || !strings.Contains(err.Error(), "Invalid API key provided") {
		t.Fatalf("expected stripe error message, got %v", err)
	}
}
