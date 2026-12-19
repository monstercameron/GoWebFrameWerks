package restaurant

// msgsMore holds the messages for requesting a bill, moving a party and the
// page-level error screen.
var msgsMore = map[string]triple{
	"bill.request":          {"Request the bill", "Pedir la cuenta", "طلب الفاتورة"},
	"bill.request_anyway":   {"Request the bill anyway", "Pedir la cuenta igualmente", "طلب الفاتورة على أي حال"},
	"bill.request_title":    {"The bill has not been requested", "La cuenta aún no se ha pedido", "لم تُطلب الفاتورة بعد"},
	"bill.request_help":     {"This is a preview. Requesting the bill closes the order to new items and opens payment. Nothing has changed on the table yet.", "Esto es una vista previa. Al pedir la cuenta, el pedido se cierra a nuevos artículos y se abre el cobro. La mesa no ha cambiado todavía.", "هذه معاينة. طلب الفاتورة يغلق الطلب أمام أصناف جديدة ويفتح الدفع. لم يتغير شيء على الطاولة بعد."},
	"clock.sim":             {"Simulated service clock", "Reloj de servicio simulado", "ساعة الخدمة المحاكاة"},
	"bill.sim_time":         {"Simulated time", "Hora simulada", "وقت محاكى"},
	"floor.move":            {"Move party", "Mover grupo", "نقل المجموعة"},
	"floor.moved":           {"Party moved", "Grupo trasladado", "تم نقل المجموعة"},
	"floor.move_title":      {"Move a party to another table", "Mover un grupo a otra mesa", "نقل مجموعة إلى طاولة أخرى"},
	"floor.move_help":       {"The order, its tickets, the bill and the server move with the party. The old table is marked for cleaning.", "El pedido, sus comandas, la cuenta y el camarero se mueven con el grupo. La mesa anterior queda pendiente de limpieza.", "ينتقل الطلب وتذاكره والفاتورة والنادل مع المجموعة، وتُعلَّم الطاولة القديمة للتنظيف."},
	"floor.move_from":       {"From table", "Desde la mesa", "من الطاولة"},
	"floor.move_to":         {"To free table", "A la mesa libre", "إلى طاولة شاغرة"},
	"order.nothing_to_send": {"Nothing to send", "Nada que enviar", "لا شيء لإرساله"},
	"crash.title":           {"This screen ran into a problem", "Esta pantalla tuvo un problema", "واجهت هذه الشاشة مشكلة"},
	"crash.body":            {"Your orders and bills are saved. Go back to the floor and try again.", "Tus pedidos y cuentas están guardados. Vuelve a la sala e inténtalo de nuevo.", "طلباتك وفواتيرك محفوظة. عد إلى الصالة وحاول مرة أخرى."},
	"crash.retry":           {"Try again", "Reintentar", "إعادة المحاولة"},
}

func init() {
	pluralMsgs["bill.warn_unsent"] = plural{
		{One: "{count} item has not been sent to the kitchen. Send it first.", Other: "{count} items have not been sent to the kitchen. Send them first."},
		{One: "{count} artículo no se ha enviado a cocina. Envíalo primero.", Other: "{count} artículos no se han enviado a cocina. Envíalos primero."},
		{One: "صنف واحد لم يُرسل إلى المطبخ. أرسله أولاً.", Two: "صنفان لم يُرسلا إلى المطبخ. أرسلهما أولاً.", Few: "{count} أصناف لم تُرسل إلى المطبخ. أرسلها أولاً.", Many: "{count} صنفاً لم تُرسل إلى المطبخ. أرسلها أولاً.", Other: "{count} صنف لم تُرسل إلى المطبخ. أرسلها أولاً."},
	}
	pluralMsgs["bill.warn_unserved"] = plural{
		{One: "{count} item is still being prepared.", Other: "{count} items are still being prepared."},
		{One: "{count} artículo aún se está preparando.", Other: "{count} artículos aún se están preparando."},
		{One: "صنف واحد قيد التحضير.", Two: "صنفان قيد التحضير.", Few: "{count} أصناف قيد التحضير.", Many: "{count} صنفاً قيد التحضير.", Other: "{count} صنف قيد التحضير."},
	}
}
