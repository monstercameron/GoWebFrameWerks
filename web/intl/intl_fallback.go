package intl

import (
	"bytes"
	"math"
	"strconv"
	"strings"
	"time"
)

// formatNumberFallback formats v according to locale and opts using a
// deterministic pure-Go fallback that does not depend on any JavaScript engine.
func formatNumberFallback(locale string, v float64, opts NumberOptions) string {
	if math.IsNaN(v) {
		return "NaN"
	}
	if math.IsInf(v, 1) {
		return "∞"
	}
	if math.IsInf(v, -1) {
		return "-∞"
	}

	val := v
	if opts.Style == "percent" {
		val *= 100
	}

	neg := val < 0
	if neg {
		val = -val
	}

	minFrac, maxFrac := fractionDigits(opts)
	intPart, fracPart := roundHalfExpand(val, maxFrac)
	// Intl.NumberFormat shows at most maxFrac digits and drops trailing zeros
	// down to minFrac; the server must print the same text or hydration
	// sees a different node.
	for len(fracPart) > minFrac && strings.HasSuffix(fracPart, "0") {
		fracPart = fracPart[:len(fracPart)-1]
	}

	groupSep, decSep := numberSeparators(locale)
	if !opts.DisableGrouping {
		intPart = insertGrouping(intPart, groupSep)
	}

	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	if opts.Style == "currency" && opts.Currency != "" {
		b.WriteString(currencyPrefix(opts.Currency))
	}
	b.WriteString(intPart)
	if fracPart != "" {
		b.WriteString(decSep)
		b.WriteString(fracPart)
	}
	if opts.Style == "percent" {
		b.WriteByte('%')
	}
	return b.String()
}

// formatDateTimeFallback formats t according to locale and opts using a
// deterministic locale-aware pure-Go fallback matching browser Intl.DateTimeFormat orders
// and localized month/weekday names.
func formatDateTimeFallback(locale string, t time.Time, opts DateTimeOptions) string {
	if opts.TimeZone != "" {
		if loc, err := time.LoadLocation(opts.TimeZone); err == nil {
			t = t.In(loc)
		}
	}

	lang := primaryLanguage(locale)
	dateStr := formatLocalizedDate(lang, regionSubtag(locale), t, opts.DateStyle)
	timeLayout := timeStyleLayout(lang, opts.TimeStyle, opts.HourCycle)

	switch {
	case dateStr != "" && timeLayout != "":
		sep := ", "
		if lang == "ja" || lang == "zh" || lang == "ko" {
			sep = " "
		}
		return dateStr + sep + t.Format(timeLayout)
	case dateStr != "":
		return dateStr
	case timeLayout != "":
		return t.Format(timeLayout)
	default:
		return t.Format("2006-01-02")
	}
}

// formatRelativeTimeFallback formats a relative time value and unit using a
// deterministic locale-aware pure-Go fallback. Unknown units are rendered as the
// raw unit string, which is the contract both platforms share.
func formatRelativeTimeFallback(locale string, value float64, unit RelativeTimeUnit) string {
	if unit == "" {
		unit = UnitSecond
	}
	absVal := math.Abs(value)
	numStr := strconv.FormatFloat(absVal, 'f', -1, 64)
	if value == 0 {
		numStr = "0"
	}
	future := value >= 0
	lang := primaryLanguage(locale)

	switch lang {
	case "es":
		u := relativeUnitES(unit, absVal != 1)
		if future {
			return "en " + numStr + " " + u
		}
		return "hace " + numStr + " " + u
	case "fr":
		u := relativeUnitFR(unit, pluralRuleFallback("fr", absVal) != PluralOne)
		if future {
			return "dans " + numStr + " " + u
		}
		return "il y a " + numStr + " " + u
	case "de":
		u := relativeUnitDE(unit, absVal != 1)
		if future {
			return "in " + numStr + " " + u
		}
		return "vor " + numStr + " " + u
	case "pt":
		u := relativeUnitPT(unit, absVal != 1)
		if future {
			return "em " + numStr + " " + u
		}
		return "há " + numStr + " " + u
	case "ja":
		u := relativeUnitJA(unit)
		if future {
			return numStr + u + "後"
		}
		return numStr + u + "前"
	case "zh":
		u := relativeUnitZH(unit)
		if future {
			return numStr + u + "后"
		}
		return numStr + u + "前"
	case "ko":
		u := relativeUnitKO(unit)
		if future {
			return numStr + u + " 후"
		}
		return numStr + u + " 전"
	case "ar":
		u := relativeUnitAR(unit, pluralRuleFallback("ar", absVal))
		if future {
			return "خلال " + numStr + " " + u
		}
		return "قبل " + numStr + " " + u
	default:
		unitStr := string(unit)
		if absVal != 1 {
			unitStr += "s"
		}
		if future {
			return "in " + numStr + " " + unitStr
		}
		return numStr + " " + unitStr + " ago"
	}
}

// pluralRuleFallback returns the CLDR plural category for n in the given locale.
func pluralRuleFallback(locale string, n float64) PluralCategory {
	lang := primaryLanguage(locale)
	absN := math.Abs(n)
	isInt := absN == math.Trunc(absN)
	i := int64(absN)

	switch lang {
	case "fr":
		if absN == 0 || absN == 1 {
			return PluralOne
		}
		return PluralOther
	case "ru", "uk":
		if !isInt {
			return PluralOther
		}
		mod10, mod100 := i%10, i%100
		if mod10 == 1 && mod100 != 11 {
			return PluralOne
		}
		if mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14) {
			return PluralFew
		}
		return PluralMany
	case "pl":
		if !isInt {
			return PluralOther
		}
		if i == 1 {
			return PluralOne
		}
		mod10, mod100 := i%10, i%100
		if mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14) {
			return PluralFew
		}
		return PluralMany
	case "ar":
		if absN == 0 {
			return PluralZero
		}
		if absN == 1 {
			return PluralOne
		}
		if absN == 2 {
			return PluralTwo
		}
		if isInt {
			mod100 := i % 100
			if mod100 >= 3 && mod100 <= 10 {
				return PluralFew
			}
			if mod100 >= 11 && mod100 <= 99 {
				return PluralMany
			}
		}
		return PluralOther
	case "ja", "zh", "ko", "vi", "th":
		return PluralOther
	default:
		if absN == 1 {
			return PluralOne
		}
		return PluralOther
	}
}

func numberSeparators(locale string) (group, dec string) {
	switch primaryLanguage(locale) {
	case "de", "es", "it", "nl", "pt":
		return ".", ","
	case "fr":
		return " ", ","
	default:
		return ",", "."
	}
}

func insertGrouping(s, sep string) string {
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	rem := len(s) % 3
	if rem == 0 {
		rem = 3
	}
	b.WriteString(s[:rem])
	for i := rem; i < len(s); i += 3 {
		b.WriteString(sep)
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func currencyPrefix(code string) string {
	switch code {
	case "USD":
		return "$"
	case "EUR":
		return "€"
	case "GBP":
		return "£"
	case "JPY":
		return "¥"
	default:
		return code + " "
	}
}

var (
	enMonthsFull  = [12]string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}
	enMonthsShort = [12]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	enDaysFull    = [7]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

	esMonthsFull  = [12]string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}
	esMonthsShort = [12]string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sept", "oct", "nov", "dic"}
	esDaysFull    = [7]string{"domingo", "lunes", "martes", "miércoles", "jueves", "viernes", "sábado"}

	frMonthsFull  = [12]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"}
	frMonthsShort = [12]string{"janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."}
	frDaysFull    = [7]string{"dimanche", "lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi"}

	deMonthsFull  = [12]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}
	deMonthsShort = [12]string{"Jan.", "Feb.", "März", "Apr.", "Mai", "Juni", "Juli", "Aug.", "Sept.", "Okt.", "Nov.", "Dez."}
	deDaysFull    = [7]string{"Sonntag", "Montag", "Dienstag", "Mittwoch", "Donnerstag", "Freitag", "Samstag"}

	ptMonthsFull  = [12]string{"janeiro", "fevereiro", "março", "abril", "maio", "junho", "julho", "agosto", "setembro", "outubro", "novembro", "dezembro"}
	ptMonthsShort = [12]string{"jan.", "fev.", "mar.", "abr.", "mai.", "jun.", "jul.", "ago.", "set.", "out.", "nov.", "dez."}
	ptDaysFull    = [7]string{"domingo", "segunda-feira", "terça-feira", "quarta-feira", "quinta-feira", "sexta-feira", "sábado"}

	jaDaysFull = [7]string{"日曜日", "月曜日", "火曜日", "水曜日", "木曜日", "金曜日", "土曜日"}
	zhDaysFull = [7]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}
	koDaysFull = [7]string{"일요일", "월요일", "화요일", "수요일", "목요일", "금요일", "토요일"}

	arMonthsFull = [12]string{"يناير", "فبراير", "مارس", "أبريل", "مايو", "يونيو", "يوليو", "أغسطس", "سبتمبر", "أكتوبر", "نوفمبر", "ديسمبر"}
	arDaysFull   = [7]string{"الأحد", "الاثنين", "الثلاثاء", "الأربعاء", "الخميس", "الجمعة", "السبت"}
)

func pad2(n int) string {
	if n >= 0 && n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

func isDMYEnglishRegion(region string) bool {
	switch region {
	case "gb", "au", "nz", "ie", "in", "za", "sg":
		return true
	default:
		return false
	}
}

func formatLocalizedDate(lang, region string, t time.Time, style string) string {
	if style == "" {
		return ""
	}
	y := t.Year()
	yStr := strconv.Itoa(y)
	yyStr := pad2(((y % 100) + 100) % 100)
	mIdx := int(t.Month()) - 1
	mStr := strconv.Itoa(mIdx + 1)
	mmStr := pad2(mIdx + 1)
	d := t.Day()
	dStr := strconv.Itoa(d)
	ddStr := pad2(d)
	wIdx := int(t.Weekday())

	switch lang {
	case "es":
		switch style {
		case "short":
			return dStr + "/" + mStr + "/" + yyStr
		case "medium":
			return dStr + " " + esMonthsShort[mIdx] + " " + yStr
		case "long":
			return dStr + " de " + esMonthsFull[mIdx] + " de " + yStr
		case "full":
			return esDaysFull[wIdx] + ", " + dStr + " de " + esMonthsFull[mIdx] + " de " + yStr
		}
	case "fr":
		switch style {
		case "short":
			return ddStr + "/" + mmStr + "/" + yStr
		case "medium":
			return dStr + " " + frMonthsShort[mIdx] + " " + yStr
		case "long":
			return dStr + " " + frMonthsFull[mIdx] + " " + yStr
		case "full":
			return frDaysFull[wIdx] + " " + dStr + " " + frMonthsFull[mIdx] + " " + yStr
		}
	case "de":
		switch style {
		case "short":
			return ddStr + "." + mmStr + "." + yyStr
		case "medium":
			return ddStr + "." + mmStr + "." + yStr
		case "long":
			return dStr + ". " + deMonthsFull[mIdx] + " " + yStr
		case "full":
			return deDaysFull[wIdx] + ", " + dStr + ". " + deMonthsFull[mIdx] + " " + yStr
		}
	case "pt":
		switch style {
		case "short":
			return ddStr + "/" + mmStr + "/" + yStr
		case "medium":
			return dStr + " de " + ptMonthsShort[mIdx] + " de " + yStr
		case "long":
			return dStr + " de " + ptMonthsFull[mIdx] + " de " + yStr
		case "full":
			return ptDaysFull[wIdx] + ", " + dStr + " de " + ptMonthsFull[mIdx] + " de " + yStr
		}
	case "ja":
		switch style {
		case "short", "medium":
			return yStr + "/" + mmStr + "/" + ddStr
		case "long":
			return yStr + "年" + mStr + "月" + dStr + "日"
		case "full":
			return yStr + "年" + mStr + "月" + dStr + "日" + jaDaysFull[wIdx]
		}
	case "zh":
		switch style {
		case "short":
			return yStr + "/" + mStr + "/" + dStr
		case "medium", "long":
			return yStr + "年" + mStr + "月" + dStr + "日"
		case "full":
			return yStr + "年" + mStr + "月" + dStr + "日" + zhDaysFull[wIdx]
		}
	case "ko":
		switch style {
		case "short":
			return yyStr + ". " + mStr + ". " + dStr + "."
		case "medium":
			return yStr + ". " + mStr + ". " + dStr + "."
		case "long":
			return yStr + "년 " + mStr + "월 " + dStr + "일"
		case "full":
			return yStr + "년 " + mStr + "월 " + dStr + "일 " + koDaysFull[wIdx]
		}
	case "ar":
		switch style {
		case "short":
			return dStr + "/" + mStr + "/" + yStr
		case "medium", "long":
			return dStr + " " + arMonthsFull[mIdx] + " " + yStr
		case "full":
			return arDaysFull[wIdx] + "، " + dStr + " " + arMonthsFull[mIdx] + " " + yStr
		}
	default:
		if isDMYEnglishRegion(region) {
			switch style {
			case "short":
				return ddStr + "/" + mmStr + "/" + yStr
			case "medium":
				return dStr + " " + enMonthsShort[mIdx] + " " + yStr
			case "long":
				return dStr + " " + enMonthsFull[mIdx] + " " + yStr
			case "full":
				return enDaysFull[wIdx] + ", " + dStr + " " + enMonthsFull[mIdx] + " " + yStr
			}
		}
		switch style {
		case "short":
			return mStr + "/" + dStr + "/" + yyStr
		case "medium":
			return enMonthsShort[mIdx] + " " + dStr + ", " + yStr
		case "long":
			return enMonthsFull[mIdx] + " " + dStr + ", " + yStr
		case "full":
			return enDaysFull[wIdx] + ", " + enMonthsFull[mIdx] + " " + dStr + ", " + yStr
		}
	}
	return ""
}

func timeStyleLayout(lang, style, hourCycle string) string {
	var h24 bool
	switch hourCycle {
	case "h23", "h24":
		h24 = true
	case "h11", "h12":
		h24 = false
	default:
		switch lang {
		case "es", "fr", "de", "pt", "ja":
			h24 = true
		default:
			h24 = false
		}
	}
	switch style {
	case "full":
		if h24 {
			return "15:04:05 MST"
		}
		return "3:04:05 PM MST"
	case "long":
		if h24 {
			return "15:04:05 MST"
		}
		return "3:04:05 PM MST"
	case "medium":
		if h24 {
			return "15:04:05"
		}
		return "3:04:05 PM"
	case "short":
		if h24 {
			return "15:04"
		}
		return "3:04 PM"
	default:
		return ""
	}
}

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
