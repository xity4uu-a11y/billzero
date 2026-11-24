package money

import "testing"

func TestParseCents(t *testing.T) {
	tests := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{"0", 0, false},
		{"100", 10000, false},
		{"125.5", 12550, false},
		{"125.50", 12550, false},
		{"$1,234.56", 123456, false},
		{".99", 99, false},
		{"-42.10", -4210, false},
		{"19.99", 1999, false},
		{"", 0, true},
		{"12.345", 0, true},
		{"abc", 0, true},
		{"1.2.3", 0, true},
	}

	for _, tc := range tests {
		got, err := ParseCents(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("ParseCents(%q) expected error, got %d", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParseCents(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseCents(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestParseQuantityMilli(t *testing.T) {
	tests := []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{"1", 1000, false},
		{"2.5", 2500, false},
		{"0.25", 250, false},
		{"12.125", 12125, false},
		{"0", 0, true},
		{"-1", 0, true},
		{"1.1234", 0, true},
	}
	for _, tc := range tests {
		got, err := ParseQuantityMilli(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("ParseQuantityMilli(%q) expected error, got %d", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParseQuantityMilli(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseQuantityMilli(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestIntegerCentArithmetic(t *testing.T) {
	// Classic float trap: 0.1 + 0.2 or 19.99 * 3 or 33.33% tax
	items := []LineInput{
		{QuantityMilli: 3000, UnitPriceCents: 1999},  // 5997
		{QuantityMilli: 1500, UnitPriceCents: 15000}, // 22500
		{QuantityMilli: 250, UnitPriceCents: 3333},   // 833.25 -> 833
	}
	totals := ComputeTotals(items, 825, 1000) // 8.25% tax, $10.00 discount

	if totals.SubtotalCents != 29330 {
		t.Fatalf("SubtotalCents = %d, want 29330", totals.SubtotalCents)
	}
	if totals.DiscountCents != 1000 {
		t.Fatalf("DiscountCents = %d, want 1000", totals.DiscountCents)
	}
	if totals.TaxableCents != 28330 {
		t.Fatalf("TaxableCents = %d, want 28330", totals.TaxableCents)
	}
	// 28330 * 825 / 10000 = 2337.225 -> 2337
	if totals.TaxCents != 2337 {
		t.Fatalf("TaxCents = %d, want 2337", totals.TaxCents)
	}
	if totals.TotalCents != 30667 {
		t.Fatalf("TotalCents = %d, want 30667", totals.TotalCents)
	}
}

func TestFormatting(t *testing.T) {
	if got := FormatCents(1250000, "USD"); got != "$12,500.00" {
		t.Fatalf("FormatCents USD = %q, want $12,500.00", got)
	}
	if got := FormatCents(9950, "EUR"); got != "EUR 99.50" {
		t.Fatalf("FormatCents EUR = %q, want EUR 99.50", got)
	}
	if got := FormatQuantityMilli(2500); got != "2.5" {
		t.Fatalf("FormatQuantityMilli = %q, want 2.5", got)
	}
	if got := FormatQuantityMilli(3000); got != "3" {
		t.Fatalf("FormatQuantityMilli = %q, want 3", got)
	}
	if got := FormatBps(825); got != "8.25%" {
		t.Fatalf("FormatBps = %q, want 8.25%%", got)
	}
	if got := FormatBps(2000); got != "20%" {
		t.Fatalf("FormatBps = %q, want 20%%", got)
	}
}
