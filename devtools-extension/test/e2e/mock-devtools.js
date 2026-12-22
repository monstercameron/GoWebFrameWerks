// Injected into the panel page before it loads. It is the ONLY mock in the e2e run:
// it provides window.chrome.devtools, which Chrome supplies only to DevTools pages.
//  - inspectedWindow.eval forwards each expression to the inspected page over CDP
//    (Runtime.evaluate in the page's main world with the command-line API), and
//    delivers the result the way DevTools does: callback(result, exceptionInfo).
//  - panels.elements.onSelectionChanged fires when the test calls __fwSelectionChanged,
//    standing in for an Elements selection (the test sets $0 over CDP first).
//  - network.onNavigated and recorder are stubs; the Recorder plugin is not exercised here.
(function () {
  var selectionListeners = [];
  var navigatedListeners = [];
  var replies = new Map();
  var seq = 0;
  window.__cspViolations = [];
  document.addEventListener("securitypolicyviolation", function (e) {
    window.__cspViolations.push(e.violatedDirective);
  });
  window.__fwEvalReply = function (id, raw, exc) {
    var cb = replies.get(id);
    replies.delete(id);
    if (cb) cb(raw, exc);
  };
  window.chrome = window.chrome || {};
  window.chrome.devtools = {
    inspectedWindow: {
      tabId: 1,
      eval: function (expression, callback) {
        var id = ++seq;
        replies.set(id, callback);
        // __fwEval is the CDP binding added by the test runner.
        window.__fwEval(JSON.stringify({ id: id, expression: expression }));
      }
    },
    panels: {
      create: function () {},
      elements: {
        onSelectionChanged: {
          addListener: function (fn) { selectionListeners.push(fn); }
        }
      }
    },
    network: {
      onNavigated: {
        addListener: function (fn) { navigatedListeners.push(fn); }
      }
    },
    recorder: {
      registerRecorderExtensionPlugin: function () {}
    }
  };
  window.__fwSelectionChanged = function () {
    selectionListeners.forEach(function (f) { f({}); });
  };
})();
