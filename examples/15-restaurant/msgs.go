package restaurant

import (
	"github.com/monstercameron/GoWebFrameWerks/i18n"

	"github.com/monstercameron/GoWebFrameWidgets/charts"
	"github.com/monstercameron/GoWebFrameWidgets/kit"
	"github.com/monstercameron/GoWebFrameWidgets/widgets"
)

// triple is one message in English, Spanish and Arabic, in that order.
type triple [3]string

// plural is one plural message in English, Spanish and Arabic.
type plural [3]i18n.PluralForms

// Locales are the supported languages in catalog order.
var Locales = []string{"en", "es", "ar"}

// LocaleNames are the languages written in themselves.
var LocaleNames = map[string]string{"en": "English", "es": "Español", "ar": "العربية"}

// allMsgs lists every message table.
var allMsgs = []map[string]triple{msgsShell, msgsErrors, msgsFloor, msgsOrder, msgsKitchen, msgsBill, msgsReports, msgsSim, msgsMore, msgsInteract}

// NewBundle assembles the message catalogs for every supported language.
func NewBundle() *i18n.Bundle {
	b := i18n.NewBundle("en")
	cats := make([]i18n.Catalog, len(Locales))
	for i := range cats {
		cats[i] = i18n.Catalog{Messages: map[string]string{}, Plurals: map[string]i18n.PluralForms{}}
	}
	for _, table := range allMsgs {
		for k, v := range table {
			for i := range cats {
				cats[i].Messages[k] = v[i]
			}
		}
	}
	for _, table := range [](map[string]plural){pluralMsgs, pluralInteract} {
		for k, v := range table {
			for i := range cats {
				cats[i].Plurals[k] = v[i]
			}
		}
	}
	// The widget library's own strings (dismiss, search, no matches, chart data
	// table ...) join the app's, so every control is named in all three languages.
	for i, l := range Locales {
		for _, lib := range []func(string) map[string]string{kit.Catalog, widgets.Catalog, charts.Catalog} {
			for k, v := range lib(l) {
				cats[i].Messages[k] = v
			}
		}
		for k, v := range kit.Plurals(l) {
			cats[i].Plurals[k] = v
		}
		b.AddCatalog(l, cats[i])
	}
	return b
}

var msgsShell = map[string]triple{
	"app.name":        {"Pass", "Pass", "باس"},
	"app.restaurant":  {"Brasa Kitchen & Bar", "Brasa Cocina y Bar", "براسا مطبخ وبار"},
	"app.title":       {"Brasa · Pass", "Brasa · Pass", "براسا · باس"},
	"skip":            {"Skip to main content", "Saltar al contenido principal", "تخطَّ إلى المحتوى الرئيسي"},
	"nav.main":        {"Main navigation", "Navegación principal", "التنقل الرئيسي"},
	"nav.floor":       {"Floor", "Sala", "الصالة"},
	"nav.kitchen":     {"Kitchen", "Cocina", "المطبخ"},
	"nav.bar":         {"Bar", "Barra", "البار"},
	"nav.reports":     {"Reports", "Informes", "التقارير"},
	"nav.history":     {"History", "Historial", "السجل"},
	"nav.sim":         {"Simulation", "Simulación", "المحاكاة"},
	"nav.settings":    {"Settings", "Ajustes", "الإعدادات"},
	"nav.manager":     {"Manager only", "Solo encargados", "للمدير فقط"},
	"role.label":      {"Role", "Rol", "الدور"},
	"role.server":     {"Server", "Camarero", "نادل"},
	"role.bartender":  {"Bartender", "Barman", "ساقي"},
	"role.manager":    {"Manager", "Encargado", "مدير"},
	"theme.label":     {"Theme", "Tema", "المظهر"},
	"theme.light":     {"Light", "Claro", "فاتح"},
	"theme.dark":      {"Dark", "Oscuro", "داكن"},
	"theme.system":    {"System", "Sistema", "النظام"},
	"theme.contrast":  {"High contrast", "Alto contraste", "تباين عالٍ"},
	"lang.label":      {"Language", "Idioma", "اللغة"},
	"action.cancel":   {"Cancel", "Cancelar", "إلغاء"},
	"action.close":    {"Close", "Cerrar", "إغلاق"},
	"action.save":     {"Save", "Guardar", "حفظ"},
	"action.confirm":  {"Confirm", "Confirmar", "تأكيد"},
	"action.undo":     {"Undo", "Deshacer", "تراجع"},
	"action.redo":     {"Redo", "Rehacer", "إعادة"},
	"action.back":     {"Back", "Volver", "رجوع"},
	"action.add":      {"Add", "Añadir", "إضافة"},
	"action.remove":   {"Remove", "Quitar", "إزالة"},
	"action.done":     {"Done", "Listo", "تم"},
	"action.clear":    {"Clear", "Borrar", "مسح"},
	"toast.refused":   {"That didn't work", "No se pudo hacer", "تعذر التنفيذ"},
	"toast.region":    {"Notifications", "Notificaciones", "الإشعارات"},
	"announce.undo":   {"Last change undone", "Último cambio deshecho", "تم التراجع عن آخر تغيير"},
	"announce.redo":   {"Change restored", "Cambio restaurado", "تمت إعادة التغيير"},
	"denied.title":    {"Managers only", "Solo para encargados", "للمديرين فقط"},
	"denied.body":     {"Switch the role to Manager in the top bar to open this page.", "Cambia el rol a Encargado en la barra superior para abrir esta página.", "بدّل الدور إلى مدير من الشريط العلوي لفتح هذه الصفحة."},
	"notfound.title":  {"This page isn't on the menu", "Esta página no está en la carta", "هذه الصفحة غير موجودة في القائمة"},
	"notfound.body":   {"The address doesn't match any screen. Head back to the floor to carry on with service.", "La dirección no coincide con ninguna pantalla. Vuelve a la sala para seguir con el servicio.", "العنوان لا يطابق أي شاشة. عد إلى الصالة لمتابعة الخدمة."},
	"notfound.cta":    {"Back to the floor", "Volver a la sala", "العودة إلى الصالة"},
	"clock.label":     {"Restaurant time", "Hora del restaurante", "وقت المطعم"},
	"status.free":     {"Free", "Libre", "شاغرة"},
	"status.reserved": {"Reserved", "Reservada", "محجوزة"},
	"status.seated":   {"Seated", "Sentados", "جالسون"},
	"status.ordering": {"Ordering", "Pidiendo", "يطلبون"},
	"status.waiting":  {"Waiting on kitchen", "Esperando cocina", "بانتظار المطبخ"},
	"status.eating":   {"Eating", "Comiendo", "يأكلون"},
	"status.bill":     {"Bill requested", "Cuenta pedida", "طُلبت الفاتورة"},
	"status.paid":     {"Paid", "Pagada", "مدفوعة"},
	"status.cleaning": {"Needs cleaning", "Por limpiar", "تحتاج تنظيفاً"},
	"offline.follow":  {"Following the simulation running in another tab", "Siguiendo la simulación de otra pestaña", "تتبع المحاكاة العاملة في تبويب آخر"},
	"sync.live":       {"Synced across tabs", "Sincronizado entre pestañas", "متزامن بين التبويبات"},
	"shortcuts.hint":  {"Ctrl+Z undo, Ctrl+Shift+Z redo, / search the menu", "Ctrl+Z deshacer, Ctrl+Shift+Z rehacer, / buscar en la carta", "Ctrl+Z تراجع، Ctrl+Shift+Z إعادة، / بحث في القائمة"},
}

var pluralMsgs = map[string]plural{
	"seats": {
		{One: "{count} seat", Other: "{count} seats"},
		{One: "{count} plaza", Other: "{count} plazas"},
		{Zero: "لا مقاعد", One: "مقعد واحد", Two: "مقعدان", Few: "{count} مقاعد", Many: "{count} مقعداً", Other: "{count} مقعد"},
	},
	"covers": {
		{One: "{count} guest", Other: "{count} guests"},
		{One: "{count} comensal", Other: "{count} comensales"},
		{Zero: "لا ضيوف", One: "ضيف واحد", Two: "ضيفان", Few: "{count} ضيوف", Many: "{count} ضيفاً", Other: "{count} ضيف"},
	},
	"items": {
		{One: "{count} item", Other: "{count} items"},
		{One: "{count} artículo", Other: "{count} artículos"},
		{Zero: "لا أصناف", One: "صنف واحد", Two: "صنفان", Few: "{count} أصناف", Many: "{count} صنفاً", Other: "{count} صنف"},
	},
	"minutes": {
		{One: "{count} min", Other: "{count} min"},
		{One: "{count} min", Other: "{count} min"},
		{Zero: "أقل من دقيقة", One: "دقيقة", Two: "دقيقتان", Few: "{count} دقائق", Many: "{count} دقيقة", Other: "{count} دقيقة"},
	},
}
