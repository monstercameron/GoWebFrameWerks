"use strict";
// A stand-in for the component registry of a -tags fwdev app.
(function () {
  var names = ["Page", "IconBar", "SaveBar", "FakeButton", "Notice", "EmailField", "Ids", "Hidden", "Stuck", "Orphan"];
  var components = names.map(function (n, i) {
    return { ownerId: i + 1, parentId: i === 0 ? 0 : 1, name: "fixture." + n, kind: "named", file: "fixture/" + n.toLowerCase() + ".go", line: 10 + i, childCount: 0 };
  });
  window.__FW_DEVTOOLS__ = {
    components: function () { return components; },
    component: function (id) {
      var c = components[id - 1];
      return c ? Object.assign({ reads: [], effects: [], nowMs: 0 }, c) : null;
    }
  };

  // The dialog keeps Tab inside itself. Escape leaves it only when a test allows it.
  var trap = document.getElementById("trap");
  var inputs = [document.getElementById("t1"), document.getElementById("t2")];
  var released = false;
  window.__escapeReleases = false;
  trap.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && window.__escapeReleases) { released = true; return; }
    if (e.key !== "Tab" || released) return;
    e.preventDefault();
    var next = inputs.indexOf(document.activeElement) + (e.shiftKey ? -1 : 1);
    inputs[(next + inputs.length) % inputs.length].focus();
  });
  window.__reset = function () { released = false; };
})();
