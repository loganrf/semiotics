/* semiotics built-in theme: graph view (spec section 12.7).
   main.js loads this file when a graph area is visible for the first time
   (GRAPH-6). The layout runs in a Web Worker (graph-worker.js) with the
   vendored d3-force (ISC license, decision D17). This file draws the graph
   on a canvas, so the page stays responsive (GRAPH-9).

   Controls (GRAPH-7):
   - Mouse or touch: drag the background to move, wheel or pinch to zoom,
     click a node to open the note.
   - Keyboard, with the focus on the graph: arrow keys select the next node
     in that direction, Enter opens the selected note, Shift+arrow keys move
     the graph, + and - zoom, 0 shows all nodes. */
(function () {
  "use strict";
  if (!window.Worker || !window.fetch) return;

  var cache = {};

  function load(url, done) {
    if (cache[url]) {
      cache[url].then(done);
      return;
    }
    cache[url] = fetch(url, { credentials: "same-origin" })
      .then(function (r) {
        if (!r.ok) throw new Error("status " + r.status);
        return r.json();
      });
    cache[url].then(done, function () { /* the graph area stays empty */ });
  }

  function css(el, name, fallback) {
    var v = getComputedStyle(el).getPropertyValue(name).trim();
    return v || fallback;
  }

  /* Keep the nodes at a distance of depth links or less from the current
     note, in the two directions (GRAPH-5). */
  function localGraph(data, currentURL, depth) {
    var byURL = {};
    data.nodes.forEach(function (n) { byURL[n.url] = n; });
    var cur = byURL[currentURL];
    if (!cur) return null;
    var adj = {};
    data.edges.forEach(function (e) {
      (adj[e.source] = adj[e.source] || []).push(e.target);
      (adj[e.target] = adj[e.target] || []).push(e.source);
    });
    var dist = {};
    dist[cur.id] = 0;
    var queue = [cur.id];
    while (queue.length) {
      var id = queue.shift();
      if (dist[id] >= depth) continue;
      (adj[id] || []).forEach(function (o) {
        if (dist[o] === undefined) {
          dist[o] = dist[id] + 1;
          queue.push(o);
        }
      });
    }
    return {
      nodes: data.nodes.filter(function (n) { return dist[n.id] !== undefined; }),
      edges: data.edges.filter(function (e) { return dist[e.source] !== undefined && dist[e.target] !== undefined; })
    };
  }

  function Graph(box, data, currentURL, workerURL, d3URL) {
    var canvas = box.querySelector("canvas");
    var status = box.querySelector(".graph-status");
    var ctx = canvas.getContext("2d");
    var nodes = data.nodes.map(function (n) {
      return { id: n.id, url: n.url, title: n.title, degree: 0, current: n.url === currentURL };
    });
    var index = {};
    nodes.forEach(function (n) { index[n.id] = n; });
    var links = [];
    data.edges.forEach(function (e) {
      if (index[e.source] && index[e.target]) {
        links.push({ source: index[e.source], target: index[e.target] });
        index[e.source].degree++;
        index[e.target].degree++;
      }
    });
    var view = { x: 0, y: 0, k: 1 };
    var selected = null;
    var hover = null;
    var width = 0, height = 0, ratio = 1;
    var colors = {};
    var big = nodes.length > 1000;

    function radius(n) {
      return big ? 1.5 + Math.min(4, Math.sqrt(n.degree) / 2) : 3 + Math.min(6, Math.sqrt(n.degree));
    }

    function readColors() {
      colors.edge = css(box, "--graph-edge", "#8c959f");
      colors.node = css(box, "--graph-node", "#59636e");
      colors.current = css(box, "--graph-current", "#0b57d0");
      colors.text = css(box, "--graph-text", "#1f2328");
      colors.focus = css(box, "--focus", "#0b57d0");
      colors.bg = css(box, "--bg", "#ffffff");
    }

    function resize() {
      ratio = window.devicePixelRatio || 1;
      width = canvas.clientWidth;
      height = canvas.clientHeight;
      canvas.width = Math.round(width * ratio);
      canvas.height = Math.round(height * ratio);
      draw();
    }

    function toScreen(n) {
      return { x: width / 2 + (n.x - view.x) * view.k, y: height / 2 + (n.y - view.y) * view.k };
    }

    function toWorld(px, py) {
      return { x: view.x + (px - width / 2) / view.k, y: view.y + (py - height / 2) / view.k };
    }

    function draw() {
      ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
      ctx.clearRect(0, 0, width, height);
      if (!updates) return; // no positions yet
      ctx.save();
      ctx.translate(width / 2, height / 2);
      ctx.scale(view.k, view.k);
      ctx.translate(-view.x, -view.y);
      ctx.lineWidth = 1 / view.k;
      ctx.strokeStyle = colors.edge;
      ctx.globalAlpha = big ? 0.35 : 0.6;
      ctx.beginPath();
      links.forEach(function (l) {
        ctx.moveTo(l.source.x, l.source.y);
        ctx.lineTo(l.target.x, l.target.y);
      });
      ctx.stroke();
      ctx.globalAlpha = 1;
      nodes.forEach(function (n) {
        ctx.beginPath();
        ctx.arc(n.x, n.y, radius(n), 0, 2 * Math.PI);
        ctx.fillStyle = n.current ? colors.current : colors.node;
        ctx.fill();
      });
      [selected, hover].forEach(function (n) {
        if (!n) return;
        ctx.beginPath();
        ctx.arc(n.x, n.y, radius(n) + 3 / view.k, 0, 2 * Math.PI);
        ctx.lineWidth = 2 / view.k;
        ctx.strokeStyle = colors.focus;
        ctx.stroke();
      });
      ctx.restore();
      // Labels: all labels when there is space, else the important ones.
      ctx.font = "12px " + css(box, "--font", "sans-serif");
      ctx.textAlign = "center";
      ctx.textBaseline = "top";
      var showAll = view.k * Math.sqrt((width * height) / Math.max(1, nodes.length)) > 90;
      nodes.forEach(function (n) {
        if (!(showAll || n.current || n === selected || n === hover)) return;
        var p = toScreen(n);
        if (p.x < -50 || p.y < -20 || p.x > width + 50 || p.y > height + 20) return;
        var y = p.y + radius(n) * view.k + 3;
        ctx.lineWidth = 3;
        ctx.strokeStyle = colors.bg;
        ctx.strokeText(n.title, p.x, y);
        ctx.fillStyle = colors.text;
        ctx.fillText(n.title, p.x, y);
      });
    }

    function nodeAt(px, py) {
      var w = toWorld(px, py);
      var best = null, bestD = Infinity;
      nodes.forEach(function (n) {
        var dx = n.x - w.x, dy = n.y - w.y;
        var d = dx * dx + dy * dy;
        var r = radius(n) + 4 / view.k;
        if (d < r * r && d < bestD) { best = n; bestD = d; }
      });
      return best;
    }

    function fit() {
      if (!nodes.length) return;
      var x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
      nodes.forEach(function (n) {
        x0 = Math.min(x0, n.x); y0 = Math.min(y0, n.y);
        x1 = Math.max(x1, n.x); y1 = Math.max(y1, n.y);
      });
      view.x = (x0 + x1) / 2;
      view.y = (y0 + y1) / 2;
      view.k = Math.max(0.05, Math.min(2, 0.85 * Math.min(width / (x1 - x0 + 40), height / (y1 - y0 + 40))));
      draw();
    }

    function zoom(f, px, py) {
      if (px === undefined) { px = width / 2; py = height / 2; }
      var before = toWorld(px, py);
      view.k = Math.max(0.05, Math.min(8, view.k * f));
      var after = toWorld(px, py);
      view.x += before.x - after.x;
      view.y += before.y - after.y;
      draw();
    }

    function announce(n) {
      if (status && n) status.textContent = n.title + (n.current ? " (this page)" : "");
    }

    function open(n) {
      if (n && !n.current) window.location.href = n.url;
    }

    /* Arrow keys: the nearest node in the direction of the key. */
    function move(dx, dy) {
      var from = selected || nodes.filter(function (n) { return n.current; })[0] || nodes[0];
      if (!selected) { selected = from; announce(from); draw(); return; }
      var best = null, bestS = Infinity;
      nodes.forEach(function (n) {
        if (n === from) return;
        var vx = n.x - from.x, vy = n.y - from.y;
        var along = vx * dx + vy * dy;
        if (along <= 0) return;
        var across = Math.abs(vx * dy - vy * dx);
        var s = along + 2 * across;
        if (s < bestS) { best = n; bestS = s; }
      });
      if (best) {
        selected = best;
        var p = toScreen(best);
        if (p.x < 20 || p.y < 20 || p.x > width - 20 || p.y > height - 20) { view.x = best.x; view.y = best.y; }
        announce(best);
        draw();
      }
    }

    // Pointer: pan, pinch, and click.
    var pointers = {};
    var drag = null;
    canvas.addEventListener("pointerdown", function (e) {
      canvas.setPointerCapture(e.pointerId);
      pointers[e.pointerId] = { x: e.offsetX, y: e.offsetY };
      drag = { x: e.offsetX, y: e.offsetY, vx: view.x, vy: view.y, moved: false };
    });
    canvas.addEventListener("pointermove", function (e) {
      var ids = Object.keys(pointers);
      if (ids.length === 2 && pointers[e.pointerId]) {
        var other = pointers[ids[0] == e.pointerId ? ids[1] : ids[0]];
        var prev = pointers[e.pointerId];
        var d0 = Math.hypot(prev.x - other.x, prev.y - other.y);
        var d1 = Math.hypot(e.offsetX - other.x, e.offsetY - other.y);
        pointers[e.pointerId] = { x: e.offsetX, y: e.offsetY };
        if (d0 > 0) zoom(d1 / d0, (e.offsetX + other.x) / 2, (e.offsetY + other.y) / 2);
        if (drag) drag.moved = true;
        return;
      }
      if (drag && pointers[e.pointerId]) {
        var mx = e.offsetX - drag.x, my = e.offsetY - drag.y;
        if (Math.abs(mx) + Math.abs(my) > 3) drag.moved = true;
        view.x = drag.vx - mx / view.k;
        view.y = drag.vy - my / view.k;
        draw();
        return;
      }
      var h = nodeAt(e.offsetX, e.offsetY);
      if (h !== hover) {
        hover = h;
        canvas.style.cursor = h ? "pointer" : "";
        draw();
      }
    });
    function up(e) {
      delete pointers[e.pointerId];
      if (drag && !drag.moved && Object.keys(pointers).length === 0) {
        open(nodeAt(e.offsetX, e.offsetY));
      }
      if (Object.keys(pointers).length === 0) drag = null;
    }
    canvas.addEventListener("pointerup", up);
    canvas.addEventListener("pointercancel", function (e) { delete pointers[e.pointerId]; drag = null; });
    canvas.addEventListener("pointerleave", function () { if (hover) { hover = null; draw(); } });
    canvas.addEventListener("wheel", function (e) {
      e.preventDefault();
      zoom(Math.exp(-e.deltaY * (e.deltaMode ? 0.05 : 0.002)), e.offsetX, e.offsetY);
    }, { passive: false });

    canvas.addEventListener("keydown", function (e) {
      var dirs = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] };
      var d = dirs[e.key];
      if (d && e.shiftKey) {
        view.x += d[0] * 60 / view.k;
        view.y += d[1] * 60 / view.k;
        draw();
      } else if (d) {
        move(d[0], d[1]);
      } else if (e.key === "Enter" && selected) {
        open(selected);
      } else if (e.key === "+" || e.key === "=") {
        zoom(1.25);
      } else if (e.key === "-" || e.key === "_") {
        zoom(0.8);
      } else if (e.key === "0") {
        fit();
      } else {
        return;
      }
      e.preventDefault();
    });
    canvas.addEventListener("blur", function () { selected = null; draw(); });

    box.querySelectorAll("[data-graph-zoom]").forEach(function (b) {
      b.addEventListener("click", function () {
        var v = b.getAttribute("data-graph-zoom");
        if (v === "fit") fit(); else zoom(parseFloat(v));
      });
    });

    document.addEventListener("semiotics:scheme", function () { readColors(); draw(); });
    if (window.ResizeObserver) new ResizeObserver(resize).observe(canvas);
    else window.addEventListener("resize", resize);

    readColors();
    resize();

    // Layout (decision D17), in a worker. The first positions come after
    // about 30 ms; the view follows the layout for the first 20 updates.
    nodes.forEach(function (n, i) { n.i = i; n.x = 0; n.y = 0; });
    var reduce = window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    var worker = new Worker(workerURL);
    var edges = new Int32Array(links.length * 2);
    links.forEach(function (l, i) {
      edges[2 * i] = l.source.i;
      edges[2 * i + 1] = l.target.i;
    });
    var updates = 0, pending = null, frame = 0, last = null;
    function apply(buf) {
      for (var i = 0; i < nodes.length; i++) {
        nodes[i].x = buf[2 * i];
        nodes[i].y = buf[2 * i + 1];
      }
      if (++updates <= 20) fit(); else draw();
      if (updates === 1) box.setAttribute("data-layout", "running");
    }
    worker.onmessage = function (e) {
      if (e.data && e.data.done) {
        worker.terminate();
        box.setAttribute("data-layout", "done");
        if (last) { apply(last); last = null; }
        return;
      }
      last = e.data;
      if (reduce) return; // show only the final layout
      pending = e.data;
      if (!frame) {
        frame = requestAnimationFrame(function () {
          frame = 0;
          if (pending) { apply(pending); pending = null; last = null; }
        });
      }
    };
    worker.postMessage({ d3: d3URL, n: nodes.length, edges: edges, big: big });
  }

  function start(box) {
    if (box.getAttribute("data-started")) return;
    box.setAttribute("data-started", "");
    var current = box.getAttribute("data-current") || "";
    var depth = parseInt(box.getAttribute("data-depth"), 10) || 1;
    load(box.getAttribute("data-src"), function (data) {
      var g = box.getAttribute("data-mode") === "local" ? localGraph(data, current, depth) : data;
      if (!g || (box.getAttribute("data-mode") === "local" && g.nodes.length < 2)) {
        box.hidden = true; // a note without links has no local graph
        return;
      }
      var abs = function (u) { return new URL(u, document.baseURI).href; };
      new Graph(box, g, current, abs(box.getAttribute("data-worker")), abs(box.getAttribute("data-d3")));
    });
  }

  window.semioticsGraph = { start: start };
  document.querySelectorAll("[data-graph][data-visible]").forEach(start);
})();
