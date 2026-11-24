package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/xity4uu-a11y/billzero/internal/money"
	"github.com/xity4uu-a11y/billzero/internal/pdf"
	"github.com/xity4uu-a11y/billzero/internal/plugins"
	"github.com/xity4uu-a11y/billzero/internal/store"
	"github.com/xity4uu-a11y/billzero/internal/stripe"
	"github.com/xity4uu-a11y/billzero/internal/web"
)

// Version is stamped at build time via -ldflags or defaults to 1.0.0.
var Version = "1.0.0"

// Run executes the BillZero CLI with given arguments and output writers.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}

	// Support global --db before subcommand
	defaultDB := strings.TrimSpace(os.Getenv("BILLZERO_DB"))
	if defaultDB == "" {
		defaultDB = "billzero.db"
	}

	if args[0] == "--db" && len(args) >= 3 {
		defaultDB = args[1]
		args = args[2:]
	} else if strings.HasPrefix(args[0], "--db=") && len(args) >= 2 {
		defaultDB = strings.TrimPrefix(args[0], "--db=")
		args = args[1:]
	}

	cmd := args[0]
	subArgs := args[1:]

	var err error
	switch cmd {
	case "serve":
		err = cmdServe(subArgs, defaultDB, stdout, stderr)
	case "init":
		err = cmdInit(subArgs, defaultDB, stdout)
	case "new-client":
		err = cmdNewClient(subArgs, defaultDB, stdout)
	case "new-invoice":
		err = cmdNewInvoice(subArgs, defaultDB, stdout)
	case "pdf":
		err = cmdPDF(subArgs, defaultDB, stdout)
	case "paylink":
		err = cmdPayLink(subArgs, defaultDB, stdout)
	case "mark-paid":
		err = cmdMarkPaid(subArgs, defaultDB, stdout)
	case "stats":
		err = cmdStats(subArgs, defaultDB, stdout)
	case "export-csv":
		err = cmdExportCSV(subArgs, defaultDB, stdout)
	case "validate-plugins":
		err = cmdValidatePlugins(subArgs, stdout)
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "billzero v%s\n", Version)
		return 0
	case "help", "--help", "-h":
		printUsage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "error: unknown command %q\n\n", cmd)
		printUsage(stderr)
		return 1
	}

	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `BillZero v%s - Offline-First Single-Binary Freelance Invoicing

Usage:
  billzero [--db path] <command> [flags]

Commands:
  serve               Start the embedded Apple-minimalist Web Studio & REST API
  init                Initialize SQLite WAL database and configure business profile
  new-client          Create a new client record
  new-invoice         Create an invoice with exact integer-cent line items
  pdf <id|number>     Render a native PDF 1.4 invoice (--out invoice.pdf)
  paylink <id|number> Create a Stripe Payment Link or offline checkout preview URL
  mark-paid <id|num>  Mark an invoice as paid
  stats               Display revenue KPIs and 6-month cashflow summary
  export-csv          Export OWASP formula-neutralized accounting CSV
  validate-plugins    Validate all plugin manifests in ./plugins
  version             Print BillZero version
`, Version)
}

func cmdServe(args []string, defaultDB string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dbPath := fs.String("db", defaultDB, "Path to SQLite WAL database")
	addr := fs.String("addr", "127.0.0.1:8080", "HTTP listen address")
	pluginsDir := fs.String("plugins", "./plugins", "Path to plugins directory")
	seedDemo := fs.Bool("demo", false, "Seed sample clients and invoices if database is empty")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"db": true, "addr": true, "plugins": true})); err != nil {
		return err
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	if *seedDemo {
		if err := st.SeedDemoData(context.Background()); err != nil {
			return fmt.Errorf("seed demo data: %w", err)
		}
	}

	reg, err := plugins.LoadOrDefault(*pluginsDir)
	if err != nil {
		return err
	}

	baseURL := "http://" + *addr
	if strings.HasPrefix(*addr, ":") {
		baseURL = "http://127.0.0.1" + *addr
	}
	pl := stripe.NewFromEnv(baseURL)
	srv := web.NewServer(st, pl, reg, Version)

	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		fmt.Fprintf(stdout, "BillZero v%s listening on %s\n", Version, baseURL)
		fmt.Fprintf(stdout, "Database: %s (SQLite WAL)\n", *dbPath)
		fmt.Fprintf(stdout, "Payment mode: %s | Plugins loaded: %d\n", pl.Mode(), len(reg.List()))
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return httpServer.Shutdown(shutdownCtx)
	}
}

func cmdInit(args []string, defaultDB string, stdout io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dbPath := fs.String("db", defaultDB, "Path to SQLite WAL database")
	company := fs.String("company", "Independent Studio", "Business or studio name")
	email := fs.String("email", "billing@studio.local", "Billing email")
	address := fs.String("address", "", "Business mailing address")
	taxID := fs.String("tax-id", "", "Tax ID / EIN / VAT")
	currency := fs.String("currency", "USD", "Default currency code")
	taxRate := fs.String("tax", "0", "Default tax percentage")
	prefix := fs.String("prefix", "INV", "Invoice number prefix")
	instructions := fs.String("instructions", "Pay online via payment link or wire transfer.", "Default payment instructions")
	demo := fs.Bool("demo", false, "Seed realistic sample clients and invoices")
	if err := fs.Parse(reorderFlags(args, map[string]bool{
		"db": true, "company": true, "email": true, "address": true,
		"tax-id": true, "currency": true, "tax": true, "prefix": true, "instructions": true,
	})); err != nil {
		return err
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx := context.Background()
	if *demo {
		if err := st.SeedDemoData(ctx); err != nil {
			return err
		}
	} else {
		bps, err := money.ParsePercentToBps(*taxRate)
		if err != nil {
			return err
		}
		cur, err := st.GetProfile(ctx)
		if err != nil {
			return err
		}
		if _, err := st.UpdateProfile(ctx, store.BusinessProfile{
			CompanyName:         *company,
			Email:               *email,
			Address:             *address,
			TaxID:               *taxID,
			DefaultCurrency:     *currency,
			DefaultTaxBps:       bps,
			InvoicePrefix:       *prefix,
			NextSeq:             cur.NextSeq,
			PaymentInstructions: *instructions,
		}); err != nil {
			return err
		}
	}

	jm, _ := st.JournalMode(ctx)
	prof, _ := st.GetProfile(ctx)
	fmt.Fprintf(stdout, "Initialized BillZero database: %s (journal_mode=%s)\n", *dbPath, jm)
	fmt.Fprintf(stdout, "Business profile: %s <%s> | Prefix: %s | Currency: %s\n", prof.CompanyName, prof.Email, prof.InvoicePrefix, prof.DefaultCurrency)
	return nil
}

func cmdNewClient(args []string, defaultDB string, stdout io.Writer) error {
	fs := flag.NewFlagSet("new-client", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dbPath := fs.String("db", defaultDB, "Path to SQLite database")
	name := fs.String("name", "", "Client contact name")
	email := fs.String("email", "", "Client billing email")
	company := fs.String("company", "", "Client company name")
	address := fs.String("address", "", "Client billing address")
	taxID := fs.String("tax-id", "", "Client Tax / VAT ID")
	currency := fs.String("currency", "USD", "Client default currency")
	if err := fs.Parse(reorderFlags(args, map[string]bool{
		"db": true, "name": true, "email": true, "company": true, "address": true, "tax-id": true, "currency": true,
	})); err != nil {
		return err
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	c, err := st.CreateClient(context.Background(), store.ClientInput{
		Name:     *name,
		Email:    *email,
		Company:  *company,
		Address:  *address,
		TaxID:    *taxID,
		Currency: *currency,
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Created client #%d: %s <%s> (%s)\n", c.ID, c.Name, c.Email, c.Currency)
	return nil
}

type multiStringFlag []string

func (m *multiStringFlag) String() string { return strings.Join(*m, "; ") }
func (m *multiStringFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

func cmdNewInvoice(args []string, defaultDB string, stdout io.Writer) error {
	fs := flag.NewFlagSet("new-invoice", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dbPath := fs.String("db", defaultDB, "Path to SQLite database")
	clientID := fs.Int64("client", 0, "Client ID")
	status := fs.String("status", store.StatusDraft, "Invoice status (draft|sent|paid)")
	currency := fs.String("currency", "", "ISO currency code (defaults to client/profile currency)")
	taxRate := fs.String("tax", "0", "Tax rate percentage (e.g. 8.25)")
	discount := fs.String("discount", "0", "Discount amount (e.g. 25.00)")
	issueDate := fs.String("issue-date", "", "Issue date YYYY-MM-DD")
	dueDate := fs.String("due-date", "", "Due date YYYY-MM-DD")
	dueDays := fs.Int("due-days", 30, "Days until due if --due-date omitted")
	notes := fs.String("notes", "", "Invoice notes")
	var itemsFlag multiStringFlag
	fs.Var(&itemsFlag, "item", `Line item in format "Description:qty:unit_price" (repeatable)`)

	if err := fs.Parse(reorderFlags(args, map[string]bool{
		"db": true, "client": true, "status": true, "currency": true, "tax": true,
		"discount": true, "issue-date": true, "due-date": true, "due-days": true, "notes": true, "item": true,
	})); err != nil {
		return err
	}

	if *clientID <= 0 {
		return errors.New("--client <id> is required")
	}
	if len(itemsFlag) == 0 {
		return errors.New(`at least one --item "Description:qty:unit_price" is required`)
	}

	items := make([]store.InvoiceItemInput, 0, len(itemsFlag))
	for _, spec := range itemsFlag {
		it, err := parseItemSpec(spec)
		if err != nil {
			return err
		}
		items = append(items, it)
	}

	taxBps, err := money.ParsePercentToBps(*taxRate)
	if err != nil {
		return err
	}
	discountCents, err := money.ParseCents(*discount)
	if err != nil {
		return err
	}

	iss := strings.TrimSpace(*issueDate)
	if iss == "" {
		iss = time.Now().UTC().Format("2006-01-02")
	}
	due := strings.TrimSpace(*dueDate)
	if due == "" {
		base, err := time.Parse("2006-01-02", iss)
		if err != nil {
			return fmt.Errorf("invalid --issue-date %q", iss)
		}
		due = base.AddDate(0, 0, *dueDays).Format("2006-01-02")
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	inv, err := st.CreateInvoice(context.Background(), store.InvoiceInput{
		ClientID:      *clientID,
		Status:        *status,
		IssueDate:     iss,
		DueDate:       due,
		Currency:      *currency,
		TaxBps:        taxBps,
		DiscountCents: discountCents,
		Notes:         *notes,
		Items:         items,
	})
	if err != nil {
		return err
	}

	fmt.Fprintf(stdout, "Created invoice #%d (%s) for %s | Total: %s | Status: %s\n",
		inv.ID, inv.InvoiceNumber, inv.ClientName, money.FormatCents(inv.TotalCents, inv.Currency), inv.Status)
	return nil
}

func cmdPDF(args []string, defaultDB string, stdout io.Writer) error {
	fs := flag.NewFlagSet("pdf", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dbPath := fs.String("db", defaultDB, "Path to SQLite database")
	outPath := fs.String("out", "", "Output PDF file path")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"db": true, "out": true})); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("usage: billzero pdf <invoice_id_or_number> [--out invoice.pdf]")
	}
	ref := fs.Arg(0)

	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx := context.Background()
	inv, err := st.ResolveInvoice(ctx, ref)
	if err != nil {
		return err
	}
	prof, err := st.GetProfile(ctx)
	if err != nil {
		return err
	}

	start := time.Now()
	pdfBytes, err := pdf.Generate(web.BuildPDFDocument(prof, inv))
	if err != nil {
		return err
	}
	elapsed := time.Since(start)

	target := strings.TrimSpace(*outPath)
	if target == "" {
		target = inv.InvoiceNumber + ".pdf"
	}
	if dir := filepath.Dir(target); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(target, pdfBytes, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Generated %s (%d bytes, PDF 1.4) in %s\n", target, len(pdfBytes), elapsed.Round(time.Microsecond))
	return nil
}

func cmdPayLink(args []string, defaultDB string, stdout io.Writer) error {
	fs := flag.NewFlagSet("paylink", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dbPath := fs.String("db", defaultDB, "Path to SQLite database")
	baseURL := fs.String("base-url", stripe.DefaultLocalBaseURL, "Local checkout base URL for offline mode")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"db": true, "base-url": true})); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("usage: billzero paylink <invoice_id_or_number>")
	}
	ref := fs.Arg(0)

	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx := context.Background()
	inv, err := st.ResolveInvoice(ctx, ref)
	if err != nil {
		return err
	}
	prof, err := st.GetProfile(ctx)
	if err != nil {
		return err
	}

	svc := stripe.NewFromEnv(*baseURL)
	res, err := svc.Generate(ctx, stripe.PayLinkRequest{
		InvoiceID:     inv.ID,
		InvoiceNumber: inv.InvoiceNumber,
		BusinessName:  prof.CompanyName,
		ClientName:    inv.ClientName,
		AmountCents:   inv.TotalCents,
		Currency:      inv.Currency,
	})
	if err != nil {
		return err
	}

	if _, err := st.SavePaymentLink(ctx, inv.ID, res.URL, res.Mode, res.Token); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Payment Link [%s]: %s\n", res.Mode, res.URL)
	return nil
}

func cmdMarkPaid(args []string, defaultDB string, stdout io.Writer) error {
	fs := flag.NewFlagSet("mark-paid", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dbPath := fs.String("db", defaultDB, "Path to SQLite database")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"db": true})); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("usage: billzero mark-paid <invoice_id_or_number>")
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx := context.Background()
	inv, err := st.ResolveInvoice(ctx, fs.Arg(0))
	if err != nil {
		return err
	}
	updated, err := st.MarkInvoicePaid(ctx, inv.ID, time.Now().UTC())
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Marked %s as PAID (%s) at %s\n",
		updated.InvoiceNumber, money.FormatCents(updated.TotalCents, updated.Currency), updated.PaidAt)
	return nil
}

func cmdStats(args []string, defaultDB string, stdout io.Writer) error {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dbPath := fs.String("db", defaultDB, "Path to SQLite database")
	asJSON := fs.Bool("json", false, "Output stats as JSON")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"db": true})); err != nil {
		return err
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	stats, err := st.GetStats(context.Background(), "")
	if err != nil {
		return err
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(stats)
	}

	cur := stats.Currency
	fmt.Fprintf(stdout, "BillZero Revenue Summary (%s)\n", cur)
	fmt.Fprintf(stdout, "----------------------------------------\n")
	fmt.Fprintf(stdout, "Paid Revenue:        %s (%d paid)\n", money.FormatCents(stats.PaidRevenueCents, cur), stats.PaidCount)
	fmt.Fprintf(stdout, "Outstanding Balance: %s (%d sent, %d overdue)\n", money.FormatCents(stats.OutstandingBalanceCents, cur), stats.SentCount, stats.OverdueCount)
	fmt.Fprintf(stdout, "Total Invoiced:      %s (%d drafts: %s)\n", money.FormatCents(stats.TotalInvoicedCents, cur), stats.DraftCount, money.FormatCents(stats.DraftCents, cur))
	fmt.Fprintf(stdout, "Clients / Invoices:  %d clients | %d invoices\n", stats.ClientCount, stats.InvoiceCount)
	return nil
}

func cmdExportCSV(args []string, defaultDB string, stdout io.Writer) error {
	fs := flag.NewFlagSet("export-csv", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dbPath := fs.String("db", defaultDB, "Path to SQLite database")
	outPath := fs.String("out", "", "Output CSV file path (stdout if omitted)")
	status := fs.String("status", "", "Optional status filter")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"db": true, "out": true, "status": true})); err != nil {
		return err
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()

	var out io.Writer = stdout
	if strings.TrimSpace(*outPath) != "" {
		f, err := os.Create(*outPath)
		if err != nil {
			return err
		}
		defer f.Close()
		out = f
	}

	if err := st.ExportInvoicesCSV(context.Background(), out, store.InvoiceFilter{Status: *status}); err != nil {
		return err
	}
	if strings.TrimSpace(*outPath) != "" {
		fmt.Fprintf(stdout, "Exported accounting CSV to %s\n", *outPath)
	}
	return nil
}

func cmdValidatePlugins(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("validate-plugins", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dir := fs.String("dir", "./plugins", "Directory containing plugin manifests")
	if err := fs.Parse(reorderFlags(args, map[string]bool{"dir": true})); err != nil {
		return err
	}

	_, results, err := plugins.LoadAndValidateDir(*dir)
	if err != nil {
		return err
	}

	pass := 0
	fail := 0
	for _, r := range results {
		if r.Valid {
			pass++
			fmt.Fprintf(stdout, "PASS  %s (%s)\n", r.File, r.PluginID)
		} else {
			fail++
			fmt.Fprintf(stdout, "FAIL  %s: %s\n", r.File, strings.Join(r.Errors, "; "))
		}
	}
	fmt.Fprintf(stdout, "\nSummary: %d/%d PASS\n", pass, len(results))
	if fail > 0 {
		return fmt.Errorf("%d plugin(s) failed validation", fail)
	}
	return nil
}

// parseItemSpec parses "Description:qty:unit_price" (splits on last two ':' so descriptions can contain colons).
func parseItemSpec(spec string) (store.InvoiceItemInput, error) {
	last := strings.LastIndex(spec, ":")
	if last <= 0 {
		return store.InvoiceItemInput{}, fmt.Errorf("invalid --item %q (expected Description:qty:unit_price)", spec)
	}
	prev := strings.LastIndex(spec[:last], ":")
	if prev <= 0 {
		return store.InvoiceItemInput{}, fmt.Errorf("invalid --item %q (expected Description:qty:unit_price)", spec)
	}
	desc := strings.TrimSpace(spec[:prev])
	qtyStr := strings.TrimSpace(spec[prev+1 : last])
	priceStr := strings.TrimSpace(spec[last+1:])

	qtyMilli, err := money.ParseQuantityMilli(qtyStr)
	if err != nil {
		return store.InvoiceItemInput{}, fmt.Errorf("item %q invalid quantity: %w", desc, err)
	}
	priceCents, err := money.ParseCents(priceStr)
	if err != nil {
		return store.InvoiceItemInput{}, fmt.Errorf("item %q invalid unit price: %w", desc, err)
	}
	if desc == "" {
		return store.InvoiceItemInput{}, errors.New("item description cannot be empty")
	}
	return store.InvoiceItemInput{
		Description:    desc,
		QuantityMilli:  qtyMilli,
		UnitPriceCents: priceCents,
	}, nil
}

// reorderFlags moves flags ahead of positional arguments so commands like
// `billzero pdf INV-2026-0001 --out invoice.pdf` work naturally with Go's standard flag package.
func reorderFlags(args []string, takesValue map[string]bool) []string {
	var flags []string
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && len(a) > 1 {
			flags = append(flags, a)
			if !strings.Contains(a, "=") {
				name := strings.TrimLeft(a, "-")
				if takesValue[name] && i+1 < len(args) {
					i++
					flags = append(flags, args[i])
				}
			}
		} else {
			positional = append(positional, a)
		}
	}
	return append(flags, positional...)
}
