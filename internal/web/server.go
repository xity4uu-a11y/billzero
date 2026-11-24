package web

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/xity4uu-a11y/billzero/internal/money"
	"github.com/xity4uu-a11y/billzero/internal/pdf"
	"github.com/xity4uu-a11y/billzero/internal/plugins"
	"github.com/xity4uu-a11y/billzero/internal/store"
	"github.com/xity4uu-a11y/billzero/internal/stripe"
)

//go:embed assets/*
var embeddedAssets embed.FS

// Server exposes BillZero's embedded Invoicing Studio, REST API, PDF renderer,
// CSV exporter, and offline checkout preview flow.
type Server struct {
	store    *store.Store
	paylinks *stripe.PaymentLinkService
	plugins  *plugins.Registry
	version  string
	mux      *http.ServeMux
}

// NewServer constructs a configured HTTP server handler.
func NewServer(st *store.Store, pl *stripe.PaymentLinkService, reg *plugins.Registry, version string) *Server {
	if pl == nil {
		pl = stripe.NewFromEnv(stripe.DefaultLocalBaseURL)
	}
	if reg == nil {
		reg = plugins.NewRegistry(plugins.BuiltinDefaults())
	}
	if version == "" {
		version = "1.0.0"
	}

	s := &Server{
		store:    st,
		paylinks: pl,
		plugins:  reg,
		version:  version,
		mux:      http.NewServeMux(),
	}
	s.routes()
	return s
}

// Handler returns the root HTTP handler with security headers middleware.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; img-src 'self' data:; form-action 'self'")
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) routes() {
	sub, err := fs.Sub(embeddedAssets, "assets")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))

	s.mux.HandleFunc("GET /{$}", s.handleIndex)
	s.mux.Handle("GET /assets/", http.StripPrefix("/assets/", fileServer))

	// Offline checkout preview endpoints
	s.mux.HandleFunc("GET /pay/{token}", s.handleCheckoutPage)
	s.mux.HandleFunc("POST /pay/{token}/complete", s.handleCheckoutComplete)

	// REST API
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/stats", s.handleStats)
	s.mux.HandleFunc("GET /api/profile", s.handleGetProfile)
	s.mux.HandleFunc("PUT /api/profile", s.handleUpdateProfile)

	s.mux.HandleFunc("GET /api/clients", s.handleListClients)
	s.mux.HandleFunc("POST /api/clients", s.handleCreateClient)
	s.mux.HandleFunc("GET /api/clients/{id}", s.handleGetClient)
	s.mux.HandleFunc("PUT /api/clients/{id}", s.handleUpdateClient)
	s.mux.HandleFunc("DELETE /api/clients/{id}", s.handleDeleteClient)

	s.mux.HandleFunc("GET /api/invoices", s.handleListInvoices)
	s.mux.HandleFunc("POST /api/invoices", s.handleCreateInvoice)
	s.mux.HandleFunc("GET /api/invoices/{id}", s.handleGetInvoice)
	s.mux.HandleFunc("PUT /api/invoices/{id}", s.handleUpdateInvoice)
	s.mux.HandleFunc("DELETE /api/invoices/{id}", s.handleDeleteInvoice)
	s.mux.HandleFunc("GET /api/invoices/{id}/pdf", s.handleInvoicePDF)
	s.mux.HandleFunc("POST /api/invoices/{id}/payment-link", s.handleCreatePaymentLink)
	s.mux.HandleFunc("POST /api/invoices/{id}/mark-paid", s.handleMarkPaid)
	s.mux.HandleFunc("POST /api/invoices/{id}/status", s.handleUpdateStatus)

	s.mux.HandleFunc("GET /api/export/invoices.csv", s.handleExportCSV)
	s.mux.HandleFunc("GET /api/plugins", s.handleListPlugins)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	data, err := embeddedAssets.ReadFile("assets/index.html")
	if err != nil {
		http.Error(w, "embedded index unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	jm, _ := s.store.JournalMode(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"status":       "ok",
		"version":      s.version,
		"payment_mode": s.paylinks.Mode(),
		"journal_mode": jm,
		"plugins":      len(s.plugins.List()),
	})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	today := r.URL.Query().Get("today")
	stats, err := s.store.GetStats(r.Context(), today)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleGetProfile(w http.ResponseWriter, r *http.Request) {
	prof, err := s.store.GetProfile(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, prof)
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	var in store.BusinessProfile
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	prof, err := s.store.UpdateProfile(r.Context(), in)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, prof)
}

func (s *Server) handleListClients(w http.ResponseWriter, r *http.Request) {
	clients, err := s.store.ListClients(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, clients)
}

func (s *Server) handleCreateClient(w http.ResponseWriter, r *http.Request) {
	var in store.ClientInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	c, err := s.store.CreateClient(r.Context(), in)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

func (s *Server) handleGetClient(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	c, err := s.store.GetClient(r.Context(), id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleUpdateClient(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var in store.ClientInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	c, err := s.store.UpdateClient(r.Context(), id, in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleDeleteClient(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.DeleteClient(r.Context(), id); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (s *Server) handleListInvoices(w http.ResponseWriter, r *http.Request) {
	var cid int64
	if raw := r.URL.Query().Get("client_id"); raw != "" {
		cid, _ = strconv.ParseInt(raw, 10, 64)
	}
	list, err := s.store.ListInvoices(r.Context(), store.InvoiceFilter{
		Status:   r.URL.Query().Get("status"),
		ClientID: cid,
		Query:    r.URL.Query().Get("q"),
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleCreateInvoice(w http.ResponseWriter, r *http.Request) {
	var in store.InvoiceInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	inv, err := s.store.CreateInvoice(r.Context(), in)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, inv)
}

func (s *Server) handleGetInvoice(w http.ResponseWriter, r *http.Request) {
	inv, err := s.store.ResolveInvoice(r.Context(), r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, inv)
}

func (s *Server) handleUpdateInvoice(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var in store.InvoiceInput
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	inv, err := s.store.UpdateInvoice(r.Context(), id, in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, inv)
}

func (s *Server) handleDeleteInvoice(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.DeleteInvoice(r.Context(), id); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

// BuildPDFDocument maps persisted store records to a PDF 1.4 InvoiceDocument.
func BuildPDFDocument(profile store.BusinessProfile, inv store.Invoice) pdf.InvoiceDocument {
	items := make([]pdf.LineItem, 0, len(inv.Items))
	for _, it := range inv.Items {
		items = append(items, pdf.LineItem{
			Description:    it.Description,
			QuantityMilli:  it.QuantityMilli,
			UnitPriceCents: it.UnitPriceCents,
			LineTotalCents: it.LineTotalCents,
		})
	}
	return pdf.InvoiceDocument{
		InvoiceNumber: inv.InvoiceNumber,
		Status:        inv.Status,
		IssueDate:     inv.IssueDate,
		DueDate:       inv.DueDate,
		Currency:      inv.Currency,
		Sender: pdf.Party{
			Name:    profile.CompanyName,
			Email:   profile.Email,
			Address: profile.Address,
			TaxID:   profile.TaxID,
		},
		Client: pdf.Party{
			Name:    inv.ClientName,
			Company: inv.ClientCompany,
			Email:   inv.ClientEmail,
			Address: inv.ClientAddress,
			TaxID:   inv.ClientTaxID,
		},
		Items:               items,
		SubtotalCents:       inv.SubtotalCents,
		TaxBps:              inv.TaxBps,
		TaxCents:            inv.TaxCents,
		DiscountCents:       inv.DiscountCents,
		TotalCents:          inv.TotalCents,
		PaymentLinkURL:      inv.PaymentLinkURL,
		PaymentLinkMode:     inv.PaymentLinkMode,
		Notes:               inv.Notes,
		PaymentInstructions: profile.PaymentInstructions,
	}
}

func (s *Server) handleInvoicePDF(w http.ResponseWriter, r *http.Request) {
	inv, err := s.store.ResolveInvoice(r.Context(), r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	profile, err := s.store.GetProfile(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	pdfBytes, err := pdf.Generate(BuildPDFDocument(profile, inv))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	disposition := "attachment"
	if r.URL.Query().Get("inline") == "1" {
		disposition = "inline"
	}
	safeName := sanitizeFilename(inv.InvoiceNumber) + ".pdf"
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`%s; filename="%s"`, disposition, safeName))
	w.Header().Set("Content-Length", strconv.Itoa(len(pdfBytes)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pdfBytes)
}

func (s *Server) handleCreatePaymentLink(w http.ResponseWriter, r *http.Request) {
	inv, err := s.store.ResolveInvoice(r.Context(), r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	profile, err := s.store.GetProfile(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}

	// Copy payment link service to adapt local base URL dynamically to the request Host if running offline
	svc := *s.paylinks
	if svc.Mode() == "offline_sim" && r.Host != "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		svc.LocalBaseURL = fmt.Sprintf("%s://%s", scheme, r.Host)
	}

	res, err := svc.Generate(r.Context(), stripe.PayLinkRequest{
		InvoiceID:     inv.ID,
		InvoiceNumber: inv.InvoiceNumber,
		BusinessName:  profile.CompanyName,
		ClientName:    inv.ClientName,
		AmountCents:   inv.TotalCents,
		Currency:      inv.Currency,
	})
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}

	updated, err := s.store.SavePaymentLink(r.Context(), inv.ID, res.URL, res.Mode, res.Token)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"invoice":      updated,
		"payment_link": res,
	})
}

func (s *Server) handleMarkPaid(w http.ResponseWriter, r *http.Request) {
	inv, err := s.store.ResolveInvoice(r.Context(), r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	updated, err := s.store.MarkInvoicePaid(r.Context(), inv.ID, time.Now().UTC())
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	inv, err := s.store.ResolveInvoice(r.Context(), r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	updated, err := s.store.UpdateInvoiceStatus(r.Context(), inv.ID, body.Status)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleExportCSV(w http.ResponseWriter, r *http.Request) {
	filter := store.InvoiceFilter{
		Status: r.URL.Query().Get("status"),
		Query:  r.URL.Query().Get("q"),
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="billzero-invoices.csv"`)
	if err := s.store.ExportInvoicesCSV(r.Context(), w, filter); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (s *Server) handleListPlugins(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"plugins": s.plugins.List(),
	})
}

// ---------- Offline Client Checkout Preview Page ----------

type checkoutItemVM struct {
	Description string
	Qty         string
	UnitPrice   string
	LineTotal   string
}

type checkoutPageVM struct {
	BusinessName  string
	BusinessEmail string
	InvoiceID     int64
	InvoiceNumber string
	ClientName    string
	ClientCompany string
	IssueDate     string
	DueDate       string
	Status        string
	IsPaid        bool
	JustPaid      bool
	Subtotal      string
	Discount      string
	HasDiscount   bool
	TaxLabel      string
	TaxAmount     string
	HasTax        bool
	Total         string
	Token         string
	FooterNotice  string
	ShowZeroFee   bool
	Items         []checkoutItemVM
}

var checkoutTmpl = template.Must(template.New("checkout").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Checkout - Invoice {{.InvoiceNumber}}</title>
  <link rel="stylesheet" href="/assets/styles.css">
</head>
<body style="background:var(--bg-subtle);padding:32px 16px;">
  <main style="max-width:640px;margin:0 auto;">
    <div style="display:flex;justify-content:space-between;align-items:center;margin-bottom:18px;">
      <div class="brand">
        <div class="brand-mark">BZ</div>
        <span class="brand-title">{{.BusinessName}}</span>
      </div>
      <span class="mode-pill">Offline Checkout Preview</span>
    </div>

    <div class="card" style="padding:28px;">
      <div style="display:flex;justify-content:space-between;align-items:flex-start;gap:16px;padding-bottom:18px;border-bottom:1px solid var(--border);">
        <div>
          <div class="kpi-label" style="margin-bottom:4px;">INVOICE</div>
          <div class="mono" style="font-size:18px;font-weight:600;">#{{.InvoiceNumber}}</div>
          <div style="font-size:13px;color:var(--text-secondary);margin-top:4px;">
            Billed to {{.ClientName}}{{if .ClientCompany}} ({{.ClientCompany}}){{end}}
          </div>
        </div>
        <div style="text-align:right;">
          <span class="badge {{if .IsPaid}}badge-paid{{else}}badge-sent{{end}}">{{.Status}}</span>
          <div class="mono" style="font-size:24px;font-weight:600;margin-top:8px;">{{.Total}}</div>
          <div class="mono" style="font-size:11px;color:var(--text-muted);">Due {{.DueDate}}</div>
        </div>
      </div>

      {{if .JustPaid}}
      <div class="hint-banner" style="margin-top:16px;">
        <span>Payment recorded locally in SQLite WAL. Invoice #{{.InvoiceNumber}} is now marked PAID.</span>
      </div>
      {{end}}

      <table style="margin-top:16px;">
        <thead>
          <tr>
            <th>Item</th>
            <th style="text-align:right;">Qty</th>
            <th style="text-align:right;">Rate</th>
            <th style="text-align:right;">Amount</th>
          </tr>
        </thead>
        <tbody>
          {{range .Items}}
          <tr>
            <td>{{.Description}}</td>
            <td class="num">{{.Qty}}</td>
            <td class="num">{{.UnitPrice}}</td>
            <td class="num">{{.LineTotal}}</td>
          </tr>
          {{end}}
        </tbody>
      </table>

      <div style="margin-top:18px;padding-top:14px;border-top:1px solid var(--border);">
        <div class="summary-row"><span>Subtotal</span><span class="mono">{{.Subtotal}}</span></div>
        {{if .HasDiscount}}
        <div class="summary-row"><span>Discount</span><span class="mono">-{{.Discount}}</span></div>
        {{end}}
        {{if .HasTax}}
        <div class="summary-row"><span>{{.TaxLabel}}</span><span class="mono">{{.TaxAmount}}</span></div>
        {{end}}
        {{if .ShowZeroFee}}
        <div class="summary-row"><span>BillZero Platform Fee</span><span class="mono">$0.00</span></div>
        {{end}}
        <div class="summary-row total"><span>Total Due</span><span class="mono">{{.Total}}</span></div>
      </div>

      <div style="margin-top:22px;display:flex;gap:10px;flex-wrap:wrap;align-items:center;">
        {{if not .IsPaid}}
        <form method="POST" action="/pay/{{.Token}}/complete" style="margin:0;">
          <button type="submit" class="btn btn-primary">Simulate Client Payment (Mark Paid)</button>
        </form>
        {{end}}
        <a class="btn" href="/api/invoices/{{.InvoiceID}}/pdf" download="{{.InvoiceNumber}}.pdf">Download Invoice PDF</a>
        <a class="btn" href="/">Back to Studio</a>
      </div>

      <p class="kpi-meta" style="margin-top:20px;padding-top:14px;border-top:1px solid var(--border);">
        {{.FooterNotice}}
      </p>
    </div>
  </main>
</body>
</html>`))

func (s *Server) handleCheckoutPage(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	inv, err := s.store.GetInvoiceByToken(r.Context(), token)
	if err != nil {
		http.Error(w, "Payment link not found", http.StatusNotFound)
		return
	}
	profile, err := s.store.GetProfile(r.Context())
	if err != nil {
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	footer, showZero := s.plugins.CheckoutBranding()
	items := make([]checkoutItemVM, 0, len(inv.Items))
	for _, it := range inv.Items {
		items = append(items, checkoutItemVM{
			Description: it.Description,
			Qty:         money.FormatQuantityMilli(it.QuantityMilli),
			UnitPrice:   money.FormatCents(it.UnitPriceCents, inv.Currency),
			LineTotal:   money.FormatCents(it.LineTotalCents, inv.Currency),
		})
	}

	vm := checkoutPageVM{
		BusinessName:  profile.CompanyName,
		BusinessEmail: profile.Email,
		InvoiceID:     inv.ID,
		InvoiceNumber: inv.InvoiceNumber,
		ClientName:    inv.ClientName,
		ClientCompany: inv.ClientCompany,
		IssueDate:     inv.IssueDate,
		DueDate:       inv.DueDate,
		Status:        inv.Status,
		IsPaid:        inv.Status == store.StatusPaid,
		JustPaid:      r.URL.Query().Get("paid") == "1",
		Subtotal:      money.FormatCents(inv.SubtotalCents, inv.Currency),
		Discount:      money.FormatCents(inv.DiscountCents, inv.Currency),
		HasDiscount:   inv.DiscountCents > 0,
		TaxLabel:      fmt.Sprintf("Tax (%s)", money.FormatBps(inv.TaxBps)),
		TaxAmount:     money.FormatCents(inv.TaxCents, inv.Currency),
		HasTax:        inv.TaxBps > 0 || inv.TaxCents > 0,
		Total:         money.FormatCents(inv.TotalCents, inv.Currency),
		Token:         token,
		FooterNotice:  footer,
		ShowZeroFee:   showZero,
		Items:         items,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = checkoutTmpl.Execute(w, vm)
}

func (s *Server) handleCheckoutComplete(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	inv, err := s.store.GetInvoiceByToken(r.Context(), token)
	if err != nil {
		http.Error(w, "Payment link not found", http.StatusNotFound)
		return
	}
	if _, err := s.store.MarkInvoicePaid(r.Context(), inv.ID, time.Now().UTC()); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/pay/"+token+"?paid=1", http.StatusSeeOther)
}

// ---------- Helpers ----------

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2<<20))
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func writeStoreErr(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	writeErr(w, http.StatusBadRequest, err)
}

func parseID(raw string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid id %q", raw)
	}
	return id, nil
}

func sanitizeFilename(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "invoice"
	}
	return b.String()
}
