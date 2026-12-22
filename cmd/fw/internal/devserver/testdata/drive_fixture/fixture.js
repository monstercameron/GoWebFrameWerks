// A page that records what a real user's input does to it: the event types in
// order, whether each was trusted, which element had focus, and the input
// types of beforeinput and input events. Tests read window.__log.
(function () {
  var log = [];
  var causal = [];
  window.__log = log;
  // Stands in for the causal trace of a fwdev build.
  window.__FW_DEVTOOLS__ = { causalTrace: function () { return causal.slice(-32); } };

  function id(t) { return t && t.id ? t.id : (t && t.nodeName ? t.nodeName.toLowerCase() : ""); }
  function record(e) {
    log.push({
      type: e.type,
      id: id(e.target),
      trusted: e.isTrusted,
      pointerType: e.pointerType || "",
      inputType: e.inputType || "",
      data: typeof e.data === "string" ? e.data : "",
      key: e.key || "",
      detail: typeof e.detail === "number" ? e.detail : 0,
      active: id(document.activeElement)
    });
  }
  ["pointerdown", "pointerup", "mousedown", "mouseup", "click", "dblclick", "contextmenu",
   "keydown", "keypress", "keyup", "beforeinput", "input", "focusin", "focusout", "paste",
   "compositionstart", "compositionupdate", "compositionend", "touchstart", "touchend",
   "wheel"].forEach(function (t) {
    document.addEventListener(t, record, { capture: true, passive: true });
  });

  // Moves and overs depend on where the pointer was before, so only some tests ask for them.
  window.__logMoves = false;
  ["pointerover", "mouseover", "pointermove", "mousemove"].forEach(function (t) {
    document.addEventListener(t, function (e) { if (window.__logMoves) record(e); }, { capture: true, passive: true });
  });

  var nodigit = document.getElementById("nodigit");
  nodigit.addEventListener("beforeinput", function (e) {
    if (e.data && /[0-9]/.test(e.data)) e.preventDefault();
  });

  var wheelTarget = document.getElementById("scroller");
  wheelTarget.addEventListener("wheel", function () {}, { passive: false });

  document.getElementById("btn").addEventListener("click", function () {
    causal.push({ kind: "signal.set", target: "count", detail: "clicked" });
  });
  document.getElementById("boom").addEventListener("click", function () { console.error("boom happened"); });
  document.getElementById("throws").addEventListener("click", function () {
    setTimeout(function () { throw new Error("kaput"); }, 0);
  });

  var list = document.getElementById("list");
  var dragging = null;
  list.addEventListener("pointerdown", function (e) {
    var li = e.target.closest("li");
    if (!li) return;
    dragging = li;
    li.setPointerCapture(e.pointerId);
  });
  list.addEventListener("pointermove", function (e) {
    if (!dragging) return;
    var under = document.elementFromPoint(e.clientX, e.clientY);
    var li = under && under.closest && under.closest("#list li");
    if (!li || li === dragging) return;
    var r = li.getBoundingClientRect();
    if (e.clientY > r.top + r.height / 2) li.after(dragging); else li.before(dragging);
  });
  list.addEventListener("pointerup", function () { dragging = null; });

  window.__order = function () {
    return Array.prototype.map.call(list.children, function (li) { return li.textContent; }).join(",");
  };
  window.__reset = function () {
    window.__logMoves = false;
    causal.length = 0;
    ["nodigit", "ime", "t1", "t2", "t3", "paste"].forEach(function (n) { document.getElementById(n).value = ""; });
    document.getElementById("backdrop").hidden = true;
    wheelTarget.scrollTop = 0;
    ["la", "lb", "lc"].forEach(function (n) { list.appendChild(document.getElementById(n)); });
    if (document.activeElement && document.activeElement.blur) document.activeElement.blur();
    window.scrollTo(0, 0);
    log.length = 0;
  };
})();

// Fixture state: what a test that cannot evaluate script reads. window.__state
// returns it, and with ?report=<tag> in the URL the page also logs the events
// and the state after they change. The query sets up the page: backdrop=1,
// moves=1 and ime=<value>.
(function () {
  function value(i) { return document.getElementById(i).value; }
  // __format returns the events as "type@id" strings, with /touch for a touch
  // pointer, (key), [inputType] and {data}. An untrusted event ends in "!",
  // except compositionend, which Chromium dispatches as untrusted even for a
  // real input method.
  window.__format = function () {
    return window.__log.map(function (e) {
      var s = e.type + "@" + e.id;
      if (e.pointerType && e.pointerType !== "mouse") s += "/" + e.pointerType;
      if (/^key/.test(e.type)) s += "(" + e.key + ")";
      if (e.inputType) s += "[" + e.inputType + "]";
      if (e.data && e.type !== "paste") s += "{" + e.data + "}";
      if (!e.trusted && e.type !== "compositionend") s += "!";
      return s;
    });
  };
  window.__state = function () {
    var downs = window.__log.filter(function (e) { return e.type === "pointerdown"; });
    return {
      ime: value("ime"), nodigit: value("nodigit"), paste: value("paste"),
      order: window.__order(),
      scrolled: String(document.getElementById("scroller").scrollTop > 0),
      lastPointer: downs.length ? downs[downs.length - 1].pointerType : ""
    };
  };
  var query = new URLSearchParams(location.search);
  if (query.get("backdrop")) document.getElementById("backdrop").hidden = false;
  if (query.get("moves")) window.__logMoves = true;
  if (query.has("ime")) document.getElementById("ime").value = query.get("ime");
  var tag = query.get("report");
  if (!tag) return;
  var pending = false;
  function report() {
    pending = false;
    console.log("fixture:" + tag + ":" + JSON.stringify({ events: window.__format(), state: window.__state() }));
  }
  function changed() {
    if (pending) return;
    pending = true;
    setTimeout(report, 50);
  }
  ["pointerdown", "pointerup", "mouseup", "click", "dblclick", "contextmenu", "keyup", "input",
   "beforeinput", "focusin", "paste", "compositionend", "touchend", "wheel", "scroll",
   "pointermove", "mousemove"].forEach(function (t) {
    document.addEventListener(t, changed, { capture: true, passive: true });
  });
  report();
})();
