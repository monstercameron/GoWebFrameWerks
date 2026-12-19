"use strict";
// Applies the saved (or OS-preferred) theme before first paint so the boot
// splash and the Go app share one colour world. Key matches the Go side:
// storage.LocalSignal(ctx, "gwf.theme", "") in site/pages.go.
(function () {
  var t = null;
  try { t = window.localStorage.getItem("gwf.theme"); } catch (_) {}
  if (t !== "light" && t !== "dark") {
    t = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }
  document.documentElement.setAttribute("data-theme", t);
  var meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute("content", t === "dark" ? "#1F2427" : "#E8ECEA");
})();
