// Behavior of the chat pages: copy buttons, Enter to send, a transcript that
// follows a streamed reply while the member reads its end, Ctrl K to search,
// a draft kept per conversation, a deletion that can be undone and the chips
// of the documents to attach, the model and collection pills over their
// native selects, the pseudonymization notice of the model selected and the
// notice of a switch to another model. Forms and links still work without
// it.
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
  var COPIED_DELAY = 2000;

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

  // The marker keeps the text posted, so a newer draft typed meanwhile, in
  // another tab, is not taken for it.
  function markSent(key, text) {
    try {
      window.sessionStorage.setItem(SENT_KEY, JSON.stringify({ key: key, text: text }));
    } catch (error) {
      // The draft is then kept until the member clears the field.
    }
  }

  function peekSent() {
    try {
      return JSON.parse(window.sessionStorage.getItem(SENT_KEY) || "null");
    } catch (error) {
      return null;
    }
  }

  function takeSent() {
    try {
      var sent = JSON.parse(window.sessionStorage.getItem(SENT_KEY) || "null");
      window.sessionStorage.removeItem(SENT_KEY);
      return sent;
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
  // and is stored in its place, unless it is the text sent and the member
  // edited it while the refused send posted: the edit wins.
  function restoreDraft(root) {
    root.querySelectorAll("[data-composer] textarea").forEach(function (textarea) {
      if (textarea.value !== "") {
        var key = draftKey(textarea);
        var sent = peekSent();
        if (sent && sent.key === key && sent.text === textarea.value) {
          takeSent();
          var stored = readDrafts()[key];
          if (stored && stored !== sent.text) {
            textarea.value = stored;
            return;
          }
        }
        saveDraft(textarea);
        return;
      }
      var draft = readDrafts()[draftKey(textarea)];
      if (draft && !textarea.disabled) {
        textarea.value = draft;
      }
    });
  }

  // The server tells that it stored a posted draft: an htmx post gets the
  // "chat-sent" event, a plain one, when htmx could not load, a redirect
  // with the #sent fragment. An error, a lost connection or a new sign-in
  // keeps the draft.
  function forgetSentDraft() {
    var sent = takeSent();
    if (sent && readDrafts()[sent.key] === sent.text) {
      forgetDraft(sent.key);
    }
  }

  function settleSentDraft() {
    if (window.location.hash !== "#sent") {
      takeSent();
      return;
    }
    window.history.replaceState(window.history.state, "", window.location.pathname + window.location.search);
    forgetSentDraft();
  }

  // toast shows a notice. One with an action stays UNDO_DELAY, paused while
  // hovered or focused, and calls action.close when it closes for any reason;
  // it returns false when no toast can be shown.
  function toast(text, action) {
    if (!window.templ || !window.templ.toast) {
      return false;
    }
    var options = { title: text, timeout: 4500 };
    if (action) {
      options.timeout = UNDO_DELAY;
      options.actionProps = { children: action.label, onClick: action.run };
      options.onClose = action.close;
    }
    action = action || {};
    action.id = window.templ.toast.add(options);
    return true;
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

  // message reads a string from the page's client-messages block, once, and
  // fills its {placeholders}; without the block it falls back to the key.
  var messages = null;
  function message(key, values) {
    if (messages === null) {
      var block = document.getElementById("client-messages");
      try {
        messages = block ? JSON.parse(block.textContent) || {} : {};
      } catch (error) {
        messages = {};
      }
    }
    var text = Object.prototype.hasOwnProperty.call(messages, key) ? messages[key] : key;
    Object.keys(values || {}).forEach(function (name) {
      text = text.split("{" + name + "}").join(values[name]);
    });
    return text;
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

  // Sizes as the server names them, in French "820 o", "12 Ko", "1,5 Mo".
  function fileSize(bytes) {
    if (bytes < 1024) {
      return message("client.chat.size_bytes", { size: String(bytes) });
    }
    if (bytes < 1048576) {
      return message("client.chat.size_kb", { size: String(Math.ceil(bytes / 1024)) });
    }
    var size = (bytes / 1048576).toFixed(1).replace(/\.0$/, "").replace(".", message("client.chat.decimal_separator"));
    return message("client.chat.size_mb", { size: size });
  }

  // The chips list the files the input holds, from the server's template;
  // the server alone checks their count, size and format.
  function renderChips(input) {
    var form = input.form;
    var list = form.querySelector("[data-attachment-chips]");
    var template = form.querySelector("template[data-attachment-chip]");
    if (!list || !template) {
      return;
    }
    list.replaceChildren();
    Array.prototype.forEach.call(input.files, function (file, index) {
      var chip = template.content.firstElementChild.cloneNode(true);
      chip.querySelector("[data-chip-name]").textContent = file.name;
      chip.querySelector("[data-chip-size]").textContent = fileSize(file.size);
      var remove = chip.querySelector("[data-chip-remove]");
      remove.setAttribute("aria-label", message("client.chat.remove_document", { name: file.name }));
      remove.setAttribute("data-chip-remove", String(index));
      list.appendChild(chip);
    });
  }

  function removeFile(input, index) {
    var transfer = new DataTransfer();
    var removed = input.files[index];
    Array.prototype.forEach.call(input.files, function (file, i) {
      if (i !== index) {
        transfer.items.add(file);
      }
    });
    input.files = transfer.files;
    renderChips(input);
    announce(message("client.chat.document_removed", { name: removed.name }));
    var next = input.form.querySelectorAll("[data-attachment-chips] [data-chip-remove]")[Math.min(index, input.files.length - 1)];
    (next || input.form.querySelector("[data-attach-documents]")).focus();
  }

  document.addEventListener("change", function (event) {
    if (event.target.matches("[data-composer-documents]")) {
      renderChips(event.target);
      var count = event.target.files.length;
      announce(count === 1 ? message("client.chat.attached_one") : message("client.chat.attached_other", { count: String(count) }));
    }
  });

  document.addEventListener("click", function (event) {
    var remove = event.target instanceof Element && event.target.closest("[data-attachment-chips] [data-chip-remove]");
    var input = remove && remove.form && remove.form.querySelector("[data-composer-documents]");
    if (input && !input.disabled) {
      removeFile(input, Number(remove.getAttribute("data-chip-remove")));
    }
  });

  // A reply's time is stored in UTC; it shows in the member's own time zone
  // and language, so it stays hidden without JavaScript.
  function showLocalTimes(root) {
    var format = new Intl.DateTimeFormat(document.documentElement.lang || undefined, { hour: "2-digit", minute: "2-digit" });
    root.querySelectorAll("time[data-local-time][hidden]").forEach(function (time) {
      var date = new Date(time.getAttribute("datetime"));
      if (!isNaN(date.getTime())) {
        time.textContent = format.format(date);
        time.hidden = false;
      }
    });
  }

  // A citation chip and the card of its source light up together while
  // either is hovered or focused; without JavaScript the chip still leads to
  // the card, which :target outlines.
  function citationPair(element) {
    var article = element.closest("article");
    if (!article) {
      return [];
    }
    var chip = element.closest("a.citation");
    var number = chip ? chip.getAttribute("data-citation") : element.closest(".source-card").getAttribute("data-source");
    return Array.prototype.slice.call(article.querySelectorAll('a.citation[data-citation="' + number + '"], .source-card[data-source="' + number + '"]'));
  }

  function lightCitation(event, on) {
    var target = event.target instanceof Element && event.target.closest("a.citation, .source-card");
    if (!target) {
      return;
    }
    citationPair(target).forEach(function (element) {
      element.toggleAttribute("data-active", on);
    });
  }

  ["mouseover", "focusin"].forEach(function (type) {
    document.addEventListener(type, function (event) {
      lightCitation(event, true);
    });
  });
  ["mouseout", "focusout"].forEach(function (type) {
    document.addEventListener(type, function (event) {
      lightCitation(event, false);
    });
  });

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

  // A copy shows a check in place of its icon, and Copié on a code block,
  // for COPIED_DELAY; a failed one, or one the browser offers no clipboard
  // for, as on a page not served over HTTPS, says so in a notice.
  // The toaster shows one notice at a time: while a deletion can still be
  // undone, its notice stays, and the failure is only announced.
  function copyFailed(button) {
    window.clearTimeout(button._copiedTimer);
    button.removeAttribute("data-copied");
    if (pendingDelete || !toast(message("client.chat.copy_failed"))) {
      announce(message("client.chat.copy_failed"));
    }
  }

  function copy(button) {
    if (!navigator.clipboard) {
      copyFailed(button);
      return;
    }
    navigator.clipboard.writeText(copiedText(button)).then(
      function () {
        window.clearTimeout(button._copiedTimer);
        button.setAttribute("data-copied", "");
        button._copiedTimer = window.setTimeout(function () {
          button.removeAttribute("data-copied");
        }, COPIED_DELAY);
        announce(message("client.chat.copied"));
      },
      function () {
        copyFailed(button);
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

  // A sent message stays a draft until the server says it accepted it;
  // Stop keeps it. The composer takes one send at a time: while htmx posts it
  // (htmx-request), then until the conversation it was accepted in swaps in
  // (aria-busy), a submit is stopped here, during capture, before htmx sees
  // it or its text is taken for the one sent.
  document.addEventListener("submit", function (event) {
    var form = event.target;
    if (form.matches("[data-composer]")) {
      if (form.classList.contains("htmx-request") || form.getAttribute("aria-busy") === "true") {
        event.preventDefault();
        event.stopPropagation();
        return;
      }
      var submitter = event.submitter;
      if (submitter && submitter.hasAttribute("formaction")) {
        return;
      }
      var key = accountKey(form.getAttribute("action"));
      var textarea = form.querySelector("textarea");
      if (key && textarea) {
        markSent(key, textarea.value);
      }
    } else if (form.getAttribute("action") === "/sign-out") {
      writeDrafts({});
    }
  }, true);

  // The conversation an accepted message waits for, until it swaps in.
  var sentPath = null;

  document.addEventListener("chat-sent", function (event) {
    if (event.target instanceof Element && event.target.matches("[data-composer]")) {
      event.target.setAttribute("aria-busy", "true");
    }
    sentPath = event.detail && event.detail.path;
    forgetSentDraft();
  });

  // The message is stored, so the composer that sent it never posts it again:
  // when htmx cannot load its conversation, the browser loads it, and shows
  // the server's answer whatever it is. An error page htmx swaps in replaces
  // the composer.
  ["htmx:responseError", "htmx:sendError", "htmx:timeout"].forEach(function (name) {
    document.addEventListener(name, function (event) {
      var path = event.detail.pathInfo && event.detail.pathInfo.requestPath;
      if (sentPath && path === sentPath) {
        window.location.assign(sentPath);
      }
    });
  });

  document.addEventListener("htmx:afterSettle", function (event) {
    if (event.detail.target === document.body) {
      sentPath = null;
    }
  });

  // htmx posts the composer as one form, files included, whichever button
  // submits it: Stop needs its fields only, as its formenctype says.
  document.addEventListener("htmx:configRequest", function (event) {
    var submitter = event.detail.triggeringEvent && event.detail.triggeringEvent.submitter;
    if (submitter && submitter.hasAttribute("formaction") && event.detail.formData) {
      event.detail.formData.delete("documents");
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

  // The search link and Ctrl K open the search dialog of the page. The click
  // is caught before htmx boosts the link; the link stays for direct use.
  document.addEventListener("click", function (event) {
    var link = event.target instanceof Element && event.target.closest("[data-open-search]");
    var trigger = document.querySelector("[data-search-dialog-trigger]");
    if (!link || !trigger || event.ctrlKey || event.metaKey || event.shiftKey) {
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    trigger.click();
  }, true);

  // A conversation picked in the dialog opens; Enter without a match, or
  // the footer link, searches all titles with what was typed.
  function searchAllHref(dialog) {
    var link = dialog.querySelector("[data-search-all]");
    return link ? link.getAttribute("href") : null;
  }

  // The dialog closes first, so its focus trap and scroll lock end before
  // the boosted navigation swaps the page.
  function leaveSearch(dialog, href) {
    var close = dialog.querySelector("[data-search-dialog-close]");
    if (close) {
      close.click();
    }
    window.setTimeout(function () {
      navigate(href);
    }, 0);
  }

  document.addEventListener("command-select", function (event) {
    var item = event.target.closest && event.target.closest("[data-search-href]");
    var dialog = item && item.closest("[data-search-dialog]");
    if (dialog) {
      leaveSearch(dialog, item.getAttribute("data-search-href"));
    }
  });

  document.addEventListener("click", function (event) {
    var link = event.target instanceof Element && event.target.closest("[data-search-all]");
    if (link && !event.ctrlKey && !event.metaKey && !event.shiftKey) {
      event.preventDefault();
      event.stopPropagation();
      leaveSearch(link.closest("[data-search-dialog]"), link.getAttribute("href"));
    }
  }, true);

  document.addEventListener("input", function (event) {
    if (event.target.id !== "search-dialog-query") {
      return;
    }
    var dialog = event.target.closest("[data-search-dialog]");
    var link = dialog && dialog.querySelector("[data-search-all]");
    if (link) {
      var base = link.getAttribute("href").split("?")[0];
      var query = event.target.value.trim();
      link.setAttribute("href", query ? base + "?q=" + encodeURIComponent(query) : base);
    }
  });

  document.addEventListener("keydown", function (event) {
    if (event.key !== "Enter" || event.target.id !== "search-dialog-query" || event.isComposing) {
      return;
    }
    var dialog = event.target.closest("[data-search-dialog]");
    if (dialog && !dialog.querySelector("[cmdk-item]:not([hidden])")) {
      event.preventDefault();
      leaveSearch(dialog, searchAllHref(dialog));
    }
  });

  // Supprimer, in a conversation menu, confirms in the dialog of the page,
  // named after the conversation; its form is the deferred deletion below.
  document.addEventListener("click", function (event) {
    var item = event.target instanceof Element && event.target.closest("[data-delete-conversation]");
    var trigger = document.querySelector("[data-delete-dialog-trigger]");
    var dialog = document.getElementById("delete-dialog");
    var form = dialog && dialog.querySelector("[data-delete-form]");
    if (!item || !trigger || !form) {
      return;
    }
    event.preventDefault();
    form.setAttribute("action", item.getAttribute("data-delete-conversation") + "/delete");
    dialog.querySelector("[data-delete-dialog-title]").textContent = message("conversation.delete_named", { title: item.getAttribute("data-title") });
    trigger.click();
  });

  // Renommer turns the title, in the sidebar entry or the header, into a
  // selected field: Enter or leaving it saves, Escape cancels, and the
  // server's refusal shows under it. The rename page stays the fallback.
  document.addEventListener("click", function (event) {
    var item = event.target instanceof Element && event.target.closest("[data-rename-conversation]");
    if (!item || !window.fetch || !window.DOMParser) {
      return;
    }
    var id = item.getAttribute("data-rename-conversation");
    var entry = item.closest("[data-conversation-item]");
    var title = entry
      ? entry.querySelector('[data-slot="sidebar-menu-button"] span')
      : document.querySelector('[data-conversation-heading="' + id + '"]');
    if (!title) {
      return;
    }
    event.preventDefault();
    window.setTimeout(function () {
      renameInPlace(title, id, item.getAttribute("href").replace(/\/rename$/, ""));
    }, 0);
  });

  function renameInPlace(title, id, conversation) {
    var previous = title.textContent;
    var field = document.createElement("input");
    field.type = "text";
    field.maxLength = 80;
    field.value = previous;
    field.setAttribute("aria-label", message("conversation.title_label"));
    field.className = "h-8 w-full min-w-0 rounded-md border border-ring bg-background px-2 text-[14px] outline-none ring-3 ring-ring-soft";
    var error = document.createElement("p");
    error.setAttribute("role", "alert");
    error.className = "m-0 text-[12px] text-destructive-strong";
    error.hidden = true;
    title.hidden = true;
    title.insertAdjacentElement("afterend", field);
    field.insertAdjacentElement("afterend", error);
    field.focus();
    field.select();
    var done = false;

    function finish(text) {
      done = true;
      field.remove();
      error.remove();
      title.hidden = false;
      document.querySelectorAll('[data-conversation-item="' + id + '"] [data-slot="sidebar-menu-button"] span, [data-conversation-heading="' + id + '"]').forEach(function (node) {
        node.textContent = text;
        node.closest("[title]") && node.closest("[title]").setAttribute("title", text);
      });
    }

    function save() {
      if (done) {
        return;
      }
      if (field.value.trim() === previous.trim()) {
        finish(previous);
        return;
      }
      done = true;
      var body = new URLSearchParams();
      body.set("title", field.value);
      fetch(conversation + "/title", { method: "POST", credentials: "same-origin", body: body }).then(function (response) {
        return response.text().then(function (html) {
          if (response.ok) {
            var page = new DOMParser().parseFromString(html, "text/html");
            var heading = page.querySelector('[data-conversation-heading="' + id + '"]');
            finish(heading ? heading.textContent : field.value.trim());
            return;
          }
          var problem = new DOMParser().parseFromString(html, "text/html").getElementById("conversation-title-error");
          if (!problem) {
            throw new Error(String(response.status));
          }
          done = false;
          error.textContent = problem.textContent;
          error.hidden = false;
          field.setAttribute("aria-invalid", "true");
          field.focus();
        });
      }).catch(function () {
        finish(previous);
        toast(message("client.chat.rename_failed"));
      });
    }

    field.addEventListener("keydown", function (event) {
      if (event.key === "Enter" && !event.isComposing) {
        event.preventDefault();
        save();
      } else if (event.key === "Escape") {
        event.preventDefault();
        event.stopPropagation();
        finish(previous);
      }
    });
    field.addEventListener("blur", save);
  }

  // A confirmed deletion hides the conversation behind an undo notice and is
  // posted when the notice closes, so it is never sent while Annuler is still
  // shown; leaving the page posts it at once. Every deletion the member
  // confirmed stays hidden while this script runs, which boosted navigation
  // keeps: a page rendered while its post was on its way still lists it. A
  // posted deletion is kept in sessionStorage, and when the server answers
  // (204, or 404 once gone) the time is noted as confirmedAt: whatever page
  // heard it, the deletion was stored by then. A page loaded in full then
  // hides each kept deletion: one still unanswered it also posts again; one
  // confirmed after this page's navigation started it only hides, since the
  // list it rendered may have been read before; one confirmed earlier it
  // forgets, as its list was read after.
  var DELETING_KEY = "chat-deleting";
  var pendingDelete = null;
  var deletions = {};
  var leaving = false;

  function deletionItems(id) {
    return document.querySelectorAll('[data-conversation-item="' + id + '"]');
  }

  function readDeleting() {
    try {
      var list = JSON.parse(window.sessionStorage.getItem(DELETING_KEY) || "[]");
      return Array.isArray(list) ? list : [];
    } catch (error) {
      return [];
    }
  }

  function writeDeleting(list) {
    try {
      if (list.length > 0) {
        window.sessionStorage.setItem(DELETING_KEY, JSON.stringify(list));
      } else {
        window.sessionStorage.removeItem(DELETING_KEY);
      }
    } catch (error) {
      // Without storage, a reload only shows the deletion once more.
    }
  }

  function unstoreDeleting(id) {
    writeDeleting(readDeleting().filter(function (stored) {
      return stored.id !== id;
    }));
  }

  function confirmDeleting(deletion) {
    var at = now();
    writeDeleting(readDeleting().filter(function (stored) {
      return stored.id !== deletion.id;
    }).concat([{ action: deletion.action, confirmedAt: at, draftKey: deletion.draftKey, id: deletion.id }]));
  }

  // now and navigationStart read the monotonic clock that pages of this
  // browser share (timeOrigin), which a change of the system clock leaves
  // alone; without it, both read the system clock.
  function now() {
    var performance = window.performance;
    return performance && performance.timeOrigin ? performance.timeOrigin + performance.now() : Date.now();
  }

  function navigationStart() {
    var performance = window.performance;
    if (performance && performance.timeOrigin) {
      return performance.timeOrigin;
    }
    return performance ? Date.now() - performance.now() : 0;
  }

  // The search dialog filters its items by showing them again, and puts back
  // the items it recorded at setup whenever its search is empty
  // (_templCommandOrder, ui/command/command.js), so a deleted conversation's
  // item is removed from the dialog and from that record. A refused deletion
  // puts it back in both; Annuler renders the page anew, item included.
  var removedSearchItems = {};

  function syncSearchGroup(container) {
    var group = container.closest("[cmdk-group]");
    if (group) {
      group.hidden = !group.querySelector("[cmdk-item]:not([hidden])");
    }
  }

  function removeSearchItems(id) {
    document.querySelectorAll('[data-search-conversation="' + id + '"]').forEach(function (item) {
      var container = item.parentElement;
      var order = container._templCommandOrder;
      var index = order ? order.indexOf(item) : -1;
      if (index >= 0) {
        order.splice(index, 1);
      }
      item.remove();
      // A refused deletion puts the item back; one the server answered
      // never needs it.
      if (!deletions[id].done) {
        (removedSearchItems[id] = removedSearchItems[id] || []).push({ item: item, container: container, index: index });
      }
      syncSearchGroup(container);
    });
  }

  function restoreSearchItems(id) {
    (removedSearchItems[id] || []).forEach(function (removed) {
      var container = removed.container;
      if (!container.isConnected) {
        return;
      }
      var order = container._templCommandOrder;
      var next = null;
      if (order && removed.index >= 0) {
        order.splice(Math.min(removed.index, order.length), 0, removed.item);
        next = order[removed.index + 1] || null;
      }
      container.insertBefore(removed.item, next && next.parentElement === container ? next : null);
      syncSearchGroup(container);
      // The dialog filters the item back in with its current query.
      var root = container.closest("[cmdk-root]");
      var input = root && root.querySelector("[cmdk-input]");
      if (input) {
        input.dispatchEvent(new Event("input", { bubbles: true }));
      }
    });
    delete removedSearchItems[id];
  }

  function hideDeletions() {
    Object.keys(deletions).forEach(function (id) {
      deletionItems(id).forEach(function (item) {
        item.hidden = true;
      });
      removeSearchItems(id);
    });
  }

  // postDelete posts a deletion. The server answers 204 to this request; a
  // redirect, such as to sign in again, is no deletion. A 404 means the
  // conversation is already gone.
  function postDelete(deletion, keepalive) {
    writeDeleting(readDeleting().filter(function (stored) {
      return stored.id !== deletion.id;
    }).concat([{ action: deletion.action, draftKey: deletion.draftKey, id: deletion.id }]));
    fetch(deletion.action, {
      method: "POST",
      credentials: "same-origin",
      headers: { "HX-Request": "true" },
      keepalive: keepalive === true,
      redirect: "manual"
    }).then(
      function (response) {
        if (response.status !== 204 && response.status !== 404) {
          throw new Error(String(response.status));
        }
        confirmDeleting(deletion);
        deletion.done = true;
        forgetDraft(deletion.draftKey);
        delete removedSearchItems[deletion.id];
        deletionItems(deletion.id).forEach(function (item) {
          item.remove();
        });
      }
    ).catch(function () {
      // A post cut short by leaving the page is posted again by the next.
      if (leaving) {
        return;
      }
      unstoreDeleting(deletion.id);
      delete deletions[deletion.id];
      deletionItems(deletion.id).forEach(function (item) {
        item.hidden = false;
      });
      restoreSearchItems(deletion.id);
      toast(message("client.chat.delete_failed"));
    });
  }

  // sendDelete posts the deletion still waiting behind its notice.
  function sendDelete(keepalive) {
    if (!pendingDelete) {
      return;
    }
    var deletion = pendingDelete;
    pendingDelete = null;
    window.clearTimeout(deletion.timer);
    postDelete(deletion, keepalive);
  }

  function resumeDeletions() {
    if (!window.fetch) {
      return;
    }
    var start = navigationStart();
    var kept = readDeleting().filter(function (deletion) {
      return !deletion.confirmedAt || deletion.confirmedAt >= start;
    });
    writeDeleting(kept);
    kept.forEach(function (deletion) {
      deletions[deletion.id] = deletion;
      if (deletion.confirmedAt) {
        deletion.done = true;
      } else {
        postDelete(deletion, false);
      }
    });
    hideDeletions();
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
    var deletion = {
      action: action,
      draftKey: accountKey(conversation + "/messages"),
      id: conversation.split("/").pop()
    };
    pendingDelete = deletion;
    deletions[deletion.id] = deletion;
    hideDeletions();
    navigate(conversation.replace(/\/[^/]+$/, ""));
    var undo = {
      label: message("client.chat.undo"),
      run: function () {
        if (pendingDelete !== deletion) {
          return;
        }
        pendingDelete = null;
        delete deletions[deletion.id];
        delete removedSearchItems[deletion.id];
        window.clearTimeout(deletion.timer);
        window.templ.toast.close(undo.id);
        deletionItems(deletion.id).forEach(function (item) {
          item.hidden = false;
        });
        navigate(conversation);
      },
      close: function () {
        if (pendingDelete === deletion) {
          sendDelete();
        }
      }
    };
    deletion.undo = undo;
    var shown = toast(message("client.chat.deleted"), undo);
    // Without a notice to undo from, the deletion waits UNDO_DELAY alone.
    if (!shown) {
      deletion.timer = window.setTimeout(function () {
        if (pendingDelete === deletion) {
          sendDelete();
        }
      }, UNDO_DELAY);
    }
  });

  // A page restored from the back-forward cache keeps its toasts: the one of
  // a deletion posted here closes, as Annuler can no longer undo it.
  window.addEventListener("pagehide", function () {
    leaving = true;
    var deletion = pendingDelete;
    sendDelete(true);
    if (deletion && deletion.undo && deletion.undo.id && window.templ && window.templ.toast) {
      window.templ.toast.close(deletion.undo.id);
    }
  });

  window.addEventListener("pageshow", function () {
    leaving = false;
  });

  // The model pill replaces the native select, which stays in the form: a
  // choice in the dialog sets it, so the status chips follow as they do.
  function setupModelMenus(root) {
    root.querySelectorAll("[data-model-trigger][hidden]").forEach(function (trigger) {
      var select = trigger.parentElement.querySelector("[data-model-select]");
      if (!select) {
        return;
      }
      select.hidden = true;
      trigger.hidden = false;
    });
  }

  // The collection pill replaces the native select, which stays in the form:
  // a choice in its listbox sets it.
  function setupCollectionMenus(root) {
    root.querySelectorAll("[data-collection-trigger][hidden]").forEach(function (trigger) {
      var select = trigger.parentElement.querySelector("[data-collection-select]");
      if (!select) {
        return;
      }
      select.hidden = true;
      trigger.hidden = false;
    });
  }

  document.addEventListener("select-change", function (event) {
    if (!event.target.matches("[data-collection-trigger]")) {
      return;
    }
    var select = document.getElementById("composer-collection");
    if (select) {
      select.value = event.detail.value;
      select.dispatchEvent(new Event("change", { bubbles: true }));
    }
  });

  function chooseModel(popup, option) {
    var select = document.getElementById("composer-model");
    if (!select || !option) {
      return;
    }
    var model = option.getAttribute("data-model-option");
    var label = option.getAttribute("data-model-label");
    select.value = model;
    select.dispatchEvent(new Event("change", { bubbles: true }));
    popup.setAttribute("data-current-model", model);
    popup.querySelectorAll("[data-model-option]").forEach(function (item) {
      item.querySelector("[data-model-used]").hidden = item !== option;
    });
    var trigger = document.querySelector("[data-model-trigger]");
    if (trigger) {
      trigger.setAttribute("aria-label", message("composer.model_trigger", { label: label }));
      trigger.querySelector("[data-model-trigger-label]").textContent = label;
    }
    var composer = document.getElementById("composer");
    if (composer) {
      composer.labels.forEach(function (text) {
        text.textContent = message("composer.message_label", { label: label });
      });
    }
    var close = popup.querySelector("[data-templ-dialog-close]");
    if (close) {
      close.click();
    }
  }

  document.addEventListener("command-select", function (event) {
    var popup = event.target.closest && event.target.closest("[data-model-dialog]");
    if (popup) {
      chooseModel(popup, event.target.closest("[data-model-option]"));
    }
  });

  // The capability filters keep the models that declare every capability
  // pressed; the search, run again, restores those a released filter hid.
  function filterCapabilities(popup) {
    var wanted = [];
    popup.querySelectorAll('[data-capability-filter][aria-pressed="true"]').forEach(function (toggle) {
      wanted.push(toggle.getAttribute("data-capability-filter"));
    });
    if (wanted.length > 0) {
      popup.querySelectorAll("[data-model-option]").forEach(function (item) {
        var declared = (item.getAttribute("data-capabilities") || "").split(" ");
        if (!wanted.every(function (key) { return declared.indexOf(key) !== -1; })) {
          item.hidden = true;
        }
      });
    }
    var first = popup.querySelector("[data-model-option]:not([hidden])");
    popup.querySelectorAll("[cmdk-empty]").forEach(function (empty) {
      empty.hidden = !!first;
    });
    var selected = popup.querySelector('[data-model-option][data-selected="true"]');
    if (first && (!selected || selected.hidden)) {
      first.dispatchEvent(new PointerEvent("pointermove", { bubbles: true }));
    }
  }

  document.addEventListener("toggle-change", function (event) {
    var popup = event.target.closest && event.target.closest("[data-model-dialog]");
    if (!popup || !event.target.hasAttribute("data-capability-filter")) {
      return;
    }
    // The toggle takes its new state once the event is dispatched.
    queueMicrotask(function () {
      var input = popup.querySelector("[cmdk-input]");
      if (input) {
        input.dispatchEvent(new Event("input", { bubbles: true }));
      }
    });
  });

  document.addEventListener("input", function (event) {
    var popup = event.target.closest && event.target.closest("[data-model-dialog]");
    if (popup && event.target.hasAttribute("cmdk-input")) {
      queueMicrotask(function () {
        filterCapabilities(popup);
      });
    }
  });

  // Send waits for a message: an empty composer cannot send.
  function syncSend(root) {
    root.querySelectorAll("[data-composer] textarea").forEach(function (textarea) {
      var send = textarea.form.querySelector("[data-send]");
      if (send && !textarea.disabled) {
        send.disabled = textarea.value.trim() === "";
      }
    });
  }

  document.addEventListener("input", function (event) {
    if (event.target.matches("[data-composer] textarea")) {
      syncSend(event.target.form);
    }
  });

  // The composer shows whether the gateway pseudonymizes the selected model,
  // and, in a conversation, that another model receives all of it.
  document.addEventListener("change", function (event) {
    if (event.target.id !== "composer-model") {
      return;
    }
    document.querySelectorAll("[data-model-pseudonymization]").forEach(function (notice) {
      notice.hidden = notice.getAttribute("data-model-pseudonymization") !== event.target.value;
    });
    var notice = document.getElementById("composer-switch");
    if (notice) {
      notice.hidden = notice.getAttribute("data-switch-from") === event.target.value;
    }
  });

  // A held message: below md one version shows at a time, chosen with the
  // segmented control, and hovering a value or its pseudonym in the texts
  // marks them everywhere in the card, documents included.
  function setupReviews(root) {
    root.querySelectorAll("[data-review]").forEach(function (card) {
      var tabs = card.querySelector("[data-review-tabs]");
      if (tabs && tabs.hidden) {
        tabs.hidden = false;
        card.setAttribute("data-review-showing", "pseudonymized");
      }
    });
  }

  document.addEventListener("click", function (event) {
    var tab = event.target instanceof Element && event.target.closest("[data-review-tab]");
    if (!tab) {
      return;
    }
    var card = tab.closest("[data-review]");
    card.setAttribute("data-review-showing", tab.getAttribute("data-review-tab"));
    card.querySelectorAll("[data-review-tab]").forEach(function (other) {
      other.setAttribute("aria-pressed", String(other === tab));
    });
  });

  function linkPseudonym(event, on) {
    var value = event.target instanceof Element && event.target.closest("[data-pseudonym]");
    var scope = value && value.closest("[data-review]");
    if (!scope) {
      return;
    }
    var key = value.getAttribute("data-pseudonym");
    scope.querySelectorAll("[data-pseudonym]").forEach(function (other) {
      if (other.getAttribute("data-pseudonym") === key) {
        other.classList.toggle("is-linked", on);
      }
    });
  }

  ["mouseover", "focusin"].forEach(function (type) {
    document.addEventListener(type, function (event) {
      linkPseudonym(event, true);
    });
  });
  ["mouseout", "focusout"].forEach(function (type) {
    document.addEventListener(type, function (event) {
      linkPseudonym(event, false);
    });
  });

  // The page that holds a message moves the focus to the card's title and
  // announces it, so the disabled composer is never a surprise.
  function focusReview(root) {
    var title = root.querySelector("[data-review-title]");
    if (title) {
      title.focus({ preventScroll: true });
      announce(title.textContent.trim());
    }
  }

  // Content swapped in is settled, and htmx:load sent, a moment later: a
  // deletion is hidden at once, before the page paints it.
  document.addEventListener("htmx:afterSwap", hideDeletions);

  // A boosted navigation loads a conversation without a page load: it opens
  // at its end as well.
  document.addEventListener("htmx:load", function (event) {
    showCopyButtons(event.target);
    showLocalTimes(event.target);
    setupReviews(event.target);
    setupModelMenus(event.target);
    setupCollectionMenus(event.target);
    restoreDraft(event.target);
    syncSend(event.target);
    hideDeletions();
    if (event.target.matches("[data-thread]") || event.target.querySelector("[data-thread]")) {
      scrollToEnd();
      focusReview(event.target);
    }
  });

  function start() {
    showCopyButtons(document);
    showLocalTimes(document);
    setupReviews(document);
    setupModelMenus(document);
    setupCollectionMenus(document);
    settleSentDraft();
    resumeDeletions();
    restoreDraft(document);
    syncSend(document);
    scrollToEnd();
    focusReview(document);
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", start);
  } else {
    start();
  }
})();
