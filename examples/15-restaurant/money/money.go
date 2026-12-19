// Package money provides integer minor-unit money arithmetic with explicit,
// tested rounding rules. No function in this package uses floating point.
//
// Rounding rule: every division rounds half away from zero. Splits use the
// largest-remainder method so the parts always sum to the whole exactly.
package money

import (
	"cmp"
	"slices"
)

// Amount is a quantity of money in minor units (cents for USD and EUR).
type Amount int64

// BasisPoints is a rate in hundredths of a percent (1000 = 10%).
type BasisPoints int64

// Currency describes how an amount is shown.
type Currency struct {
	// Code is the ISO 4217 code.
	Code string
	// Digits is the number of minor-unit digits (2 for USD).
	Digits int
}

// Currencies lists the currencies the restaurant can be configured with.
var Currencies = []Currency{{"USD", 2}, {"EUR", 2}, {"GBP", 2}, {"AED", 2}}

// CurrencyByCode returns the configured currency, falling back to USD.
func CurrencyByCode(code string) Currency {
	for _, c := range Currencies {
		if c.Code == code {
			return c
		}
	}
	return Currencies[0]
}

// Major converts a to major units for display formatting only. Arithmetic must
// stay in Amount; this is the single place a float is produced.
func (c Currency) Major(a Amount) float64 {
	d := 1.0
	for i := 0; i < c.Digits; i++ {
		d *= 10
	}
	return float64(a) / d
}

// MulDiv returns a*num/den rounded half away from zero. den must be positive.
func (a Amount) MulDiv(num, den int64) Amount {
	if den <= 0 {
		return 0
	}
	n := int64(a) * num
	neg := n < 0
	if neg {
		n = -n
	}
	q := (n + den/2) / den
	if neg {
		q = -q
	}
	return Amount(q)
}

// Rate returns a * r rounded half away from zero.
func (a Amount) Rate(r BasisPoints) Amount { return a.MulDiv(int64(r), 10000) }

// TaxOnNet returns the tax charged on a tax-exclusive net amount.
func TaxOnNet(net Amount, r BasisPoints) Amount { return net.Rate(r) }

// TaxInGross returns the tax contained in a tax-inclusive gross amount, as
// gross minus the rounded net, so net+tax always equals gross.
func TaxInGross(gross Amount, r BasisPoints) (net, tax Amount) {
	net = gross.MulDiv(10000, 10000+int64(r))
	return net, gross - net
}

// Allocate splits total across weights proportionally using the
// largest-remainder method. Parts sum to total exactly. Ties go to the lower
// index. When every weight is zero the total is split evenly.
func Allocate(total Amount, weights []int64) []Amount {
	n := len(weights)
	out := make([]Amount, n)
	if n == 0 {
		return out
	}
	var sum int64
	for _, w := range weights {
		if w > 0 {
			sum += w
		}
	}
	if sum == 0 {
		return SplitEven(total, n)
	}
	sign := Amount(1)
	t := total
	if t < 0 {
		sign, t = -1, -t
	}
	type rem struct {
		i int
		r int64
	}
	rems := make([]rem, 0, n)
	var given Amount
	for i, w := range weights {
		if w < 0 {
			w = 0
		}
		num := int64(t) * w
		q := num / sum
		out[i] = Amount(q)
		given += Amount(q)
		rems = append(rems, rem{i, num % sum})
	}
	slices.SortStableFunc(rems, func(a, b rem) int { return cmp.Compare(b.r, a.r) })
	for k := 0; k < int(t-given); k++ {
		out[rems[k%n].i]++
	}
	for i := range out {
		out[i] *= sign
	}
	return out
}

// SplitEven divides total into n parts that differ by at most one minor unit;
// the first parts receive the extra units.
func SplitEven(total Amount, n int) []Amount {
	if n <= 0 {
		return nil
	}
	out := make([]Amount, n)
	base, extra := total/Amount(n), total%Amount(n)
	for i := range out {
		out[i] = base
		switch {
		case extra > 0 && i < int(extra):
			out[i]++
		case extra < 0 && i < int(-extra):
			out[i]--
		}
	}
	return out
}

// Sum adds amounts.
func Sum(parts []Amount) (s Amount) {
	for _, p := range parts {
		s += p
	}
	return s
}

// Parse reads a typed amount such as "12", "12.5" or "12,50" into minor units.
// It accepts either "." or "," as the decimal mark, rejects more fraction
// digits than the currency has, and never touches floating point.
func (c Currency) Parse(s string) (Amount, bool) {
	var whole, frac Amount
	digits, fracDigits, seenMark, any := 0, 0, false, false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch >= '0' && ch <= '9':
			any = true
			if seenMark {
				fracDigits++
				if fracDigits > c.Digits {
					return 0, false
				}
				frac = frac*10 + Amount(ch-'0')
			} else {
				digits++
				if digits > 9 {
					return 0, false
				}
				whole = whole*10 + Amount(ch-'0')
			}
		case (ch == '.' || ch == ',') && !seenMark:
			seenMark = true
		default:
			return 0, false
		}
	}
	if !any {
		return 0, false
	}
	for ; fracDigits < c.Digits; fracDigits++ {
		frac *= 10
	}
	scale := Amount(1)
	for i := 0; i < c.Digits; i++ {
		scale *= 10
	}
	return whole*scale + frac, true
}
