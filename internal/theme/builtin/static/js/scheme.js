/* semiotics: applies the color scheme of the visitor before the page shows (DEF-2).
   This file loads without defer in <head>, so the page does not flash. */
(function () {
  var root = document.documentElement;
  root.className += (root.className ? " " : "") + "js";
  try {
    var s = localStorage.getItem("semiotics-scheme");
    if (s === "light" || s === "dark") root.setAttribute("data-scheme", s);
  } catch (e) { /* storage is not available */ }
})();
