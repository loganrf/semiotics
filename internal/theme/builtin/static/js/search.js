/* semiotics built-in theme: search in the browser (SRCH-2, SRCH-3).
   js/main.js loads this file the first time the search box gets focus. The index
   is a JSON array of {url, title, aliases, tags, headings, text}. */
(function () {
  "use strict";
  var form = document.querySelector("form.search");
  if (!form || form.hasAttribute("data-ready")) return;
  form.setAttribute("data-ready", "");

  var input = form.querySelector("input");
  var panel = form.querySelector(".search-panel");
  var list = form.querySelector(".search-results");
  var message = form.querySelector(".search-message");
  var status = form.querySelector(".search-status");
  var MAX = 10;
  var entries = null, failed = false, results = [], active = -1, timer = 0;

  var marks = /[\u0300-\u036f]/g;
  var hasNormalize = typeof "".normalize === "function";
  // Lowercase text without diacritics, for comparisons.
  function fold(s) {
    s = String(s || "");
    if (hasNormalize) s = s.normalize("NFD").replace(marks, "");
    return s.toLowerCase();
  }

  var boundary;
  try { boundary = new RegExp("[^\\p{L}\\p{N}]", "u"); } catch (e) { boundary = /[^A-Za-z0-9\u00c0-\uffff]/; }
  function atWordStart(s, i) { return i === 0 || boundary.test(s.charAt(i - 1)); }

  function load() {
    return fetch(form.getAttribute("data-index"), { credentials: "same-origin" })
      .then(function (r) {
        if (!r.ok) throw new Error("HTTP " + r.status);
        return r.json();
      })
      .then(function (data) {
        entries = (Array.isArray(data) ? data : []).map(function (e) {
          return {
            e: e,
            title: fold(e.title),
            alt: fold([].concat(e.aliases || [], e.headings || []).join("\n")),
            tags: fold((e.tags || []).join(" ")),
            text: fold(e.text)
          };
        });
      }, function () {
        failed = true;
      });
  }

  function terms(q) {
    return fold(q).split(/\s+/).map(function (t) { return t.replace(/^#/, ""); }).filter(Boolean);
  }

  // Title > aliases and headings > tags > text. All terms must match.
  function score(x, ts) {
    var total = 0;
    for (var i = 0; i < ts.length; i++) {
      var t = ts[i], p;
      if ((p = x.title.indexOf(t)) >= 0) total += atWordStart(x.title, p) ? 14 : 10;
      else if ((p = x.alt.indexOf(t)) >= 0) total += atWordStart(x.alt, p) ? 7 : 5;
      else if ((p = x.tags.indexOf(t)) >= 0) total += 4;
      else if ((p = x.text.indexOf(t)) >= 0) total += atWordStart(x.text, p) ? 2 : 1;
      else return 0;
    }
    if (x.title === ts.join(" ")) total += 20;
    return total;
  }

  // Appends text to el, with <mark> around the parts that match a term.
  function highlight(el, text, ts) {
    var folded = "", map = [];
    for (var i = 0; i < text.length; i++) {
      var f = fold(text.charAt(i));
      for (var j = 0; j < f.length; j++) { folded += f.charAt(j); map.push(i); }
    }
    var ranges = [];
    ts.forEach(function (t) {
      var p = 0;
      while (t && (p = folded.indexOf(t, p)) >= 0) {
        ranges.push([map[p], map[p + t.length - 1] + 1]);
        p += t.length;
      }
    });
    ranges.sort(function (a, b) { return a[0] - b[0]; });
    var pos = 0;
    ranges.forEach(function (r) {
      if (r[1] <= pos) return;
      var start = Math.max(r[0], pos);
      if (start > pos) el.appendChild(document.createTextNode(text.slice(pos, start)));
      var m = document.createElement("mark");
      m.textContent = text.slice(start, r[1]);
      el.appendChild(m);
      pos = r[1];
    });
    if (pos < text.length) el.appendChild(document.createTextNode(text.slice(pos)));
  }

  function snippet(x, ts) {
    var text = String(x.e.text || "");
    if (!text) return "";
    var at = -1;
    ts.forEach(function (t) {
      var p = x.text.indexOf(t);
      if (p >= 0 && (at < 0 || p < at)) at = p;
    });
    var start = Math.max(0, at - 60), end = Math.min(text.length, start + 180);
    if (start > 0) {
      var sp = text.indexOf(" ", start);
      if (sp > 0 && sp < start + 20) start = sp + 1;
    }
    if (end < text.length) {
      var ep = text.lastIndexOf(" ", end);
      if (ep > start + 100) end = ep;
    }
    return (start > 0 ? "\u2026" : "") + text.slice(start, end) + (end < text.length ? "\u2026" : "");
  }

  function open(show) {
    panel.hidden = !show;
    input.setAttribute("aria-expanded", show && results.length ? "true" : "false");
  }

  function setActive(i) {
    var opts = list.children;
    if (active >= 0 && opts[active]) opts[active].setAttribute("aria-selected", "false");
    active = i;
    if (i >= 0 && opts[i]) {
      opts[i].setAttribute("aria-selected", "true");
      input.setAttribute("aria-activedescendant", opts[i].id);
      var o = opts[i], top = o.offsetTop, bottom = top + o.offsetHeight;
      if (top < panel.scrollTop) panel.scrollTop = top;
      else if (bottom > panel.scrollTop + panel.clientHeight) panel.scrollTop = bottom - panel.clientHeight;
    } else {
      input.removeAttribute("aria-activedescendant");
    }
  }

  function say(text) {
    message.textContent = text;
    status.textContent = text;
  }

  function render() {
    var q = input.value;
    var ts = terms(q);
    list.textContent = "";
    results = [];
    setActive(-1);
    if (!ts.length) {
      say("");
      open(false);
      return;
    }
    if (failed) { say("Search is not available."); open(true); return; }
    if (!entries) { say("Loading the search index\u2026"); open(true); return; }

    var found = [];
    for (var i = 0; i < entries.length; i++) {
      var sc = score(entries[i], ts);
      if (sc) found.push({ x: entries[i], s: sc });
    }
    found.sort(function (a, b) {
      return b.s - a.s || String(a.x.e.title).localeCompare(String(b.x.e.title));
    });
    results = found.slice(0, MAX);
    results.forEach(function (r, n) {
      var li = document.createElement("li");
      li.id = "_search-r" + n;
      li.setAttribute("role", "option");
      li.setAttribute("aria-selected", "false");
      var a = document.createElement("a");
      a.href = r.x.e.url;
      a.tabIndex = -1;
      var t = document.createElement("span");
      t.className = "search-title";
      highlight(t, String(r.x.e.title || r.x.e.url), ts);
      a.appendChild(t);
      var sn = snippet(r.x, ts);
      if (sn) {
        var p = document.createElement("span");
        p.className = "search-snippet";
        highlight(p, sn, ts);
        a.appendChild(p);
      }
      li.appendChild(a);
      // Keep the focus in the search box when the visitor clicks a result.
      li.addEventListener("mousedown", function (e) { e.preventDefault(); });
      list.appendChild(li);
    });
    if (!results.length) say("No notes found.");
    else {
      message.textContent = "";
      var more = found.length > MAX ? " The first " + MAX + " show." : "";
      status.textContent = found.length + (found.length === 1 ? " result." : " results.") + more;
    }
    open(true);
  }

  function go(i) {
    var r = results[i];
    if (r) window.location.href = r.x.e.url;
  }

  input.addEventListener("input", function () {
    clearTimeout(timer);
    timer = setTimeout(render, 60);
  });

  input.addEventListener("keydown", function (e) {
    var n = results.length;
    switch (e.key) {
      case "ArrowDown":
        e.preventDefault();
        if (panel.hidden) { render(); return; }
        if (n) setActive(active < n - 1 ? active + 1 : 0);
        break;
      case "ArrowUp":
        e.preventDefault();
        if (n) setActive(active > 0 ? active - 1 : n - 1);
        break;
      case "Enter":
        if (n) { e.preventDefault(); go(active >= 0 ? active : 0); }
        break;
      case "Escape":
        if (!panel.hidden) { e.preventDefault(); open(false); setActive(-1); }
        else if (input.value) { e.preventDefault(); input.value = ""; render(); }
        break;
    }
  });

  input.addEventListener("focus", function () {
    if (input.value && panel.hidden) render();
  });

  form.addEventListener("focusout", function () {
    setTimeout(function () {
      if (!form.contains(document.activeElement)) { open(false); setActive(-1); }
    }, 0);
  });

  document.addEventListener("click", function (e) {
    if (!form.contains(e.target)) open(false);
  });

  load().then(function () {
    if (input.value && document.activeElement === input) render();
  });
})();
