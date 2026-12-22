package intl

import (
	"strconv"
	"time"
)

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
