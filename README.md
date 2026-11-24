<p align="center">
  <img src="assets/banner.svg" alt="BillZero - Offline-First Freelance Invoicing" width="100%">
</p>

# Stop paying $15/mo for FreshBooks and Wave. Invoice clients and get paid with a free, offline-first app.

**BillZero** is a single-binary, offline-first invoicing application written in pure Go (`CGO_ENABLED=0`) with embedded **SQLite WAL** storage, a zero-dependency **native PDF 1.4 generator**, direct **Stripe Payment Links** (plus an offline checkout simulator), and an embedded Apple-minimalist Web Studio.

No accounts. No subscriptions. No headless Chrome or LaTeX installs. No middleman taking a cut of your invoices.

<p align="center">
  <img src="assets/demo-invoice-pdf.svg" alt="BillZero Invoice Creation, 2ms Native PDF Rendering, and Stripe Payment Link Demo" width="100%">
</p>

<!-- Optional recorded screen capture slot: assets/demo.gif -->

---

## Why This Exists

Every freelancer, consultant, and independent engineer eventually runs into the same billing racket:

1. **Forced Cloud Lock-In for Simple Ledgers:** You should not have to hand your entire client directory, rates, tax IDs, and cashflow history to a third-party cloud database just to print a 1-page PDF invoice.
2. **$15 to $60/month Paywalls for Basic Invoicing:** Wave killed free features and pushed freelancers onto $16/mo Wave Pro. FreshBooks starts at $19/mo and caps your active clients unless you upgrade to $33-$60/mo tiers. QuickBooks Simple Start runs $35/mo.
3. **Hidden Payment Platform Markups:** Cloud billing platforms routinely skim extra fees on top of Stripe processing, gate direct bank/ACH instructions, or brand your client receipts with their own upsells.

BillZero replaces that entire SaaS stack with one self-contained executable you own forever. Your financial data stays in a single local `billzero.db` SQLite file under your control, PDFs render locally in ~2 milliseconds using pure Go, and Stripe Payment Links settle directly into your own Stripe account with **$0.00 BillZero platform fees**.

---

## SaaS Killed

| Capability | BillZero (`v1.0.0`) | FreshBooks Lite | Wave Pro | QuickBooks Simple Start | Harvest |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **Monthly Price** | **$0 / mo** | $19 / mo (5 clients max) | $16 / mo | $35 / mo | $11 / seat / mo |
| **Client & Invoice Caps** | **Unlimited** | 5 billable clients | Unlimited | Unlimited | Unlimited |
| **Invoicing Platform Fee** | **$0.00 (0%)** | Stripe/WePay + upsell | 2.9% + $0.60 + Pro fee | 2.99%+ Intuit Payments | Stripe/PayPal |
| **Offline-First Local Storage** | **Yes (SQLite WAL)** | No (Cloud only) | No (Cloud only) | No (Cloud only) | No (Cloud only) |
| **Native PDF Generation** | **Pure-Go PDF 1.4 (~2ms)** | Cloud server render | Cloud server render | Cloud server render | Cloud server render |
| **Money Arithmetic** | **Exact `int64` cents** | Opaque SaaS | Opaque SaaS | Opaque SaaS | Opaque SaaS |
| **Accountant CSV Export** | **OWASP Formula-Safe** | Paid tier | Paid tier | Paid tier | Paid tier |
| **Single-Binary Deploy** | **Yes (Win / Linux / macOS)** | No | No | No | No |

---

## Quick Start (1-Click Single Binary)

Download the pre-compiled static binary for your platform from [GitHub Releases](https://github.com/xity4uu-a11y/billzero/releases) — zero runtime dependencies, zero Docker required, zero external PDF engines.

### 1. Launch the Embedded Web Studio

```bash
# Optional: initialize with realistic sample clients & invoices to explore immediately
./billzero serve --demo

# Or start clean with your own ledger
./billzero serve --addr 127.0.0.1:8080 --db ./billzero.db
```

Open `http://127.0.0.1:8080` in your browser. BillZero serves an embedded light/dark Apple-minimalist Invoicing Studio directly from the binary with zero CDN requests.

### 2. CLI-First Workflow (Scriptable & Offline)

```bash
# Initialize local SQLite WAL database and business header
billzero init \
  --company "Northstar Engineering LLC" \
  --email "billing@northstar.local" \
  --address "548 Market St, San Francisco, CA" \
  --tax-id "US-94-1234567" \
  --currency USD

# Add a client
billzero new-client \
  --name "Clara Vance" \
  --email "ap@acmerobotics.example" \
  --company "Acme Robotics Inc." \
  --currency USD

# Create an invoice using exact integer-cent math (supports fractional quantities)
billzero new-invoice \
  --client 1 \
  --item "Distributed Systems Architecture:20:180.00" \
  --item "SQLite WAL Performance Audit:2.5:180.00" \
  --tax 8.25 \
  --discount 100.00 \
  --notes "Net-30 payment terms."

# Generate a live Stripe Payment Link (or offline checkout preview URL if no key set)
billzero paylink INV-2026-0001

# Render a crisp US Letter PDF 1.4 file in ~2ms (with clickable payment URL)
billzero pdf INV-2026-0001 --out INV-2026-0001.pdf

# Mark paid, view KPIs, and export OWASP formula-neutralized CSV for your accountant
billzero mark-paid INV-2026-0001
billzero stats
billzero export-csv --out tax-year-ledger.csv
```

---

## Stripe Payment Links & Offline Simulator

BillZero supports two zero-lock-in payment modes:

1. **Offline Test-Mode Simulator (Default — Zero Cloud Required):**
   When `STRIPE_API_KEY` is unset, `billzero paylink <id>` (and the Web Studio **Pay Link** button) generates a deterministic HMAC-SHA256 signed local checkout URL:
   ```text
   http://127.0.0.1:8080/pay/sim_<24-hex-signature>
   ```
   Opening that link renders a clean client checkout preview page showing the itemized invoice, `$0.00 BillZero platform fee`, a PDF download button, and an interactive **Simulate Client Payment (Mark Paid)** button so you can test the entire invoicing-to-settlement lifecycle 100% offline.

2. **Direct Stripe REST API Mode (Live Payments — $0 BillZero Markup):**
   Export your Stripe API key and BillZero automatically calls Stripe's official REST API (`POST /v1/prices` followed by `POST /v1/payment_links` using `application/x-www-form-urlencoded` and deterministic `Idempotency-Key: billzero-inv-<number>`):
   ```bash
   export STRIPE_API_KEY="your_stripe_api_key"
   billzero serve
   ```
   Funds settle directly to your Stripe account. BillZero never proxies traffic, stores card data, or charges a platform percentage.

---

## Native Pure-Go PDF 1.4 Engine

Most open-source invoicing tools bundle 300MB+ headless Chromium images, fragile `wkhtmltopdf` wrappers, or LaTeX toolchains. BillZero writes raw, spec-compliant **PDF 1.4 (`%PDF-1.4`)** bytes directly from pure Go (`internal/pdf/generator.go`):

- Exact byte-offset `xref` table and `startxref` verified byte-for-byte in automated unit tests
- US Letter (`612 x 792 pt`) minimalist typography using Type-1 `Helvetica` + `Courier` monospace
- Automatic multi-line text wrapping and multi-page pagination with repeated table headers and `Page X of Y` footers
- Clickable PDF URI Link Annotations (`/Subtype /Link /A << /S /URI ... >>`) embedded directly over the Online Payment box
- Renders single-page invoices in roughly **1 to 3 milliseconds** with zero external binaries

---

## Architecture

```text
billzero/
├── cmd/billzero/main.go             # Single-binary entry point
├── internal/
│   ├── cli/                         # CLI command parser & subcommands
│   ├── money/                       # Overflow-safe int64 cents & milli-unit arithmetic
│   ├── pdf/                         # Zero-dependency pure-Go PDF 1.4 generator
│   ├── plugins/                     # Strict schema validator & plugin registry
│   ├── store/                       # Pure-Go modernc.org/sqlite WAL store + OWASP CSV export
│   ├── stripe/                      # Stripe REST Payment Links + HMAC offline simulator
│   └── web/                         # REST API + embedded Light/Dark Web Studio (embed.FS)
├── plugins/                         # JSON Schema + 5 validated community plugins
├── scripts/validate-plugins.mjs     # Standalone Node.js plugin manifest validator
├── assets/                          # Minimalist vector banner & 15s animated workflow SVG
├── ci/ci.yml                        # Reference CI pipeline specification
├── Dockerfile                       # Multi-stage CGO_ENABLED=0 static container build
└── Makefile                         # Cross-compilation, test, and checksum targets
```

---

## Community Plugins

BillZero ships with 5 declarative, schema-validated offline plugins in `plugins/`:

| Plugin ID | Category | Purpose |
| :--- | :--- | :--- |
| `net30-late-fee-policy` | `pricing` | Applies Net-30 payment terms, 5-day grace window, and 1.5% monthly late-fee disclosure. |
| `eu-vat-reverse-charge` | `tax` | Detects cross-border EU B2B VAT Tax IDs, sets 0% tax, and appends Article 196 Directive 2006/112/EC footnote. |
| `recurring-retainer-template` | `template` | 1-click monthly engineering retainer line-item preset with Net-15 due dates. |
| `stripe-checkout-branding` | `checkout` | Minimalist receipt footer and transparent `$0.00` platform fee display on checkout pages. |
| `tax-year-csv-exporter` | `export` | Fiscal-year CSV accounting column definitions with OWASP formula neutralization. |

Validate all plugin manifests using either the native binary or the standalone Node validator:

```bash
billzero validate-plugins --dir ./plugins
node scripts/validate-plugins.mjs
```

---

## Security & Accounting Guarantees

- **Zero Floating-Point Money:** Every unit price, line total, subtotal, discount, tax rate (basis points), and grand total is stored and computed in exact `int64` cents (`math/big` half-up rounding for multiplication/tax). Quantities use `int64` milli-units (`2.5` hours = `2500`).
- **OWASP CSV Formula Injection Defense:** All exported CSV text fields starting with `=`, `+`, `-`, `@`, `\t`, or `\r` are neutralized with a leading single quote so spreadsheet applications cannot execute injected formulas.
- **SQLite WAL Durability:** Enforces `PRAGMA journal_mode=WAL`, `PRAGMA foreign_keys=ON`, and atomic transactions across invoice numbering (`next_seq`) and line items.
- **Hardened Embedded HTTP Server:** Sets strict `Content-Security-Policy`, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and `http.MaxBytesReader` payload limits.

---

## Building from Source

Requires Go 1.24+ (zero C compiler required):

```bash
# Run full test suite (money math, PDF 1.4 xref integrity, SQLite WAL, Stripe API mock, Web API, CLI)
CGO_ENABLED=0 go test -v -count=1 ./...

# Build static single binary
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o billzero ./cmd/billzero

# Or build Windows, Linux, and macOS binaries + SHA256SUMS
make release-binaries
```

---

## Contributing & License

Contributions, bug reports, and new declarative plugins are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for guidelines.

Released under the [MIT License](LICENSE).
