package store

import (
	"bytes"
	"context"
	"encoding/csv"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSQLiteWALAndFullInvoiceLifecycle(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "billzero-test.db")

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer st.Close()

	mode, err := st.JournalMode(ctx)
	if err != nil {
		t.Fatalf("JournalMode failed: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("expected WAL journal_mode, got %q", mode)
	}

	prof, err := st.UpdateProfile(ctx, BusinessProfile{
		CompanyName:         "Northstar Studio",
		Email:               "billing@northstar.test",
		Address:             "100 Market St\nSan Francisco, CA",
		TaxID:               "US-12-3456789",
		DefaultCurrency:     "USD",
		DefaultTaxBps:       825,
		InvoicePrefix:       "BZ",
		NextSeq:             1,
		PaymentInstructions: "ACH / Wire",
	})
	if err != nil {
		t.Fatalf("UpdateProfile failed: %v", err)
	}
	if prof.InvoicePrefix != "BZ" || prof.DefaultTaxBps != 825 {
		t.Fatalf("unexpected profile: %+v", prof)
	}

	client, err := st.CreateClient(ctx, ClientInput{
		Name:     "Ada Lovelace",
		Email:    "ada@analytical.example",
		Company:  "Analytical Engines Ltd",
		Address:  "10 Downing St",
		TaxID:    "GB123456789",
		Currency: "USD",
	})
	if err != nil {
		t.Fatalf("CreateClient failed: %v", err)
	}

	// Create invoice 1 (sent, due in past -> should transition to overdue)
	inv1, err := st.CreateInvoice(ctx, InvoiceInput{
		ClientID:      client.ID,
		Status:        StatusSent,
		IssueDate:     "2026-01-15",
		DueDate:       "2026-02-14",
		Currency:      "USD",
		TaxBps:        825,
		DiscountCents: 1000,
		Notes:         "First milestone",
		Items: []InvoiceItemInput{
			{Description: "Architecture Review", QuantityMilli: 2500, UnitPriceCents: 20000}, // 50000
			{Description: "Implementation Sprint", QuantityMilli: 1000, UnitPriceCents: 150000}, // 150000
		},
	})
	if err != nil {
		t.Fatalf("CreateInvoice 1 failed: %v", err)
	}
	if inv1.InvoiceNumber != "BZ-2026-0001" {
		t.Fatalf("expected BZ-2026-0001, got %q", inv1.InvoiceNumber)
	}
	// Subtotal 200000 - Discount 1000 = 199000; tax 8.25% = 16417.5 -> 16418; total = 215418
	if inv1.SubtotalCents != 200000 || inv1.TaxCents != 16418 || inv1.TotalCents != 215418 {
		t.Fatalf("unexpected totals: subtotal=%d tax=%d total=%d", inv1.SubtotalCents, inv1.TaxCents, inv1.TotalCents)
	}

	// Create invoice 2 and mark paid
	inv2, err := st.CreateInvoice(ctx, InvoiceInput{
		ClientID:  client.ID,
		Status:    StatusDraft,
		IssueDate: "2026-03-01",
		DueDate:   "2026-03-31",
		Currency:  "USD",
		TaxBps:    0,
		Items: []InvoiceItemInput{
			{Description: "Monthly Retainer", QuantityMilli: 1000, UnitPriceCents: 300000},
		},
	})
	if err != nil {
		t.Fatalf("CreateInvoice 2 failed: %v", err)
	}
	if inv2.InvoiceNumber != "BZ-2026-0002" {
		t.Fatalf("expected sequential BZ-2026-0002, got %q", inv2.InvoiceNumber)
	}

	// Save payment link transitions draft -> sent
	inv2, err = st.SavePaymentLink(ctx, inv2.ID, "http://127.0.0.1:8080/pay/sim_abc123", "offline_sim", "sim_abc123")
	if err != nil {
		t.Fatalf("SavePaymentLink failed: %v", err)
	}
	if inv2.Status != StatusSent {
		t.Fatalf("expected draft invoice to transition to sent on payment link, got %q", inv2.Status)
	}
	byTok, err := st.GetInvoiceByToken(ctx, "sim_abc123")
	if err != nil || byTok.ID != inv2.ID {
		t.Fatalf("GetInvoiceByToken failed: %v", err)
	}

	// Mark paid
	inv2, err = st.MarkInvoicePaid(ctx, inv2.ID, time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("MarkInvoicePaid failed: %v", err)
	}
	if inv2.Status != StatusPaid || inv2.PaidAt == "" {
		t.Fatalf("expected paid status and timestamp")
	}

	// KPI rollup as of 2026-03-10 -> inv1 becomes overdue
	stats, err := st.GetStats(ctx, "2026-03-10")
	if err != nil {
		t.Fatalf("GetStats failed: %v", err)
	}
	if stats.OverdueCount != 1 || stats.PaidCount != 1 {
		t.Fatalf("unexpected status counts: overdue=%d paid=%d", stats.OverdueCount, stats.PaidCount)
	}
	if stats.PaidRevenueCents != 300000 {
		t.Fatalf("PaidRevenueCents = %d, want 300000", stats.PaidRevenueCents)
	}
	if stats.OutstandingBalanceCents != 215418 {
		t.Fatalf("OutstandingBalanceCents = %d, want 215418", stats.OutstandingBalanceCents)
	}
	if stats.TotalInvoicedCents != 515418 {
		t.Fatalf("TotalInvoicedCents = %d, want 515418", stats.TotalInvoicedCents)
	}
	if len(stats.MonthlyCashflow) != 6 {
		t.Fatalf("expected 6 monthly cashflow points, got %d", len(stats.MonthlyCashflow))
	}

	// Client deletion must fail while invoices exist
	if err := st.DeleteClient(ctx, client.ID); err == nil {
		t.Fatalf("expected DeleteClient to reject client with existing invoices")
	}
}

func TestCSVFormulaInjectionNeutralization(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "csv-safety.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer st.Close()

	client, err := st.CreateClient(ctx, ClientInput{
		Name:     `=CMD|'/C calc'!A0`,
		Email:    "security@example.com",
		Company:  "+SUM(1,2)",
		TaxID:    "@IMPORTXML()",
		Currency: "USD",
	})
	if err != nil {
		t.Fatalf("CreateClient failed: %v", err)
	}

	_, err = st.CreateInvoice(ctx, InvoiceInput{
		ClientID:  client.ID,
		Status:    StatusSent,
		IssueDate: "2026-03-01",
		DueDate:   "2026-03-31",
		Currency:  "USD",
		Notes:     "-2+3+cmd|' /C calc'!A0",
		Items: []InvoiceItemInput{
			{Description: "Audit", QuantityMilli: 1000, UnitPriceCents: 10000},
		},
	})
	if err != nil {
		t.Fatalf("CreateInvoice failed: %v", err)
	}

	var buf bytes.Buffer
	if err := st.ExportInvoicesCSV(ctx, &buf, InvoiceFilter{}); err != nil {
		t.Fatalf("ExportInvoicesCSV failed: %v", err)
	}

	r := csv.NewReader(strings.NewReader(buf.String()))
	records, err := r.ReadAll()
	if err != nil {
		t.Fatalf("parse exported CSV failed: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("expected header + 1 row, got %d rows", len(records))
	}
	row := records[1]
	// Columns: 5=client_name, 6=client_company, 8=client_tax_id, 17=notes
	for _, idx := range []int{5, 6, 8, 17} {
		if !strings.HasPrefix(row[idx], "'") {
			t.Fatalf("column %d (%q) was NOT neutralized with leading quote", idx, row[idx])
		}
	}
	// Numeric total column (14) remains clean decimal
	if row[14] != "100.00" {
		t.Fatalf("expected clean decimal total 100.00, got %q", row[14])
	}
}
