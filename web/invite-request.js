// The request for an invite code (ADR 0098). The gateway writes the form into the landing page where a request
// reaches our team. This script leads the three ways to ask in the share door to it, checks the two fields that
// it needs, and sends it. When it does not go through, what was typed leaves by email instead, through letter.js.
// Without the form, and without this script, the three ways open an email with the same questions.
"use strict";

(function () {
  const { $, BOX_RE, show, setText, say, call, letter, withoutSecrets } = window.CT;
  const win = $("request-an-invite");
  if (!win || typeof win.showModal !== "function") {
    return; // the first step of the share door has this name where there is no form
  }
  const HERE = "#request-an-invite";
  const LEAST = 3200; // ms from opening the form to sending it: the gateway takes a faster one for a program's
  const EMAIL = /^[A-Za-z0-9_+'-]+(\.[A-Za-z0-9_+'-]+)*@([A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?\.)+[A-Za-z][A-Za-z0-9-]*[A-Za-z0-9]$/;
  // The answer to a request begins with the name, so a name with a web address in it is refused there too.
  const LINK = /:\/\/|\bwww\.|\.[a-z]{2,}\//i;
  const form = $("ask-form");
  const fields = form.elements;
  const parts = [form, $("ask-sent"), $("ask-letter")];
  const NAMES = ["name", "email", "computer", "model", "box", "heard", "message"];
  let opened = 0;
  let went = null; // what the fields held when a request went, for whoever corrects the address

  // Whoever came by a friend's link says so, in the field where they can read and change it.
  const friend = (new URLSearchParams(window.location.search).get("ref") || "").trim().toLowerCase();
  const heard = friend.length >= 3 && friend.length <= 32 && BOX_RE.test(friend) ? "Invited by " + friend : "";
  fields.heard.defaultValue = heard;

  // turn shows one of the three parts, and takes the focus to its head.
  function turn(to) {
    for (const p of parts) {
      show(p, p === to);
    }
    (to === form ? $("ask-title") : to.querySelector("h3")).focus();
  }

  // forget drops a request that went, and says whether there was one.
  function forget() {
    const had = went !== null;
    if (had) {
      went = null;
      setText($("ask-to"), "");
      turn(form);
    }
    return had;
  }

  // The window follows the address, so a link leads to it and the browser's Back closes it.
  function follow() {
    if (window.location.hash !== HERE) {
      win.close();
    } else if (!win.open) {
      opened = performance.now();
      win.showModal();
    }
  }
  for (const a of document.querySelectorAll('#share-your-computer a[href^="mailto:"]')) {
    a.href = HERE;
  }
  window.addEventListener("hashchange", follow);
  win.addEventListener("close", () => {
    if (window.location.hash === HERE) {
      window.history.replaceState(null, "", window.location.pathname + window.location.search);
    }
    forget();
  });
  // Back brings the page as somebody left it, and the next person at a shared computer may be the one who presses it.
  // The browser also writes into the fields what they held: they are empty from the moment the request went.
  window.addEventListener("pagehide", () => {
    if (forget()) {
      win.close();
    }
  });
  win.addEventListener("click", (ev) => {
    if (ev.target.closest("[data-ask-close]")) {
      win.close();
    } else if (ev.target.closest("[data-ask-again]")) {
      turn(form);
      if (went) {
        for (const name of NAMES) {
          fields[name].value = went[name];
        }
        went = null;
        fields.email.focus();
      }
    }
  });

  const text = (name) => fields[name].value.trim();
  const refresh = letter($("ask-letter"), () => ({
    subject: "Community Tokens invite request",
    body: [["Name", "name"], ["Email", "email"], ["Computer and memory", "computer"], ["Model and program", "model"], ["Box name I would like", "box"], ["Where did you hear of us?", "heard"], ["Message", "message"]]
      .filter(([, name]) => text(name)).map(([label, name]) => label + ": " + text(name)).join("\n"),
  }));

  // check says under a field what does not fit.
  function check(name, words) {
    const field = fields[name];
    say($("ask-" + name + "-message"), words, words !== "");
    if (words) {
      field.setAttribute("aria-invalid", "true");
    } else {
      field.removeAttribute("aria-invalid");
    }
    return words === "";
  }
  for (const name of ["name", "email"]) {
    fields[name].addEventListener("input", () => check(name, ""));
  }

  form.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const button = $("ask-send");
    if (button.disabled) {
      return;
    }
    const named = check("name", !text("name") ? "Tell us a name or a handle, so that we can greet you."
      : LINK.test(text("name")) ? "A web address does not fit here. Tell us a name or a handle, and put the address under Message." : "");
    const reached = check("email", !text("email") ? "Tell us your email address, so that the code can reach you."
      : EMAIL.test(text("email")) ? "" : "This does not look like one email address. Check it, or send us an email from it.");
    if (!named || !reached) {
      fields[named ? "email" : "name"].focus();
      return;
    }
    button.disabled = true;
    setText(button, "Sending");
    await new Promise((done) => window.setTimeout(done, opened + LEAST - performance.now()));
    const body = { website: fields.website.value, waited: Math.round(performance.now() - opened) };
    for (const name of NAMES) {
      body[name] = withoutSecrets(text(name));
    }
    const r = await call("POST", "/api/invite-requests", { body: body });
    button.disabled = false;
    setText(button, "Send the request");
    if (r.ok) {
      setText($("ask-to"), body.email);
      went = Object.fromEntries(NAMES.map((name) => [name, fields[name].value]));
      form.reset();
      turn($("ask-sent"));
    } else {
      setText($("ask-why"), r.status === 429 ? "The form has taken as many requests as it can for today. An email reaches us all the same."
        : "The form could not send your request. An email reaches us all the same.");
      refresh();
      turn($("ask-letter"));
    }
  });

  follow();
})();
