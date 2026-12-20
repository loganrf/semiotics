/* semiotics built-in theme: renders Mermaid diagrams (MERM-1) with the vendored
   Mermaid. The diagrams follow the color scheme and render again when it changes.
   Without JavaScript the diagram source shows. */
(function () {
  "use strict";
  var mermaid = window.mermaid;
  var nodes = Array.prototype.slice.call(document.querySelectorAll("pre.mermaid"));
  if (!mermaid || !nodes.length) return;
  var root = document.documentElement;
  var sources = nodes.map(function (n) { return n.textContent; });
  var current = null;
  var queue = Promise.resolve();

  function scheme() {
    var s = root.getAttribute("data-scheme");
    if (s === "light" || s === "dark") return s;
    return window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  }

  function render() {
    var s = scheme();
    if (s === current) return;
    current = s;
    queue = queue.then(function () {
      nodes.forEach(function (n, i) {
        n.removeAttribute("data-processed");
        n.textContent = sources[i];
      });
      mermaid.initialize({
        startOnLoad: false,
        securityLevel: "strict",
        theme: s === "dark" ? "dark" : "default",
        fontFamily: window.getComputedStyle(document.body).fontFamily
      });
      return mermaid.run({ querySelector: "pre.mermaid", suppressErrors: true });
    }).catch(function () { /* Mermaid shows its own error message. */ });
  }

  render();
  document.addEventListener("semiotics:scheme", render);
})();
