// Community Tokens landing page. Every value from the API goes into the page as text
// (textContent); secrets live in this script's memory only and leave it only in API headers.
"use strict";

(function () {
  const $ = (id) => document.getElementById(id);
  const numFmt = new Intl.NumberFormat("en-CA");
  const num = (n) => numFmt.format(n);
  const BOX_RE = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;
  // Card values are the producer's to set. Only these shapes go into a shell or Python example.
  const SAFE_MODEL = /^[A-Za-z0-9._:\/@+-]{1,128}$/;
  const SAFE_BASE = /^https?:\/\/[a-z0-9.-]+(:[0-9]{1,5})?\/v1$/;
  const STATUS_EVERY = 2000;
  const REFRESH_EVERY = 5000;

  function show(el, on) {
    (typeof el === "string" ? $(el) : el).hidden = !on;
  }

  // setText writes text only when it changed, so a refresh keeps a selection someone is copying.
  function setText(el, text) {
    if (el.textContent !== text) {
      el.textContent = text;
    }
  }

  // say writes a message; an error shows in the accent colour.
  function say(el, text, isError) {
    el.textContent = text;
    el.classList.toggle("error", !!isError);
  }

  // reveal scrolls a step's panel to the top of the screen and moves the focus into it.
  function reveal(panel, focusEl) {
    panel.scrollIntoView({ block: "start" });
    focusEl.focus({ preventScroll: true });
  }

  // showCommand writes the install command with its code in a span of its own, so a wide screen
  // breaks the line before the code and never inside "--". Copy reads the text unchanged.
  function showCommand(command) {
    const el = $("command");
    const i = command.lastIndexOf(" ");
    const code = document.createElement("span");
    code.className = "cmd-code";
    code.textContent = command.slice(i + 1);
    el.replaceChildren(document.createTextNode(command.slice(0, i + 1)), code);
  }

  function announce(msg) {
    const a = $("announce");
    a.textContent = "";
    window.setTimeout(() => {
      a.textContent = msg;
    }, 60);
  }

  function clock(d) {
    return d.toLocaleTimeString("en-CA", { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
  }

  function secs(ms) {
    return (ms / 1000).toFixed(2) + " s";
  }

  function plural(n, one, many) {
    return num(n) + " " + (n === 1 ? one : many);
  }

  function errorOf(data) {
    return data && data.error && typeof data.error.message === "string" ? data.error.message : "";
  }

  // call sends one request to the site's own API and returns {ok, status, data, message}. A status
  // of 0 means the server could not be reached.
  async function call(method, path, opts) {
    const o = opts || {};
    const init = { method: method, headers: Object.assign({}, o.headers), cache: "no-store" };
    if (o.body !== undefined) {
      init.headers["Content-Type"] = "application/json";
      init.body = JSON.stringify(o.body);
    }
    let res;
    try {
      res = await fetch(path, init);
    } catch (e) {
      return { ok: false, status: 0, data: null, message: "Cannot reach the server. Check the connection and try again." };
    }
    let data = null;
    try {
      data = await res.json();
    } catch (e) {
      data = null;
    }
    let message = errorOf(data);
    if (!res.ok && !message) {
      message = "The server answered " + res.status + ".";
    }
    return { ok: res.ok, status: res.status, data: data, message: message };
  }

  // poller runs fn every `every` ms, one call at a time, and sleeps while the tab is hidden.
  const pollers = [];
  function poller(fn, every) {
    let timer = 0;
    let running = false;
    let active = false;
    async function tick() {
      timer = 0;
      if (!active || document.hidden) {
        return;
      }
      running = true;
      try {
        await fn();
      } catch (e) {
        // a failed refresh shows on the next one; the loop keeps going
      } finally {
        running = false;
      }
      if (active && !document.hidden && !timer) {
        timer = window.setTimeout(tick, every);
      }
    }
    const p = {
      start() {
        active = true;
        if (!timer && !running) {
          tick();
        }
      },
      stop() {
        active = false;
        window.clearTimeout(timer);
        timer = 0;
      },
      sleep() {
        window.clearTimeout(timer);
        timer = 0;
      },
      wake() {
        if (active && !timer && !running) {
          tick();
        }
      },
      now() {
        if (active && !running) {
          window.clearTimeout(timer);
          tick();
        }
      },
    };
    pollers.push(p);
    return p;
  }

  document.addEventListener("visibilitychange", () => {
    for (const p of pollers) {
      if (document.hidden) {
        p.sleep();
      } else {
        p.wake();
      }
    }
  });

  // secrets holds values shown masked, by the id of the element that shows them. Copy reads
  // the value from here, so copying never reveals it on the screen.
  const secrets = new Map();

  // Copy buttons copy the text of the element their data-copy names.
  document.addEventListener("click", (ev) => {
    const btn = ev.target instanceof Element ? ev.target.closest("button.copy") : null;
    if (!btn || !btn.dataset.copy) {
      return;
    }
    const src = $(btn.dataset.copy);
    if (!src) {
      return;
    }
    const text = secrets.has(src.id) ? secrets.get(src.id) : src.textContent;
    const done = (ok) => {
      btn.textContent = ok ? "Copied" : "Selected";
      announce(ok ? "Copied." : "Selected. Copy it with your keyboard.");
      window.setTimeout(() => {
        btn.textContent = "Copy";
      }, 2000);
    };
    const select = () => {
      if (secrets.has(src.id)) {
        revealSecret(src.id, true); // there is no other way to copy it here
      }
      const range = document.createRange();
      range.selectNodeContents(src);
      const sel = window.getSelection();
      sel.removeAllRanges();
      sel.addRange(range);
      done(false);
    };
    if (navigator.clipboard && window.isSecureContext) {
      navigator.clipboard.writeText(text).then(() => done(true), select);
    } else {
      select();
    }
  });

  // A masked secret shows its prefix and a dot for each character after it.
  function masked(value) {
    const cut = value.indexOf("_") + 1;
    return value.slice(0, cut) + "\u2022".repeat(value.length - cut);
  }

  function setSecret(id, value) {
    secrets.set(id, value);
    revealSecret(id, false);
  }

  function revealSecret(id, on) {
    const value = secrets.get(id) || "";
    $(id).textContent = on ? value : masked(value);
    const btn = document.querySelector('[aria-controls="' + id + '"]');
    if (btn) {
      btn.setAttribute("aria-pressed", on ? "true" : "false");
      btn.textContent = on ? "Hide" : "Show";
    }
  }

  $("owner-key-show").addEventListener("click", () => {
    revealSecret("owner-key-value", $("owner-key-show").getAttribute("aria-pressed") !== "true");
  });

  const siteHost = location.host.replace(/^www\./, "");
  $("site-host").textContent = siteHost;

  // ---- Share your computer ----

  const en = { code: "", secret: "", state: "", invite: "", box: "", display: "", lastMessage: "" };
  const statusPoller = poller(pollStatus, STATUS_EVERY);

  const boxInput = $("box");
  boxInput.addEventListener("input", () => {
    const v = boxInput.value.trim().toLowerCase();
    $("boxname-preview").textContent = v || "yourbox";
    boxInput.removeAttribute("aria-invalid");
  });
  $("invite").addEventListener("input", () => $("invite").removeAttribute("aria-invalid"));

  function clearEnrollment() {
    statusPoller.stop();
    en.code = "";
    en.secret = "";
    en.state = "";
    en.lastMessage = "";
    for (const id of ["enroll-command", "enroll-machine", "enroll-expired", "enroll-live", "taken", "proved", "owner-key-once", "owner-key-kept"]) {
      show(id, false);
    }
    for (const id of ["command", "waiting-status", "confirm-message", "owner-message", "expired-message", "owner-key-value", "live-address", "live-api"]) {
      $(id).textContent = "";
    }
    $("machine-facts").replaceChildren();
    secrets.delete("owner-key-value");
    revealSecret("owner-key-value", false);
    $("confirm-code").value = "";
    $("owner-key").value = "";
    $("confirm-button").disabled = false;
  }

  $("enroll-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const msg = $("start-message");
    const invite = $("invite").value.trim();
    const box = boxInput.value.trim().toLowerCase();
    const display = $("display-name").value.trim();
    if (!invite) {
      say(msg, "Enter your invite code.", true);
      $("invite").setAttribute("aria-invalid", "true");
      $("invite").focus();
      return;
    }
    if (box.length < 3 || box.length > 32 || !BOX_RE.test(box)) {
      say(msg, "A box name has 3 to 32 lowercase letters, digits and hyphens, and starts and ends with a letter or digit.", true);
      boxInput.setAttribute("aria-invalid", "true");
      boxInput.focus();
      return;
    }
    boxInput.value = box;
    await start({ invite: invite, box: box, display: display }, "");
  });

  $("owner-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const key = $("owner-key").value.trim();
    if (!key) {
      say($("owner-message"), "Enter the box's owner key.", true);
      $("owner-key").focus();
      return;
    }
    await start({ invite: en.invite, box: en.box, display: en.display }, key);
  });

  async function start(f, ownerKey) {
    const msg = ownerKey ? $("owner-message") : $("start-message");
    const buttons = [$("start-button"), $("owner-button")];
    buttons.forEach((b) => (b.disabled = true));
    say(msg, "Starting.");
    const body = { invite: f.invite, box: f.box, display_name: f.display };
    if (ownerKey) {
      body.owner_key = ownerKey;
    }
    const r = await call("POST", "/api/enroll/start", { body: body });
    buttons.forEach((b) => (b.disabled = false));
    if (!r.ok || !r.data || !r.data.code || !r.data.browser_secret) {
      say(msg, r.message || "The server's answer lacks a code.", true);
      return;
    }
    clearEnrollment();
    say($("start-message"), "");
    en.invite = f.invite;
    en.box = f.box;
    en.display = f.display;
    en.code = r.data.code;
    en.secret = r.data.browser_secret;
    en.state = "waiting";
    showCommand(r.data.command);
    show("taken", r.data.taken && !r.data.proved);
    show("proved", !!r.data.proved);
    $("waiting-status").textContent = "Checking every 2 seconds.";
    show("enroll-command", true);
    reveal($("enroll-command"), $("command-title"));
    statusPoller.start();
  }

  async function pollStatus() {
    const code = en.code;
    if (!code) {
      return;
    }
    // The code goes in a header, which Caddy keeps out of its logs, never in the URL.
    const r = await call("GET", "/api/enroll/status", {
      headers: { "X-Enroll-Code": code, "X-Browser-Secret": en.secret },
    });
    if (code !== en.code) {
      return; // a new enrollment started meanwhile
    }
    const waiting = $("waiting-status");
    if (!r.ok) {
      if (r.status === 404 || r.status === 410) {
        expire(r.message);
      } else {
        say(waiting, r.status === 0 ? "Cannot reach the server. Trying again." : r.message, true);
      }
      return;
    }
    const s = r.data || {};
    if (s.state === "waiting") {
      const until = s.expires_at ? new Date(s.expires_at) : null;
      say(waiting, "Checking every 2 seconds." + (until ? " The code works until " + clock(until) + "." : ""));
    } else if (s.state === "redeemed") {
      if (en.state !== "redeemed") {
        en.state = "redeemed";
        say(waiting, "Your computer ran the command.");
        renderMachine(s.machine || {});
        show("enroll-machine", true);
        reveal($("enroll-machine"), $("confirm-code"));
      }
    } else if (s.state === "expired") {
      expire(en.lastMessage || "This code has expired.");
    } else if (s.state === "confirmed") {
      statusPoller.stop();
    }
  }

  function fact(dl, label, value) {
    if (value === "" || value === undefined || value === null) {
      return;
    }
    const div = document.createElement("div");
    const dt = document.createElement("dt");
    const dd = document.createElement("dd");
    dt.textContent = label;
    if (value instanceof Node) {
      dd.append(value);
    } else {
      dd.textContent = String(value);
    }
    div.append(dt, dd);
    dl.append(div);
  }

  function modelDetail(m) {
    const parts = [];
    if (m.parameters) {
      parts.push(m.parameters);
    }
    if (m.quantization) {
      parts.push(m.quantization);
    }
    if (m.context_length) {
      parts.push("context " + num(m.context_length));
    }
    return parts.join(", ");
  }

  function modelList(models) {
    const ul = document.createElement("ul");
    ul.className = "models";
    fillModels(ul, models);
    return ul;
  }

  function fillModels(ul, models) {
    const items = [];
    for (const m of models || []) {
      const li = document.createElement("li");
      const name = document.createElement("span");
      name.textContent = m.name || "";
      li.append(name);
      const d = modelDetail(m);
      if (d) {
        const detail = document.createElement("span");
        detail.className = "detail";
        detail.textContent = " (" + d + ")";
        li.append(detail);
      }
      items.push(li);
    }
    ul.replaceChildren(...items);
  }

  function engineText(e) {
    return e ? [e.name, e.version].filter(Boolean).join(" ") : "";
  }

  function systemText(h) {
    return [h.os, h.arch].filter(Boolean).join(", ");
  }

  function renderMachine(m) {
    const dl = $("machine-facts");
    dl.replaceChildren();
    const h = m.hardware || {};
    fact(dl, "Computer", m.hostname);
    fact(dl, "Chip", h.chip);
    fact(dl, "Memory", h.memory_gb ? num(h.memory_gb) + " GB" : "");
    fact(dl, "GPU cores", h.gpu_cores ? num(h.gpu_cores) : "");
    fact(dl, "System", systemText(h));
    fact(dl, "Engine", engineText(m.engine));
    if (m.models && m.models.length) {
      fact(dl, m.models.length === 1 ? "Model shared" : "Models shared", modelList(m.models));
    }
  }

  $("confirm-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const msg = $("confirm-message");
    const input = $("confirm-code");
    const typed = input.value.trim();
    if (!typed) {
      say(msg, "Type the confirmation code from your terminal first.", true);
      input.focus();
      return;
    }
    const code = en.code;
    if (!code) {
      return;
    }
    const btn = $("confirm-button");
    btn.disabled = true;
    say(msg, "Checking the code.");
    const r = await call("POST", "/api/enroll/confirm", {
      body: { code: code, confirm_code: typed },
      headers: { "X-Browser-Secret": en.secret },
    });
    btn.disabled = false;
    if (code !== en.code) {
      return; // the producer started again meanwhile; this answer is for the old code
    }
    if (r.ok && r.data) {
      live(r.data);
      return;
    }
    if (r.status === 410) {
      expire(r.message);
      return;
    }
    say(msg, r.message, true);
    en.lastMessage = r.message;
    input.select();
    statusPoller.now(); // the fifth wrong code expires the enrollment; the status shows it
  });

  function live(d) {
    statusPoller.stop();
    en.code = "";
    en.secret = "";
    en.state = "confirmed";
    show("enroll-command", false);
    show("enroll-machine", false);
    $("live-address").textContent = d.address || "";
    $("live-api").textContent = d.address ? d.address + "/v1" : "";
    if (d.owner_key) {
      setSecret("owner-key-value", d.owner_key);
      show("owner-key-once", true);
      show("owner-key-kept", false);
    } else {
      $("owner-key-kept").textContent = d.message || "";
      show("owner-key-kept", !!d.message);
      show("owner-key-once", false);
    }
    if (typeof d.box === "string" && BOX_RE.test(d.box)) {
      $("live-card-link").setAttribute("href", "#" + d.box);
    }
    show("enroll-live", true);
    reveal($("enroll-live"), $("live-title"));
    cardsPoller.now();
  }

  function expire(message) {
    statusPoller.stop();
    en.code = "";
    en.secret = "";
    en.state = "expired";
    show("enroll-command", false);
    show("enroll-machine", false);
    say($("expired-message"), message || "This code has expired.", true);
    show("enroll-expired", true);
    reveal($("enroll-expired"), $("start-again"));
  }

  $("start-again").addEventListener("click", () => {
    clearEnrollment();
    $("invite").focus();
  });

  $("share-another").addEventListener("click", () => {
    clearEnrollment();
    $("invite").value = "";
    $("invite").focus();
  });

  // ---- Get an API key ----

  let consumerKey = "";

  $("accept").addEventListener("change", () => {
    if ($("accept").checked) {
      say($("key-message"), "");
    }
  });

  $("key-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const msg = $("key-message");
    if (!$("accept").checked) {
      say(msg, "Tick the box to accept the notice first.", true);
      $("accept").focus();
      return;
    }
    const btn = $("key-button");
    btn.disabled = true;
    say(msg, "Getting a key.");
    const r = await call("POST", "/api/keys", { body: { accept: true, label: $("key-label").value.trim() } });
    btn.disabled = false;
    if (!r.ok || !r.data || !r.data.key) {
      say(msg, r.message || "The server's answer lacks a key.", true);
      return;
    }
    say(msg, "");
    consumerKey = r.data.key;
    $("key-value").textContent = consumerKey;
    btn.textContent = "Get another key";
    show("key-result", true);
    renderExamples();
    for (const entry of cardEls.values()) {
      updateTryNote(entry);
    }
    reveal($("key-result"), $("key-result-title"));
  });

  function renderExamples() {
    if (!consumerKey) {
      return;
    }
    const card = cards.find((c) => c.status === "online") || cards[0];
    let base = location.protocol + "//BOX." + siteHost + "/v1";
    let model = "MODEL";
    if (card && SAFE_BASE.test(card.api_base || "")) {
      base = card.api_base;
      const m = (card.models || []).find((x) => SAFE_MODEL.test(x.name || ""));
      if (m) {
        model = m.name;
      }
    }
    setText(
      $("example-note"),
      card
        ? "The examples call " + card.name + (card.status === "online" ? ", which is online." : ", which is offline right now.")
        : "Replace BOX and MODEL with a box and model from a card."
    );
    setText($("example-curl"),
      "curl " + base + "/chat/completions \\\n" +
      '  -H "Authorization: Bearer ' + consumerKey + '" \\\n' +
      '  -H "Content-Type: application/json" \\\n' +
      "  -d '{\n" +
      '    "model": "' + model + '",\n' +
      '    "messages": [{"role": "user", "content": "Hello"}],\n' +
      '    "stream": true\n' +
      "  }'");
    setText($("example-python"),
      "from openai import OpenAI\n\n" +
      "client = OpenAI(\n" +
      '    base_url="' + base + '",\n' +
      '    api_key="' + consumerKey + '",\n' +
      ")\n" +
      "stream = client.chat.completions.create(\n" +
      '    model="' + model + '",\n' +
      '    messages=[{"role": "user", "content": "Hello"}],\n' +
      "    stream=True,\n" +
      ")\n" +
      "for chunk in stream:\n" +
      "    if chunk.choices and chunk.choices[0].delta.content:\n" +
      '        print(chunk.choices[0].delta.content, end="", flush=True)\n' +
      "print()");
  }

  // ---- Compute you can use ----

  let cards = [];
  let firstCards = true;
  const cardEls = new Map(); // box name -> {el, f, card, ctl, models}
  const cardsPoller = poller(pollCards, REFRESH_EVERY);

  async function pollCards() {
    const r = await call("GET", "/api/boxes");
    const err = $("cards-error");
    if (!r.ok || !Array.isArray(r.data)) {
      say(err, r.status === 0 ? "Cannot reach the server. These cards may be out of date." : r.message || "The cards did not load.", true);
      return;
    }
    err.textContent = "";
    cards = r.data.filter((c) => c && typeof c.name === "string" && BOX_RE.test(c.name));
    renderCards(cards);
    renderExamples();
    if (firstCards) {
      firstCards = false;
      scrollToCard();
    }
  }

  // scrollToCard follows #<box> (the address the agent prints) to that box's card. A page
  // section with the same id wins, so a box name cannot take over the page's own links.
  function scrollToCard() {
    let name = "";
    try {
      name = decodeURIComponent(location.hash.slice(1));
    } catch (e) {
      return;
    }
    if (document.getElementById(name)) {
      return;
    }
    const entry = BOX_RE.test(name) ? cardEls.get(name) : null;
    if (entry) {
      entry.el.scrollIntoView({ block: "start" });
    }
  }

  function makeCard(name) {
    const el = $("card-template").content.firstElementChild.cloneNode(true);
    const f = {};
    for (const node of el.querySelectorAll("[data-f]")) {
      f[node.dataset.f] = node;
    }
    // Card ids are "box-<name>", and ids inside a card "box-<name>_<part>". No page id starts with
    // "box-" and box names have no "_", so a box name can never take a page element's id or
    // another card's.
    el.id = "box-" + name;
    const id = (part) => "box-" + name + "_" + part;
    f.address.id = id("address");
    f.copy.dataset.copy = f.address.id;
    f.copy.setAttribute("aria-label", "Copy the API address of " + name);
    f.prompt.id = id("prompt");
    f["prompt-label"].htmlFor = f.prompt.id;
    f.model.id = id("model");
    f["model-label"].htmlFor = f.model.id;
    f.send.setAttribute("aria-label", "Send the prompt to " + name);
    f.answer.setAttribute("aria-label", "Answer from " + name);
    const entry = { el: el, f: f, card: null, ctl: null, models: "" };
    f.try.addEventListener("submit", (ev) => {
      ev.preventDefault();
      if (entry.ctl) {
        entry.ctl.abort();
      } else {
        tryIt(entry);
      }
    });
    return entry;
  }

  function hoursText(h) {
    if (!h || h <= 0) {
      return "Under a minute";
    }
    if (h < 1) {
      const m = Math.max(1, Math.round(h * 60));
      return plural(m, "minute", "minutes");
    }
    return h.toFixed(1) + " hours";
  }

  function hardwareText(h) {
    if (!h) {
      return "";
    }
    const parts = [];
    if (h.chip) {
      parts.push(h.chip);
    }
    if (h.memory_gb) {
      parts.push(num(h.memory_gb) + " GB memory");
    }
    if (h.gpu_cores) {
      parts.push(num(h.gpu_cores) + " GPU cores");
    }
    if (h.os) {
      parts.push(h.os);
    }
    return parts.join(", ");
  }

  function updateCard(entry, c) {
    const f = entry.f;
    entry.card = c;
    entry.el.dataset.status = c.status === "online" ? "online" : "offline";
    setText(f.title, c.display_name || c.name);
    setText(f.box, c.name);
    setText(f.status, c.status === "online" ? "Online" : "Offline");
    setText(f.description, c.description || "");
    if (c.status === "online") {
      setText(f.seen, "");
    } else if (c.last_seen) {
      const seen = new Date(c.last_seen);
      const today = seen.toDateString() === new Date().toDateString();
      setText(f.seen, "Last seen " + (today ? "" : seen.toLocaleDateString("en-CA") + " ") + clock(seen) + ".");
    } else {
      setText(f.seen, "Not connected yet.");
    }
    setText(f.hardware, hardwareText(c.hardware) || "Not reported");
    setText(f.engine, engineText(c.engine) || "Not reported");
    const modelsKey = JSON.stringify(c.models || []);
    if (modelsKey !== entry.models) {
      entry.models = modelsKey;
      fillModels(f.models, c.models);
      const keep = f.model.value;
      const opts = (c.models || []).map((m) => {
        const o = document.createElement("option");
        o.value = m.name || "";
        o.textContent = m.name || "";
        return o;
      });
      f.model.replaceChildren(...opts);
      if (keep && (c.models || []).some((m) => m.name === keep)) {
        f.model.value = keep;
      }
    }
    setText(f.hours, hoursText(c.hours_online));
    const u = c.usage || {};
    setText(f.served, plural(u.requests_served || 0, "request", "requests") + ", " + plural(u.tokens_served || 0, "token", "tokens"));
    setText(f.queue, num(c.queue || 0) + " waiting, " + num(c.in_flight || 0) + " running");
    setText(f.address, c.api_base || "");
    updateTryNote(entry);
  }

  function updateTryNote(entry) {
    entry.f.note.textContent = consumerKey ? "" : "Get an API key below to try this box.";
  }

  function renderCards(list) {
    const container = $("cards");
    const seen = new Set();
    for (const c of list) {
      let entry = cardEls.get(c.name);
      if (!entry) {
        entry = makeCard(c.name);
        cardEls.set(c.name, entry);
      }
      updateCard(entry, c);
      seen.add(c.name);
    }
    for (const [name, entry] of cardEls) {
      if (!seen.has(name)) {
        if (entry.ctl) {
          entry.ctl.abort();
        }
        entry.el.remove();
        cardEls.delete(name);
      }
    }
    const want = list.map((c) => cardEls.get(c.name).el);
    const have = Array.from(container.children);
    if (want.length !== have.length || want.some((el, i) => el !== have[i])) {
      // Moving a card would drop the focus and the caret of someone typing in it; put them back.
      const active = document.activeElement;
      const caret = active && "selectionStart" in active ? [active.selectionStart, active.selectionEnd] : null;
      for (const el of want) {
        container.append(el);
      }
      if (active && active !== document.activeElement && container.contains(active)) {
        active.focus({ preventScroll: true });
        if (caret) {
          try {
            active.setSelectionRange(caret[0], caret[1]);
          } catch (e) {
            // not a text field
          }
        }
      }
    }
    show("cards-empty", list.length === 0);
  }

  async function tryIt(entry) {
    const f = entry.f;
    const card = entry.card;
    if (!consumerKey) {
      say(f.meta, "Get an API key below first.", true);
      return;
    }
    const prompt = f.prompt.value.trim();
    if (!prompt) {
      say(f.meta, "Type a prompt first.", true);
      f.prompt.focus();
      return;
    }
    const model = f.model.value;
    if (!model || !card || !card.api_base) {
      say(f.meta, "This box lists no model to call.", true);
      return;
    }
    const ctl = new AbortController();
    entry.ctl = ctl;
    f.send.textContent = "Stop";
    f.send.setAttribute("aria-label", "Stop the answer from " + card.name);
    const text = document.createTextNode("");
    f.answer.replaceChildren(text);
    show(f.answer, true);
    say(f.meta, "Waiting for the first token.");
    const t0 = performance.now();
    let first = 0;
    let usage = null;
    let failure = "";
    const onEvent = (obj) => {
      if (obj.error) {
        failure = errorOf(obj) || "The box reported an error.";
        return;
      }
      const ch = Array.isArray(obj.choices) ? obj.choices[0] : null;
      const delta = ch && (ch.delta || ch.message);
      if (delta) {
        const content = typeof delta.content === "string" ? delta.content : "";
        const reasoning = delta.reasoning_content || delta.reasoning;
        if ((content || reasoning) && !first) {
          first = performance.now();
          f.meta.textContent = "Streaming.";
        }
        if (content) {
          text.appendData(content);
          f.answer.scrollTop = f.answer.scrollHeight;
        }
      }
      if (obj.usage) {
        usage = obj.usage;
      }
    };
    try {
      const res = await fetch(card.api_base + "/chat/completions", {
        method: "POST",
        headers: { Authorization: "Bearer " + consumerKey, "Content-Type": "application/json" },
        body: JSON.stringify({ model: model, messages: [{ role: "user", content: prompt }], stream: true }),
        signal: ctl.signal,
        cache: "no-store",
      });
      if (!res.ok) {
        let data = null;
        try {
          data = await res.json();
        } catch (e) {
          data = null;
        }
        failure = errorOf(data) || "The box answered " + res.status + ".";
      } else if ((res.headers.get("Content-Type") || "").includes("text/event-stream")) {
        await readStream(res, onEvent);
      } else {
        onEvent(await res.json());
      }
    } catch (e) {
      failure = ctl.signal.aborted ? "Stopped." : "Could not reach the box.";
    }
    entry.ctl = null;
    f.send.textContent = "Send";
    f.send.setAttribute("aria-label", "Send the prompt to " + card.name);
    if (failure) {
      say(f.meta, failure, true);
      if (!text.data) {
        show(f.answer, false);
      }
      return;
    }
    const parts = [];
    if (usage && Number.isFinite(usage.prompt_tokens) && Number.isFinite(usage.completion_tokens)) {
      parts.push(num(usage.prompt_tokens) + " prompt and " + num(usage.completion_tokens) + " completion tokens");
    } else {
      parts.push("Token counts not reported");
    }
    if (first) {
      parts.push("first token in " + secs(first - t0));
    }
    parts.push(secs(performance.now() - t0) + " in all");
    say(f.meta, parts.join(", ") + ".");
    ledgerPoller.now();
  }

  // readStream reads server-sent events and hands each JSON data line to onEvent.
  async function readStream(res, onEvent) {
    const reader = res.body.getReader();
    const dec = new TextDecoder();
    let buf = "";
    const line = (l) => {
      const s = l.replace(/\r$/, "");
      if (!s.startsWith("data:")) {
        return;
      }
      const data = s.slice(5).trim();
      if (!data || data === "[DONE]") {
        return;
      }
      let obj;
      try {
        obj = JSON.parse(data);
      } catch (e) {
        return;
      }
      if (obj && typeof obj === "object") {
        onEvent(obj);
      }
    };
    for (;;) {
      const { done, value } = await reader.read();
      if (done) {
        break;
      }
      buf += dec.decode(value, { stream: true });
      let i;
      while ((i = buf.indexOf("\n")) >= 0) {
        line(buf.slice(0, i));
        buf = buf.slice(i + 1);
      }
    }
    buf += dec.decode();
    if (buf) {
      line(buf);
    }
  }

  // ---- Ledger ----

  const ledgerPoller = poller(pollLedger, REFRESH_EVERY);

  function cell(tag, text, label, cls) {
    const c = document.createElement(tag);
    c.textContent = text;
    if (label) {
      c.dataset.label = label;
    }
    if (cls) {
      c.className = cls;
    }
    return c;
  }

  function count(n) {
    return n === null || n === undefined ? "none" : num(n);
  }

  function totalsRow(t, name, tag) {
    const tr = document.createElement("tr");
    const head = cell(tag || "td", name, "", "lead");
    if (tag === "th") {
      head.scope = "row";
    }
    tr.append(
      head,
      cell("td", num(t.requests_served || 0), "Requests", "num"),
      cell("td", num(t.prompt_tokens || 0), "Prompt tokens", "num"),
      cell("td", num(t.completion_tokens || 0), "Completion tokens", "num"),
      cell("td", num(t.tokens_served || 0), "Tokens", "num")
    );
    return tr;
  }

  function renderLedger(d) {
    const totals = (d.totals && d.totals.boxes) || [];
    const tb = totals.map((t) => totalsRow(t, t.box || "", "td"));
    if (!tb.length) {
      const tr = document.createElement("tr");
      const td = cell("td", "Totals appear after the first call.", "", "none");
      td.colSpan = 5;
      tr.append(td);
      tb.push(tr);
    }
    $("totals-body").replaceChildren(...tb);
    $("totals-foot").replaceChildren(totalsRow((d.totals && d.totals.all) || {}, "All boxes", "th"));

    const rows = (d.rows || []).map((r) => {
      const tr = document.createElement("tr");
      const when = new Date(r.ts);
      const time = document.createElement("time");
      time.dateTime = r.ts;
      time.textContent = clock(when);
      const tc = cell("td", "", "Time", "lead");
      tc.append(time);
      const ok = r.status >= 200 && r.status < 300;
      tr.append(
        tc,
        cell("td", r.box || "", "Box"),
        cell("td", r.model || "none", "Model", r.model ? "" : "none"),
        cell("td", r.key || "", "Key"),
        cell("td", count(r.prompt_tokens), "Prompt tokens", "num" + (r.prompt_tokens == null ? " none" : "")),
        cell("td", count(r.completion_tokens), "Completion tokens", "num" + (r.completion_tokens == null ? " none" : "")),
        cell("td", r.ttft_ms_including_queue == null ? "none" : secs(r.ttft_ms_including_queue), "First token", "num" + (r.ttft_ms_including_queue == null ? " none" : "")),
        cell("td", secs(r.duration_ms || 0), "Duration", "num"),
        cell("td", String(r.status), "Status", "num" + (ok ? "" : " failed"))
      );
      return tr;
    });
    if (!rows.length) {
      const tr = document.createElement("tr");
      const td = cell("td", "Calls appear here as they happen.", "", "none");
      td.colSpan = 9;
      tr.append(td);
      rows.push(tr);
    }
    $("rows-body").replaceChildren(...rows);
  }

  async function pollLedger() {
    const r = await call("GET", "/api/ledger?limit=50");
    const err = $("ledger-error");
    if (!r.ok || !r.data) {
      say(err, r.status === 0 ? "Cannot reach the server. The ledger may be out of date." : r.message || "The ledger did not load.", true);
      return;
    }
    err.textContent = "";
    renderLedger(r.data);
    $("ledger-updated").textContent = "Updated " + clock(new Date()) + ".";
  }

  window.addEventListener("hashchange", scrollToCard);

  cardsPoller.start();
  ledgerPoller.start();
})();
