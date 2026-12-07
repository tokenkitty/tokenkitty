// Applies the saved theme before the page draws, so dark mode never flashes
// white. A file, not an inline script, so a strict Content-Security-Policy
// (script-src 'self') still allows it. The app keeps it in sync (src/lib/theme.ts).
try {
  var t = localStorage.getItem("tk-theme");
  if (t === "light" || t === "dark") document.documentElement.setAttribute("data-theme", t);
} catch (e) {
  // storage blocked: follow the system
}
