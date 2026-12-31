// The steward's desk (ADR 0090): the passkey, and what a script makes quicker. Every choice on the desk is a
// form that works without it, the passkey excepted.
"use strict";

(function () {
  const root = document.documentElement;
  const one = (sel, from = document) => from.querySelector(sel);
  const all = (sel, from = document) => [...from.querySelectorAll(sel)];
  root.classList.add("js");

  function say(text) {
    one("#say").textContent = text;
  }

  // ---- The passkey: WebAuthn's options come as JSON, with its bytes in base64url ----

  function bytes(text) {
    const raw = atob(text.replace(/-/g, "+").replace(/_/g, "/"));
    return Uint8Array.from(raw, (c) => c.charCodeAt(0));
  }

  function text(buffer) {
    if (!buffer) return undefined;
    let raw = "";
    for (const b of new Uint8Array(buffer)) raw += String.fromCharCode(b);
    return btoa(raw).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  }

  function optionsOf(json) {
    const o = { ...json, challenge: bytes(json.challenge) };
    if (json.user) o.user = { ...json.user, id: bytes(json.user.id) };
    for (const list of ["excludeCredentials", "allowCredentials"]) {
      if (json[list]) o[list] = json[list].map((c) => ({ ...c, id: bytes(c.id) }));
    }
    return o;
  }

  function answerOf(c) {
    const r = c.response;
    const response = { clientDataJSON: text(r.clientDataJSON) };
    if (r.attestationObject) {
      response.attestationObject = text(r.attestationObject);
      response.transports = r.getTransports ? r.getTransports() : [];
    } else {
      response.authenticatorData = text(r.authenticatorData);
      response.signature = text(r.signature);
      response.userHandle = text(r.userHandle);
    }
    return { id: c.id, rawId: text(c.rawId), type: c.type, authenticatorAttachment: c.authenticatorAttachment || undefined,
      clientExtensionResults: c.getClientExtensionResults(), response };
  }

  async function post(path, body) {
    const r = await fetch(path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
    const out = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(out.error ? out.error.message : "The desk did not answer. Try again.");
    return out;
  }

  // ceremony asks the desk for a challenge, the device for its answer, and the desk to check it.
  async function ceremony(form, path, first, ask) {
    const fault = one("#door-fault"), button = one("button", form);
    fault.hidden = true;
    button.disabled = true;
    try {
      if (!window.PublicKeyCredential) throw new Error("This browser has no passkeys. Use another one, or the terminal.");
      const options = await post(path + "/start", first);
      const c = await ask(optionsOf(options));
      await post(path + "/finish", answerOf(c));
      return true;
    } catch (e) {
      fault.textContent = e.name === "NotAllowedError" ? "The device did not say yes. Try again."
        : e.name === "InvalidStateError" ? "This device has a passkey for the desk already. Open the desk with it."
          : e.message;
      fault.hidden = false;
      button.disabled = false;
      return false;
    }
  }

  const open = one("#open"), register = one("#register");
  if (open) {
    open.addEventListener("submit", async (e) => {
      e.preventDefault();
      if (await ceremony(open, "/sign-in", {}, (publicKey) => navigator.credentials.get({ publicKey }))) {
        if (location.pathname === "/sign-in") location.replace("/");
        else location.reload();
      }
    });
  }
  if (register) {
    register.addEventListener("submit", async (e) => {
      e.preventDefault();
      if (await ceremony(register, "/register", { code: register.elements.code.value }, (publicKey) => navigator.credentials.create({ publicKey }))) location.replace("/");
    });
  }

  // ---- The box: a choice shows at once ----

  const form = one("#dress"), stage = one("#stage");
  if (form && stage) {
    const view = one("#view"), so = one("#so");
    const base = stage.getAttribute("src").replace(/\/view\/.*$/, "/view/");
    let shown = all(".views button").find((b) => b.getAttribute("aria-pressed") === "true").value;
    let timer = 0, now = stage.getAttribute("src");

    function show() {
      const data = new FormData(form), q = new URLSearchParams();
      for (const name of ["closer", "letters", "place", "side", "x", "y"]) {
        if (data.get(name) !== null) q.set(name, data.get(name));
      }
      const letters = data.get("letters");
      if (letters) {
        so.textContent = letters === "none" ? "Without the title" : letters[0].toUpperCase() + letters.slice(1) + (data.get("place") === "foot" ? ", at the foot" : ", at the top");
      }
      view.classList.toggle("movable", Number(data.get("closer")) > 100);
      const src = base + shown + "?" + q;
      clearTimeout(timer);
      view.classList.toggle("waits", src !== now);
      if (src === now) return;
      timer = setTimeout(() => {
        now = src;
        stage.contentWindow.location.replace(src); // the frame adds no step to the way back
        one("#mini").src = base.replace(/view\/$/, "box") + "?" + q;
      }, 150);
    }
    stage.addEventListener("load", () => view.classList.remove("waits"));
    form.addEventListener("input", show);
    for (const b of all(".views button")) {
      b.addEventListener("click", (e) => {
        e.preventDefault();
        for (const o of all(".views button")) o.setAttribute("aria-pressed", String(o === b));
        view.classList.remove(shown);
        shown = b.value;
        view.classList.add(shown);
        show();
      });
    }
    view.classList.toggle("movable", Number(form.elements.closer.value) > 100);

    // Closer than whole, the picture can be dragged under its frame.
    let from = null;
    view.addEventListener("pointerdown", (e) => {
      if (!view.classList.contains("movable")) return;
      from = { x: e.clientX, y: e.clientY, at: [Number(form.elements.x.value), Number(form.elements.y.value)] };
      view.setPointerCapture(e.pointerId);
    });
    view.addEventListener("pointermove", (e) => {
      if (!from) return;
      const r = view.getBoundingClientRect(), step = (moved, size) => Math.round((-moved / size) * 100);
      form.elements.x.value = from.at[0] + step(e.clientX - from.x, r.width);
      form.elements.y.value = from.at[1] + step(e.clientY - from.y, r.height);
      show();
    });
    for (const end of ["pointerup", "pointercancel"]) view.addEventListener(end, () => { from = null; });
  }
  const dress = one(".dress");
  if (dress && window.matchMedia("(min-width: 800px)").matches) dress.open = true;

  // ---- The sheets ----

  for (const a of all("[data-sheet]")) {
    a.addEventListener("click", (e) => {
      e.preventDefault();
      one("#sheet-" + a.dataset.sheet).showModal();
    });
  }
  for (const a of all("dialog [data-close]")) {
    a.addEventListener("click", (e) => {
      e.preventDefault();
      a.closest("dialog").close();
    });
  }
  for (const b of all("[data-ready]")) {
    b.addEventListener("click", () => {
      const area = one("textarea", b.form || b.closest("form"));
      area.value = b.textContent;
      area.dispatchEvent(new Event("input"));
      area.focus();
    });
  }
  for (const c of all("[data-count]")) {
    const area = one("#" + c.dataset.count);
    const count = () => { c.textContent = area.value ? [...area.value].length + " of 500 letters." : "At most 500 letters."; };
    area.addEventListener("input", count);
    count();
  }

  // ---- A request for an invite ----

  // The link in the mail holds the request behind its #, so no server hears it. Anybody can write such a link:
  // the page shows it as text, and makes an invite with the press alone.
  const making = one("#make-invite");
  if (making) {
    // The same addresses that the form takes (invite_requests.go): one alone, and no sign that a mail link reads.
    const EMAIL = /^[A-Za-z0-9_+'-]+(\.[A-Za-z0-9_+'-]+)*@([A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?\.)+[A-Za-z][A-Za-z0-9-]*[A-Za-z0-9]$/;
    const plain = (s) => s.replace(/[\p{Cc}\p{Zl}\p{Zp}]+/gu, " ").replace(/\p{Cf}/gu, "").trim();
    const fault = one("#request-fault"), button = one("button", making);
    let asked = {};

    function read() {
      const q = new URLSearchParams(location.hash.slice(1));
      asked = {};
      for (const f of ["name", "email", "box"]) {
        asked[f] = [...plain(q.get(f) || "")].slice(0, f === "email" ? 254 : 60).join("");
        for (const el of all('[data-of="' + f + '"]')) el.textContent = asked[f] || "They named none";
      }
      const fits = EMAIL.test(asked.email);
      one("#request").hidden = !asked.name;
      one("#no-request").hidden = !!asked.name;
      one("#answer").hidden = true;
      button.disabled = !fits;
      fault.textContent = fits ? "" : "This is no address that an answer can go to. Look at the mail.";
      fault.hidden = fits;
    }

    making.addEventListener("submit", async (e) => {
      e.preventDefault();
      const { name, email } = asked;
      fault.hidden = true;
      button.disabled = true;
      try {
        const r = await fetch("/invite", { method: "POST", body: new URLSearchParams({ name }), redirect: "manual" });
        if (r.type === "opaqueredirect") throw new Error("The desk is closed. Load this page again, and open it with your passkey.");
        const out = await r.json().catch(() => ({}));
        if (!r.ok || !out.text) throw new Error(out.error ? out.error.message : "The desk did not answer. Try again.");
        one("#answer-to").textContent = email;
        one("#answer-subject").textContent = out.subject;
        one("#answer-text").textContent = out.text;
        const code = (s) => encodeURIComponent(s.replace(/\n/g, "\r\n"));
        const mail = one("#answer-mail");
        mail.href = "mailto:" + code(email).replace("%40", "@") + "?subject=" + code(out.subject) + "&body=" + code(out.text);
        if ("registerProtocolHandler" in navigator) { // the mail may open as a web page, and this one has the invite
          mail.target = "_blank";
          mail.rel = "noopener";
        }
        one("#request").hidden = true; // the answer has the address and the name, and is what counts now
        one("#answer").hidden = false;
        one("#answer-title").focus();
      } catch (err) {
        fault.textContent = err.message;
        fault.hidden = false;
        button.disabled = false;
      }
    });
    window.addEventListener("hashchange", read); // the link of another mail in this tab
    read();
  }

  // ---- The link to share, and how long Undo lasts ----

  for (const b of all("[data-copy]")) {
    b.addEventListener("click", async () => {
      await navigator.clipboard.writeText(one("#" + b.dataset.copy).textContent);
      b.textContent = "Copied";
      say("Copied.");
    });
  }
  for (const b of all("[data-share]")) {
    if (!navigator.share) continue;
    b.hidden = false;
    b.addEventListener("click", () => navigator.share({ url: one("#" + b.dataset.share).textContent }).catch(() => {}));
  }
  const until = all("[data-until]");
  if (until.length) {
    setInterval(() => {
      for (const u of until) {
        const left = Math.ceil((Number(u.dataset.until) * 1000 - Date.now()) / 60000);
        u.closest("form").hidden = left <= 0;
        u.textContent = left === 1 ? "for 1 more minute" : "for " + left + " more minutes";
      }
    }, 15000);
  }

  // One press is one press.
  for (const f of all('form[method="post"]')) {
    f.addEventListener("submit", () => setTimeout(() => { for (const b of all("button", f)) b.disabled = true; }, 0));
  }
})();
