// Behavior of the chat pages: copy buttons, Enter to send, and a transcript
// that follows a streamed reply while the member reads its end. Forms and
// links still work without it.
(function () {
  "use strict";

  // How close to the end the transcript must be to follow new text.
  var FOLLOW_MARGIN = 80;

  function announce(text) {
    var region = document.querySelector("[data-live-polite]");
    if (region) {
      region.textContent = "";
      window.setTimeout(function () {
        region.textContent = text;
      }, 50);
    }
  }

  // Copy buttons need JavaScript, so they are hidden until it runs.
  function showCopyButtons(root) {
    root.querySelectorAll("[data-copy-message][hidden], [data-copy-code][hidden]").forEach(function (button) {
      button.hidden = false;
    });
  }

  function copiedText(button) {
    if (button.hasAttribute("data-copy-code")) {
      var code = button.closest("[data-code-block]").querySelector("pre");
      return code ? code.innerText : "";
    }
    var text = button.closest("article").querySelector("[data-message-text]");
    if (!text) {
      return "";
    }
    // The caption of a code block, with its own copy button, is no part of
    // the reply; innerText leaves out what is not displayed.
    var captions = text.querySelectorAll("[data-code-block] figcaption");
    captions.forEach(function (caption) {
      caption.style.display = "none";
    });
    var copied = text.innerText;
    captions.forEach(function (caption) {
      caption.style.display = "";
    });
    return copied;
  }

  function copy(button) {
    if (!navigator.clipboard) {
      return;
    }
    navigator.clipboard.writeText(copiedText(button)).then(
      function () {
        announce("Copié dans le presse-papiers.");
      },
      function () {
        announce("La copie a échoué.");
      }
    );
  }

  function transcript() {
    var thread = document.querySelector("[data-thread]");
    return thread ? thread.parentElement : null;
  }

  function nearEnd(scroller) {
    return scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < FOLLOW_MARGIN;
  }

  function scrollToEnd() {
    var scroller = transcript();
    if (scroller) {
      scroller.scrollTop = scroller.scrollHeight;
    }
  }

  document.addEventListener("click", function (event) {
    var button = event.target.closest("[data-copy-message], [data-copy-code]");
    if (button) {
      copy(button);
    }
  });

  // Enter sends and Shift+Enter adds a line, except while composing text
  // with an input method.
  document.addEventListener("keydown", function (event) {
    if (event.key !== "Enter" || event.shiftKey || event.isComposing || !event.target.matches("[data-composer] textarea")) {
      return;
    }
    var send = event.target.form.querySelector("[data-send]");
    if (send && !send.disabled) {
      event.preventDefault();
      event.target.form.requestSubmit(send);
    }
  });

  // A conversation opens at its end; a streamed fragment keeps it there
  // unless the member scrolled up to read.
  var following = true;
  document.addEventListener("htmx:sseBeforeMessage", function () {
    var scroller = transcript();
    following = scroller !== null && nearEnd(scroller);
  });
  document.addEventListener("htmx:sseMessage", function () {
    if (following) {
      scrollToEnd();
    }
  });

  // A reconnected stream replays the reply from its start.
  document.addEventListener("htmx:sseOpen", function (event) {
    var text = event.target.querySelector("[data-stream-text]");
    if (text) {
      text.textContent = "";
    }
  });

  // A finished stream swaps the idle composer in; it keeps the draft the
  // member could not send while the reply generated.
  document.addEventListener("htmx:oobBeforeSwap", function (event) {
    if (!event.target.matches("[data-composer]")) {
      return;
    }
    var draft = event.target.querySelector("textarea");
    var textarea = event.detail.fragment.querySelector("textarea");
    if (draft && textarea && draft.value !== "") {
      textarea.textContent = draft.value;
    }
  });

  // A boosted navigation loads a conversation without a page load: it opens
  // at its end as well.
  document.addEventListener("htmx:load", function (event) {
    showCopyButtons(event.target);
    if (event.target.matches("[data-thread]") || event.target.querySelector("[data-thread]")) {
      scrollToEnd();
    }
  });

  function start() {
    showCopyButtons(document);
    scrollToEnd();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", start);
  } else {
    start();
  }
})();
