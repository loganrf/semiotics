/* semiotics built-in theme: color scheme control, small-screen menu, lazy search,
   scrollable tables, copy buttons, and the table of contents.
   The page works without this file (DEF-4). */
(function () {
  "use strict";
  var root = document.documentElement;
  var KEY = "semiotics-scheme";
  var darkQuery = window.matchMedia ? window.matchMedia("(prefers-color-scheme: dark)") : null;

  function $(sel, ctx) { return (ctx || document).querySelector(sel); }
  function $$(sel, ctx) { return Array.prototype.slice.call((ctx || document).querySelectorAll(sel)); }

  /* ---- Color scheme (DEF-2): auto -> light -> dark -> auto ---- */
  var NAMES = { auto: "automatic", light: "light", dark: "dark" };
  var NEXT = { auto: "light", light: "dark", dark: "auto" };
  var pref = "auto";
  try {
    var s = localStorage.getItem(KEY);
    if (s === "light" || s === "dark") pref = s;
  } catch (e) { /* storage is not available */ }

  function effective() {
    if (pref !== "auto") return pref;
    return darkQuery && darkQuery.matches ? "dark" : "light";
  }

  function notify() {
    var ev;
    try {
      ev = new CustomEvent("semiotics:scheme", { detail: { scheme: effective() } });
    } catch (e) {
      return;
    }
    document.dispatchEvent(ev);
  }

  function applyScheme() {
    if (pref === "auto") root.removeAttribute("data-scheme");
    else root.setAttribute("data-scheme", pref);
    var b = $(".scheme-toggle");
    if (b) {
      var label = "Color scheme: " + NAMES[pref];
      b.setAttribute("aria-label", label);
      b.title = label + ". Select to change.";
    }
  }

  var toggle = $(".scheme-toggle");
  if (toggle) {
    applyScheme();
    toggle.addEventListener("click", function () {
      pref = NEXT[pref];
      try { localStorage.setItem(KEY, pref); } catch (e) { /* not kept */ }
      applyScheme();
      notify();
    });
  }
  window.addEventListener("storage", function (e) {
    if (e.key !== KEY) return;
    pref = e.newValue === "light" || e.newValue === "dark" ? e.newValue : "auto";
    applyScheme();
    notify();
  });
  if (darkQuery) {
    var onSystem = function () { if (pref === "auto") notify(); };
    if (darkQuery.addEventListener) darkQuery.addEventListener("change", onSystem);
    else if (darkQuery.addListener) darkQuery.addListener(onSystem);
  }

  /* ---- Side navigation ---- */
  var nav = document.getElementById("_nav");
  var menu = $(".menu-link");
  if (nav && menu) {
    var close = $(".nav-close", nav);
    menu.setAttribute("role", "button");
    menu.setAttribute("aria-expanded", "false");
    var setNav = function (open) {
      root.classList.toggle("nav-open", open);
      menu.setAttribute("aria-expanded", open ? "true" : "false");
      if (open) {
        if (close) close.focus();
        revealCurrent();
      } else {
        menu.focus();
      }
    };
    menu.addEventListener("click", function (e) {
      e.preventDefault();
      setNav(!root.classList.contains("nav-open"));
    });
    menu.addEventListener("keydown", function (e) {
      if (e.key === " ") { e.preventDefault(); menu.click(); }
    });
    if (close) {
      close.setAttribute("role", "button");
      close.addEventListener("click", function (e) {
        // If the address targets the menu (#_nav), let the link clear it.
        if (window.location.hash !== "#_nav") e.preventDefault();
        setNav(false);
      });
      close.addEventListener("keydown", function (e) {
        if (e.key === " ") { e.preventDefault(); close.click(); }
      });
    }
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && root.classList.contains("nav-open")) setNav(false);
    });
  }

  // Scroll the side navigation, not the page, to the link of the current page.
  function revealCurrent() {
    if (!nav) return;
    var cur = $('[aria-current="page"]', nav);
    if (!cur || nav.scrollHeight <= nav.clientHeight) return;
    var r = cur.getBoundingClientRect(), n = nav.getBoundingClientRect();
    if (r.top < n.top || r.bottom > n.bottom) nav.scrollTop += r.top - n.top - n.height / 3;
  }
  revealCurrent();

  /* ---- Search: load js/search.js the first time the search box gets focus ---- */
  var form = $("form.search");
  if (form) {
    var input = $("input", form);
    form.addEventListener("submit", function (e) { e.preventDefault(); });
    var loadSearch = function () {
      if (form.hasAttribute("data-loaded")) return;
      form.setAttribute("data-loaded", "");
      var sc = document.createElement("script");
      sc.src = form.getAttribute("data-script");
      sc.async = true;
      document.head.appendChild(sc);
    };
    input.addEventListener("focus", loadSearch);
    // Ctrl+K or Cmd+K moves the focus to the search box.
    document.addEventListener("keydown", function (e) {
      if ((e.ctrlKey || e.metaKey) && !e.altKey && (e.key === "k" || e.key === "K")) {
        e.preventDefault();
        input.focus();
        input.select();
      }
    });
  }

  /* ---- Graph view: load the scripts when a graph area is visible (GRAPH-6) ---- */
  var graphs = $$("[data-graph]");
  if (graphs.length && window.fetch) {
    var graphState = 0; // 0: not loaded, 1: loading, 2: loaded
    var loadGraph = function (box) {
      box.setAttribute("data-visible", "");
      if (graphState === 2) {
        if (window.semioticsGraph) window.semioticsGraph.start(box);
        return;
      }
      if (graphState === 1) return;
      graphState = 1;
      var urls = (box.getAttribute("data-scripts") || "").split(" ").filter(Boolean);
      var next = function () {
        var u = urls.shift();
        if (!u) { graphState = 2; return; }
        var sc = document.createElement("script");
        sc.src = u;
        sc.onload = next;
        document.head.appendChild(sc);
      };
      next();
    };
    graphs.forEach(function (box) {
      box.hidden = false;
      if (!window.IntersectionObserver) { loadGraph(box); return; }
      var io = new IntersectionObserver(function (entries) {
        if (entries.some(function (e) { return e.isIntersecting; })) {
          io.disconnect();
          loadGraph(box);
        }
      }, { rootMargin: "200px" });
      io.observe(box);
    });
  }

  /* ---- Base views as tabs (BASE-34). Without JavaScript all views show. ---- */
  $$(".base[data-base-views]").forEach(function (base) {
    var views = $$(".base-view", base).filter(function (v) { return v.parentNode === base; });
    if (views.length < 2) return;
    var list = document.createElement("div");
    list.className = "base-tabs";
    list.setAttribute("role", "tablist");
    var tabs = views.map(function (v, i) {
      var t = document.createElement("button");
      var title = v.querySelector(".base-view-title");
      t.type = "button";
      t.className = "base-tab";
      t.id = v.id + "-tab";
      t.textContent = title ? title.textContent : "View " + (i + 1);
      t.setAttribute("role", "tab");
      t.setAttribute("aria-controls", v.id);
      v.setAttribute("role", "tabpanel");
      v.setAttribute("aria-labelledby", t.id);
      list.appendChild(t);
      return t;
    });
    var select = function (i, focus) {
      tabs.forEach(function (t, j) {
        var on = i === j;
        t.setAttribute("aria-selected", on ? "true" : "false");
        t.tabIndex = on ? 0 : -1;
        views[j].hidden = !on;
      });
      if (focus) tabs[i].focus();
    };
    tabs.forEach(function (t, i) {
      t.addEventListener("click", function () { select(i, false); });
      t.addEventListener("keydown", function (e) {
        var k = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: tabs.length - 1 }[e.key];
        if (k === undefined) return;
        e.preventDefault();
        select((k + tabs.length) % tabs.length, true);
      });
    });
    base.insertBefore(list, views[0]);
    base.setAttribute("data-tabs", "");
    var hash = window.location.hash.slice(1), first = 0;
    views.forEach(function (v, i) { if (v.id === hash) first = i; });
    select(first, false);
  });

  /* ---- Wide tables scroll horizontally ---- */
  $$(".content table").forEach(function (t) {
    var p = t.parentNode;
    if (p.classList && p.classList.contains("table-wrap")) return;
    var w = document.createElement("div");
    w.className = "table-wrap";
    p.insertBefore(w, t);
    w.appendChild(t);
    if (w.scrollWidth > w.clientWidth + 1) {
      // A keyboard user can scroll a region that can get focus.
      w.setAttribute("tabindex", "0");
      w.setAttribute("role", "region");
      var cap = t.querySelector("caption");
      w.setAttribute("aria-label", cap ? cap.textContent : "Table");
    }
  });

  // Task check boxes: give each one a name that tells its status.
  var TASK = { " ": "Not done", x: "Done", X: "Done", "-": "Cancelled", "/": "In progress", ">": "Forwarded", "<": "Scheduled", "!": "Important", "?": "Question", "*": "Star" };
  $$(".task-list-item input[type=checkbox]").forEach(function (box) {
    if (box.hasAttribute("aria-label") || box.labels && box.labels.length) return;
    var item = box.closest(".task-list-item"), c = item && item.getAttribute("data-task");
    box.setAttribute("aria-label", TASK[c] || (c ? "Status " + c : "Task"));
  });

  // A keyboard user can scroll a code block or a formula that is too wide.
  $$(".content pre, .content .math-display").forEach(function (el) {
    if (el.scrollWidth > el.clientWidth + 1 && !el.hasAttribute("tabindex")) el.setAttribute("tabindex", "0");
  });

  /* ---- Copy buttons on code blocks ---- */
  if (navigator.clipboard && window.isSecureContext) {
    $$(".code-block").forEach(function (block) {
      var code = $("code", block);
      if (!code) return;
      var btn = document.createElement("button");
      btn.type = "button";
      btn.className = "code-copy";
      btn.textContent = "Copy";
      btn.setAttribute("aria-label", "Copy code");
      var timer;
      btn.addEventListener("click", function () {
        navigator.clipboard.writeText(code.textContent).then(function () {
          btn.textContent = "Copied";
        }, function () {
          btn.textContent = "Not copied";
        }).then(function () {
          clearTimeout(timer);
          timer = setTimeout(function () { btn.textContent = "Copy"; }, 2000);
        });
      });
      block.classList.add("has-copy");
      block.appendChild(btn);
    });
  }

  /* ---- Table of contents ---- */
  var toc = $(".toc");
  if (toc) {
    var wide = window.matchMedia && window.matchMedia("(min-width: 75em)");
    if (wide && !wide.matches) toc.open = false;
    var links = $$('a[href^="#"]', toc);
    var items = [];
    links.forEach(function (a) {
      var id;
      try { id = decodeURIComponent(a.getAttribute("href").slice(1)); } catch (e) { return; }
      var h = document.getElementById(id);
      if (h) items.push({ a: a, h: h });
    });
    var active = null, ticking = false;
    var spy = function () {
      ticking = false;
      var line = 120, cur = null;
      for (var i = 0; i < items.length; i++) {
        if (items[i].h.getBoundingClientRect().top <= line) cur = items[i];
        else break;
      }
      if (cur !== active) {
        if (active) active.a.classList.remove("is-active");
        if (cur) cur.a.classList.add("is-active");
        active = cur;
      }
    };
    if (items.length) {
      window.addEventListener("scroll", function () {
        if (!ticking) { ticking = true; window.requestAnimationFrame(spy); }
      }, { passive: true });
      spy();
    }
  }
})();
