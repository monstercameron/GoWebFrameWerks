// The click handler adds window.__step to the count. A test that wants a broken
// handler sets window.__step to 2, which is what the framework's broken counter does.
(function () {
  var count = 0;
  window.__step = 1;
  function show() { document.getElementById("count").textContent = String(count); }
  document.getElementById("inc").addEventListener("click", function () {
    count += window.__step;
    show();
  });
  window.__reset = function () {
    count = 0;
    window.__step = 1;
    show();
    return true;
  };
})();
