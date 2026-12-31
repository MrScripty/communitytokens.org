// An owner's own status, beside their box's (ADR 0070). A box's owner turns sharing on in this
// browser, on the box's Hero Profile, and while any page of the site is open its script says
// "online" or "away" once a minute. The gateway forgets a status it has not heard for three minutes,
// so a closed laptop, a lost connection and a browser that froze the page all end it.
//
// What the browser keeps is a pass, which sets this owner's status and opens nothing else, and when
// the last input came. The owner key goes out once, in a header, and is kept nowhere. The pages of
// one browser share both, so input in any of them counts for all. On a box's own address the store
// is another site's and empty, so the messenger there says nothing.
//
// Every page loads this file from /presence.js, the messenger from /_/presence.js.
"use strict";

window.CTPresence = (function () {
  const PASSES = "ct.presence.v1"; // {"away": bool, "boxes": {name: {"pass", "ends_at"}}}
  const INPUT = "ct.presence.input.v1"; // the last input, in ms since 1970 by this computer's clock
  const RENEW = 60 * 1000; // the gateway holds a page's word for three times this
  const AWAY_AFTER = 10 * 60 * 1000;
  const PAUSE_AFTER = 60 * 60 * 1000;
  const NOTE_EVERY = 5 * 1000; // how often input is written down
  const GONE_AFTER = 12 * 1000; // the gateway lets a closed page's word stand for ten seconds
  const PRESS = 1000; // a press on the bar's buttons is over by then
  const PASS_RE = /^cts_[a-z2-7]{80,200}$/;
  const BOX_RE = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;

  // The statuses a person can share. Anything else, and a card without the field, reads as blank.
  const statusOf = (v) => (v === "online" || v === "away" ? v : "");

  // ---- What the browser keeps ----

  const memory = new Map(); // in place of a store the browser refuses: this page alone then shares
  let refused = false;

  function read(key) {
    try {
      return refused ? memory.get(key) || null : window.localStorage.getItem(key);
    } catch (e) {
      refused = true;
      return memory.get(key) || null;
    }
  }

  function write(key, value) {
    memory.set(key, value);
    try {
      window.localStorage.setItem(key, value);
    } catch (e) {
      refused = true;
    }
  }

  function drop(key) {
    memory.delete(key);
    try {
      window.localStorage.removeItem(key);
    } catch (e) {
      refused = true;
    }
  }

  // load is the passes as they stand, with anything misshapen left out.
  function load() {
    let kept = null;
    try {
      kept = JSON.parse(read(PASSES) || "null");
    } catch (e) {
      kept = null;
    }
    const boxes = new Map();
    for (const [name, v] of Object.entries((kept && kept.boxes) || {})) {
      if (BOX_RE.test(name) && v && typeof v.pass === "string" && PASS_RE.test(v.pass)) {
        boxes.set(name, { pass: v.pass, ends_at: typeof v.ends_at === "string" ? v.ends_at : "" });
      }
    }
    return { away: !!(kept && kept.away), boxes: boxes };
  }

  function save(s) {
    if (s.boxes.size === 0) {
      drop(PASSES);
      drop(INPUT);
      return;
    }
    write(PASSES, JSON.stringify({ away: s.away, boxes: Object.fromEntries(s.boxes) }));
  }

  // quiet is how long ago the last input came, in ms. A clock set back would make it negative, and
  // the count then starts again from now.
  function quiet() {
    const now = Date.now();
    const at = Number(read(INPUT));
    if (!Number.isFinite(at) || at <= 0) {
      return PAUSE_AFTER; // nobody has touched a page since the store was cleared
    }
    if (at > now) {
      write(INPUT, String(now));
      return 0;
    }
    return now - at;
  }

  // ---- What the pages say to the gateway ----

  const newPage = () => Array.from(crypto.getRandomValues(new Uint8Array(12)), (b) => b.toString(16).padStart(2, "0")).join("");
  let page = newPage(); // this page's name for itself; a new one each time it says goodbye
  let status = "off"; // off, online, away or paused
  let reached = true; // the gateway took this page's last word
  const seen = new Map(); // box name -> what everyone sees of its owner, "" for blank, while that is known
  let note = ""; // what the bar says of sharing that ends or has ended
  let idle = false; // the last look found no input for ten minutes
  let timer = 0;
  let turn = Promise.resolve(); // one renewal at a time, so an older word never lands last
  const watchers = [];

  const inTime = () => (typeof AbortSignal.timeout === "function" ? AbortSignal.timeout(10 * 1000) : undefined);

  // send makes one request and returns {ok, status, data, message}; status 0 is no answer. With
  // keepalive the request goes on when its page closes.
  async function send(method, query, secret, body, keepalive) {
    const init = { method: method, headers: { Authorization: "Bearer " + secret }, cache: "no-store", keepalive: !!keepalive,
      signal: inTime() };
    if (body) {
      init.headers["Content-Type"] = "application/json";
      init.body = JSON.stringify(body);
    }
    try {
      const res = await fetch("/api/presence" + query, init);
      const data = await res.json().catch(() => null);
      const message = data && data.error && typeof data.error.message === "string" ? data.error.message : "";
      return { ok: res.ok, status: res.status, data: data, message: message };
    } catch (e) {
      return { ok: false, status: 0, data: null, message: "" };
    }
  }

  // goodbye tells the gateway that this page is closing, or its owner has gone quiet. The browser
  // may cut it short, and then the gateway forgets the page by itself.
  function goodbye() {
    const gone = page;
    page = newPage();
    for (const v of load().boxes.values()) {
      send("DELETE", "?page=" + gone, v.pass, null, true);
    }
  }

  // ask reads what everyone sees of this owner, for a page that has gone quiet and sends no word:
  // another browser of theirs can still share.
  async function ask() {
    for (const name of load().boxes.keys()) {
      let card = null;
      try {
        const res = await fetch("/api/boxes/" + name, { cache: "no-store", signal: inTime() });
        card = res.ok ? await res.json() : null;
      } catch (e) {
        card = null;
      }
      if (status !== "paused") {
        return;
      }
      if (card) {
        seen.set(name, statusOf(card.owner_status));
      } else {
        seen.delete(name);
      }
    }
    draw();
  }

  // tell renews every box's status once. A pass the gateway no longer takes leaves the store, unless
  // another page has put a newer one in its place.
  async function tell(word) {
    let all = true;
    for (const [name, v] of load().boxes) {
      if (status !== word) {
        return; // a newer look is waiting its turn
      }
      const r = await send("PUT", "", v.pass, { page: page, status: word });
      if (r.status === 401) {
        const s = load();
        if (s.boxes.has(name) && s.boxes.get(name).pass === v.pass) {
          s.boxes.delete(name);
          save(s);
          note = "Your status as the owner of " + name + " is off: the site no longer takes this browser's pass. Turn it on again on the box's Hero Profile.";
        }
      } else if (!r.ok) {
        all = false;
      } else if (status === word) {
        seen.set(name, statusOf(r.data && r.data.owner_status));
      }
    }
    reached = all;
    if (load().boxes.size === 0) {
      status = "off";
    }
    draw();
  }

  // look works out what to say from the last input in any page and says it. It runs once a minute, at
  // the moment a quiet stretch reaches ten minutes or an hour, and when something changes. After a
  // sleep the clock has moved on, so the first look finds the quiet hours and says nothing.
  function look() {
    window.clearTimeout(timer);
    timer = 0;
    const s = load();
    if (s.boxes.size === 0) {
      status = "off";
      draw();
      return turn;
    }
    note = "";
    const q = quiet();
    idle = q >= AWAY_AFTER;
    const next = q < AWAY_AFTER ? AWAY_AFTER - q : q < PAUSE_AFTER ? PAUSE_AFTER - q : status === "paused" ? RENEW : GONE_AFTER;
    timer = window.setTimeout(look, Math.min(RENEW, next));
    if (q >= PAUSE_AFTER) {
      if (status !== "paused") {
        status = "paused";
        seen.clear();
        goodbye();
      } else if (!document.hidden) {
        ask();
      }
      draw(); // each time: a page back from the browser's cache still shows the words it left with
      return turn;
    }
    const word = s.away || q >= AWAY_AFTER ? "away" : "online";
    if (status !== word) {
      status = word;
      seen.clear(); // until the gateway answers this word
    }
    draw();
    turn = turn.then(() => (status === word ? tell(word) : undefined));
    return turn;
  }

  // touched notes input. A person who comes back after a quiet stretch shows as here at once, unless
  // they had chosen away. When that input is a press on one of the bar's buttons, the look waits for its
  // click: other words above the button can wrap to fewer lines and move it from under a finger.
  let notedAt = 0;
  function touched(ev) {
    if (status === "off") {
      return; // most visitors share nothing, so their input costs no read of the store
    }
    const now = Date.now();
    const was = quiet();
    if (Math.abs(now - notedAt) < NOTE_EVERY && was < AWAY_AFTER) {
      return;
    }
    if (load().boxes.size === 0) {
      return; // sharing stopped in another page, whose word of it is on its way here
    }
    notedAt = now;
    write(INPUT, String(now));
    if (was >= AWAY_AFTER && bar && ev.target instanceof Node && bar.actions.contains(ev.target)) {
      window.clearTimeout(timer);
      timer = window.setTimeout(look, PRESS); // the click looks sooner
    } else if (was >= AWAY_AFTER) {
      look();
    }
  }

  // ---- What its owner does ----

  // start turns sharing on for box with its owner key and returns send's answer. That answer is the
  // pass alone: the status starts with the first renewal, in a browser that can also end it.
  async function start(box, ownerKey) {
    const r = await send("POST", "", ownerKey, { box: box });
    if (r.ok && r.data && PASS_RE.test(r.data.pass)) {
      const s = load();
      const old = s.boxes.get(box);
      s.away = false;
      s.boxes.set(box, { pass: r.data.pass, ends_at: String(r.data.ends_at || "") });
      write(INPUT, String(Date.now()));
      save(s);
      if (old) {
        send("DELETE", "", old.pass);
      }
      await look();
    }
    return r;
  }

  // stop turns sharing off in this browser, for box or for every box. The passes go first, so no page
  // renews again, whatever the gateway answers. It returns the words that say how it went.
  async function stop(box) {
    const s = load();
    const gone = [...s.boxes].filter(([name]) => !box || name === box);
    for (const [name] of gone) {
      s.boxes.delete(name);
    }
    save(s);
    if (s.boxes.size === 0) {
      status = "off"; // at once: input while the answers are on their way is no longer written down
      note = "Turning sharing off."; // and the bar stays, with no button to press twice
      draw();
    }
    const answers = await Promise.all(gone.map(([, v]) => send("DELETE", "", v.pass, null, true)));
    let how = "Sharing is off. Your status shows as blank.";
    if (answers.some((r) => r.status === 0 || r.status >= 500)) {
      how = "Sharing is off in this browser. The server did not answer, so your status can show for up to 3 more minutes.";
    } else if (answers.some((r) => r.data && statusOf(r.data.owner_status))) {
      how = "Sharing is off in this browser. Another browser of yours still shares your status.";
    }
    note = how;
    look();
    return how;
  }

  function setAway(away) {
    const s = load();
    s.away = away;
    write(INPUT, String(Date.now()));
    save(s);
    return look();
  }

  // ---- The bar at the top of each page ----

  // Whoever shares sees so on every page, with the way to change it. The bar is no live region: it
  // speaks only after a press of one of its own buttons.
  let bar = null;

  // The bar's first button offers the other choice than the one kept. A quiet stretch and the input
  // that ends it change the status and leave the choice, so the words hold still under a press.
  const IM_AWAY = "I'm away";
  const IM_ONLINE = "I'm online";

  function button(text, onClick) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "btn btn-sm";
    b.textContent = text;
    b.addEventListener("click", onClick);
    return b;
  }

  function makeBar() {
    const el = document.createElement("div");
    el.className = "presence-bar";
    el.setAttribute("role", "group");
    el.setAttribute("aria-label", "Your status");
    const text = document.createElement("p");
    text.className = "presence-text";
    text.tabIndex = -1;
    const said = document.createElement("p");
    said.className = "visually-hidden";
    said.setAttribute("role", "status");
    const mode = button("", async () => {
      await setAway(mode.textContent === IM_AWAY); // the press does what the button says
      said.textContent = text.textContent;
    });
    const off = button("Stop sharing", async () => {
      text.focus({ preventScroll: true }); // both buttons go
      said.textContent = await stop("");
    });
    const actions = document.createElement("div");
    actions.className = "presence-actions";
    actions.append(mode, off);
    el.append(text, actions, said);
    const site = document.querySelector("header.window");
    if (site) {
      site.append(el);
    } else {
      document.querySelector("main .window > .titlebar").after(el); // the messenger
    }
    return { el: el, text: text, actions: actions, mode: mode };
  }

  const asOwner = (names) => "as the owner of " + (names.length < 2 ? names.join("") : names.slice(0, -1).join(", ") + " and " + names[names.length - 1]);

  // words says what everyone sees. Between browsers online stands over away, and away over a quiet
  // one, so another browser's word can stand where this one's does not.
  function words(boxes) {
    const said = status === "paused" ? "" : status;
    const stands = (v) => boxes.filter((name) => v !== said && seen.get(name) === v);
    const others = ["online", "away"].filter((v) => stands(v).length > 0)
      .map((v) => "Everyone still sees you as " + v + ", " + asOwner(stands(v)) + ", from another page or browser of yours.");
    if (status === "paused") {
      return ["This browser shares nothing after an hour without input. It shares again when you are back."].concat(
        others, boxes.every((name) => seen.get(name) === "") ? "Your status shows as blank." : []).join(" ");
    }
    if (!reached) {
      return "The server did not take your status, so it may show as blank. This page keeps trying.";
    }
    const mine = boxes.filter((name) => !seen.get(name) || seen.get(name) === said);
    return (others.length > 0 ? ["You are " + status + " in this browser."] : []).concat(
      others, mine.length > 0 ? "Everyone can see that you are " + status + ", " + asOwner(mine) + "." : []).join(" ");
  }

  function draw() {
    const s = load();
    const boxes = [...s.boxes.keys()];
    if (boxes.length > 0 || note) {
      bar = bar || makeBar();
      const text = [boxes.length > 0 ? words(boxes) : "", note].filter(Boolean).join(" ");
      if (bar.text.textContent !== text) {
        bar.text.textContent = text;
      }
      bar.mode.textContent = s.away ? IM_ONLINE : IM_AWAY;
      bar.actions.hidden = boxes.length === 0;
      bar.el.dataset.status = status;
    }
    if (bar) {
      bar.el.hidden = boxes.length === 0 && !note;
    }
    for (const fn of watchers) {
      fn();
    }
  }

  // ---- Start ----

  for (const type of ["pointerdown", "pointermove", "keydown", "wheel", "touchstart", "touchmove"]) {
    window.addEventListener(type, touched, { passive: true, capture: true });
  }
  window.addEventListener("storage", (ev) => {
    // Sharing changed in another page (a null key is a cleared store), or someone came back in one.
    if (ev.key === PASSES || ev.key === null || (ev.key === INPUT && (idle || quiet() >= AWAY_AFTER))) {
      look();
    }
  });
  window.addEventListener("pagehide", () => {
    if (status === "online" || status === "away") {
      goodbye();
      status = "paused"; // a renewal still in line stays unsent
    }
  });
  window.addEventListener("pageshow", (ev) => {
    if (ev.persisted) { // back from the browser's cache of pages
      look();
    }
  });
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden && status !== "off") {
      look();
    }
  });
  look();

  return {
    statusOf: statusOf,
    start: start,
    stop: stop,
    boxes: () => load().boxes,
    status: () => status,
    onChange: (fn) => watchers.push(fn),
  };
})();
