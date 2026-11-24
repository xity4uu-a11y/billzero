package store

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/xity4uu-a11y/billzero/internal/money"
)

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("record not found")

// Valid invoice statuses.
const (
	StatusDraft   = "draft"
	StatusSent    = "sent"
	StatusPaid    = "paid"
	StatusOverdue = "overdue"
	StatusVoid    = "void"
)

// BusinessProfile holds sender identity, defaults, and sequential invoice numbering.
type BusinessProfile struct {
	CompanyName         string `json:"company_name"`
	Email               string `json:"email"`
	Address             string `json:"address"`
	TaxID               string `json:"tax_id"`
	DefaultCurrency     string `json:"default_currency"`
	DefaultTaxBps       int64  `json:"default_tax_bps"`
	InvoicePrefix       string `json:"invoice_prefix"`
	NextSeq             int64  `json:"next_seq"`
	PaymentInstructions string `json:"payment_instructions"`
	UpdatedAt           string `json:"updated_at"`
}

// Client represents a billable customer record.
type Client struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Company   string `json:"company"`
	Address   string `json:"address"`
	TaxID     string `json:"tax_id"`
	Currency  string `json:"currency"`
	CreatedAt string `json:"created_at"`
}

// ClientInput captures editable fields for creating or updating a client.
type ClientInput struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Company  string `json:"company"`
	Address  string `json:"address"`
	TaxID    string `json:"tax_id"`
	Currency string `json:"currency"`
}

// InvoiceItem represents one line item stored in integer milli-units and integer cents.
type InvoiceItem struct {
	ID             int64  `json:"id"`
	InvoiceID      int64  `json:"invoice_id"`
	Description    string `json:"description"`
	QuantityMilli  int64  `json:"quantity_milli"`
	UnitPriceCents int64  `json:"unit_price_cents"`
	LineTotalCents int64  `json:"line_total_cents"`
	SortOrder      int    `json:"sort_order"`
}

// InvoiceItemInput captures one line item submitted during invoice creation or edit.
type InvoiceItemInput struct {
	Description    string `json:"description"`
	QuantityMilli  int64  `json:"quantity_milli"`
	UnitPriceCents int64  `json:"unit_price_cents"`
}

// Invoice represents a full persisted invoice with exact integer-cent totals.
type Invoice struct {
	ID              int64         `json:"id"`
	InvoiceNumber   string        `json:"invoice_number"`
	ClientID        int64         `json:"client_id"`
	ClientName      string        `json:"client_name"`
	ClientCompany   string        `json:"client_company"`
	ClientEmail     string        `json:"client_email"`
	ClientAddress   string        `json:"client_address"`
	ClientTaxID     string        `json:"client_tax_id"`
	Status          string        `json:"status"`
	IssueDate       string        `json:"issue_date"`
	DueDate         string        `json:"due_date"`
	Currency        string        `json:"currency"`
	SubtotalCents   int64         `json:"subtotal_cents"`
	TaxBps          int64         `json:"tax_bps"`
	TaxCents        int64         `json:"tax_cents"`
	DiscountCents   int64         `json:"discount_cents"`
	TotalCents      int64         `json:"total_cents"`
	Notes           string        `json:"notes"`
	PaymentLinkURL  string        `json:"payment_link_url"`
	PaymentLinkMode string        `json:"payment_link_mode"`
	PaymentToken    string        `json:"payment_token"`
	PaidAt          string        `json:"paid_at"`
	CreatedAt       string        `json:"created_at"`
	Items           []InvoiceItem `json:"items,omitempty"`
}

// InvoiceInput defines the payload for creating or updating an invoice.
type InvoiceInput struct {
	InvoiceNumber string             `json:"invoice_number"`
	ClientID      int64              `json:"client_id"`
	Status        string             `json:"status"`
	IssueDate     string             `json:"issue_date"`
	DueDate       string             `json:"due_date"`
	Currency      string             `json:"currency"`
	TaxBps        int64              `json:"tax_bps"`
	DiscountCents int64              `json:"discount_cents"`
	Notes         string             `json:"notes"`
	Items         []InvoiceItemInput `json:"items"`
}

// InvoiceFilter filters invoice listings and CSV exports.
type InvoiceFilter struct {
	Status   string
	ClientID int64
	Query    string
}

// MonthlyPoint represents invoiced vs paid cashflow for a calendar month (YYYY-MM).
type MonthlyPoint struct {
	Month         string `json:"month"`
	InvoicedCents int64  `json:"invoiced_cents"`
	PaidCents     int64  `json:"paid_cents"`
}

// DashboardStats holds exact integer-cent revenue KPIs and cashflow series.
type DashboardStats struct {
	Currency                string         `json:"currency"`
	TotalInvoicedCents      int64          `json:"total_invoiced_cents"`
	PaidRevenueCents        int64          `json:"paid_revenue_cents"`
	OutstandingBalanceCents int64          `json:"outstanding_balance_cents"`
	DraftCents              int64          `json:"draft_cents"`
	OverdueCount            int            `json:"overdue_count"`
	PaidCount               int            `json:"paid_count"`
	SentCount               int            `json:"sent_count"`
	DraftCount              int            `json:"draft_count"`
	VoidCount               int            `json:"void_count"`
	InvoiceCount            int            `json:"invoice_count"`
	ClientCount             int            `json:"client_count"`
	MonthlyCashflow         []MonthlyPoint `json:"monthly_cashflow"`
}

// Store wraps the pure-Go SQLite database handle.
type Store struct {
	db   *sql.DB
	path string
}

// Open initializes the SQLite WAL database and runs idempotent schema migrations.
func Open(path string) (*Store, error) {
	if path == "" {
		path = "billzero.db"
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		dir := filepath.Dir(path)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create db directory: %w", err)
			}
		}
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single writer connection guarantees zero lock contention on local WAL SQLite.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	s := &Store{db: db, path: path}
	if err := s.initPragmasAndSchema(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the underlying SQLite connection.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// JournalMode returns the active SQLite journal_mode (e.g. "wal" for file DBs).
func (s *Store) JournalMode(ctx context.Context) (string, error) {
	var mode string
	err := s.db.QueryRowContext(ctx, "PRAGMA journal_mode;").Scan(&mode)
	return strings.ToLower(strings.TrimSpace(mode)), err
}

func (s *Store) initPragmasAndSchema(ctx context.Context) error {
	pragmas := []string{
		"PRAGMA foreign_keys = ON;",
		"PRAGMA busy_timeout = 5000;",
		"PRAGMA journal_mode = WAL;",
		"PRAGMA synchronous = NORMAL;",
	}
	for _, p := range pragmas {
		if _, err := s.db.ExecContext(ctx, p); err != nil {
			return fmt.Errorf("exec pragma %q: %w", p, err)
		}
	}

	const schema = `
CREATE TABLE IF NOT EXISTS business_profile (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	company_name TEXT NOT NULL DEFAULT 'Independent Studio',
	email TEXT NOT NULL DEFAULT 'billing@example.com',
	address TEXT NOT NULL DEFAULT '',
	tax_id TEXT NOT NULL DEFAULT '',
	default_currency TEXT NOT NULL DEFAULT 'USD',
	default_tax_bps INTEGER NOT NULL DEFAULT 0,
	invoice_prefix TEXT NOT NULL DEFAULT 'INV',
	next_seq INTEGER NOT NULL DEFAULT 1,
	payment_instructions TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS clients (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	email TEXT NOT NULL,
	company TEXT NOT NULL DEFAULT '',
	address TEXT NOT NULL DEFAULT '',
	tax_id TEXT NOT NULL DEFAULT '',
	currency TEXT NOT NULL DEFAULT 'USD',
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS invoices (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	invoice_number TEXT NOT NULL UNIQUE,
	client_id INTEGER NOT NULL REFERENCES clients(id) ON DELETE RESTRICT,
	status TEXT NOT NULL CHECK (status IN ('draft','sent','paid','overdue','void')),
	issue_date TEXT NOT NULL,
	due_date TEXT NOT NULL,
	currency TEXT NOT NULL DEFAULT 'USD',
	subtotal_cents INTEGER NOT NULL DEFAULT 0,
	tax_bps INTEGER NOT NULL DEFAULT 0,
	tax_cents INTEGER NOT NULL DEFAULT 0,
	discount_cents INTEGER NOT NULL DEFAULT 0,
	total_cents INTEGER NOT NULL DEFAULT 0,
	notes TEXT NOT NULL DEFAULT '',
	payment_link_url TEXT NOT NULL DEFAULT '',
	payment_link_mode TEXT NOT NULL DEFAULT '',
	payment_token TEXT NOT NULL DEFAULT '',
	paid_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS invoice_items (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	invoice_id INTEGER NOT NULL REFERENCES invoices(id) ON DELETE CASCADE,
	description TEXT NOT NULL,
	quantity_milli INTEGER NOT NULL,
	unit_price_cents INTEGER NOT NULL,
	line_total_cents INTEGER NOT NULL,
	sort_order INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_invoices_client_id ON invoices(client_id);
CREATE INDEX IF NOT EXISTS idx_invoices_status ON invoices(status);
CREATE INDEX IF NOT EXISTS idx_invoices_payment_token ON invoices(payment_token);
CREATE INDEX IF NOT EXISTS idx_invoice_items_invoice_id ON invoice_items(invoice_id, sort_order);
`
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("apply schema: %w", err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO business_profile
			(id, company_name, email, address, tax_id, default_currency, default_tax_bps, invoice_prefix, next_seq, payment_instructions, updated_at)
		VALUES
			(1, 'Independent Studio', 'billing@studio.local', '100 Main Street\nSuite 200', '', 'USD', 0, 'INV', 1, 'Pay online via link or wire transfer within payment terms.', ?)
	`, now)
	if err != nil {
		return fmt.Errorf("seed default business profile: %w", err)
	}
	return nil
}

// GetProfile loads the single-row business profile.
func (s *Store) GetProfile(ctx context.Context) (BusinessProfile, error) {
	var p BusinessProfile
	err := s.db.QueryRowContext(ctx, `
		SELECT company_name, email, address, tax_id, default_currency, default_tax_bps,
		       invoice_prefix, next_seq, payment_instructions, updated_at
		FROM business_profile WHERE id = 1
	`).Scan(
		&p.CompanyName, &p.Email, &p.Address, &p.TaxID, &p.DefaultCurrency,
		&p.DefaultTaxBps, &p.InvoicePrefix, &p.NextSeq, &p.PaymentInstructions, &p.UpdatedAt,
	)
	return p, err
}

// UpdateProfile updates the business profile settings.
func (s *Store) UpdateProfile(ctx context.Context, in BusinessProfile) (BusinessProfile, error) {
	if strings.TrimSpace(in.CompanyName) == "" {
		return BusinessProfile{}, errors.New("company name is required")
	}
	prefix := strings.ToUpper(strings.TrimSpace(in.InvoicePrefix))
	if prefix == "" {
		prefix = "INV"
	}
	if in.NextSeq < 1 {
		cur, err := s.GetProfile(ctx)
		if err == nil && cur.NextSeq >= 1 {
			in.NextSeq = cur.NextSeq
		} else {
			in.NextSeq = 1
		}
	}
	if in.DefaultTaxBps < 0 || in.DefaultTaxBps > 10000 {
		return BusinessProfile{}, errors.New("default_tax_bps must be between 0 and 10000")
	}
	curCode := money.NormalizeCurrency(in.DefaultCurrency)
	now := time.Now().UTC().Format(time.RFC3339)

	_, err := s.db.ExecContext(ctx, `
		UPDATE business_profile
		SET company_name = ?, email = ?, address = ?, tax_id = ?,
		    default_currency = ?, default_tax_bps = ?, invoice_prefix = ?,
		    next_seq = ?, payment_instructions = ?, updated_at = ?
		WHERE id = 1
	`,
		strings.TrimSpace(in.CompanyName),
		strings.TrimSpace(in.Email),
		strings.TrimSpace(in.Address),
		strings.TrimSpace(in.TaxID),
		curCode,
		in.DefaultTaxBps,
		prefix,
		in.NextSeq,
		strings.TrimSpace(in.PaymentInstructions),
		now,
	)
	if err != nil {
		return BusinessProfile{}, err
	}
	return s.GetProfile(ctx)
}

// CreateClient inserts a new client.
func (s *Store) CreateClient(ctx context.Context, in ClientInput) (Client, error) {
	if strings.TrimSpace(in.Name) == "" {
		return Client{}, errors.New("client name is required")
	}
	if strings.TrimSpace(in.Email) == "" {
		return Client{}, errors.New("client email is required")
	}
	cur := money.NormalizeCurrency(in.Currency)
	now := time.Now().UTC().Format(time.RFC3339)

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO clients (name, email, company, address, tax_id, currency, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`,
		strings.TrimSpace(in.Name),
		strings.TrimSpace(in.Email),
		strings.TrimSpace(in.Company),
		strings.TrimSpace(in.Address),
		strings.TrimSpace(in.TaxID),
		cur,
		now,
	)
	if err != nil {
		return Client{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Client{}, err
	}
	return s.GetClient(ctx, id)
}

// UpdateClient edits an existing client.
func (s *Store) UpdateClient(ctx context.Context, id int64, in ClientInput) (Client, error) {
	if strings.TrimSpace(in.Name) == "" {
		return Client{}, errors.New("client name is required")
	}
	if strings.TrimSpace(in.Email) == "" {
		return Client{}, errors.New("client email is required")
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE clients
		SET name = ?, email = ?, company = ?, address = ?, tax_id = ?, currency = ?
		WHERE id = ?
	`,
		strings.TrimSpace(in.Name),
		strings.TrimSpace(in.Email),
		strings.TrimSpace(in.Company),
		strings.TrimSpace(in.Address),
		strings.TrimSpace(in.TaxID),
		money.NormalizeCurrency(in.Currency),
		id,
	)
	if err != nil {
		return Client{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return Client{}, ErrNotFound
	}
	return s.GetClient(ctx, id)
}

// DeleteClient removes a client if they have no invoices attached.
func (s *Store) DeleteClient(ctx context.Context, id int64) error {
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM invoices WHERE client_id = ?", id).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("cannot delete client with %d existing invoice(s)", count)
	}
	res, err := s.db.ExecContext(ctx, "DELETE FROM clients WHERE id = ?", id)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// GetClient retrieves a single client by ID.
func (s *Store) GetClient(ctx context.Context, id int64) (Client, error) {
	var c Client
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, email, company, address, tax_id, currency, created_at
		FROM clients WHERE id = ?
	`, id).Scan(&c.ID, &c.Name, &c.Email, &c.Company, &c.Address, &c.TaxID, &c.Currency, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Client{}, ErrNotFound
	}
	return c, err
}

// ListClients returns all clients ordered alphabetically.
func (s *Store) ListClients(ctx context.Context) ([]Client, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, email, company, address, tax_id, currency, created_at
		FROM clients ORDER BY LOWER(name) ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	clients := make([]Client, 0)
	for rows.Next() {
		var c Client
		if err := rows.Scan(&c.ID, &c.Name, &c.Email, &c.Company, &c.Address, &c.TaxID, &c.Currency, &c.CreatedAt); err != nil {
			return nil, err
		}
		clients = append(clients, c)
	}
	return clients, rows.Err()
}

// CreateInvoice creates a new invoice and its line items in a single atomic transaction.
func (s *Store) CreateInvoice(ctx context.Context, in InvoiceInput) (Invoice, error) {
	if in.ClientID <= 0 {
		return Invoice{}, errors.New("client_id is required")
	}
	if len(in.Items) == 0 {
		return Invoice{}, errors.New("at least one line item is required")
	}
	if in.TaxBps < 0 || in.TaxBps > 10000 {
		return Invoice{}, errors.New("tax_bps must be between 0 and 10000")
	}
	if in.DiscountCents < 0 {
		return Invoice{}, errors.New("discount_cents cannot be negative")
	}

	status := normalizeStatus(in.Status)
	if status == "" {
		status = StatusDraft
	}

	today := time.Now().UTC().Format("2006-01-02")
	issueDate := strings.TrimSpace(in.IssueDate)
	if issueDate == "" {
		issueDate = today
	}
	dueDate := strings.TrimSpace(in.DueDate)
	if dueDate == "" {
		if parsed, err := time.Parse("2006-01-02", issueDate); err == nil {
			dueDate = parsed.AddDate(0, 0, 30).Format("2006-01-02")
		} else {
			dueDate = time.Now().UTC().AddDate(0, 0, 30).Format("2006-01-02")
		}
	}

	lineInputs := make([]money.LineInput, 0, len(in.Items))
	for i, it := range in.Items {
		if strings.TrimSpace(it.Description) == "" {
			return Invoice{}, fmt.Errorf("line item %d description is required", i+1)
		}
		if it.QuantityMilli <= 0 {
			return Invoice{}, fmt.Errorf("line item %d quantity must be greater than zero", i+1)
		}
		if it.UnitPriceCents < 0 {
			return Invoice{}, fmt.Errorf("line item %d unit price cannot be negative", i+1)
		}
		lineInputs = append(lineInputs, money.LineInput{
			QuantityMilli:  it.QuantityMilli,
			UnitPriceCents: it.UnitPriceCents,
		})
	}
	totals := money.ComputeTotals(lineInputs, in.TaxBps, in.DiscountCents)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Invoice{}, err
	}
	defer func() { _ = tx.Rollback() }()

	// Verify client exists and grab default currency if omitted
	var clientCurrency string
	err = tx.QueryRowContext(ctx, "SELECT currency FROM clients WHERE id = ?", in.ClientID).Scan(&clientCurrency)
	if errors.Is(err, sql.ErrNoRows) {
		return Invoice{}, fmt.Errorf("client %d not found", in.ClientID)
	}
	if err != nil {
		return Invoice{}, err
	}

	var prefix string
	var nextSeq int64
	var profileCur string
	if err := tx.QueryRowContext(ctx, "SELECT invoice_prefix, next_seq, default_currency FROM business_profile WHERE id = 1").Scan(&prefix, &nextSeq, &profileCur); err != nil {
		return Invoice{}, err
	}

	currency := strings.TrimSpace(in.Currency)
	if currency == "" {
		if clientCurrency != "" {
			currency = clientCurrency
		} else {
			currency = profileCur
		}
	}
	currency = money.NormalizeCurrency(currency)

	invNum := strings.TrimSpace(in.InvoiceNumber)
	if invNum == "" {
		year := time.Now().UTC().Year()
		if parsed, err := time.Parse("2006-01-02", issueDate); err == nil {
			year = parsed.Year()
		}
		if prefix == "" {
			prefix = "INV"
		}
		invNum = fmt.Sprintf("%s-%d-%04d", prefix, year, nextSeq)
		if _, err := tx.ExecContext(ctx, "UPDATE business_profile SET next_seq = next_seq + 1 WHERE id = 1"); err != nil {
			return Invoice{}, err
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	paidAt := ""
	if status == StatusPaid {
		paidAt = now
	}

	res, err := tx.ExecContext(ctx, `
		INSERT INTO invoices (
			invoice_number, client_id, status, issue_date, due_date, currency,
			subtotal_cents, tax_bps, tax_cents, discount_cents, total_cents,
			notes, payment_link_url, payment_link_mode, payment_token, paid_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', '', '', ?, ?)
	`,
		invNum, in.ClientID, status, issueDate, dueDate, currency,
		totals.SubtotalCents, in.TaxBps, totals.TaxCents, totals.DiscountCents, totals.TotalCents,
		strings.TrimSpace(in.Notes), paidAt, now,
	)
	if err != nil {
		return Invoice{}, fmt.Errorf("insert invoice: %w", err)
	}
	invID, err := res.LastInsertId()
	if err != nil {
		return Invoice{}, err
	}

	for idx, it := range in.Items {
		lineTotal := money.CalculateLineTotalCents(it.QuantityMilli, it.UnitPriceCents)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO invoice_items (invoice_id, description, quantity_milli, unit_price_cents, line_total_cents, sort_order)
			VALUES (?, ?, ?, ?, ?, ?)
		`, invID, strings.TrimSpace(it.Description), it.QuantityMilli, it.UnitPriceCents, lineTotal, idx); err != nil {
			return Invoice{}, fmt.Errorf("insert invoice item %d: %w", idx+1, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return Invoice{}, err
	}
	return s.GetInvoice(ctx, invID)
}

// UpdateInvoice updates metadata and line items for an existing invoice.
func (s *Store) UpdateInvoice(ctx context.Context, id int64, in InvoiceInput) (Invoice, error) {
	if in.ClientID <= 0 {
		return Invoice{}, errors.New("client_id is required")
	}
	if len(in.Items) == 0 {
		return Invoice{}, errors.New("at least one line item is required")
	}
	if in.TaxBps < 0 || in.TaxBps > 10000 {
		return Invoice{}, errors.New("tax_bps must be between 0 and 10000")
	}
	if in.DiscountCents < 0 {
		return Invoice{}, errors.New("discount_cents cannot be negative")
	}

	lineInputs := make([]money.LineInput, 0, len(in.Items))
	for i, it := range in.Items {
		if strings.TrimSpace(it.Description) == "" {
			return Invoice{}, fmt.Errorf("line item %d description is required", i+1)
		}
		if it.QuantityMilli <= 0 {
			return Invoice{}, fmt.Errorf("line item %d quantity must be greater than zero", i+1)
		}
		lineInputs = append(lineInputs, money.LineInput{
			QuantityMilli:  it.QuantityMilli,
			UnitPriceCents: it.UnitPriceCents,
		})
	}
	totals := money.ComputeTotals(lineInputs, in.TaxBps, in.DiscountCents)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Invoice{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var existingStatus string
	var existingPaidAt string
	err = tx.QueryRowContext(ctx, "SELECT status, paid_at FROM invoices WHERE id = ?", id).Scan(&existingStatus, &existingPaidAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Invoice{}, ErrNotFound
	}
	if err != nil {
		return Invoice{}, err
	}

	status := normalizeStatus(in.Status)
	if status == "" {
		status = existingStatus
	}
	paidAt := existingPaidAt
	if status == StatusPaid && paidAt == "" {
		paidAt = time.Now().UTC().Format(time.RFC3339)
	} else if status != StatusPaid {
		paidAt = ""
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE invoices
		SET client_id = ?, status = ?, issue_date = ?, due_date = ?, currency = ?,
		    subtotal_cents = ?, tax_bps = ?, tax_cents = ?, discount_cents = ?, total_cents = ?,
		    notes = ?, paid_at = ?
		WHERE id = ?
	`,
		in.ClientID, status, strings.TrimSpace(in.IssueDate), strings.TrimSpace(in.DueDate),
		money.NormalizeCurrency(in.Currency),
		totals.SubtotalCents, in.TaxBps, totals.TaxCents, totals.DiscountCents, totals.TotalCents,
		strings.TrimSpace(in.Notes), paidAt, id,
	)
	if err != nil {
		return Invoice{}, err
	}

	if _, err := tx.ExecContext(ctx, "DELETE FROM invoice_items WHERE invoice_id = ?", id); err != nil {
		return Invoice{}, err
	}
	for idx, it := range in.Items {
		lineTotal := money.CalculateLineTotalCents(it.QuantityMilli, it.UnitPriceCents)
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO invoice_items (invoice_id, description, quantity_milli, unit_price_cents, line_total_cents, sort_order)
			VALUES (?, ?, ?, ?, ?, ?)
		`, id, strings.TrimSpace(it.Description), it.QuantityMilli, it.UnitPriceCents, lineTotal, idx); err != nil {
			return Invoice{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return Invoice{}, err
	}
	return s.GetInvoice(ctx, id)
}

// GetInvoice returns a single invoice with hydrated client details and ordered line items.
func (s *Store) GetInvoice(ctx context.Context, id int64) (Invoice, error) {
	inv, err := s.scanSingleInvoice(ctx, "WHERE i.id = ?", id)
	if err != nil {
		return Invoice{}, err
	}
	items, err := s.listInvoiceItems(ctx, inv.ID)
	if err != nil {
		return Invoice{}, err
	}
	inv.Items = items
	return inv, nil
}

// GetInvoiceByNumber retrieves an invoice by its unique invoice number.
func (s *Store) GetInvoiceByNumber(ctx context.Context, number string) (Invoice, error) {
	inv, err := s.scanSingleInvoice(ctx, "WHERE UPPER(i.invoice_number) = UPPER(?)", strings.TrimSpace(number))
	if err != nil {
		return Invoice{}, err
	}
	items, err := s.listInvoiceItems(ctx, inv.ID)
	if err != nil {
		return Invoice{}, err
	}
	inv.Items = items
	return inv, nil
}

// GetInvoiceByToken retrieves an invoice by its stored payment link token.
func (s *Store) GetInvoiceByToken(ctx context.Context, token string) (Invoice, error) {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return Invoice{}, ErrNotFound
	}
	inv, err := s.scanSingleInvoice(ctx, "WHERE i.payment_token = ?", tok)
	if err != nil {
		return Invoice{}, err
	}
	items, err := s.listInvoiceItems(ctx, inv.ID)
	if err != nil {
		return Invoice{}, err
	}
	inv.Items = items
	return inv, nil
}

// ResolveInvoice looks up an invoice by integer ID or invoice number string.
func (s *Store) ResolveInvoice(ctx context.Context, ref string) (Invoice, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return Invoice{}, ErrNotFound
	}
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil {
		if inv, err := s.GetInvoice(ctx, id); err == nil {
			return inv, nil
		}
	}
	return s.GetInvoiceByNumber(ctx, ref)
}

// RefreshOverdue transitions past-due 'sent' invoices to 'overdue'.
func (s *Store) RefreshOverdue(ctx context.Context, today string) (int64, error) {
	if strings.TrimSpace(today) == "" {
		today = time.Now().UTC().Format("2006-01-02")
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE invoices
		SET status = 'overdue'
		WHERE status = 'sent' AND due_date <> '' AND due_date < ?
	`, today)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ListInvoices returns invoices matching optional filters ordered newest-first.
func (s *Store) ListInvoices(ctx context.Context, f InvoiceFilter) ([]Invoice, error) {
	_, _ = s.RefreshOverdue(ctx, time.Now().UTC().Format("2006-01-02"))

	var where []string
	var args []any

	if st := normalizeStatus(f.Status); st != "" {
		where = append(where, "i.status = ?")
		args = append(args, st)
	}
	if f.ClientID > 0 {
		where = append(where, "i.client_id = ?")
		args = append(args, f.ClientID)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + strings.ToLower(q) + "%"
		where = append(where, "(LOWER(i.invoice_number) LIKE ? OR LOWER(c.name) LIKE ? OR LOWER(c.company) LIKE ? OR LOWER(i.notes) LIKE ?)")
		args = append(args, like, like, like, like)
	}

	clause := ""
	if len(where) > 0 {
		clause = "WHERE " + strings.Join(where, " AND ")
	}

	query := `
		SELECT i.id, i.invoice_number, i.client_id, c.name, c.company, c.email, c.address, c.tax_id,
		       i.status, i.issue_date, i.due_date, i.currency,
		       i.subtotal_cents, i.tax_bps, i.tax_cents, i.discount_cents, i.total_cents,
		       i.notes, i.payment_link_url, i.payment_link_mode, i.payment_token, i.paid_at, i.created_at
		FROM invoices i
		JOIN clients c ON c.id = i.client_id
		` + clause + `
		ORDER BY i.issue_date DESC, i.id DESC
	`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Invoice, 0)
	for rows.Next() {
		var inv Invoice
		if err := rows.Scan(
			&inv.ID, &inv.InvoiceNumber, &inv.ClientID, &inv.ClientName, &inv.ClientCompany, &inv.ClientEmail, &inv.ClientAddress, &inv.ClientTaxID,
			&inv.Status, &inv.IssueDate, &inv.DueDate, &inv.Currency,
			&inv.SubtotalCents, &inv.TaxBps, &inv.TaxCents, &inv.DiscountCents, &inv.TotalCents,
			&inv.Notes, &inv.PaymentLinkURL, &inv.PaymentLinkMode, &inv.PaymentToken, &inv.PaidAt, &inv.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// UpdateInvoiceStatus transitions an invoice status.
func (s *Store) UpdateInvoiceStatus(ctx context.Context, id int64, status string) (Invoice, error) {
	st := normalizeStatus(status)
	if st == "" {
		return Invoice{}, fmt.Errorf("invalid status %q", status)
	}
	paidAt := ""
	if st == StatusPaid {
		paidAt = time.Now().UTC().Format(time.RFC3339)
	}
	res, err := s.db.ExecContext(ctx, "UPDATE invoices SET status = ?, paid_at = ? WHERE id = ?", st, paidAt, id)
	if err != nil {
		return Invoice{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return Invoice{}, ErrNotFound
	}
	return s.GetInvoice(ctx, id)
}

// MarkInvoicePaid marks an invoice as paid with a timestamp.
func (s *Store) MarkInvoicePaid(ctx context.Context, id int64, paidAt time.Time) (Invoice, error) {
	if paidAt.IsZero() {
		paidAt = time.Now().UTC()
	}
	res, err := s.db.ExecContext(ctx, "UPDATE invoices SET status = 'paid', paid_at = ? WHERE id = ?", paidAt.UTC().Format(time.RFC3339), id)
	if err != nil {
		return Invoice{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return Invoice{}, ErrNotFound
	}
	return s.GetInvoice(ctx, id)
}

// SavePaymentLink persists the generated payment link URL, mode, and token.
// Draft invoices automatically transition to 'sent' when a payment link is issued.
func (s *Store) SavePaymentLink(ctx context.Context, id int64, url, mode, token string) (Invoice, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE invoices
		SET payment_link_url = ?,
		    payment_link_mode = ?,
		    payment_token = ?,
		    status = CASE WHEN status = 'draft' THEN 'sent' ELSE status END
		WHERE id = ?
	`, strings.TrimSpace(url), strings.TrimSpace(mode), strings.TrimSpace(token), id)
	if err != nil {
		return Invoice{}, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return Invoice{}, ErrNotFound
	}
	return s.GetInvoice(ctx, id)
}

// DeleteInvoice deletes an invoice and cascades to its line items.
func (s *Store) DeleteInvoice(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM invoices WHERE id = ?", id)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// GetStats computes exact integer-cent revenue KPIs and 6-month cashflow rollups.
func (s *Store) GetStats(ctx context.Context, today string) (DashboardStats, error) {
	if strings.TrimSpace(today) == "" {
		today = time.Now().UTC().Format("2006-01-02")
	}
	_, _ = s.RefreshOverdue(ctx, today)

	profile, err := s.GetProfile(ctx)
	if err != nil {
		return DashboardStats{}, err
	}

	stats := DashboardStats{
		Currency: money.NormalizeCurrency(profile.DefaultCurrency),
	}

	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM clients").Scan(&stats.ClientCount); err != nil {
		return DashboardStats{}, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT status, COUNT(*), COALESCE(SUM(total_cents), 0)
		FROM invoices
		GROUP BY status
	`)
	if err != nil {
		return DashboardStats{}, err
	}
	defer rows.Close()

	for rows.Next() {
		var status string
		var cnt int
		var sum int64
		if err := rows.Scan(&status, &cnt, &sum); err != nil {
			return DashboardStats{}, err
		}
		stats.InvoiceCount += cnt
		switch status {
		case StatusPaid:
			stats.PaidCount = cnt
			stats.PaidRevenueCents = sum
			stats.TotalInvoicedCents += sum
		case StatusSent:
			stats.SentCount = cnt
			stats.OutstandingBalanceCents += sum
			stats.TotalInvoicedCents += sum
		case StatusOverdue:
			stats.OverdueCount = cnt
			stats.OutstandingBalanceCents += sum
			stats.TotalInvoicedCents += sum
		case StatusDraft:
			stats.DraftCount = cnt
			stats.DraftCents = sum
			stats.TotalInvoicedCents += sum
		case StatusVoid:
			stats.VoidCount = cnt
		}
	}
	if err := rows.Err(); err != nil {
		return DashboardStats{}, err
	}

	// Build 6-month cashflow timeline anchored on today's month
	anchor, err := time.Parse("2006-01-02", today)
	if err != nil {
		anchor = time.Now().UTC()
	}
	anchorMonth := time.Date(anchor.Year(), anchor.Month(), 1, 0, 0, 0, 0, time.UTC)
	monthOrder := make([]string, 0, 6)
	monthMap := make(map[string]*MonthlyPoint, 6)
	for i := 5; i >= 0; i-- {
		m := anchorMonth.AddDate(0, -i, 0).Format("2006-01")
		monthOrder = append(monthOrder, m)
		monthMap[m] = &MonthlyPoint{Month: m}
	}

	mRows, err := s.db.QueryContext(ctx, `
		SELECT substr(issue_date, 1, 7) AS ym, status, COALESCE(SUM(total_cents), 0)
		FROM invoices
		WHERE status <> 'void'
		GROUP BY ym, status
	`)
	if err != nil {
		return DashboardStats{}, err
	}
	defer mRows.Close()

	for mRows.Next() {
		var ym, st string
		var sum int64
		if err := mRows.Scan(&ym, &st, &sum); err != nil {
			return DashboardStats{}, err
		}
		if pt, ok := monthMap[ym]; ok {
			pt.InvoicedCents += sum
			if st == StatusPaid {
				pt.PaidCents += sum
			}
		}
	}
	if err := mRows.Err(); err != nil {
		return DashboardStats{}, err
	}

	stats.MonthlyCashflow = make([]MonthlyPoint, 0, len(monthOrder))
	for _, m := range monthOrder {
		stats.MonthlyCashflow = append(stats.MonthlyCashflow, *monthMap[m])
	}

	return stats, nil
}

// SanitizeCSVCell applies OWASP CSV Formula Injection neutralization.
// Any field beginning with =, +, -, @, tab, or carriage return (including after leading whitespace)
// is prefixed with a single quote so spreadsheet software renders it strictly as plain text.
func SanitizeCSVCell(value string) string {
	if value == "" {
		return ""
	}
	check := strings.TrimLeft(value, " ")
	if check == "" {
		return value
	}
	switch check[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + value
	}
	switch value[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + value
	}
	return value
}

// ExportInvoicesCSV writes an OWASP-safe accounting ledger CSV to w.
func (s *Store) ExportInvoicesCSV(ctx context.Context, w io.Writer, filter InvoiceFilter) error {
	invoices, err := s.ListInvoices(ctx, filter)
	if err != nil {
		return err
	}

	cw := csv.NewWriter(w)
	header := []string{
		"invoice_number",
		"status",
		"issue_date",
		"due_date",
		"paid_at",
		"client_name",
		"client_company",
		"client_email",
		"client_tax_id",
		"currency",
		"subtotal",
		"discount",
		"tax_rate",
		"tax_amount",
		"total",
		"payment_link_mode",
		"payment_link_url",
		"notes",
	}
	if err := cw.Write(header); err != nil {
		return err
	}

	for _, inv := range invoices {
		row := []string{
			SanitizeCSVCell(inv.InvoiceNumber),
			SanitizeCSVCell(inv.Status),
			SanitizeCSVCell(inv.IssueDate),
			SanitizeCSVCell(inv.DueDate),
			SanitizeCSVCell(inv.PaidAt),
			SanitizeCSVCell(inv.ClientName),
			SanitizeCSVCell(inv.ClientCompany),
			SanitizeCSVCell(inv.ClientEmail),
			SanitizeCSVCell(inv.ClientTaxID),
			SanitizeCSVCell(inv.Currency),
			money.FormatCentsPlain(inv.SubtotalCents),
			money.FormatCentsPlain(inv.DiscountCents),
			money.FormatBps(inv.TaxBps),
			money.FormatCentsPlain(inv.TaxCents),
			money.FormatCentsPlain(inv.TotalCents),
			SanitizeCSVCell(inv.PaymentLinkMode),
			SanitizeCSVCell(inv.PaymentLinkURL),
			SanitizeCSVCell(inv.Notes),
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// SeedDemoData populates realistic sample freelance clients and invoices for quick local evaluation.
func (s *Store) SeedDemoData(ctx context.Context) error {
	clients, err := s.ListClients(ctx)
	if err != nil {
		return err
	}
	if len(clients) > 0 {
		return nil
	}

	_, err = s.UpdateProfile(ctx, BusinessProfile{
		CompanyName:         "Northstar Independent Engineering",
		Email:               "billing@northstar.local",
		Address:             "548 Market Street, Suite 410\nSan Francisco, CA 94104",
		TaxID:               "US-94-0001234",
		DefaultCurrency:     "USD",
		DefaultTaxBps:       0,
		InvoicePrefix:       "INV",
		NextSeq:             1,
		PaymentInstructions: "Pay online via Stripe Payment Link or ACH wire transfer. Net-30 terms.",
	})
	if err != nil {
		return err
	}

	c1, err := s.CreateClient(ctx, ClientInput{
		Name:     "Clara Vance",
		Email:    "ap@acmerobotics.example",
		Company:  "Acme Robotics Inc.",
		Address:  "1200 Broadway, Floor 8\nNew York, NY 10001",
		TaxID:    "US-13-7654321",
		Currency: "USD",
	})
	if err != nil {
		return err
	}
	c2, err := s.CreateClient(ctx, ClientInput{
		Name:     "Henrik Lindholm",
		Email:    "finance@nordicgrid.example",
		Company:  "NordicGrid Systems AB",
		Address:  "Kungsgatan 44\n111 35 Stockholm, Sweden",
		TaxID:    "SE556012345601",
		Currency: "EUR",
	})
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	m1 := now.AddDate(0, -1, 0)
	_, err = s.CreateInvoice(ctx, InvoiceInput{
		ClientID:  c1.ID,
		Status:    StatusPaid,
		IssueDate: m1.Format("2006-01-02"),
		DueDate:   m1.AddDate(0, 0, 30).Format("2006-01-02"),
		Currency:  "USD",
		TaxBps:    0,
		Notes:     "Monthly backend architecture retainer. Paid in full via ACH.",
		Items: []InvoiceItemInput{
			{Description: "Distributed Systems Architecture Retainer", QuantityMilli: 1000, UnitPriceCents: 450000},
			{Description: "PostgreSQL Query Optimization Audit", QuantityMilli: 6500, UnitPriceCents: 18000},
		},
	})
	if err != nil {
		return err
	}

	_, err = s.CreateInvoice(ctx, InvoiceInput{
		ClientID:  c2.ID,
		Status:    StatusSent,
		IssueDate: now.Format("2006-01-02"),
		DueDate:   now.AddDate(0, 0, 30).Format("2006-01-02"),
		Currency:  "EUR",
		TaxBps:    0,
		Notes:     "Reverse charge applies: VAT to be accounted for by the recipient under Article 196 of Council Directive 2006/112/EC.",
		Items: []InvoiceItemInput{
			{Description: "Go Telemetry Collector Implementation", QuantityMilli: 24000, UnitPriceCents: 14500},
		},
	})
	return err
}

func (s *Store) scanSingleInvoice(ctx context.Context, whereClause string, arg any) (Invoice, error) {
	var inv Invoice
	err := s.db.QueryRowContext(ctx, `
		SELECT i.id, i.invoice_number, i.client_id, c.name, c.company, c.email, c.address, c.tax_id,
		       i.status, i.issue_date, i.due_date, i.currency,
		       i.subtotal_cents, i.tax_bps, i.tax_cents, i.discount_cents, i.total_cents,
		       i.notes, i.payment_link_url, i.payment_link_mode, i.payment_token, i.paid_at, i.created_at
		FROM invoices i
		JOIN clients c ON c.id = i.client_id
		`+whereClause, arg).Scan(
		&inv.ID, &inv.InvoiceNumber, &inv.ClientID, &inv.ClientName, &inv.ClientCompany, &inv.ClientEmail, &inv.ClientAddress, &inv.ClientTaxID,
		&inv.Status, &inv.IssueDate, &inv.DueDate, &inv.Currency,
		&inv.SubtotalCents, &inv.TaxBps, &inv.TaxCents, &inv.DiscountCents, &inv.TotalCents,
		&inv.Notes, &inv.PaymentLinkURL, &inv.PaymentLinkMode, &inv.PaymentToken, &inv.PaidAt, &inv.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Invoice{}, ErrNotFound
	}
	return inv, err
}

func (s *Store) listInvoiceItems(ctx context.Context, invoiceID int64) ([]InvoiceItem, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, invoice_id, description, quantity_milli, unit_price_cents, line_total_cents, sort_order
		FROM invoice_items
		WHERE invoice_id = ?
		ORDER BY sort_order ASC, id ASC
	`, invoiceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]InvoiceItem, 0)
	for rows.Next() {
		var it InvoiceItem
		if err := rows.Scan(&it.ID, &it.InvoiceID, &it.Description, &it.QuantityMilli, &it.UnitPriceCents, &it.LineTotalCents, &it.SortOrder); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func normalizeStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case StatusDraft:
		return StatusDraft
	case StatusSent:
		return StatusSent
	case StatusPaid:
		return StatusPaid
	case StatusOverdue:
		return StatusOverdue
	case StatusVoid:
		return StatusVoid
	default:
		return ""
	}
}
