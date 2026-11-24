package money

import (
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// LineInput represents a line item quantity (in thousandths) and unit price (in integer cents).
type LineInput struct {
	QuantityMilli  int64
	UnitPriceCents int64
}

// Totals holds exact integer-cent invoice monetary totals.
type Totals struct {
	SubtotalCents int64
	DiscountCents int64
	TaxableCents  int64
	TaxCents      int64
	TotalCents    int64
}

// NormalizeCurrency standardizes a 3-letter ISO currency code.
func NormalizeCurrency(code string) string {
	c := strings.ToUpper(strings.TrimSpace(code))
	if len(c) != 3 {
		return "USD"
	}
	for i := 0; i < 3; i++ {
		if c[i] < 'A' || c[i] > 'Z' {
			return "USD"
		}
	}
	return c
}

// ParseCents parses a decimal monetary string (e.g. "125.50", "$1,200.00", "40") into exact integer cents.
// Zero floating-point operations are used.
func ParseCents(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, errors.New("amount cannot be empty")
	}
	s = strings.ReplaceAll(s, ",", "")
	s = strings.TrimPrefix(s, "$")
	s = strings.TrimSpace(s)

	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = strings.TrimPrefix(s, "-")
	} else if strings.HasPrefix(s, "+") {
		s = strings.TrimPrefix(s, "+")
	}
	if s == "" {
		return 0, fmt.Errorf("invalid amount %q", raw)
	}

	parts := strings.Split(s, ".")
	if len(parts) > 2 {
		return 0, fmt.Errorf("invalid decimal amount %q", raw)
	}

	wholeStr := parts[0]
	if wholeStr == "" {
		wholeStr = "0"
	}
	for i := 0; i < len(wholeStr); i++ {
		if wholeStr[i] < '0' || wholeStr[i] > '9' {
			return 0, fmt.Errorf("invalid amount %q", raw)
		}
	}
	whole, err := strconv.ParseInt(wholeStr, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("amount out of range %q: %w", raw, err)
	}

	fracCents := int64(0)
	if len(parts) == 2 {
		fracStr := parts[1]
		for i := 0; i < len(fracStr); i++ {
			if fracStr[i] < '0' || fracStr[i] > '9' {
				return 0, fmt.Errorf("invalid fractional amount %q", raw)
			}
		}
		switch len(fracStr) {
		case 0:
			fracCents = 0
		case 1:
			v, err := strconv.ParseInt(fracStr, 10, 64)
			if err != nil {
				return 0, err
			}
			fracCents = v * 10
		case 2:
			v, err := strconv.ParseInt(fracStr, 10, 64)
			if err != nil {
				return 0, err
			}
			fracCents = v
		default:
			return 0, fmt.Errorf("amount %q has more than 2 decimal places", raw)
		}
	}

	total := whole*100 + fracCents
	if neg {
		total = -total
	}
	return total, nil
}

// ParseQuantityMilli parses a quantity string (up to 3 decimal places, e.g. "2.5", "0.25", "10")
// into exact integer thousandths (milli-units).
func ParseQuantityMilli(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, errors.New("quantity cannot be empty")
	}
	s = strings.ReplaceAll(s, ",", "")
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("quantity must be positive: %q", raw)
	}
	s = strings.TrimPrefix(s, "+")

	parts := strings.Split(s, ".")
	if len(parts) > 2 {
		return 0, fmt.Errorf("invalid quantity %q", raw)
	}

	wholeStr := parts[0]
	if wholeStr == "" {
		wholeStr = "0"
	}
	for i := 0; i < len(wholeStr); i++ {
		if wholeStr[i] < '0' || wholeStr[i] > '9' {
			return 0, fmt.Errorf("invalid quantity %q", raw)
		}
	}
	whole, err := strconv.ParseInt(wholeStr, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("quantity out of range %q: %w", raw, err)
	}

	fracMilli := int64(0)
	if len(parts) == 2 {
		fracStr := parts[1]
		for i := 0; i < len(fracStr); i++ {
			if fracStr[i] < '0' || fracStr[i] > '9' {
				return 0, fmt.Errorf("invalid fractional quantity %q", raw)
			}
		}
		if len(fracStr) > 3 {
			return 0, fmt.Errorf("quantity %q supports at most 3 decimal places", raw)
		}
		padded := fracStr + strings.Repeat("0", 3-len(fracStr))
		v, err := strconv.ParseInt(padded, 10, 64)
		if err != nil {
			return 0, err
		}
		fracMilli = v
	}

	total := whole*1000 + fracMilli
	if total <= 0 {
		return 0, fmt.Errorf("quantity must be greater than zero: %q", raw)
	}
	return total, nil
}

// ParsePercentToBps parses a percentage string (e.g. "8.25", "10", "0") into integer basis points (100 bps = 1%).
func ParsePercentToBps(raw string) (int64, error) {
	s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), "%"))
	if s == "" {
		return 0, nil
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("tax rate cannot be negative: %q", raw)
	}
	cents, err := ParseCents(s)
	if err != nil {
		return 0, fmt.Errorf("invalid tax percentage %q: %w", raw, err)
	}
	if cents > 10000 {
		return 0, fmt.Errorf("tax percentage %q exceeds 100%%", raw)
	}
	return cents, nil
}

// CalculateLineTotalCents computes exact half-up rounded cents for (quantityMilli * unitPriceCents) / 1000.
func CalculateLineTotalCents(quantityMilli, unitPriceCents int64) int64 {
	num := new(big.Int).Mul(big.NewInt(quantityMilli), big.NewInt(unitPriceCents))
	sign := num.Sign()
	if sign == 0 {
		return 0
	}
	absNum := new(big.Int).Abs(num)
	absNum.Add(absNum, big.NewInt(500))
	absNum.Quo(absNum, big.NewInt(1000))
	res := absNum.Int64()
	if sign < 0 {
		return -res
	}
	return res
}

// CalculateTaxCents computes exact half-up rounded tax cents for (taxableCents * taxBps) / 10000.
func CalculateTaxCents(taxableCents, taxBps int64) int64 {
	if taxableCents <= 0 || taxBps <= 0 {
		return 0
	}
	num := new(big.Int).Mul(big.NewInt(taxableCents), big.NewInt(taxBps))
	num.Add(num, big.NewInt(5000))
	num.Quo(num, big.NewInt(10000))
	return num.Int64()
}

// ComputeTotals aggregates line totals, clamps discount to subtotal, applies tax to taxable subtotal,
// and returns exact integer-cent invoice totals.
func ComputeTotals(items []LineInput, taxBps int64, discountCents int64) Totals {
	var subtotal int64
	for _, it := range items {
		subtotal += CalculateLineTotalCents(it.QuantityMilli, it.UnitPriceCents)
	}
	if discountCents < 0 {
		discountCents = 0
	}
	if discountCents > subtotal {
		discountCents = subtotal
	}
	taxable := subtotal - discountCents
	tax := CalculateTaxCents(taxable, taxBps)
	return Totals{
		SubtotalCents: subtotal,
		DiscountCents: discountCents,
		TaxableCents:  taxable,
		TaxCents:      tax,
		TotalCents:    taxable + tax,
	}
}

// FormatCents formats integer cents with currency prefix and thousands separators.
// Uses ASCII-safe prefixes so output renders cleanly across terminals, CSVs, and Type-1 PDF fonts.
func FormatCents(cents int64, currency string) string {
	cur := NormalizeCurrency(currency)
	neg := cents < 0
	abs := cents
	if neg {
		abs = -abs
	}
	dollars := abs / 100
	rem := abs % 100
	formatted := addThousands(dollars) + fmt.Sprintf(".%02d", rem)

	prefix := cur + " "
	switch cur {
	case "USD":
		prefix = "$"
	case "CAD":
		prefix = "CA$"
	case "AUD":
		prefix = "A$"
	}
	if neg {
		return "-" + prefix + formatted
	}
	return prefix + formatted
}

// FormatCentsPlain formats integer cents as a plain decimal string (e.g. "1250.00").
func FormatCentsPlain(cents int64) string {
	neg := cents < 0
	abs := cents
	if neg {
		abs = -abs
	}
	s := fmt.Sprintf("%d.%02d", abs/100, abs%100)
	if neg {
		return "-" + s
	}
	return s
}

// FormatQuantityMilli formats milli-units without unnecessary trailing zeros (e.g. 2500 -> "2.5", 1000 -> "1").
func FormatQuantityMilli(milli int64) string {
	whole := milli / 1000
	rem := milli % 1000
	if rem < 0 {
		rem = -rem
	}
	if rem == 0 {
		return strconv.FormatInt(whole, 10)
	}
	frac := fmt.Sprintf("%03d", rem)
	frac = strings.TrimRight(frac, "0")
	return fmt.Sprintf("%d.%s", whole, frac)
}

// FormatBps formats basis points as a clean percentage string (e.g. 825 -> "8.25%", 2000 -> "20%").
func FormatBps(bps int64) string {
	whole := bps / 100
	rem := bps % 100
	if rem == 0 {
		return fmt.Sprintf("%d%%", whole)
	}
	frac := fmt.Sprintf("%02d", rem)
	frac = strings.TrimRight(frac, "0")
	return fmt.Sprintf("%d.%s%%", whole, frac)
}

func addThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	lead := len(s) % 3
	if lead > 0 {
		b.WriteString(s[:lead])
		b.WriteByte(',')
	}
	for i := lead; i < len(s); i += 3 {
		if i > lead {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}
