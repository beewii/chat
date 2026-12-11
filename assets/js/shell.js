// Behavior of the application shell: the theme kept in this browser, the
// account menu actions, the organization switcher and the pages boosted
// requests answer with an error status. Links and forms still work without
// it.
(function () {
  "use strict";

  var SETTINGS_KEY = "chat-settings";
  var FLASH_KEY = "chat-flash";

  // The translated copy of the page, rendered by the server.
  function message(key) {
    var element = document.getElementById("client-messages");
    if (!element) {
      return key;
    }
    try {
      return JSON.parse(element.textContent)[key] || key;
    } catch (error) {
      return key;
    }
  }

  // Storage is named rather than passed: reading window.localStorage itself
  // throws when the browser blocks it, and a setting must never stop a
  // navigation.
  function read(storage, key, fallback) {
    try {
      var value = window[storage].getItem(key);
      return value ? JSON.parse(value) : fallback;
    } catch (error) {
      return fallback;
    }
  }

  function write(storage, key, value) {
    try {
      window[storage].setItem(key, JSON.stringify(value));
    } catch (error) {
      // Private windows and blocked storage keep the defaults.
    }
  }

  function remove(storage, key) {
    try {
      window[storage].removeItem(key);
    } catch (error) {
      // Nothing stored.
    }
  }

  function setTheme(preference) {
    var settings = read("localStorage", SETTINGS_KEY, {}) || {};
    settings.themePref = preference;
    write("localStorage", SETTINGS_KEY, settings);
    document.documentElement.classList.toggle("dark", preference === "dark");
  }

  function toast(text) {
    if (window.templ && window.templ.toast) {
      window.templ.toast.add({ title: text, timeout: 4500 });
    }
  }

  // A flash survives one navigation, for the toast that confirms it.
  function showFlash() {
    var text = read("sessionStorage", FLASH_KEY, null);
    if (!text) {
      return;
    }
    remove("sessionStorage", FLASH_KEY);
    toast(text);
  }

  document.addEventListener("click", function (event) {
    if (!(event.target instanceof Element)) {
      return;
    }
    var target = event.target.closest("[data-toggle-theme], [data-sign-out], [data-locale], [data-slot='dropdown-menu-radio-item'][data-href]");
    if (!target) {
      return;
    }
    if (target.matches("[data-toggle-theme]")) {
      setTheme(document.documentElement.classList.contains("dark") ? "light" : "dark");
    } else if (target.matches("[data-locale]")) {
      var localeForm = document.getElementById("locale-form");
      if (localeForm) {
        localeForm.elements.locale.value = target.getAttribute("data-locale");
        localeForm.submit();
      }
    } else if (target.matches("[data-sign-out]")) {
      var form = document.getElementById("sign-out-form");
      if (form) {
        form.submit();
      }
    } else {
      var name = target.querySelector("[data-organization-name]");
      if (name) {
        write("sessionStorage", FLASH_KEY, message("client.shell.organization_switched").replace("{name}", function () {
          return name.textContent;
        }));
      }
      window.location.assign(target.getAttribute("data-href"));
    }
  });

  // Collapsing the sidebar from its own button hides that button, so focus
  // moves to the visible button that brings the sidebar back.
  document.addEventListener("click", function (event) {
    if (!(event.target instanceof Element) || !event.target.closest("[data-slot='sidebar-container'] [data-templ-sidebar-trigger]")) {
      return;
    }
    window.setTimeout(function () {
      var reopen = document.querySelector("#contenu [data-templ-sidebar-trigger]");
      if (reopen && reopen.offsetParent !== null) {
        reopen.focus();
      }
    }, 0);
  });

  // A boosted form or link answered with an error page, such as a refused
  // message, shows that page, as the browser would without htmx. Any other
  // failure leaves the page, and what the member typed, as it was, and says
  // the request did not go through.
  document.addEventListener("htmx:beforeSwap", function (event) {
    var type = event.detail.xhr.getResponseHeader("Content-Type") || "";
    if (event.detail.boosted && event.detail.xhr.status >= 400 && type.indexOf("text/html") === 0) {
      event.detail.shouldSwap = true;
      event.detail.isError = false;
    }
  });

  ["htmx:responseError", "htmx:sendError"].forEach(function (name) {
    document.addEventListener(name, function () {
      toast(message("client.shell.request_failed"));
    });
  });

  htmx.onLoad(function () {
    showFlash();
  });
})();
