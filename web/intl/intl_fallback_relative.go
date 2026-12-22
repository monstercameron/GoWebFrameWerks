package intl

import (
	"bytes"
	"strconv"
	"strings"
)

func relativeUnitES(unit RelativeTimeUnit, plural bool) string {
	switch unit {
	case UnitSecond:
		if plural {
			return "segundos"
		}
		return "segundo"
	case UnitMinute:
		if plural {
			return "minutos"
		}
		return "minuto"
	case UnitHour:
		if plural {
			return "horas"
		}
		return "hora"
	case UnitDay:
		if plural {
			return "días"
		}
		return "día"
	case UnitWeek:
		if plural {
			return "semanas"
		}
		return "semana"
	case UnitMonth:
		if plural {
			return "meses"
		}
		return "mes"
	case UnitQuarter:
		if plural {
			return "trimestres"
		}
		return "trimestre"
	case UnitYear:
		if plural {
			return "años"
		}
		return "año"
	default:
		return string(unit)
	}
}

func relativeUnitFR(unit RelativeTimeUnit, plural bool) string {
	switch unit {
	case UnitSecond:
		if plural {
			return "secondes"
		}
		return "seconde"
	case UnitMinute:
		if plural {
			return "minutes"
		}
		return "minute"
	case UnitHour:
		if plural {
			return "heures"
		}
		return "heure"
	case UnitDay:
		if plural {
			return "jours"
		}
		return "jour"
	case UnitWeek:
		if plural {
			return "semaines"
		}
		return "semaine"
	case UnitMonth:
		return "mois"
	case UnitQuarter:
		if plural {
			return "trimestres"
		}
		return "trimestre"
	case UnitYear:
		if plural {
			return "ans"
		}
		return "an"
	default:
		return string(unit)
	}
}

func relativeUnitDE(unit RelativeTimeUnit, plural bool) string {
	switch unit {
	case UnitSecond:
		if plural {
			return "Sekunden"
		}
		return "Sekunde"
	case UnitMinute:
		if plural {
			return "Minuten"
		}
		return "Minute"
	case UnitHour:
		if plural {
			return "Stunden"
		}
		return "Stunde"
	case UnitDay:
		if plural {
			return "Tagen"
		}
		return "Tag"
	case UnitWeek:
		if plural {
			return "Wochen"
		}
		return "Woche"
	case UnitMonth:
		if plural {
			return "Monaten"
		}
		return "Monat"
	case UnitQuarter:
		if plural {
			return "Quartalen"
		}
		return "Quartal"
	case UnitYear:
		if plural {
			return "Jahren"
		}
		return "Jahr"
	default:
		return string(unit)
	}
}

func relativeUnitPT(unit RelativeTimeUnit, plural bool) string {
	switch unit {
	case UnitSecond:
		if plural {
			return "segundos"
		}
		return "segundo"
	case UnitMinute:
		if plural {
			return "minutos"
		}
		return "minuto"
	case UnitHour:
		if plural {
			return "horas"
		}
		return "hora"
	case UnitDay:
		if plural {
			return "dias"
		}
		return "dia"
	case UnitWeek:
		if plural {
			return "semanas"
		}
		return "semana"
	case UnitMonth:
		if plural {
			return "meses"
		}
		return "mês"
	case UnitQuarter:
		if plural {
			return "trimestres"
		}
		return "trimestre"
	case UnitYear:
		if plural {
			return "anos"
		}
		return "ano"
	default:
		return string(unit)
	}
}

func relativeUnitJA(unit RelativeTimeUnit) string {
	switch unit {
	case UnitSecond:
		return "秒"
	case UnitMinute:
		return "分"
	case UnitHour:
		return "時間"
	case UnitDay:
		return "日"
	case UnitWeek:
		return "週間"
	case UnitMonth:
		return "か月"
	case UnitQuarter:
		return "四半期"
	case UnitYear:
		return "年"
	default:
		return string(unit)
	}
}

func relativeUnitZH(unit RelativeTimeUnit) string {
	switch unit {
	case UnitSecond:
		return "秒"
	case UnitMinute:
		return "分钟"
	case UnitHour:
		return "小时"
	case UnitDay:
		return "天"
	case UnitWeek:
		return "周"
	case UnitMonth:
		return "个月"
	case UnitQuarter:
		return "个季度"
	case UnitYear:
		return "年"
	default:
		return string(unit)
	}
}

func relativeUnitKO(unit RelativeTimeUnit) string {
	switch unit {
	case UnitSecond:
		return "초"
	case UnitMinute:
		return "분"
	case UnitHour:
		return "시간"
	case UnitDay:
		return "일"
	case UnitWeek:
		return "주"
	case UnitMonth:
		return "개월"
	case UnitQuarter:
		return "분기"
	case UnitYear:
		return "년"
	default:
		return string(unit)
	}
}

func relativeUnitAR(unit RelativeTimeUnit, cat PluralCategory) string {
	var sing, dual, few string
	switch unit {
	case UnitSecond:
		sing, dual, few = "ثانية", "ثانيتين", "ثوانٍ"
	case UnitMinute:
		sing, dual, few = "دقيقة", "دقيقتين", "دقائق"
	case UnitHour:
		sing, dual, few = "ساعة", "ساعتين", "ساعات"
	case UnitDay:
		sing, dual, few = "يوم", "يومين", "أيام"
	case UnitWeek:
		sing, dual, few = "أسبوع", "أسبوعين", "أسابيع"
	case UnitMonth:
		sing, dual, few = "شهر", "شهرين", "أشهر"
	case UnitQuarter:
		sing, dual, few = "ربع سنة", "ربعي سنة", "أرباع سنة"
	case UnitYear:
		sing, dual, few = "سنة", "سنتين", "سنوات"
	default:
		return string(unit)
	}
	switch cat {
	case PluralTwo:
		return dual
	case PluralZero, PluralFew:
		return few
	default:
		return sing
	}
}

// roundHalfExpand rounds non-negative v to frac fraction digits the way V8's
// Intl.NumberFormat does: it rounds the shortest decimal that reads back as v
// (1.005, not the binary 1.00499...), with ties away from zero. strconv alone
// rounds the binary value with ties to even, so 1.005 and 0.125 would print
// 1 and 0.12 where the browser prints 1.01 and 0.13.
func roundHalfExpand(v float64, frac int) (intPart, fracPart string) {
	digits := []byte(strconv.FormatFloat(v, 'f', -1, 64))
	dot := bytes.IndexByte(digits, '.')
	if dot < 0 {
		dot = len(digits)
		digits = append(digits, '.')
	}
	for len(digits) < dot+2+frac {
		digits = append(digits, '0')
	}
	keep := dot + 1 + frac
	up := digits[keep] >= '5'
	digits = digits[:keep]
	if frac == 0 {
		digits = digits[:dot]
	}
	if up {
		i := len(digits) - 1
		for ; i >= 0; i-- {
			if digits[i] == '.' {
				continue
			}
			if digits[i] < '9' {
				digits[i]++
				break
			}
			digits[i] = '0'
		}
		if i < 0 {
			digits = append([]byte{'1'}, digits...)
		}
	}
	whole, part, _ := strings.Cut(string(digits), ".")
	return whole, part
}

// currencyDigits is the ISO 4217 minor unit Intl.NumberFormat uses for code:
// two digits except for the currencies listed here.
func currencyDigits(code string) int {
	switch strings.ToUpper(code) {
	case "BIF", "CLP", "DJF", "GNF", "ISK", "JPY", "KMF", "KRW", "PYG", "RWF", "UGX", "UYI", "VND", "VUV", "XAF", "XOF", "XPF":
		return 0
	case "BHD", "IQD", "JOD", "KWD", "LYD", "OMR", "TND":
		return 3
	}
	return 2
}

// fractionDigits resolves the fraction digit range the way Intl.NumberFormat
// does: a zero option takes the style's default (decimal 0 to 3, percent 0,
// currency 2), and a default minimum never exceeds an explicit maximum.
func fractionDigits(opts NumberOptions) (minFrac, maxFrac int) {
	defMin, defMax := 0, 3
	switch {
	case opts.Style == "percent":
		defMax = 0
	case opts.Style == "currency" && opts.Currency != "":
		d := currencyDigits(opts.Currency)
		defMin, defMax = d, d
	}
	minFrac, maxFrac = opts.MinimumFractionDigits, opts.MaximumFractionDigits
	if maxFrac == 0 {
		maxFrac = max(defMax, minFrac)
	}
	if minFrac == 0 {
		minFrac = min(defMin, maxFrac)
	}
	if maxFrac < minFrac {
		maxFrac = minFrac
	}
	return minFrac, maxFrac
}
