package restaurant

var msgsKitchen = map[string]triple{
	"kds.kitchen":        {"Kitchen display", "Pantalla de cocina", "شاشة المطبخ"},
	"kds.bar":            {"Bar display", "Pantalla de barra", "شاشة البار"},
	"kds.clear":          {"All clear", "Todo despachado", "لا طلبات معلقة"},
	"kds.clear_help":     {"New tickets appear here the moment a table sends an order.", "Los tiques nuevos aparecen aquí en cuanto una mesa envía un pedido.", "تظهر التذاكر الجديدة هنا فور إرسال أي طاولة لطلبها."},
	"kds.recent":         {"Recently bumped", "Despachados hace poco", "أُنجزت مؤخراً"},
	"kds.recall":         {"Recall", "Recuperar", "استرجاع"},
	"kds.bump":           {"Bump", "Despachar", "أنجز"},
	"kds.all_day":        {"All day", "Total del día", "الإجمالي"},
	"kds.nothing":        {"Nothing waiting", "Nada pendiente", "لا شيء بالانتظار"},
	"kds.soldout":        {"Sold out (86)", "Agotados (86)", "نفد (86)"},
	"kds.soldout_help":   {"A sold-out item disappears from the menu on every screen immediately.", "Un artículo agotado desaparece al instante de la carta en todas las pantallas.", "يختفي الصنف النافد من القائمة فوراً على كل الشاشات."},
	"kds.soldout_pick":   {"Item to mark as sold out", "Artículo a marcar como agotado", "الصنف المراد تعليمه كنافد"},
	"kds.soldout_choose": {"Choose an item", "Elige un artículo", "اختر صنفاً"},
	"kds.mark_out":       {"Mark sold out", "Marcar agotado", "تعليم كنافد"},
	"kds.restore":        {"restore", "restaurar", "إعادة"},
	"urgency.0":          {"On time", "A tiempo", "في الوقت"},
	"urgency.1":          {"Slow", "Lento", "بطيء"},
	"urgency.2":          {"Late", "Tarde", "متأخر"},
}

func init() {
	pluralMsgs["tickets_open"] = plural{
		{Zero: "No open tickets", One: "1 open ticket", Other: "{count} open tickets"},
		{Zero: "Sin tiques abiertos", One: "1 tique abierto", Other: "{count} tiques abiertos"},
		{Zero: "لا تذاكر مفتوحة", One: "تذكرة مفتوحة", Two: "تذكرتان مفتوحتان", Few: "{count} تذاكر مفتوحة", Many: "{count} تذكرة مفتوحة", Other: "{count} تذكرة مفتوحة"},
	}
}
