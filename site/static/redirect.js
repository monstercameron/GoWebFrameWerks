"use strict";
// GitHub Pages 404 fallback: forward to the hash-routed app (Strict-CSP safe, no inline script).
(function () {
  var hash = window.location.hash || "#/";
  try { window.location.replace("./" + hash); } catch (_) {}
})();
