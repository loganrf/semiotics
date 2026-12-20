/* semiotics built-in theme: renders math with the vendored KaTeX (MATH-1).
   Elements: <span class="math math-inline">\( ... \)</span> and
   <div class="math math-display">\[ ... \]</div>. Without JavaScript the TeX shows. */
(function () {
  "use strict";
  var katex = window.katex;
  if (!katex) return;
  var nodes = document.querySelectorAll(".math");
  for (var i = 0; i < nodes.length; i++) {
    var el = nodes[i];
    if (el.classList.contains("is-rendered")) continue;
    var tex = el.textContent.trim();
    var m = /^\\\(([\s\S]*)\\\)$/.exec(tex) || /^\\\[([\s\S]*)\\\]$/.exec(tex);
    if (m) tex = m[1];
    try {
      katex.render(tex, el, {
        displayMode: el.classList.contains("math-display"),
        throwOnError: false
      });
      el.classList.add("is-rendered");
    } catch (e) {
      /* Keep the TeX source. */
    }
  }
})();
