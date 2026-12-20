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

  // Diagram colors come from the theme custom properties (main.css): square,
  // hairline boxes on the raised surface, with the text color for lines.
  function variables() {
    var cs = window.getComputedStyle(root);
    function v(name) { return cs.getPropertyValue(name).trim(); }
    var paper = v("--paper"), raised = v("--paper-raised"), ink = v("--ink"), muted = v("--ink-muted");
    var rule = v("--rule"), strong = v("--rule-strong");
    return {
      background: paper,
      primaryColor: raised,
      primaryTextColor: ink,
      primaryBorderColor: strong,
      secondaryColor: paper,
      secondaryTextColor: ink,
      secondaryBorderColor: strong,
      tertiaryColor: paper,
      tertiaryTextColor: ink,
      tertiaryBorderColor: rule,
      lineColor: muted,
      textColor: ink,
      mainBkg: raised,
      nodeBorder: strong,
      clusterBkg: paper,
      clusterBorder: rule,
      edgeLabelBackground: paper,
      noteBkgColor: raised,
      noteTextColor: ink,
      noteBorderColor: strong,
      actorBkg: raised,
      actorBorder: strong,
      actorTextColor: ink,
      signalColor: ink,
      signalTextColor: ink,
      labelBoxBkgColor: raised,
      labelBoxBorderColor: strong,
      git0: v("--data-1"), git1: v("--data-2"), git2: v("--data-3"), git3: v("--data-4"),
      git4: v("--data-5"), git5: v("--data-6"), git6: v("--data-7"), git7: v("--data-8"),
      pie1: v("--data-1"), pie2: v("--data-2"), pie3: v("--data-3"), pie4: v("--data-4"),
      pie5: v("--data-5"), pie6: v("--data-6"), pie7: v("--data-7"), pie8: v("--data-8"),
      pieStrokeColor: paper,
      pieOuterStrokeColor: rule
    };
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
        theme: "base",
        darkMode: s === "dark",
        themeVariables: variables(),
        fontFamily: window.getComputedStyle(document.body).fontFamily
      });
      return mermaid.run({ querySelector: "pre.mermaid", suppressErrors: true });
    }).catch(function () { /* Mermaid shows its own error message. */ });
  }

  render();
  document.addEventListener("semiotics:scheme", render);
})();
