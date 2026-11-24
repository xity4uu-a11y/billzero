package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	idPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{2,63}$`)
	versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

	validCategories = map[string]bool{
		"pricing":  true,
		"tax":      true,
		"template": true,
		"checkout": true,
		"export":   true,
	}

	validPermissions = map[string]bool{
		"invoice:read":      true,
		"invoice:transform": true,
		"tax:override":      true,
		"checkout:brand":    true,
		"export:csv":        true,
	}

	validEvents = map[string]bool{
		"invoice.before_create":   true,
		"invoice.overdue_check":   true,
		"invoice.template_apply":  true,
		"checkout.render":         true,
		"export.csv_columns":      true,
	}
)

// Hook declares a single sandboxed plugin rule.
type Hook struct {
	Event      string         `json:"event"`
	Action     string         `json:"action"`
	Condition  string         `json:"condition,omitempty"`
	Parameters map[string]any `json:"parameters,omitempty"`
}

// Plugin represents a validated BillZero community plugin manifest.
type Plugin struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	Version          string         `json:"version"`
	Category         string         `json:"category"`
	Author           string         `json:"author"`
	Description      string         `json:"description"`
	EnabledByDefault bool           `json:"enabled_by_default"`
	Permissions      []string       `json:"permissions"`
	Config           map[string]any `json:"config"`
	Hooks            []Hook         `json:"hooks"`
	SourceFile       string         `json:"source_file,omitempty"`
}

// ValidationResult reports validation status for a single manifest file.
type ValidationResult struct {
	File     string   `json:"file"`
	PluginID string   `json:"plugin_id"`
	Valid    bool     `json:"valid"`
	Errors   []string `json:"errors,omitempty"`
}

// TemplateLine describes a pre-populated invoice line item from a template plugin.
type TemplateLine struct {
	Description    string `json:"description"`
	QuantityMilli  int64  `json:"quantity_milli"`
	UnitPriceCents int64  `json:"unit_price_cents"`
}

// Registry stores loaded plugins.
type Registry struct {
	plugins []Plugin
}

// NewRegistry wraps a slice of validated plugins.
func NewRegistry(list []Plugin) *Registry {
	cp := make([]Plugin, len(list))
	copy(cp, list)
	sort.Slice(cp, func(i, j int) bool { return cp[i].ID < cp[j].ID })
	return &Registry{plugins: cp}
}

// List returns all loaded plugins in deterministic ID order.
func (r *Registry) List() []Plugin {
	if r == nil {
		return nil
	}
	out := make([]Plugin, len(r.plugins))
	copy(out, r.plugins)
	return out
}

// Get retrieves a plugin by ID.
func (r *Registry) Get(id string) (Plugin, bool) {
	if r == nil {
		return Plugin{}, false
	}
	for _, p := range r.plugins {
		if p.ID == id {
			return p, true
		}
	}
	return Plugin{}, false
}

// LoadOrDefault loads all plugins from dir if it exists and contains JSON manifests,
// falling back to built-in default community plugins when running as a standalone binary outside the repo.
func LoadOrDefault(dir string) (*Registry, error) {
	if dir != "" {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			list, results, err := LoadAndValidateDir(dir)
			if err != nil {
				return nil, err
			}
			for _, res := range results {
				if !res.Valid {
					return nil, fmt.Errorf("plugin %s invalid: %s", res.File, strings.Join(res.Errors, "; "))
				}
			}
			if len(list) > 0 {
				return NewRegistry(list), nil
			}
		}
	}
	return NewRegistry(BuiltinDefaults()), nil
}

// LoadAndValidateDir scans dir for *.json manifests (excluding schema.json) and validates each strictly.
func LoadAndValidateDir(dir string) ([]Plugin, []ValidationResult, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("read plugins dir %q: %w", dir, err)
	}

	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(strings.ToLower(name), ".json") || strings.EqualFold(name, "schema.json") {
			continue
		}
		files = append(files, name)
	}
	sort.Strings(files)

	if len(files) == 0 {
		return nil, nil, fmt.Errorf("no plugin manifests found in %q", dir)
	}

	seenIDs := make(map[string]string)
	loaded := make([]Plugin, 0, len(files))
	results := make([]ValidationResult, 0, len(files))

	for _, name := range files {
		full := filepath.Join(dir, name)
		raw, readErr := os.ReadFile(full)
		if readErr != nil {
			results = append(results, ValidationResult{
				File:   name,
				Valid:  false,
				Errors: []string{readErr.Error()},
			})
			continue
		}

		p, errs := ParseAndValidate(raw)
		if p.ID != "" {
			if prev, dup := seenIDs[p.ID]; dup {
				errs = append(errs, fmt.Sprintf("duplicate plugin id %q (already defined in %s)", p.ID, prev))
			} else {
				seenIDs[p.ID] = name
			}
		}
		p.SourceFile = name
		res := ValidationResult{
			File:     name,
			PluginID: p.ID,
			Valid:    len(errs) == 0,
			Errors:   errs,
		}
		results = append(results, res)
		if res.Valid {
			loaded = append(loaded, p)
		}
	}

	return loaded, results, nil
}

// ParseAndValidate decodes raw JSON strictly (disallowing unknown fields) and checks all schema rules.
func ParseAndValidate(raw []byte) (Plugin, []string) {
	var p Plugin
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return Plugin{}, []string{fmt.Sprintf("invalid JSON or disallowed field: %v", err)}
	}
	errs := ValidatePlugin(p)
	return p, errs
}

// ValidatePlugin enforces all rules defined in plugins/schema.json.
func ValidatePlugin(p Plugin) []string {
	var errs []string

	if !idPattern.MatchString(p.ID) {
		errs = append(errs, fmt.Sprintf("id %q must match ^[a-z0-9][a-z0-9-]{2,63}$", p.ID))
	}
	if len(strings.TrimSpace(p.Name)) < 3 || len(p.Name) > 80 {
		errs = append(errs, "name must be 3..80 characters")
	}
	if !versionPattern.MatchString(p.Version) {
		errs = append(errs, fmt.Sprintf("version %q must be valid semver X.Y.Z", p.Version))
	}
	if !validCategories[p.Category] {
		errs = append(errs, fmt.Sprintf("unsupported category %q", p.Category))
	}
	if len(strings.TrimSpace(p.Author)) < 2 || len(p.Author) > 80 {
		errs = append(errs, "author must be 2..80 characters")
	}
	if len(strings.TrimSpace(p.Description)) < 10 || len(p.Description) > 280 {
		errs = append(errs, "description must be 10..280 characters")
	}
	if len(p.Permissions) == 0 {
		errs = append(errs, "permissions must contain at least one capability")
	} else {
		seenPerm := make(map[string]bool)
		for _, perm := range p.Permissions {
			if !validPermissions[perm] {
				errs = append(errs, fmt.Sprintf("unsupported permission %q", perm))
			}
			if seenPerm[perm] {
				errs = append(errs, fmt.Sprintf("duplicate permission %q", perm))
			}
			seenPerm[perm] = true
		}
	}
	if len(p.Config) == 0 {
		errs = append(errs, "config must contain at least one setting")
	}
	if len(p.Hooks) == 0 {
		errs = append(errs, "hooks must contain at least one rule")
	}
	for i, h := range p.Hooks {
		if !validEvents[h.Event] {
			errs = append(errs, fmt.Sprintf("hooks[%d].event %q is unsupported", i, h.Event))
		}
		if len(strings.TrimSpace(h.Action)) < 3 || len(h.Action) > 80 {
			errs = append(errs, fmt.Sprintf("hooks[%d].action must be 3..80 characters", i))
		}
	}
	return errs
}

// ShouldApplyEUVATReverseCharge checks if the eu-vat-reverse-charge plugin triggers for given Tax IDs.
func (r *Registry) ShouldApplyEUVATReverseCharge(senderTaxID, clientTaxID string) (bool, string) {
	p, ok := r.Get("eu-vat-reverse-charge")
	if !ok {
		return false, ""
	}
	clientVAT := strings.ToUpper(strings.TrimSpace(clientTaxID))
	if len(clientVAT) < 4 {
		return false, ""
	}
	clientPrefix := clientVAT[:2]
	senderVAT := strings.ToUpper(strings.TrimSpace(senderTaxID))
	senderPrefix := ""
	if len(senderVAT) >= 2 {
		senderPrefix = senderVAT[:2]
	}

	prefixes, _ := p.Config["eu_vat_prefixes"].([]any)
	isEU := false
	for _, raw := range prefixes {
		if s, ok := raw.(string); ok && strings.EqualFold(s, clientPrefix) {
			isEU = true
			break
		}
	}
	if !isEU || clientPrefix == senderPrefix {
		return false, ""
	}
	note, _ := p.Config["legal_footnote"].(string)
	if note == "" {
		note = "Reverse charge applies: VAT to be accounted for by the recipient under Article 196 of Council Directive 2006/112/EC."
	}
	return true, note
}

// CheckoutBranding returns branding footer and zero-fee notice toggle from stripe-checkout-branding plugin.
func (r *Registry) CheckoutBranding() (footer string, showZeroFee bool) {
	footer = "Direct settlement via BillZero. Zero recurring SaaS markups or invoicing middleman fees."
	showZeroFee = true
	p, ok := r.Get("stripe-checkout-branding")
	if !ok {
		return footer, showZeroFee
	}
	if f, ok := p.Config["receipt_footer"].(string); ok && strings.TrimSpace(f) != "" {
		footer = f
	}
	if b, ok := p.Config["show_zero_platform_fee_notice"].(bool); ok {
		showZeroFee = b
	}
	return footer, showZeroFee
}

// RetainerTemplate returns the preset due days, notes, and line items from recurring-retainer-template.
func (r *Registry) RetainerTemplate() (int, string, []TemplateLine, error) {
	p, ok := r.Get("recurring-retainer-template")
	if !ok {
		return 0, "", nil, errors.New("recurring-retainer-template plugin not loaded")
	}
	dueDays := 15
	if v, ok := p.Config["default_due_days"].(float64); ok && v > 0 {
		dueDays = int(v)
	}
	notes, _ := p.Config["default_notes"].(string)
	rawItems, _ := p.Config["template_items"].([]any)
	items := make([]TemplateLine, 0, len(rawItems))
	for _, ri := range rawItems {
		m, ok := ri.(map[string]any)
		if !ok {
			continue
		}
		desc, _ := m["description"].(string)
		qty, _ := m["quantity_milli"].(float64)
		price, _ := m["unit_price_cents"].(float64)
		if desc != "" && qty > 0 {
			items = append(items, TemplateLine{
				Description:    desc,
				QuantityMilli:  int64(qty),
				UnitPriceCents: int64(price),
			})
		}
	}
	return dueDays, notes, items, nil
}

// BuiltinDefaults returns the 5 standard community plugins for zero-config single-binary execution.
func BuiltinDefaults() []Plugin {
	return []Plugin{
		{
			ID:               "eu-vat-reverse-charge",
			Name:             "EU B2B VAT Reverse Charge",
			Version:          "1.0.0",
			Category:         "tax",
			Author:           "BillZero Community",
			Description:      "Sets tax to 0% and appends the mandatory EU Council Directive 2006/112/EC Article 196 reverse-charge notice when billing cross-border EU VAT-registered clients.",
			EnabledByDefault: true,
			Permissions:      []string{"invoice:read", "invoice:transform", "tax:override"},
			Config: map[string]any{
				"eu_vat_prefixes":  []any{"AT", "BE", "BG", "CY", "CZ", "DE", "DK", "EE", "EL", "ES", "FI", "FR", "HR", "HU", "IE", "IT", "LT", "LU", "LV", "MT", "NL", "PL", "PT", "RO", "SE", "SI", "SK"},
				"override_tax_bps": float64(0),
				"legal_footnote":   "Reverse charge applies: VAT to be accounted for by the recipient under Article 196 of Council Directive 2006/112/EC.",
			},
			Hooks: []Hook{{Event: "invoice.before_create", Action: "apply_eu_vat_reverse_charge"}},
		},
		{
			ID:               "net30-late-fee-policy",
			Name:             "Net-30 Late Fee Policy",
			Version:          "1.0.0",
			Category:         "pricing",
			Author:           "BillZero Community",
			Description:      "Applies standard Net-30 payment terms, a 5-day grace window, and a clear 1.5% monthly late fee disclosure footnote on new invoices.",
			EnabledByDefault: true,
			Permissions:      []string{"invoice:read", "invoice:transform"},
			Config: map[string]any{
				"payment_terms_days":   float64(30),
				"grace_period_days":    float64(5),
				"late_fee_bps_monthly": float64(150),
				"append_note":          "Payment is due within 30 days of issue date. Balances past the 5-day grace period accrue a 1.5% monthly late fee.",
			},
			Hooks: []Hook{{Event: "invoice.before_create", Action: "apply_due_terms_and_note"}},
		},
		{
			ID:               "recurring-retainer-template",
			Name:             "Recurring Retainer Template",
			Version:          "1.0.0",
			Category:         "template",
			Author:           "BillZero Community",
			Description:      "Pre-populates monthly advisory and engineering retainer invoices with Net-15 due terms and standardized line items.",
			EnabledByDefault: true,
			Permissions:      []string{"invoice:transform"},
			Config: map[string]any{
				"default_due_days": float64(15),
				"default_notes":    "Monthly engineering retainer billed in advance on Net-15 terms. Unused advisory hours do not roll over.",
				"template_items": []any{
					map[string]any{"description": "Monthly Engineering & Architecture Retainer", "quantity_milli": float64(1000), "unit_price_cents": float64(450000)},
					map[string]any{"description": "Priority On-Call & Incident Advisory Block (Hours)", "quantity_milli": float64(4000), "unit_price_cents": float64(17500)},
				},
			},
			Hooks: []Hook{{Event: "invoice.template_apply", Action: "populate_retainer_lines"}},
		},
		{
			ID:               "stripe-checkout-branding",
			Name:             "Stripe Checkout Minimal Branding",
			Version:          "1.0.0",
			Category:         "checkout",
			Author:           "BillZero Community",
			Description:      "Configures clean statement descriptors, neutral minimalist checkout copy, and a transparent $0 platform fee summary on local and Stripe checkout screens.",
			EnabledByDefault: true,
			Permissions:      []string{"invoice:read", "checkout:brand"},
			Config: map[string]any{
				"statement_descriptor_prefix":   "BILLZERO",
				"show_zero_platform_fee_notice": true,
				"receipt_footer":                "Direct settlement via BillZero. Zero recurring SaaS markups or invoicing middleman fees.",
				"accent_surface":                "#111113",
			},
			Hooks: []Hook{{Event: "checkout.render", Action: "apply_checkout_branding"}},
		},
		{
			ID:               "tax-year-csv-exporter",
			Name:             "Tax Year Accounting CSV Exporter",
			Version:          "1.0.0",
			Category:         "export",
			Author:           "BillZero Community",
			Description:      "Defines fiscal-year CSV column mappings and OWASP formula-neutralized cash-basis and accrual-basis ledger exports for tax filing.",
			EnabledByDefault: true,
			Permissions:      []string{"invoice:read", "export:csv"},
			Config: map[string]any{
				"accounting_basis":             "cash",
				"fiscal_year_start_month":      float64(1),
				"owasp_formula_neutralization": true,
			},
			Hooks: []Hook{{Event: "export.csv_columns", Action: "select_tax_year_columns"}},
		},
	}
}
