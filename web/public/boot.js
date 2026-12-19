// Applies the stored theme before the first paint, so a page never flashes in
// the wrong theme. The server's Content-Security-Policy forbids inline
// scripts, so this is a file. index.html loads it in the head, without
// "defer" or "async", on purpose.
//
// Keep the keys and the rules the same as src/app/prefs.tsx. A test compares
// the two.
(function () {
  var choice = null;
  try {
    var fromQuery = new URLSearchParams(window.location.search).get("theme");
    if (fromQuery === "system" || fromQuery === "linen" || fromQuery === "cast-iron") {
      choice = fromQuery;
    } else {
      choice = window.localStorage.getItem("spork.theme");
    }
  } catch (error) {
    // Storage can be refused. The system theme applies.
    choice = null;
  }
  if (choice === "linen" || choice === "cast-iron") {
    var root = document.documentElement;
    root.setAttribute("data-theme", choice);
    // The style sheet may arrive after the first paint. Until then the
    // browser paints its own canvas, and this gives it the stored theme.
    root.style.setProperty("color-scheme", choice === "linen" ? "light" : "dark");
  }
})();
