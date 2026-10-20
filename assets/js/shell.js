// Behavior of the application shell: the theme kept in this browser, the
// account menu actions and the organization switcher. Links and forms still
// work without it.
(function () {
  "use strict";

  var SETTINGS_KEY = "chat-settings";
  var FLASH_KEY = "chat-flash";

  function read(storage, key, fallback) {
    try {
      var value = storage.getItem(key);
      return value ? JSON.parse(value) : fallback;
    } catch (error) {
      return fallback;
    }
  }

  function write(storage, key, value) {
    try {
      storage.setItem(key, JSON.stringify(value));
    } catch (error) {
      // Private windows and blocked storage keep the defaults.
    }
  }

  function setTheme(preference) {
    var settings = read(window.localStorage, SETTINGS_KEY, {}) || {};
    settings.themePref = preference;
    write(window.localStorage, SETTINGS_KEY, settings);
    document.documentElement.classList.toggle("dark", preference === "dark");
  }

  function toast(text) {
    if (window.templ && window.templ.toast) {
      window.templ.toast.add({ title: text, timeout: 4500 });
    }
  }

  // A flash survives one navigation, for the toast that confirms it.
  function showFlash() {
    var text = read(window.sessionStorage, FLASH_KEY, null);
    if (!text) {
      return;
    }
    try {
      window.sessionStorage.removeItem(FLASH_KEY);
    } catch (error) {
      // Nothing stored.
    }
    toast(text);
  }

  document.addEventListener("click", function (event) {
    if (!(event.target instanceof Element)) {
      return;
    }
    var target = event.target.closest("[data-toggle-theme], [data-sign-out], [data-slot='dropdown-menu-radio-item'][data-href]");
    if (!target) {
      return;
    }
    if (target.matches("[data-toggle-theme]")) {
      setTheme(document.documentElement.classList.contains("dark") ? "light" : "dark");
    } else if (target.matches("[data-sign-out]")) {
      var form = document.getElementById("sign-out-form");
      if (form) {
        form.submit();
      }
    } else {
      var name = target.querySelector("[data-organization-name]");
      if (name) {
        write(window.sessionStorage, FLASH_KEY, "Organisation : " + name.textContent);
      }
      window.location.assign(target.getAttribute("data-href"));
    }
  });

  htmx.onLoad(function () {
    showFlash();
  });
})();
