package restaurant

// msgsSave holds the messages about saving the service to the browser.
var msgsSave = map[string]triple{
	"sync.save_full_title":    {"Browser storage is full", "El almacenamiento del navegador está lleno", "مساحة التخزين في المتصفح ممتلئة"},
	"sync.save_full_body":     {"New activity is kept in this tab and shared with your other tabs, but it will be lost if you reload. Free up space for this site, then service saves again by itself.", "La actividad nueva se conserva en esta pestaña y se comparte con las demás, pero se perderá si recargas. Libera espacio para este sitio y el servicio volverá a guardarse solo.", "يُحفظ النشاط الجديد في هذا التبويب ويُشارَك مع تبويباتك الأخرى، لكنه سيضيع إذا أعدت تحميل الصفحة. حرّر مساحة لهذا الموقع وسيعود الحفظ تلقائياً."},
	"sync.save_blocked_title": {"This browser won't save", "Este navegador no guarda", "هذا المتصفح لا يحفظ"},
	"sync.save_blocked_body":  {"Storage is turned off or restricted here, for example in a private window. The service keeps running and syncs between tabs, but it will not survive a reload.", "El almacenamiento está desactivado o restringido, por ejemplo en una ventana privada. El servicio sigue funcionando y se sincroniza entre pestañas, pero no sobrevivirá a una recarga.", "التخزين معطَّل أو مقيَّد هنا، مثلاً في نافذة خاصة. تستمر الخدمة وتتزامن بين التبويبات لكنها لن تبقى بعد إعادة التحميل."},
	"sync.save_ok":            {"Saving works again", "El guardado vuelve a funcionar", "عاد الحفظ إلى العمل"},
}

func init() { allMsgs = append(allMsgs, msgsSave) }
