/* semiotics built-in theme: the graph layout in a Web Worker (GRAPH-9).
   The page stays responsive while d3-force (ISC license) moves the nodes.
   Message in:  { d3: url, n: node count, edges: Int32Array, degree: Int32Array, big: bool }
   Messages out: Float32Array of x, y for each node, then { done: true }. */
"use strict";
self.onmessage = function (e) {
  var m = e.data;
  if (m.stop) { self.close(); return; }
  importScripts(m.d3);
  var d3 = self.d3;
  var nodes = [];
  for (var i = 0; i < m.n; i++) nodes.push({ index: i });
  var links = [];
  for (var j = 0; j < m.edges.length; j += 2) links.push({ source: m.edges[j], target: m.edges[j + 1] });
  var sim = d3.forceSimulation(nodes)
    .force("link", d3.forceLink(links).distance(40).strength(0.4))
    .force("charge", d3.forceManyBody().strength(m.big ? -25 : -80).theta(0.9).distanceMax(m.big ? 300 : 600))
    .force("x", d3.forceX(0).strength(0.04))
    .force("y", d3.forceY(0).strength(0.04))
    .stop();
  var buf = new Float32Array(m.n * 2);
  function send() {
    for (var k = 0; k < m.n; k++) {
      buf[2 * k] = nodes[k].x;
      buf[2 * k + 1] = nodes[k].y;
    }
    self.postMessage(buf);
  }
  var ticks = 0;
  var max = 300;
  function step() {
    var t0 = Date.now();
    // Send the first positions soon, then about 30 times each second.
    while (Date.now() - t0 < 30 && ticks < max && sim.alpha() > sim.alphaMin()) {
      sim.tick();
      ticks++;
    }
    send();
    if (ticks < max && sim.alpha() > sim.alphaMin()) setTimeout(step, 0);
    else self.postMessage({ done: true });
  }
  step();
};
