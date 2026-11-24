package pdf

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func verifyPDFStructure(t *testing.T, data []byte) {
	t.Helper()
	if !bytes.HasPrefix(data, []byte("%PDF-1.4\n")) {
		t.Fatalf("PDF must begin with %%PDF-1.4 header, got %q", string(data[:min(20, len(data))]))
	}
	if !bytes.HasSuffix(data, []byte("%%EOF\n")) {
		t.Fatalf("PDF must terminate with %%%%EOF")
	}

	str := string(data)
	startXrefIdx := strings.LastIndex(str, "startxref\n")
	if startXrefIdx < 0 {
		t.Fatalf("missing startxref")
	}
	rest := str[startXrefIdx+len("startxref\n"):]
	nl := strings.IndexByte(rest, '\n')
	if nl < 0 {
		t.Fatalf("malformed startxref offset")
	}
	xrefOffset, err := strconv.Atoi(strings.TrimSpace(rest[:nl]))
	if err != nil {
		t.Fatalf("invalid startxref integer: %v", err)
	}
	if xrefOffset <= 0 || xrefOffset >= len(data) {
		t.Fatalf("xrefOffset %d out of range [1..%d]", xrefOffset, len(data)-1)
	}
	if !bytes.HasPrefix(data[xrefOffset:], []byte("xref\n")) {
		t.Fatalf("startxref offset %d does not point to xref table", xrefOffset)
	}

	// Parse xref entries and verify EVERY non-free object offset literally points to "<id> 0 obj\n"
	xrefSection := str[xrefOffset:]
	lines := strings.Split(xrefSection, "\n")
	if len(lines) < 4 {
		t.Fatalf("xref table too short")
	}
	parts := strings.Fields(lines[1])
	if len(parts) != 2 {
		t.Fatalf("invalid xref header line: %q", lines[1])
	}
	count, err := strconv.Atoi(parts[1])
	if err != nil || count < 8 {
		t.Fatalf("unexpected object count in xref: %q", lines[1])
	}
	for id := 1; id < count; id++ {
		entry := lines[2+id]
		if len(entry) < 18 {
			t.Fatalf("short xref entry for id %d: %q", id, entry)
		}
		off, err := strconv.Atoi(entry[:10])
		if err != nil {
			t.Fatalf("invalid offset for id %d: %v", id, err)
		}
		wantPrefix := fmt.Sprintf("%d 0 obj\n", id)
		if off >= len(data) || !bytes.HasPrefix(data[off:], []byte(wantPrefix)) {
			t.Fatalf("xref offset %d for object %d does not point to %q", off, id, wantPrefix)
		}
	}
}

func TestGenerateValidSinglePageInvoicePDF(t *testing.T) {
	doc := InvoiceDocument{
		InvoiceNumber: "INV-2026-0001",
		Status:        "sent",
		IssueDate:     "2026-03-01",
		DueDate:       "2026-03-31",
		Currency:      "USD",
		Sender: Party{
			Name:    "Northstar Engineering LLC",
			Email:   "billing@northstar.example",
			Address: "400 Market St, Suite 900\nSan Francisco, CA 94105",
			TaxID:   "US-94-1234567",
		},
		Client: Party{
			Name:    "Clara Vance",
			Company: "Acme Robotics Inc.",
			Email:   "ap@acmerobotics.example",
			Address: "1200 Broadway\nNew York, NY 10001",
			TaxID:   "US-13-7654321",
		},
		Items: []LineItem{
			{
				Description:    "Backend Architecture (Phase 1) \\ API Hardening",
				QuantityMilli:  12500,
				UnitPriceCents: 18000,
				LineTotalCents: 225000,
			},
			{
				Description:    "SQLite WAL Migration & Load Testing",
				QuantityMilli:  5000,
				UnitPriceCents: 18000,
				LineTotalCents: 90000,
			},
		},
		SubtotalCents:       315000,
		DiscountCents:       15000,
		TaxBps:              825,
		TaxCents:            24750,
		TotalCents:          324750,
		PaymentLinkURL:      "https://buy.stripe.com/test_demo_invoice_0001",
		PaymentLinkMode:     "stripe",
		Notes:               "Thank you for your business. Net-30 terms apply.",
		PaymentInstructions: "ACH Routing: 021000021 | Account: 000123456789",
	}

	pdfBytes, err := Generate(doc)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if len(pdfBytes) < 1500 {
		t.Fatalf("expected substantial PDF output, got %d bytes", len(pdfBytes))
	}

	verifyPDFStructure(t, pdfBytes)

	content := string(pdfBytes)
	expectedSubstrings := []string{
		"(#INV-2026-0001)",
		"(Northstar Engineering LLC)",
		"(Clara Vance)",
		"(Backend Architecture \\(Phase 1\\) \\\\ API Hardening)",
		"($3,150.00)",
		"(-$150.00)",
		"(Tax \\(8.25%\\))",
		"($247.50)",
		"($3,247.50)",
		"/Subtype /Link",
		"/URI (https://buy.stripe.com/test_demo_invoice_0001)",
		"(Page 1 of 1)",
	}
	for _, want := range expectedSubstrings {
		if !strings.Contains(content, want) {
			t.Fatalf("expected PDF to contain %q", want)
		}
	}
}

func TestGenerateMultiPagePagination(t *testing.T) {
	items := make([]LineItem, 0, 42)
	var subtotal int64
	for i := 1; i <= 42; i++ {
		items = append(items, LineItem{
			Description:    fmt.Sprintf("Consulting Milestone #%02d - Distributed Systems Audit and Documentation", i),
			QuantityMilli:  1000,
			UnitPriceCents: 25000,
			LineTotalCents: 25000,
		})
		subtotal += 25000
	}

	doc := InvoiceDocument{
		InvoiceNumber: "INV-2026-0099",
		Status:        "paid",
		IssueDate:     "2026-04-01",
		DueDate:       "2026-05-01",
		Currency:      "USD",
		Sender:        Party{Name: "Solo Foundry"},
		Client:        Party{Name: "Enterprise Client Corp"},
		Items:         items,
		SubtotalCents: subtotal,
		TotalCents:    subtotal,
	}

	pdfBytes, err := Generate(doc)
	if err != nil {
		t.Fatalf("Generate multipage failed: %v", err)
	}
	verifyPDFStructure(t, pdfBytes)

	content := string(pdfBytes)
	countMarker := "/Type /Pages /Count "
	idx := strings.Index(content, countMarker)
	if idx < 0 {
		t.Fatalf("missing /Type /Pages /Count header")
	}
	rest := content[idx+len(countMarker):]
	sp := strings.IndexByte(rest, ' ')
	if sp <= 0 {
		t.Fatalf("malformed page count in %q", rest[:min(20, len(rest))])
	}
	pageCount, err := strconv.Atoi(rest[:sp])
	if err != nil || pageCount < 2 {
		t.Fatalf("expected at least 2 pages in multi-page invoice, got %d (err=%v)", pageCount, err)
	}
	if !strings.Contains(content, fmt.Sprintf("(Page 2 of %d)", pageCount)) {
		t.Fatalf("expected continuation page footer (Page 2 of %d)", pageCount)
	}
	if !strings.Contains(content, fmt.Sprintf("(Page %d of %d)", pageCount, pageCount)) {
		t.Fatalf("expected final page footer (Page %d of %d)", pageCount, pageCount)
	}
	if !strings.Contains(content, "($10,500.00)") {
		t.Fatalf("expected exact grand total $10,500.00")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
