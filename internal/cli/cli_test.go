package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIEndToEndWorkflow(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "billzero.db")
	pdfPath := filepath.Join(dir, "invoice.pdf")
	csvPath := filepath.Join(dir, "ledger.csv")

	run := func(args ...string) (string, string, int) {
		var out, errBuf bytes.Buffer
		code := Run(args, &out, &errBuf)
		return out.String(), errBuf.String(), code
	}

	// 1. version
	out, errOut, code := run("version")
	if code != 0 || !strings.Contains(out, "billzero v") {
		t.Fatalf("version failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// 2. init
	out, errOut, code = run("init", "--db", dbPath, "--company", "Solo Systems LLC", "--email", "billing@solosystems.test", "--currency", "USD")
	if code != 0 || !strings.Contains(out, "journal_mode=wal") {
		t.Fatalf("init failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// 3. new-client
	out, errOut, code = run("new-client", "--db", dbPath, "--name", "Grace Hopper", "--email", "grace@navy.example", "--company", "Compiler Group")
	if code != 0 || !strings.Contains(out, "Created client #1") {
		t.Fatalf("new-client failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// 4. new-invoice
	out, errOut, code = run(
		"new-invoice", "--db", dbPath,
		"--client", "1",
		"--item", "Compiler Architecture:10:200.00",
		"--item", "Performance Audit:2.5:180.00",
		"--tax", "8.25",
		"--discount", "50.00",
		"--notes", "Net-30 payment terms",
	)
	if code != 0 || !strings.Contains(out, "Created invoice #1") {
		t.Fatalf("new-invoice failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// 5. paylink
	out, errOut, code = run("paylink", "1", "--db", dbPath)
	if code != 0 || !strings.Contains(out, "/pay/sim_") {
		t.Fatalf("paylink failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// 6. pdf with positional arg BEFORE --out flag
	out, errOut, code = run("pdf", "1", "--out", pdfPath, "--db", dbPath)
	if code != 0 || !strings.Contains(out, "PDF 1.4") {
		t.Fatalf("pdf failed: code=%d out=%q err=%q", code, out, errOut)
	}
	pdfBytes, err := os.ReadFile(pdfPath)
	if err != nil {
		t.Fatalf("read generated PDF: %v", err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-1.4\n")) || !bytes.Contains(pdfBytes, []byte("%%EOF")) {
		t.Fatalf("generated PDF invalid header/footer")
	}

	// 7. mark-paid
	out, errOut, code = run("mark-paid", "1", "--db", dbPath)
	if code != 0 || !strings.Contains(out, "PAID") {
		t.Fatalf("mark-paid failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// 8. stats
	out, errOut, code = run("stats", "--db", dbPath)
	if code != 0 || !strings.Contains(out, "Paid Revenue:") || !strings.Contains(out, "1 paid") {
		t.Fatalf("stats failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// 9. export-csv
	out, errOut, code = run("export-csv", "--db", dbPath, "--out", csvPath)
	if code != 0 {
		t.Fatalf("export-csv failed: code=%d out=%q err=%q", code, out, errOut)
	}
	csvBytes, err := os.ReadFile(csvPath)
	if err != nil || !strings.Contains(string(csvBytes), "Grace Hopper") {
		t.Fatalf("exported CSV missing expected client row")
	}

	// 10. validate-plugins
	pluginsDir := filepath.Join("..", "..", "plugins")
	out, errOut, code = run("validate-plugins", "--dir", pluginsDir)
	if code != 0 || !strings.Contains(out, "Summary: 5/5 PASS") {
		t.Fatalf("validate-plugins failed: code=%d out=%q err=%q", code, out, errOut)
	}
}
