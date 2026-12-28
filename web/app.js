// Community Tokens landing page: share a computer, get a key. Every value from the API goes into
// the page as text (textContent); secrets live in this script's memory and leave it only in API
// headers, or in the fragment of a link the person follows, which the browser's history keeps.
"use strict";

(function () {
  const { $, num, plural, BOX_RE, show, setText, say, reveal, clock, call, poller, served, eventText, callsText, setSecret, setSecretText, forgetSecret, revealSecret, keyOnClick } = CT;
  // Card values are the producer's to set. Only these shapes go into a shell or Python example.
  const SAFE_MODEL = /^[A-Za-z0-9._:\/@+-]{1,128}$/;
  const SAFE_BASE = /^https?:\/\/[a-z0-9.-]+(:[0-9]{1,5})?\/v1$/;
  const STATUS_EVERY = 2000;
  const NETWORK_EVERY = 10000; // the map, its figures and the key's examples: the home page has more visitors than the dashboard

  // The agent prints the site's address with #<box>. Cards live on the dashboard, so a box name
  // in the fragment that names nothing on this page goes there.
  function followBox() {
    let name = "";
    try {
      name = decodeURIComponent(location.hash.slice(1));
    } catch (e) {
      return;
    }
    if (BOX_RE.test(name) && !document.getElementById(name)) {
      location.replace("/dashboard#" + name);
    }
  }
  followBox();
  window.addEventListener("hashchange", followBox);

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

  $("owner-key-show").addEventListener("click", () => {
    revealSecret("owner-key-value", $("owner-key-show").getAttribute("aria-pressed") !== "true");
  });

  $("key-show").addEventListener("click", () => {
    revealSecret("key-value", $("key-show").getAttribute("aria-pressed") !== "true");
    renderExamples();
  });

  const siteHost = location.host.replace(/^www\./, "");
  for (const el of document.querySelectorAll("[data-site-host]")) {
    el.textContent = siteHost;
  }
  const updateCmd = $("update-command");
  if (updateCmd) {
    // install.sh works with communitytokens.org unless CT_SERVER names another gateway.
    const server = location.host === "communitytokens.org" ? "" : "CT_SERVER=" + location.origin + " ";
    updateCmd.textContent = "curl -fsSL " + location.origin + "/install.sh | " + server + "sh -s -- --update";
  }

  // On a phone the menu stands folded behind a button, so the live map is on the first screen
  // (style.css). Without scripts the button stays hidden and the menu open.
  const menu = $("menubar");
  function openMenu(open) {
    menu.classList.toggle("open", open);
    $("menu-toggle").setAttribute("aria-expanded", String(open));
  }
  show("menu-toggle", true);
  $("menu-toggle").addEventListener("click", () => openMenu(!menu.classList.contains("open")));
  menu.addEventListener("click", (ev) => {
    if (ev.target.closest("a")) {
      openMenu(false);
    }
  });

  // ---- The live network ----

  // The dashboard's map, standing alone, and three figures of /api/stats. A figure the API did not
  // give shows as a dash. When a read fails, what it gave before stays, and a line says which part is
  // old and when it is from.
  let cards = [];
  let named = false; // whether the gateway's name came
  const readAt = { boxes: null, figures: null, activity: null }; // when each last came
  const map = createNetworkMap({ alone: true });
  const networkPoller = poller(pollNetwork, NETWORK_EVERY);

  async function pollBoxes() {
    const r = await call("GET", "/api/boxes");
    if (!r.ok || !Array.isArray(r.data)) {
      map.still();
      return false;
    }
    cards = r.data.filter((c) => c && typeof c.name === "string" && BOX_RE.test(c.name) && !c.test);
    readAt.boxes = new Date();
    map.setBoxes(cards);
    renderExamples();
    return true;
  }

  async function pollFigures() {
    const r = await call("GET", "/api/stats");
    if (!r.ok || !r.data) {
      return false;
    }
    readAt.figures = new Date();
    for (const el of document.querySelectorAll("[data-net-figure]")) {
      const v = r.data[el.dataset.netFigure];
      setText(el, typeof v === "number" && Number.isFinite(v) ? num(v) : "–");
    }
    return true;
  }

  // readName reads the site's settings, the gateway's name among them, until they come once.
  async function readName() {
    const site = await CT.siteInfo();
    if (site) {
      named = true;
      const name = typeof site.gateway_name === "string" ? site.gateway_name : "";
      map.setName(name.length <= 40 ? name : "");
    }
  }

  const old = (what, at) => what + " did not load." + (at ? " What you see is from " + clock(at) + "." : " Trying again.");

  // One poll reads the boxes, the figures and the activity. The activity has a line of its own for a
  // read that failed, so the map's line waits for the first two alone.
  async function pollNetwork() {
    const activity = pollActivity();
    const [boxes, figures] = await Promise.all([pollBoxes(), pollFigures(), named ? null : readName()]);
    let line = "";
    if (!boxes && !figures) {
      const at = readAt.boxes && readAt.figures ? new Date(Math.min(readAt.boxes, readAt.figures)) : null;
      line = "Cannot reach the server." + (at ? " The map and the figures are from " + clock(at) + "." : " Trying again.");
    } else if (!boxes) {
      line = old("The map", readAt.boxes);
    } else if (!figures) {
      line = old("The figures", readAt.figures);
    }
    say($("net-status"), line, line !== "");
    await activity;
  }

  // ---- Recent activity ----

  // What the boxes did in the last hour, a few lines beside the map (ADR 0075): one came online, one went
  // offline and stayed so, one answered calls, which share a line a box. The rest of the journal is on the
  // dashboard. Every time on it runs by the gateway's clock, so a wrong clock here misleads nobody.
  const MINUTE = 60000;
  const COVERS = 60; // minutes
  const SETTLED = 2 * MINUTE; // a drop shorter than this is left out; an agent tries again within 30 s
  const LIGHTS = MINUTE; // a call older than this, read late, lights no box
  const EVENTS_READ = 200; // events a read asks for, the most the gateway gives
  const EVENTS_KEPT = 500;
  const EVENT_LINES = 5;
  let after = null; // the place in the journal the next read goes on from
  let kept = []; // events with a line here, oldest first
  let since = 0; // from when on the page has every event

  // readEvents reads the newest events, or those after a place in the journal; null when it failed.
  async function readEvents(cursor) {
    const r = await call("GET", "/api/activity?" + (cursor === null ? "" : "after=" + cursor + "&") + "limit=" + EVENTS_READ);
    if (!r.ok || !r.data || !Array.isArray(r.data.events) || !Number.isInteger(r.data.next_after)) {
      return null;
    }
    const events = r.data.events.filter((e) => e && Number.isInteger(e.id) && typeof e.ts === "string" && !Number.isNaN(Date.parse(e.ts)))
      .sort((a, b) => a.id - b.id).map((e) => ({ e: e, at: Date.parse(e.ts) }));
    return { events: events, full: r.data.events.length >= EVENTS_READ, next: r.data.next_after, now: Number.isNaN(r.date) ? Date.now() : r.date };
  }

  // pollActivity reads what is new. When the journal ends before the page's place in it (a database put
  // back from a backup), or a full page says that more waits than one read holds, the page takes the
  // newest events afresh and drops what it had: two reads at most.
  async function pollActivity() {
    let read = await readEvents(after);
    const afresh = after === null || (read !== null && (read.next < after || read.full));
    if (afresh && after !== null) {
      read = await readEvents(null);
    }
    if (!read) {
      say($("home-events-status"), old("The activity", readAt.activity), true);
      show("home-events-span", false); // the hour ran up to the time that line gives
      return;
    }
    if (afresh) {
      kept = [];
      since = read.full && read.events.length > 0 ? read.events[0].at : 0;
    }
    for (const ev of read.events) {
      keep(ev);
      if (!afresh && ev.e.kind === "call" && served(ev.e) && read.now - ev.at < LIGHTS) {
        map.flash(ev.e.box);
      }
    }
    after = read.next;
    readAt.activity = new Date();
    showActivity(read.now);
    say($("home-events-status"), "");
  }

  // keep takes an event the panel has a line for. A box back within SETTLED takes its drop away and adds
  // nothing, so a restart of the gateway leaves no trace. A box back after longer came online. Where the
  // read began in the middle of a restart, the drop itself is out of sight.
  function keep(ev) {
    const { box, kind } = ev.e;
    if (typeof box !== "string" || !BOX_RE.test(box) || !(kind === "box_online" || kind === "box_offline" || (kind === "call" && served(ev.e)))) {
      return;
    }
    if (kind === "box_online") {
      const drop = kept.findLast((k) => k.e.box === box && k.e.kind === "box_offline");
      kept = kept.filter((k) => k !== drop);
      if (ev.at - (drop ? drop.at : since) < SETTLED) {
        return;
      }
    }
    kept.push(ev);
    if (kept.length > EVENTS_KEPT) {
      since = kept.shift().at;
    }
  }

  function ago(ms) {
    const minutes = Math.floor(ms / MINUTE);
    const hours = Math.floor(minutes / 60);
    if (minutes < 1) {
      return "under 1 min ago";
    }
    return minutes < 60 ? minutes + " min ago" : hours < 48 ? hours + " h ago" : num(Math.floor(hours / 24)) + " days ago";
  }

  // showActivity writes the lines as of now, newest first, or the plain line of a quiet network. The hour
  // is shorter while the page has fewer events than that.
  function showActivity(now) {
    const minutes = Math.min(COVERS, Math.floor((now - since) / MINUTE));
    const from = minutes < 1 ? since : now - minutes * MINUTE;
    const settledAt = (k) => k.e.kind !== "box_offline" || now - k.at >= SETTLED;
    // The newest settled event stays past the hour, for the quiet line: a drop beside it may yet end.
    const newest = kept.findLast(settledAt);
    kept = kept.filter((k) => k === newest || k.at >= now - COVERS * MINUTE);
    const words = (events) => (events[0].kind === "call" ? callsText(events) : eventText(events[events.length - 1]));
    const settled = kept.filter(settledAt);
    const lines = new Map(); // box and kind -> its line, the latest last
    for (const k of settled) {
      if (k.at >= from) {
        const key = k.e.box + " " + k.e.kind;
        const events = lines.has(key) ? lines.get(key).events : [];
        events.push(k.e);
        lines.delete(key);
        lines.set(key, { key: key, events: events, at: k.at });
      }
    }
    const shown = [...lines.values()].reverse().slice(0, EVENT_LINES).map((l) => ({ key: l.key, words: words(l.events), at: l.at, ago: ago(now - l.at) }));
    writeLines(shown);
    const period = "In the last " + (minutes === COVERS ? "hour" : minutes > 0 ? minutes + " min" : Math.max(1, Math.ceil((now - since) / 1000)) + " s");
    setText($("home-events-span"), period);
    show("home-events-span", shown.length > 0);
    show("home-quiet", shown.length === 0);
    if (shown.length === 0) {
      const last = settled[settled.length - 1];
      const text = document.createElement("span");
      text.append("The network is quiet: no box came online or answered a call " + period.replace("In", "in") + ".",
        ...(last ? [" Before that: ", ...words([last.e]), ", " + ago(now - last.at) + "."] : []));
      if ($("home-quiet").textContent !== text.textContent) {
        $("home-quiet").replaceChildren(text);
      }
    }
  }

  // writeLines puts the lines in the list. A line that is there already keeps its row, and a text that
  // has not changed is left alone, so a selection in it holds.
  const rows = new Map(); // key -> its row
  function writeLines(lines) {
    const list = $("home-events");
    const keys = new Set(lines.map((l) => l.key));
    for (const [key, li] of rows) {
      if (!keys.has(key)) {
        li.remove();
        rows.delete(key);
      }
    }
    lines.forEach((l, i) => {
      let li = rows.get(l.key);
      if (!li) {
        li = document.createElement("li");
        li.append(document.createElement("span"), " ", document.createElement("time"));
        rows.set(l.key, li);
      }
      const text = document.createElement("span");
      text.append(...l.words);
      if (li.firstElementChild.textContent !== text.textContent) {
        li.firstElementChild.replaceWith(text);
      }
      li.lastElementChild.dateTime = new Date(l.at).toISOString();
      setText(li.lastElementChild, l.ago);
      if (list.children[i] !== li) {
        list.insertBefore(li, list.children[i] || null);
      }
    });
    show(list, lines.length > 0);
  }

  // The map is laid out for the drawing's size and the page's font.
  window.addEventListener("resize", () => map.resize());
  document.fonts.ready.then(() => map.resize());

  // ---- Share your computer ----

  const rawRef = (new URLSearchParams(location.search).get("ref") || "").trim().toLowerCase();
  const referredBy = rawRef.length >= 3 && rawRef.length <= 32 && BOX_RE.test(rawRef) ? rawRef : "";
  if (referredBy) {
    const note = $("referral-note");
    const who = document.createElement("strong");
    who.textContent = referredBy;
    note.replaceChildren(
      document.createTextNode("Invited by "),
      who,
      document.createTextNode(": once your computer answers its first call for another key, they receive the Friend Bringer badge.")
    );
    show(note, true);
  }

  // Choose your gateway: the hub's list of community gateways. This page's own is chosen, and each
  // other online one is a plain link to its own page, so no code, key, invite or referral goes along.
  // Names, places and addresses are the gateways' to set: they go in as isolated text, and a link
  // takes an origin alone.
  const MAX_GATEWAYS = 24;
  const gatewayPoller = poller(loadGateways, 15000);

  function gatewayOrigin(raw) {
    let u;
    try {
      u = new URL(raw);
    } catch (e) {
      return "";
    }
    const secure = u.protocol === "https:" || (u.protocol === "http:" && location.protocol === "http:");
    const bare = !u.username && !u.password && u.pathname === "/" && !u.search && !u.hash;
    return secure && bare && u.host ? u.origin : "";
  }

  function enrollsOn(name) {
    const line = $("enroll-gateway");
    if (!name) {
      line.textContent = "This form enrolls on " + siteHost + ".";
      return;
    }
    const who = document.createElement("bdi");
    who.textContent = name;
    line.replaceChildren("This form enrolls on ", who, ", " + siteHost + ".");
  }

  function gatewayItem(gw, origin) {
    const open = !gw.self && gw.status === "online";
    const li = document.createElement("li");
    const card = document.createElement(open ? "a" : "div");
    card.className = "gateway-option";
    if (open) {
      card.href = origin + "/#share-your-computer";
      card.rel = "noopener noreferrer";
    } else if (gw.self) {
      card.setAttribute("aria-current", "true");
    }
    const part = (tag, cls, text) => {
      const el = document.createElement(tag);
      el.className = cls;
      el.textContent = text;
      card.append(el);
    };
    part("bdi", "gateway-name", gw.name || gw.id || siteHost);
    // A gateway sets its own name. Its id is fixed at the hub from enrollment on.
    if (!gw.self && typeof gw.id === "string" && gw.id) {
      part("span", "gateway-id", "ID: " + gw.id);
    }
    if (typeof gw.location === "string" && gw.location) {
      part("bdi", "gateway-place", gw.location);
    }
    const count = (n) => (Number.isInteger(n) && n >= 0 ? num(n) : "\u2013");
    part("span", "gateway-state", (gw.status === "online" ? "Online" : "Offline") + ", " + count(gw.online_boxes) + " of " +
      count(gw.total_boxes) + " boxes online");
    part("span", "gateway-host", gw.self ? siteHost : new URL(origin).host);
    if (gw.self) {
      part("span", "gateway-chosen", "Chosen: this page");
    } else if (open && gw.open_to_members === false) {
      part("span", "gateway-members", "Members chosen by its steward");
    }
    li.append(card);
    return li;
  }

  async function loadGateways() {
    const r = await call("GET", "/api/constellation");
    const list = r.ok && r.data && Array.isArray(r.data.gateways) ? r.data.gateways.filter((g) => g && typeof g === "object") : [];
    const self = list.find((g) => g.self === true);
    if (!self) {
      say($("gateway-status"), "The list of gateways did not load. Trying again; the form below works meanwhile.");
      return;
    }
    gatewayPoller.stop();
    const usable = list.map((g) => [g, g.self === true ? location.origin : gatewayOrigin(g.public_url)]).filter((e) => e[1]);
    const shown = usable.slice(0, MAX_GATEWAYS);
    $("gateway-list").replaceChildren(...shown.map((e) => gatewayItem(e[0], e[1])));
    const missing = list.length - shown.length;
    say($("gateway-status"), missing > 0 ? plural(missing, "more gateway is", "more gateways are") + " listed on the dashboard." : "");
    enrollsOn(typeof self.name === "string" ? self.name : "");
  }
  enrollsOn("");
  gatewayPoller.start();

  const en = { code: "", secret: "", state: "", invite: "", box: "", display: "", lastMessage: "" };
  const statusPoller = poller(pollStatus, STATUS_EVERY);

  const boxInput = $("box");
  boxInput.addEventListener("input", () => {
    const v = boxInput.value.trim().toLowerCase();
    $("boxname-preview").textContent = v || "yourbox";
    boxInput.removeAttribute("aria-invalid");
  });
  $("invite").addEventListener("input", () => $("invite").removeAttribute("aria-invalid"));
  $("start-owner-key").addEventListener("input", () => $("start-owner-key").removeAttribute("aria-invalid"));

  // The invite and recovery owner key are masked like passwords, since the form may be on a
  // projector and anyone who reads them can start enrollment. Show reveals them while typed; Get
  // the command, and starting again, mask them.
  function showInvite(on) {
    $("invite").type = on ? "text" : "password";
    $("invite-show").setAttribute("aria-pressed", on ? "true" : "false");
    $("invite-show").textContent = on ? "Hide" : "Show";
  }
  $("invite-show").addEventListener("click", () => showInvite($("invite-show").getAttribute("aria-pressed") !== "true"));

  function showStartOwnerKey(on) {
    $("start-owner-key").type = on ? "text" : "password";
    $("start-owner-key-show").setAttribute("aria-pressed", on ? "true" : "false");
    $("start-owner-key-show").textContent = on ? "Hide" : "Show";
  }
  $("start-owner-key-show").addEventListener("click", () =>
    showStartOwnerKey($("start-owner-key-show").getAttribute("aria-pressed") !== "true")
  );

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
    forgetSecret("owner-key-value");
    $("confirm-code").value = "";
    $("owner-key").value = "";
    $("start-owner-key").value = "";
    showStartOwnerKey(false);
    $("confirm-button").disabled = false;
  }

  // The steps of the two forms are counted by name alone (ADR 0087): a form was begun, the command was shown,
  // the computer ran it and was confirmed, a key was made.
  $("enroll-form").addEventListener("focusin", () => CT.visit("share_opened"), { once: true });
  $("key-form").addEventListener("focusin", () => CT.visit("key_opened"), { once: true });

  $("enroll-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    showInvite(false);
    showStartOwnerKey(false);
    const msg = $("start-message");
    const invite = $("invite").value.trim();
    const startOwnerKey = $("start-owner-key").value.trim();
    const box = boxInput.value.trim().toLowerCase();
    const display = $("display-name").value.trim();
    if (!invite && !startOwnerKey) {
      say(msg, "Enter an invite code, or enter your box's owner key to re-enroll it.", true);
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
    await start({ invite: invite, box: box, display: display }, startOwnerKey, false);
  });

  $("owner-form").addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const key = $("owner-key").value.trim();
    if (!key) {
      say($("owner-message"), "Enter the box's owner key.", true);
      $("owner-key").focus();
      return;
    }
    await start({ invite: en.invite, box: en.box, display: en.display }, key, true);
  });

  // start begins an enrollment. A declared location goes with it when the field holds one. From
  // the taken-name owner-key form, the field's value always goes: prefilled from the box it keeps
  // the box's location, emptied it clears it. From the main form without a location, the gateway
  // keeps a re-enrolled box's existing location.
  async function start(f, ownerKey, fromTaken) {
    const msg = fromTaken ? $("owner-message") : $("start-message");
    const buttons = [$("start-button"), $("owner-button")];
    buttons.forEach((b) => (b.disabled = true));
    say(msg, "Starting.");
    const body = { invite: f.invite, box: f.box, display_name: f.display };
    const place = $("location").value.trim();
    if (fromTaken || place) {
      body.location = place;
    }
    if (ownerKey) {
      body.owner_key = ownerKey;
    }
    if (referredBy && referredBy !== f.box) {
      body.referred_by = referredBy;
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
    const taken = r.data.taken && !r.data.proved;
    show("taken", taken);
    show("proved", !!r.data.proved);
    $("waiting-status").textContent = "Checking every 2 seconds.";
    show("enroll-command", true);
    CT.visit("share_command_shown");
    reveal($("enroll-command"), $("command-title"));
    statusPoller.start();
    if (taken && !place) {
      prefillLocation(f.box);
    }
  }

  // prefillLocation shows a taken box's declared location, so the owner key keeps it unless the
  // producer changes the field.
  async function prefillLocation(box) {
    const r = await call("GET", "/api/boxes/" + encodeURIComponent(box));
    if (r.ok && r.data && typeof r.data.location === "string" && !$("location").value.trim() && en.box === box) {
      $("location").value = r.data.location;
    }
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
        CT.visit("share_command_ran");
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
    if (m.context_length) { // what the figure is: "served" by the engine, or the "model maximum"
      parts.push("context " + num(m.context_length) + (m.context_label ? ", " + m.context_label : ""));
    }
    return parts.join(", ");
  }

  function modelList(models) {
    const ul = document.createElement("ul");
    ul.className = "models";
    for (const m of models || []) {
      const li = document.createElement("li");
      const name = document.createElement("span");
      name.textContent = m.name || "";
      li.append(name);
      const d = modelDetail(m);
      if (d) {
        const detail = document.createElement("span");
        detail.textContent = " (" + d + ")";
        li.append(detail);
      }
      ul.append(li);
    }
    return ul;
  }

  function renderMachine(m) {
    const dl = $("machine-facts");
    dl.replaceChildren();
    const h = m.hardware || {};
    const e = m.engine;
    fact(dl, "Computer", m.hostname);
    fact(dl, "Chip", h.chip);
    fact(dl, "Memory", h.memory_gb ? num(h.memory_gb) + " GB" : "");
    fact(dl, "GPU cores", h.gpu_cores ? num(h.gpu_cores) : "");
    fact(dl, "System", [h.os, h.arch].filter(Boolean).join(", "));
    fact(dl, "Engine", e ? [e.name, e.version].filter(Boolean).join(" ") : "");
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
      $("live-card-link").setAttribute("href", "/dashboard#" + d.box);
    }
    show("enroll-live", true);
    CT.visit("share_computer_confirmed");
    reveal($("enroll-live"), $("live-title"));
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
    showInvite(false);
    $("invite").focus();
  });

  $("share-another").addEventListener("click", () => {
    clearEnrollment();
    showInvite(false);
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

  // The two links carry the key in the fragment, which never reaches a server, and only while
  // they are followed; each page takes the key from it and removes it from the address bar. The
  // browser's history keeps the keyed address (ledger ruling 7e), which the panel says.
  keyOnClick($("key-dashboard"), () => (consumerKey ? "/dashboard#k=" + encodeURIComponent(consumerKey) : ""));
  keyOnClick($("key-messenger"), () => (consumerKey ? "/messenger#k=" + encodeURIComponent(consumerKey) : ""));

  function retryDate(r) {
    if (r.data && typeof r.data.retry_at === "string") {
      const d = new Date(r.data.retry_at);
      if (!Number.isNaN(d.getTime())) {
        return d;
      }
    }
    const wait = Number.parseInt(r.retryAfter || "", 10);
    if (Number.isFinite(wait) && wait > 0) {
      return new Date(Date.now() + wait * 1000);
    }
    return null;
  }

  function localHHMM(d) {
    return d.toLocaleTimeString("en-CA", { hour: "2-digit", minute: "2-digit", hour12: false });
  }

  function showKeyRefusal(msg, text) {
    const link = document.createElement("a");
    link.href = "/messenger";
    link.textContent = "Open the messenger";
    msg.replaceChildren(document.createTextNode(text + " "), link, document.createTextNode("."));
    msg.classList.add("error");
  }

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
      if (r.status === 429) {
        const at = retryDate(r);
        const text = at
          ? "This network has used its keys for this hour. Try again at " + localHHMM(at) + ", or paste a key you saved."
          : "This network has used its keys for this hour. Try again later, or paste a key you saved.";
        showKeyRefusal(msg, text);
      } else if (r.status === 503) {
        showKeyRefusal(msg, "New keys are paused. Keys already issued still work.");
      } else {
        say(msg, r.message || "The server's answer lacks a key.", true);
      }
      return;
    }
    say(msg, "");
    consumerKey = r.data.key;
    setSecret("key-value", consumerKey);
    showVouch(typeof r.data.label === "string" && /^[a-z2-7]{6}$/.test(r.data.label) ? r.data.label : "");
    btn.textContent = "Get another key";
    await pollBoxes(); // the examples name the first online box
    renderExamples();
    show("key-result", true);
    CT.visit("key_made");
    reveal($("key-result"), $("key-result-title"));
  });

  // The vouch part names the key by its public label, which the ledger shows too, and links to the
  // dashboard's vouch window with the label in the fragment. The key itself stays out of both.
  let keyLabel = "";
  function showVouch(label) {
    keyLabel = label;
    show("key-vouch", label !== "");
    if (!label) {
      return;
    }
    setText($("key-public-label"), label);
    setText($("key-vouch-link"), location.origin + "/dashboard#vouch=" + label);
    checkVouches();
  }

  // checkVouches reads the key's public vouchers: box names, and steward for the network's steward.
  async function checkVouches() {
    const label = keyLabel;
    const status = $("key-vouch-status");
    say(status, "Checking.");
    const r = await call("GET", "/api/vouches?subject_type=key&subject_id=" + encodeURIComponent(label));
    if (label !== keyLabel) {
      return;
    }
    if (!r.ok || !r.data || !Array.isArray(r.data.vouchers)) {
      say(status, r.message || "Could not check the vouches.", true);
      return;
    }
    const steward = r.data.vouchers.includes("steward");
    const boxes = r.data.vouchers.filter((v) => v !== "steward").length;
    const boxText = num(boxes) + (boxes === 1 ? " box" : " boxes");
    let text = "Not vouched yet.";
    if (steward && boxes > 0) {
      text = "Vouched by the steward and " + boxText + ".";
    } else if (steward) {
      text = "Vouched by the steward.";
    } else if (boxes > 0) {
      text = "Vouched by " + boxText + ".";
    }
    say(status, text);
  }
  $("key-vouch-refresh").addEventListener("click", checkVouches);

  // The examples call the first online box.
  function renderExamples() {
    if (!consumerKey) {
      return;
    }
    // An open box first, so a new key's first call is not refused; a vouched-only box only when
    // no open box is online.
    const online = cards.filter((c) => c.status === "online");
    const card = online.find((c) => !c.vouched_only) || online[0] || cards[0];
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
        : "Replace BOX and MODEL with a box and model from a card on the dashboard."
    );
    const shown = $("key-show").getAttribute("aria-pressed") === "true";
    const displayedKey = shown ? consumerKey : "ctk_your_key";
    const curlWith = (k) =>
      "curl " + base + "/chat/completions \\\n" +
      '  -H "Authorization: Bearer ' + k + '" \\\n' +
      '  -H "Content-Type: application/json" \\\n' +
      "  -d '{\n" +
      '    "model": "' + model + '",\n' +
      '    "messages": [{"role": "user", "content": "Hello"}],\n' +
      '    "stream": true\n' +
      "  }'";
    const pythonWith = (k) =>
      "from openai import OpenAI\n\n" +
      "client = OpenAI(\n" +
      '    base_url="' + base + '",\n' +
      '    api_key="' + k + '",\n' +
      ")\n" +
      "stream = client.chat.completions.create(\n" +
      '    model="' + model + '",\n' +
      '    messages=[{"role": "user", "content": "Hello"}],\n' +
      "    stream=True,\n" +
      ")\n" +
      "for chunk in stream:\n" +
      "    if chunk.choices and chunk.choices[0].delta.content:\n" +
      '        print(chunk.choices[0].delta.content, end="", flush=True)\n' +
      "print()";
    setSecretText("example-curl", curlWith(consumerKey), curlWith(displayedKey));
    setSecretText("example-python", pythonWith(consumerKey), pythonWith(displayedKey));
  }

  // ---- Featured Community Showcase & Hero Boxes ----

  function safeShowcasePath(path) {
    return typeof path === "string" && path.startsWith("/api/showcase/") ? path : "";
  }

  function cleanHeroRole(role) {
    const r = String(role || "").trim();
    if (!r || r.length > 18 || (r.includes("(") && !r.includes(")"))) {
      return "";
    }
    return r;
  }

  function makeHeroPill(boxName, model, role, boxInfo) {
    const link = document.createElement("a");
    link.className = "home-hero-pill";
    link.href = "/hero/" + encodeURIComponent(boxName);
    const dot = document.createElement("span");
    dot.className = "hero-dot" + (boxInfo && boxInfo.status === "online" ? " online" : "");
    dot.setAttribute("aria-hidden", "true");
    link.append(dot);
    const label = (boxInfo && boxInfo.display_name) ? boxInfo.display_name : boxName;
    const nameEl = document.createElement("strong");
    nameEl.textContent = label;
    link.append(nameEl);
    const shortRole = cleanHeroRole(role);
    const parts = [];
    if (model) parts.push(model);
    if (shortRole && shortRole !== model) parts.push(shortRole);
    if (parts.length > 0) {
      const meta = document.createElement("span");
      meta.className = "home-hero-pill-meta";
      meta.textContent = parts.join(" · ");
      link.append(meta);
    }
    link.title = label + (model ? " · " + model : "") + (role ? " · " + role : "");
    return link;
  }

  function showcaseNodesOf(item) {
    if (Array.isArray(item.nodes) && item.nodes.length > 0) {
      return item.nodes.filter((n) => n && typeof n.box === "string" && BOX_RE.test(n.box));
    }
    const out = [];
    if (typeof item.code_box === "string" && BOX_RE.test(item.code_box)) {
      out.push({ box: item.code_box, model: item.code_model || "", role: "code" });
    }
    if (typeof item.image_box === "string" && BOX_RE.test(item.image_box)) {
      out.push({ box: item.image_box, model: item.image_model || "", role: "images" });
    }
    return out;
  }

  function renderHomeShowcaseCard(item, boxMap, isLead) {
    const card = document.createElement("article");
    card.className = isLead ? "home-showcase-card home-showcase-card--lead" : "home-showcase-card";

    const head = document.createElement("div");
    head.className = "home-showcase-head";
    const title = document.createElement("h3");
    const titleLink = document.createElement("a");
    titleLink.href = safeShowcasePath(item.preview_url) || "/showcase";
    if (safeShowcasePath(item.preview_url)) {
      titleLink.target = "_blank";
      titleLink.rel = "noopener noreferrer";
    }
    titleLink.textContent = item.title || item.id;
    title.append(titleLink);
    head.append(title);
    if (typeof item.item_count === "number" && item.item_count > 0) {
      const count = document.createElement("span");
      count.className = "home-showcase-count";
      count.textContent = item.item_count === 1 ? "1 item" : num(item.item_count) + " items";
      head.append(count);
    }
    card.append(head);

    const blurb = String(item.summary || item.prompt || "").trim();
    if (blurb) {
      const sum = document.createElement("p");
      sum.className = "home-showcase-summary";
      sum.textContent = blurb.length > 180 ? blurb.slice(0, 177).trimEnd() + "..." : blurb;
      card.append(sum);
    }

    const previewPath = safeShowcasePath(item.preview_url);
    if (previewPath) {
      const frame = document.createElement("iframe");
      frame.className = "home-showcase-frame";
      frame.setAttribute("sandbox", "");
      frame.loading = "lazy";
      frame.title = (item.title || item.id) + " sandboxed preview";
      frame.src = previewPath + "?t=" + encodeURIComponent(item.updated_at || "");
      card.append(frame);
    }

    const nodes = showcaseNodesOf(item);
    if (nodes.length > 0) {
      const heroWrap = document.createElement("div");
      heroWrap.className = "home-showcase-heroes";
      const lbl = document.createElement("span");
      lbl.className = "home-heroes-label";
      lbl.textContent = "Powered by Hero Boxes:";
      heroWrap.append(lbl);
      for (const n of nodes) {
        heroWrap.append(makeHeroPill(n.box, n.model || "", n.role || "", boxMap[n.box]));
      }
      card.append(heroWrap);
    }

    const actions = document.createElement("div");
    actions.className = "home-showcase-actions";
    if (previewPath) {
      const prev = document.createElement("a");
      prev.className = "button";
      prev.href = previewPath;
      prev.target = "_blank";
      prev.rel = "noopener noreferrer";
      prev.textContent = "Open full preview";
      actions.append(prev);
    }
    const all = document.createElement("a");
    all.className = "button";
    all.href = "/showcase";
    all.textContent = "View on Showcase";
    actions.append(all);
    card.append(actions);

    return card;
  }

  async function loadHomeShowcase() {
    const listEl = $("home-showcase-list");
    const statusEl = $("home-showcase-status");
    if (!listEl || !statusEl) return;

    const [scRes, boxRes] = await Promise.all([
      call("GET", "/api/showcase"),
      call("GET", "/api/boxes"),
    ]);

    const boxMap = {};
    if (boxRes.ok && Array.isArray(boxRes.data)) {
      for (const b of boxRes.data) {
        if (b && typeof b.name === "string" && BOX_RE.test(b.name) && !b.test) {
          boxMap[b.name] = b;
        }
      }
    }

    const items = scRes.ok && Array.isArray(scRes.data) ? scRes.data : [];
    const featured = items.slice(0, 3);

    if (featured.length === 0) {
      setText(statusEl, "Community builds published via POST /api/showcase appear here.");
      listEl.replaceChildren();
    } else {
      setText(
        statusEl,
        featured.length === 1
          ? "Showing 1 featured community build."
          : "Showing " + featured.length + " featured community builds."
      );
      listEl.replaceChildren(...featured.map((it, idx) => renderHomeShowcaseCard(it, boxMap, idx === 0)));
    }
  }

  networkPoller.start();
  loadHomeShowcase();
  CT.playLive();
})();
