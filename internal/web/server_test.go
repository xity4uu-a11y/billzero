package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xity4uu-a11y/billzero/internal/plugins"
	"github.com/xity4uu-a11y/billzero/internal/store"
	"github.com/xity4uu-a11y/billzero/internal/stripe"
)

func TestFullWebStudioAPIFlow(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "web-test.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer st.Close()

	reg := plugins.NewRegistry(plugins.BuiltinDefaults())
	pl := &stripe.PaymentLinkService{
		LocalBaseURL:  "http://127.0.0.1:8080",
		SigningSecret: "test-web-secret",
	}
	srv := NewServer(st, pl, reg, "1.0.0-test")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Embedded HTML index + security headers
	res, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d", res.StatusCode)
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing X-Content-Type-Options header")
	}
	res.Body.Close()

	// 2. Create client
	clientBody := `{"name":"=FormulaClient","email":"finance@client.test","company":"Widget Corp","currency":"USD"}`
	res, err = http.Post(ts.URL+"/api/clients", "application/json", strings.NewReader(clientBody))
	if err != nil {
		t.Fatalf("POST /api/clients: %v", err)
	}
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/clients status = %d", res.StatusCode)
	}
	var client store.Client
	if err := json.NewDecoder(res.Body).Decode(&client); err != nil {
		t.Fatalf("decode client: %v", err)
	}
	res.Body.Close()

	// 3. Create invoice
	invPayload := map[string]any{
		"client_id":      client.ID,
		"status":         "draft",
		"issue_date":     "2026-03-01",
		"due_date":       "2026-03-31",
		"currency":       "USD",
		"tax_bps":        1000,
		"discount_cents": 5000,
		"notes":          "Deliverable Phase 1",
		"items": []map[string]any{
			{"description": "API Engineering", "quantity_milli": 10000, "unit_price_cents": 15000},
		},
	}
	b, _ := json.Marshal(invPayload)
	res, err = http.Post(ts.URL+"/api/invoices", "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("POST /api/invoices: %v", err)
	}
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/invoices status = %d", res.StatusCode)
	}
	var inv store.Invoice
	if err := json.NewDecoder(res.Body).Decode(&inv); err != nil {
		t.Fatalf("decode invoice: %v", err)
	}
	res.Body.Close()
	// Subtotal 150000 - 5000 = 145000; 10% tax = 14500; total = 159500
	if inv.TotalCents != 159500 {
		t.Fatalf("expected total 159500, got %d", inv.TotalCents)
	}

	// 4. Generate offline payment link
	res, err = http.Post(ts.URL+"/api/invoices/1/payment-link", "application/json", nil)
	if err != nil {
		t.Fatalf("POST payment-link: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("POST payment-link status = %d", res.StatusCode)
	}
	var plResp struct {
		Invoice     store.Invoice        `json:"invoice"`
		PaymentLink stripe.PayLinkResult `json:"payment_link"`
	}
	if err := json.NewDecoder(res.Body).Decode(&plResp); err != nil {
		t.Fatalf("decode payment link resp: %v", err)
	}
	res.Body.Close()
	if plResp.PaymentLink.Mode != "offline_sim" || !strings.Contains(plResp.PaymentLink.URL, "/pay/sim_") {
		t.Fatalf("unexpected payment link: %+v", plResp.PaymentLink)
	}

	// 5. Download native PDF 1.4 (includes payment link URI!)
	res, err = http.Get(ts.URL + "/api/invoices/1/pdf")
	if err != nil {
		t.Fatalf("GET pdf: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET pdf status = %d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/pdf" {
		t.Fatalf("expected application/pdf, got %q", ct)
	}
	var pdfBuf bytes.Buffer
	_, _ = pdfBuf.ReadFrom(res.Body)
	res.Body.Close()
	if !bytes.HasPrefix(pdfBuf.Bytes(), []byte("%PDF-1.4\n")) || !bytes.Contains(pdfBuf.Bytes(), []byte("%%EOF")) {
		t.Fatalf("PDF endpoint did not return valid PDF 1.4 bytes")
	}
	if !bytes.Contains(pdfBuf.Bytes(), []byte("/Subtype /Link")) {
		t.Fatalf("PDF did not include clickable payment link annotation")
	}

	// 6. Visit Offline Checkout Preview page and complete test payment
	res, err = http.Get(plResp.PaymentLink.URL)
	if err != nil {
		t.Fatalf("GET checkout page: %v", err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET checkout page status = %d", res.StatusCode)
	}
	res.Body.Close()

	noRedirectClient := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	res, err = noRedirectClient.Post(plResp.PaymentLink.URL+"/complete", "application/x-www-form-urlencoded", nil)
	if err != nil {
		t.Fatalf("POST checkout complete: %v", err)
	}
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect after checkout complete, got %d", res.StatusCode)
	}
	res.Body.Close()

	// 7. Verify stats show paid revenue
	res, err = http.Get(ts.URL + "/api/stats")
	if err != nil {
		t.Fatalf("GET /api/stats: %v", err)
	}
	var stats store.DashboardStats
	_ = json.NewDecoder(res.Body).Decode(&stats)
	res.Body.Close()
	if stats.PaidRevenueCents != 159500 || stats.PaidCount != 1 {
		t.Fatalf("expected paid revenue 159500, got %+v", stats)
	}

	// 8. Verify CSV export neutralizes formula client name
	res, err = http.Get(ts.URL + "/api/export/invoices.csv")
	if err != nil {
		t.Fatalf("GET csv: %v", err)
	}
	var csvBuf bytes.Buffer
	_, _ = csvBuf.ReadFrom(res.Body)
	res.Body.Close()
	if !strings.Contains(csvBuf.String(), "'=FormulaClient") {
		t.Fatalf("expected OWASP formula neutralization in CSV output, got:\n%s", csvBuf.String())
	}

	// 9. Verify plugins endpoint returns 5 plugins
	res, err = http.Get(ts.URL + "/api/plugins")
	if err != nil {
		t.Fatalf("GET /api/plugins: %v", err)
	}
	var pResp struct {
		Plugins []plugins.Plugin `json:"plugins"`
	}
	_ = json.NewDecoder(res.Body).Decode(&pResp)
	res.Body.Close()
	if len(pResp.Plugins) != 5 {
		t.Fatalf("expected 5 plugins, got %d", len(pResp.Plugins))
	}
}
