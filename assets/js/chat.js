// Behavior of the chat pages: copy buttons, Enter to send, a transcript that
// follows a streamed reply while the member reads its end, Ctrl K to search,
// a draft kept per conversation and a deletion that can be undone. Forms and
// links still work without it.
(function () {
  "use strict";

  // How close to the end the transcript must be to follow new text.
  var FOLLOW_MARGIN = 80;
  // Drafts stay in this browser only, by account and composer action, until
  // the server accepts them. SENT_KEY names the draft a composer just posted.
  var DRAFTS_KEY = "chat-drafts";
  var SENT_KEY = "chat-draft-sent";
  // How long a deletion can be undone before it is sent.
  var UNDO_DELAY = 8000;

  // Storage can throw when the browser blocks it: drafts are then not kept.
  function readDrafts() {
    try {
      return JSON.parse(window.localStorage.getItem(DRAFTS_KEY) || "{}") || {};
    } catch (error) {
      return {};
    }
  }

  function writeDrafts(drafts) {
    try {
      if (Object.keys(drafts).length === 0) {
        window.localStorage.removeItem(DRAFTS_KEY);
      } else {
        window.localStorage.setItem(DRAFTS_KEY, JSON.stringify(drafts));
      }
    } catch (error) {
      // Blocked storage keeps no draft.
    }
  }

  // A draft belongs to the signed-in account, so another account of this
  // browser never finds it.
  function accountKey(action) {
    var account = document.querySelector("[data-account]");
    return account && action ? account.getAttribute("data-account") + " " + action : null;
  }

  function draftKey(textarea) {
    return textarea.form ? accountKey(textarea.form.getAttribute("action")) : null;
  }

  function markSent(key) {
    try {
      window.sessionStorage.setItem(SENT_KEY, key);
    } catch (error) {
      // The draft is then kept until the member clears the field.
    }
  }

  function takeSent() {
    try {
      var key = window.sessionStorage.getItem(SENT_KEY);
      window.sessionStorage.removeItem(SENT_KEY);
      return key;
    } catch (error) {
      return null;
    }
  }

  function saveDraft(textarea) {
    var key = draftKey(textarea);
    if (!key) {
      return;
    }
    var drafts = readDrafts();
    if (textarea.value.trim() === "") {
      delete drafts[key];
    } else {
      drafts[key] = textarea.value;
    }
    writeDrafts(drafts);
  }

  function forgetDraft(key) {
    if (!key) {
      return;
    }
    var drafts = readDrafts();
    delete drafts[key];
    writeDrafts(drafts);
  }

  // A draft the server gave back, after a refusal, wins over the stored one
  // and is stored in its place.
  function restoreDraft(root) {
    root.querySelectorAll("[data-composer] textarea").forEach(function (textarea) {
      if (textarea.value !== "") {
        saveDraft(textarea);
        return;
      }
      var draft = readDrafts()[draftKey(textarea)];
      if (draft && !textarea.disabled) {
        textarea.value = draft;
      }
    });
  }

  // The composer posts without htmx. The server shows a message in the thread
  // only once it stored it, so the posted draft is forgotten only when the
  // next page ends with it; an error, a lost connection or a new sign-in
  // keeps it.
  function settleSentDraft() {
    var sent = takeSent();
    var draft = sent ? readDrafts()[sent] : undefined;
    if (draft === undefined) {
      return;
    }
    var messages = document.querySelectorAll("[data-thread] [data-user-message] [data-message-text]");
    var last = messages.length > 0 ? messages[messages.length - 1].textContent : null;
    if (last !== null && normalizeText(last) === normalizeText(draft)) {
      forgetDraft(sent);
    }
  }

  function normalizeText(text) {
    return text.replace(/\r\n?/g, "\n").trim();
  }

  function toast(text, action) {
    if (!window.templ || !window.templ.toast) {
      return;
    }
    var options = { title: text, timeout: 4500 };
    if (action) {
      options.timeout = UNDO_DELAY;
      options.actionProps = { children: action.label, onClick: action.run };
    }
    window.templ.toast.add(options);
  }

  // A boosted link keeps this script's state, which a pending deletion needs;
  // without one, the page loads in full. Below md the sidebar links live in
  // its sheet, so the link is looked up in the whole page.
  function navigate(href) {
    var links = document.querySelectorAll('a[href="' + href + '"]');
    for (var i = 0; i < links.length; i++) {
      if (!links[i].closest('[hx-boost="false"]')) {
        links[i].click();
        return;
      }
    }
    window.location.assign(href);
  }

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

  document.addEventListener("input", function (event) {
    if (event.target.matches("[data-composer] textarea")) {
      saveDraft(event.target);
    }
  });

  // A sent message stays a draft until the next page shows the server
  // accepted it; Stop keeps it.
  document.addEventListener("submit", function (event) {
    var form = event.target;
    if (form.matches("[data-composer]")) {
      var submitter = event.submitter;
      var key = accountKey(form.getAttribute("action"));
      if (key && (!submitter || !submitter.hasAttribute("formaction"))) {
        markSent(key);
      }
    } else if (form.getAttribute("action") === "/sign-out") {
      writeDrafts({});
    }
  });

  // Signing out leaves no draft in this browser; the account menu submits
  // its form from a script, which raises no submit event.
  document.addEventListener("click", function (event) {
    if (event.target instanceof Element && event.target.closest("[data-sign-out]")) {
      writeDrafts({});
    }
  });

  // Ctrl K, or Cmd K, opens the search.
  document.addEventListener("keydown", function (event) {
    if ((event.ctrlKey || event.metaKey) && !event.shiftKey && !event.altKey && event.key.toLowerCase() === "k") {
      var search = document.querySelector("[data-open-search]");
      if (search) {
        event.preventDefault();
        search.click();
      }
    }
  });

  // A confirmed deletion waits UNDO_DELAY with the conversation hidden, then
  // is posted; leaving the page posts it at once.
  var pendingDelete = null;

  function hidePendingDelete() {
    if (pendingDelete) {
      document.querySelectorAll('[data-conversation-item="' + pendingDelete.id + '"]').forEach(function (item) {
        item.hidden = true;
      });
    }
  }

  function sendDelete(keepalive) {
    if (!pendingDelete) {
      return;
    }
    var deletion = pendingDelete;
    pendingDelete = null;
    window.clearTimeout(deletion.timer);
    fetch(deletion.action, { method: "POST", credentials: "same-origin", keepalive: keepalive === true, redirect: "manual" }).then(
      function (response) {
        if (response.type !== "opaqueredirect" && !response.ok) {
          throw new Error(String(response.status));
        }
        forgetDraft(deletion.draftKey);
        document.querySelectorAll('[data-conversation-item="' + deletion.id + '"]').forEach(function (item) {
          item.remove();
        });
      }
    ).catch(function () {
      document.querySelectorAll('[data-conversation-item="' + deletion.id + '"]').forEach(function (item) {
        item.hidden = false;
      });
      toast("La conversation n'a pas pu être supprimée. Réessayez.");
    });
  }

  document.addEventListener("submit", function (event) {
    var form = event.target;
    if (!form.matches("[data-delete-form]") || !window.fetch) {
      return;
    }
    event.preventDefault();
    // A deletion still pending is posted before this one replaces it.
    sendDelete();
    var action = form.getAttribute("action");
    var conversation = action.replace(/\/delete$/, "");
    pendingDelete = {
      action: action,
      draftKey: accountKey(conversation + "/messages"),
      conversation: conversation,
      id: conversation.split("/").pop(),
      timer: window.setTimeout(sendDelete, UNDO_DELAY)
    };
    hidePendingDelete();
    navigate(conversation.replace(/\/[^/]+$/, ""));
    toast("Conversation supprimée", {
      label: "Annuler",
      run: function () {
        if (!pendingDelete || pendingDelete.conversation !== conversation) {
          return;
        }
        window.clearTimeout(pendingDelete.timer);
        var id = pendingDelete.id;
        pendingDelete = null;
        document.querySelectorAll('[data-conversation-item="' + id + '"]').forEach(function (item) {
          item.hidden = false;
        });
        navigate(conversation);
      }
    });
  });

  window.addEventListener("pagehide", function () {
    sendDelete(true);
  });

  // A boosted navigation loads a conversation without a page load: it opens
  // at its end as well.
  document.addEventListener("htmx:load", function (event) {
    showCopyButtons(event.target);
    restoreDraft(event.target);
    hidePendingDelete();
    if (event.target.matches("[data-thread]") || event.target.querySelector("[data-thread]")) {
      scrollToEnd();
    }
  });

  function start() {
    showCopyButtons(document);
    settleSentDraft();
    restoreDraft(document);
    scrollToEnd();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", start);
  } else {
    start();
  }
})();
