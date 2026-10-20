// Applies the stored theme before the first paint, so a page never flashes
// the wrong one. shell.js owns the setting afterwards.
(function () {
  var settings = {};
  try {
    settings = JSON.parse(window.localStorage.getItem("chat-settings") || "{}") || {};
  } catch (error) {
    settings = {};
  }
  var preference = settings.themePref || "system";
  var dark = preference === "dark" || (preference === "system" && window.matchMedia("(prefers-color-scheme: dark)").matches);
  document.documentElement.classList.toggle("dark", dark);
})();
