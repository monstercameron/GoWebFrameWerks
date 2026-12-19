package money

import "testing"

func TestMulDivRounding(t *testing.T) {
	tests := []struct {
		name     string
		a        Amount
		num, den int64
		want     Amount
	}{
		{"half rounds up", 5, 1, 2, 3},
		{"below half rounds down", 1, 1, 3, 0},
		{"negative half rounds away from zero", -5, 1, 2, -3},
		{"exact", 1000, 1, 10, 100},
		{"zero denominator is zero", 10, 1, 0, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.a.MulDiv(tc.num, tc.den); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTaxInclusiveAndExclusive(t *testing.T) {
	tests := []struct {
		name         string
		amount       Amount
		rate         BasisPoints
		wantNet, tax Amount
		inclusive    bool
	}{
		{"exclusive 10 percent", 1000, 1000, 1000, 100, false},
		{"exclusive rounds half up", 1005, 1000, 1005, 101, false},
		{"inclusive 10 percent", 1100, 1000, 1000, 100, true},
		{"inclusive awkward", 999, 2000, 833, 166, true},
		{"inclusive zero rate", 999, 0, 999, 0, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var net, tax Amount
			if tc.inclusive {
				net, tax = TaxInGross(tc.amount, tc.rate)
				if net+tax != tc.amount {
					t.Fatalf("net+tax = %v, want %v", net+tax, tc.amount)
				}
			} else {
				net, tax = tc.amount, TaxOnNet(tc.amount, tc.rate)
			}
			if net != tc.wantNet || tax != tc.tax {
				t.Errorf("got net %v tax %v, want net %v tax %v", net, tax, tc.wantNet, tc.tax)
			}
		})
	}
}

func TestAllocateSumsExactly(t *testing.T) {
	tests := []struct {
		name    string
		total   Amount
		weights []int64
	}{
		{"thirds of 100", 100, []int64{1, 1, 1}},
		{"awkward weights", 9999, []int64{1250, 777, 3, 4500}},
		{"one cent", 1, []int64{5, 5, 5}},
		{"negative total", -101, []int64{2, 3}},
		{"zero weights split evenly", 10, []int64{0, 0, 0}},
		{"single", 777, []int64{9}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			parts := Allocate(tc.total, tc.weights)
			if got := Sum(parts); got != tc.total {
				t.Errorf("sum got %v, want %v (parts %v)", got, tc.total, parts)
			}
		})
	}
	if got := Allocate(100, []int64{1, 1, 1}); got[0] != 34 || got[1] != 33 || got[2] != 33 {
		t.Errorf("ties go to the lower index: got %v, want [34 33 33]", got)
	}
}

func TestSplitEvenAwkwardAmounts(t *testing.T) {
	for _, total := range []Amount{1, 7, 100, 9999, 12345, -7} {
		for n := 1; n <= 9; n++ {
			parts := SplitEven(total, n)
			if len(parts) != n || Sum(parts) != total {
				t.Fatalf("SplitEven(%v,%d) = %v", total, n, parts)
			}
			lo, hi := parts[0], parts[0]
			for _, p := range parts {
				lo, hi = min(lo, p), max(hi, p)
			}
			if hi-lo > 1 {
				t.Errorf("SplitEven(%v,%d) spread %v, want <= 1", total, n, hi-lo)
			}
		}
	}
}

func TestCurrencyMajor(t *testing.T) {
	if got := CurrencyByCode("EUR").Major(12345); got != 123.45 {
		t.Errorf("got %v, want 123.45", got)
	}
	if got := CurrencyByCode("nope").Code; got != "USD" {
		t.Errorf("fallback got %v, want USD", got)
	}
}

func TestParse(t *testing.T) {
	usd := Currency{"USD", 2}
	tests := []struct {
		in   string
		want Amount
		ok   bool
	}{
		{"12", 1200, true},
		{"12.5", 1250, true},
		{"12,50", 1250, true},
		{"0.05", 5, true},
		{".5", 50, true},
		{"12.345", 0, false},
		{"", 0, false},
		{"-3", 0, false},
		{"1.2.3", 0, false},
		{"abc", 0, false},
		{"9999999999", 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			got, ok := usd.Parse(tc.in)
			if got != tc.want || ok != tc.ok {
				t.Errorf("got %v, %v, want %v, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}
