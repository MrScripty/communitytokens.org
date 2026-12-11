// Community Compute Dashboard. Every figure on it comes from the gateway's API: /api/stats,
// /api/boxes, /api/activity and /api/ledger. Every value goes into the page as text
// (textContent); a key handed over in the address lives in this script's memory only.
"use strict";

(function () {
  // takeKey takes a key handed over as #k=<key> into memory and removes it from the address,
  // so it stays out of the history and off the screen. "" when the fragment holds none.
  function takeKey() {
    const m = /^#k=([^&]*)$/.exec(location.hash);
    if (!m) {
      return "";
    }
    let key = "";
    try {
      key = decodeURIComponent(m[1]);
    } catch (e) {
      key = "";
    }
    history.replaceState(null, "", location.pathname + location.search);
    return /^ctk_[a-z2-7]{8,64}$/.test(key) ? key : "";
  }
  // This script runs in the head, before the body exists, so the key leaves the address before
  // the page is drawn.
  const handed = takeKey();
  document.addEventListener("DOMContentLoaded", () => main(handed, takeKey));
})();

function main(handed, takeKey) {
  let consumerKey = handed;
  const { $, num, BOX_RE, show, setText, say, clock, secs, plural, errorOf, call, poller, keyOnClick } = CT;
  const EVERY = 2000; // stats, boxes and activity
  const LEDGER_EVERY = 5000;
  const CONSOLE_MAX = 200;
  const RECENT_MAX = 6;
  const NET_MAX = 16;
  const PAGE = 50; // activity events per request
  const SAFE_ADDR = /^https?:\/\/[a-z0-9.-]+(:[0-9]{1,5})?$/;
  const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)");
  const SVG_NS = $("net-svg").namespaceURI;

  const finite = (v) => typeof v === "number" && Number.isFinite(v);
  // A figure the API did not give shows as a dash, never as 0 or a guess.
  const DASH = "–";
  const n = (v) => (finite(v) ? num(v) : DASH);

  // place returns a <bdi> holding a declared location, so right-to-left letters in it cannot
  // reorder the rest of the line.
  function place(text) {
    const b = document.createElement("bdi");
    b.textContent = text;
    return b;
  }

  // isolated wraps a declared location in first-strong isolate characters, for SVG text, which
  // has no <bdi>.
  function isolated(text) {
    return "\u2068" + text + "\u2069";
  }

  function span(cls, text) {
    const s = document.createElement("span");
    if (cls) {
      s.className = cls;
    }
    s.textContent = text;
    return s;
  }

  // ---- Health of the live figures ----

  // The status line says "Live" only once stats, boxes and activity have each answered since the
  // page opened (or the tab showed again), and while each answered within the last STALE_AFTER ms.
  // STALE_AFTER is longer than a poll's pause plus call()'s read timeout, so a slow answer that
  // arrives in time never flips the line; a read that hangs ends at the timeout and flips it then,
  // and the watchdog below flips it even when nothing returns.
  const STALE_AFTER = 8000; // 2 s between polls + 5 s read timeout + 1 s
  const LIVE_POLLS = ["stats", "boxes", "activity"];
  const failing = new Set();
  const lastOK = {}; // poll name -> time of its last success since the clock started; absent before
  let since = 0; // when the clock started: page open, or the tab shown again
  function startClock() {
    since = performance.now();
    for (const name of LIVE_POLLS) {
      delete lastOK[name];
    }
    failing.clear();
  }
  startClock();
  function health(name, ok) {
    if (ok) {
      failing.delete(name);
      lastOK[name] = performance.now();
    } else {
      failing.add(name);
    }
    showHealth();
  }
  function showHealth() {
    const now = performance.now();
    const answered = LIVE_POLLS.every((name) => name in lastOK);
    const stale = failing.size > 0 ||
      LIVE_POLLS.some((name) => now - (name in lastOK ? lastOK[name] : since) > STALE_AFTER);
    const el = $("dash-status");
    setText(el, stale ? "Cannot reach the server. The figures may be out of date."
      : answered ? "Live: the figures refresh every 2 seconds." : "Waiting for the first figures.");
    el.classList.toggle("error", stale);
  }
  showHealth();
  window.setInterval(() => {
    if (!document.hidden) {
      showHealth();
    }
  }, 1000);
  // Polls sleep while the tab is hidden; when it shows again, Live waits for fresh answers.
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) {
      startClock();
      showHealth();
    }
  });

  // fit keeps the first items of a list that its window shows on the projector, where the window
  // has a fixed height; note(k), when given, says what the k items left out are. Elsewhere the
  // window grows with its list and nothing is left out.
  function fit(list, note) {
    const body = list.parentElement;
    const over = () => body.scrollHeight > body.clientHeight + 1;
    let hidden = 0;
    while (list.childElementCount > 1 && over()) {
      list.lastElementChild.remove();
      hidden++;
    }
    if (hidden && note) {
      const more = document.createElement("li");
      more.className = "more";
      more.textContent = note(hidden);
      list.append(more);
      while (list.childElementCount > 2 && over()) {
        more.previousElementSibling.remove();
        hidden++;
        more.textContent = note(hidden);
      }
    }
  }

  // ---- Community Stats and Network Throughput ----

  function stat(name, text) {
    for (const el of document.querySelectorAll('[data-stat="' + name + '"]')) {
      setText(el, text);
    }
  }

  let lastThroughput = [];

  async function pollStats() {
    const r = await call("GET", "/api/stats");
    health("stats", r.ok && !!r.data);
    if (!r.ok || !r.data) {
      return;
    }
    const s = r.data;
    stat("boxes_online", n(s.boxes_online));
    stat("boxes_total_text", finite(s.boxes_total) ? "of " + num(s.boxes_total) + " enrolled" : "");
    stat("memory_gb_shared", finite(s.memory_gb_shared) ? num(s.memory_gb_shared) + " GB" : DASH);
    stat("gpu_cores_shared", n(s.gpu_cores_shared));
    stat("keys_today", n(s.keys_today));
    stat("calls_today", n(s.calls_today));
    stat("tokens_today", n(s.tokens_today));
    stat("tokens_all", n(s.tokens_all));
    lastThroughput = Array.isArray(s.throughput) ? s.throughput : [];
    renderThroughput();
  }

  function svgEl(tag, attrs, cls) {
    const el = document.createElementNS(SVG_NS, tag);
    for (const k of Object.keys(attrs || {})) {
      el.setAttribute(k, String(attrs[k]));
    }
    if (cls) {
      el.setAttribute("class", cls);
    }
    return el;
  }

  // renderThroughput draws one bar per minute, oldest first; the last is the current minute,
  // still filling. Heights are relative to the hour's peak.
  function renderThroughput() {
    const list = lastThroughput;
    const svg = $("thr-svg");
    const w = svg.clientWidth;
    const h = svg.clientHeight;
    if (!w || !h) {
      return;
    }
    svg.setAttribute("viewBox", "0 0 " + w + " " + h);
    const values = list.map((x) => (x && finite(x.completion_tokens) ? x.completion_tokens : null));
    const peak = values.reduce((a, v) => (v !== null && v > a ? v : a), 0);
    const slot = list.length ? w / list.length : w;
    const gap = slot > 5 ? 2 : 0;
    const parts = [svgEl("line", { x1: 0, y1: h - 1, x2: w, y2: h - 1 }, "baseline")];
    values.forEach((v, i) => {
      const height = v && peak ? Math.max(3, Math.round(((h - 6) * v) / peak)) : 0;
      const bar = svgEl("rect", { x: (i * slot).toFixed(1), y: h - 2 - height, width: Math.max(1, slot - gap).toFixed(1), height: height },
        i === values.length - 1 ? "bar now" : "bar");
      bar.setAttribute("data-tokens", v === null ? "" : String(v));
      bar.setAttribute("data-minute", list[i] && typeof list[i].minute === "string" ? list[i].minute : "");
      parts.push(bar);
    });
    svg.replaceChildren(...parts);
    const last = values.length ? values[values.length - 1] : null;
    setText($("thr-now"), n(last));
    setText($("thr-peak"), values.some((v) => v !== null) ? num(peak) : DASH);
    setText($("thr-summary"), values.length
      ? "Bars for " + values.length + " minutes. This minute: " + n(last) + " completion tokens. Peak: " + num(peak) + "."
      : "");
  }

  // ---- Boxes: network, load, top boxes and cards ----

  let cards = [];
  let firstCards = true;
  const cardEls = new Map(); // box name -> {el, f, card, ctl, models}

  async function pollBoxes() {
    const r = await call("GET", "/api/boxes");
    // The console names a box's hardware from its card, so activity starts once cards were asked for.
    activityPoller.start();
    const err = $("cards-error");
    health("boxes", r.ok && Array.isArray(r.data));
    if (!r.ok || !Array.isArray(r.data)) {
      say(err, r.status === 0 ? "Cannot reach the server. These cards may be out of date." : r.message || "The cards did not load.", true);
      return;
    }
    setText(err, "");
    cards = r.data.filter((c) => c && typeof c.name === "string" && BOX_RE.test(c.name) && !c.test);
    renderNetwork();
    renderLoad();
    renderTop();
    renderCards(cards);
    if (firstCards) {
      firstCards = false;
      scrollToCard();
    }
  }

  // The network: the gateway in the middle, each box a pixel computer around it. The drawing is
  // laid out again only when the boxes, their locations or the window's size change, so a
  // pulse is never restarted by a refresh.
  const PC = [
    "OOOOOOOOOOOOOO",
    "OGGGGGGGGGGGGO",
    "OGOOOOOOOOOOGO",
    "OGOSSSSSSSSOGO",
    "OGOSSSSSSSSOGO",
    "OGOSSSSSSSSOGO",
    "OGOSSSSSSSSOGO",
    "OGOOOOOOOOOOGO",
    "OGGGGGGGGGGGGO",
    "OOOOOOOOOOOOOO",
    "     OGGGO    ",
    "   OOOOOOOOO  ",
    "   OGGGGGGGO  ",
    "   OOOOOOOOO  ",
  ];
  const PC_CELLS = 14;

  const net = { nodes: new Map(), key: "", links: null, boxes: null, gateway: null, more: null };

  function pixelComputer() {
    const g = svgEl("g", {}, "pc");
    PC.forEach((row, y) => {
      let x = 0;
      while (x < row.length) {
        const ch = row[x];
        let end = x + 1;
        while (end < row.length && row[end] === ch) {
          end++;
        }
        if (ch !== " ") {
          g.append(svgEl("rect", { x: x, y: y, width: end - x, height: 1 }, ch === "O" ? "px-o" : ch === "G" ? "px-g" : "screen"));
        }
        x = end;
      }
    });
    return g;
  }

  function netFrame() {
    if (net.links) {
      return;
    }
    const svg = $("net-svg");
    svg.setAttribute("shape-rendering", "crispEdges");
    net.links = svgEl("g", {}, "links");
    net.boxes = svgEl("g", {}, "nodes");
    const gw = svgEl("g", {}, "gateway");
    const img = svgEl("image", { href: "/img/logo.png", width: 88, height: 88, x: 0, y: 0 });
    const label = svgEl("text", { "text-anchor": "middle" }, "net-label");
    label.textContent = "Gateway";
    gw.append(img, label);
    net.gateway = { g: gw, img: img, label: label };
    net.more = svgEl("text", { x: 12, y: 0 }, "net-label place");
    svg.replaceChildren(net.links, gw, net.boxes, net.more);
  }

  function makeNode(name) {
    const link = svgEl("line", {}, "link");
    const g = svgEl("g", { "data-box": name }, "node");
    const icon = pixelComputer();
    const label = svgEl("text", { "text-anchor": "middle" }, "net-label");
    const nameT = svgEl("tspan", {}, "");
    nameT.textContent = name;
    const placeT = svgEl("tspan", {}, "net-label place");
    label.append(nameT, placeT);
    g.append(icon, label);
    net.links.append(link);
    net.boxes.append(g);
    return { g: g, link: link, icon: icon, label: label, nameT: nameT, placeT: placeT, flashTimer: 0 };
  }

  function renderNetwork() {
    netFrame();
    const svg = $("net-svg");
    const W = svg.clientWidth;
    const H = svg.clientHeight;
    // Online boxes first when there are more than the drawing holds; each keeps its place by name,
    // so a box going offline does not move.
    const shown = cards.slice(0, NET_MAX).sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    const key = [W, H].concat(shown.map((c) => c.name + "\u0000" + (c.location || ""))).join("\u0001"); // bidi: a layout key, never shown
    if (key !== net.key && W && H) {
      net.key = key;
      layoutNetwork(shown, W, H);
    }
    for (const c of shown) {
      const node = net.nodes.get(c.name);
      if (!node) {
        continue;
      }
      const online = c.status === "online";
      const serving = online && finite(c.in_flight) && c.in_flight > 0;
      for (const el of [node.g, node.link]) {
        el.setAttribute("data-status", online ? "online" : "offline");
        el.classList.toggle("serving", serving);
      }
    }
    const online = cards.filter((c) => c.status === "online");
    show("net-empty", online.length === 0);
    const sentence = (list) => list.map((c) => c.name + (c.location ? " (" + isolated(c.location) + ")" : "")).join(", ");
    const offline = cards.filter((c) => c.status !== "online");
    setText($("net-summary"),
      plural(online.length, "box", "boxes") + " online." +
      (online.length ? " Online: " + sentence(online) + "." : "") +
      (offline.length ? " Offline: " + sentence(offline) + "." : ""));
  }

  function layoutNetwork(shown, W, H) {
    svgSize($("net-svg"), W, H);
    const small = W < 600;
    const px = small ? 3 : 4;
    const icon = PC_CELLS * px;
    const gs = small ? 64 : 92;
    const cx = W / 2;
    const cy = H / 2 - (small ? 8 : 14);
    const gw = net.gateway;
    gw.img.setAttribute("x", String(cx - gs / 2));
    gw.img.setAttribute("y", String(cy - gs / 2));
    gw.img.setAttribute("width", String(gs));
    gw.img.setAttribute("height", String(gs));
    gw.label.setAttribute("x", String(cx));
    gw.label.setAttribute("y", String(cy + gs / 2 + 20));

    const names = new Set(shown.map((c) => c.name));
    for (const [name, node] of net.nodes) {
      if (!names.has(name)) {
        node.g.remove();
        node.link.remove();
        net.nodes.delete(name);
      }
    }
    const count = shown.length;
    const lineH = 1.2 * parseFloat(getComputedStyle(gw.label).fontSize);
    // Each label: the box name and, when declared, "· <location>" on a second line. On a wide
    // drawing it sits beside the node, so the ellipse needs only the icon's height; on a narrow
    // one it sits over or under the node.
    let widest = 0;
    const nodes = shown.map((c) => {
      let node = net.nodes.get(c.name);
      if (!node) {
        node = makeNode(c.name);
        net.nodes.set(c.name, node);
      }
      const loc = typeof c.location === "string" ? c.location : ""; // bidi: shown through isolated()
      node.placeT.textContent = loc ? "· " + isolated(loc) : "";
      node.lines = loc ? 2 : 1;
      node.width = Math.max(node.nameT.getComputedTextLength(), loc ? node.placeT.getComputedTextLength() : 0);
      widest = Math.max(widest, node.width);
      return node;
    });
    const beside = !small;
    const rx = beside
      ? Math.max(gs / 2 + icon, W / 2 - icon / 2 - 12 - widest - 6)
      : Math.max(icon, W / 2 - icon / 2 - 8);
    const ry = beside
      ? Math.max(icon / 2, H / 2 - icon / 2 - 10)
      : Math.max(icon / 2, H / 2 - (icon / 2 + 2 * lineH + 14));
    // Four, eight or twelve boxes turn by half a step, so none sits on the gateway's vertical.
    const turn = count % 4 === 0 ? Math.PI / count : 0;
    nodes.forEach((node, i) => {
      const a = Math.PI + turn + (2 * Math.PI * i) / Math.max(count, 1);
      const x = cx + rx * Math.cos(a);
      const y = cy + ry * Math.sin(a);
      node.g.setAttribute("transform", "translate(" + (x - icon / 2).toFixed(1) + " " + (y - icon / 2).toFixed(1) + ")");
      node.icon.setAttribute("transform", "scale(" + px + ")");
      node.link.setAttribute("x1", String(cx));
      node.link.setAttribute("y1", String(cy));
      node.link.setAttribute("x2", x.toFixed(1));
      node.link.setAttribute("y2", y.toFixed(1));
      let lx;
      let ly;
      if (beside) {
        // Right of a node on the right, left of one on the left, centred on the icon.
        const right = Math.cos(a) >= 0;
        node.label.setAttribute("text-anchor", right ? "start" : "end");
        lx = right ? icon + 12 : -12;
        ly = icon / 2 - ((node.lines - 1) * lineH) / 2 + 0.35 * lineH;
      } else {
        // Over the node in the upper half, under it otherwise; whichever stays inside the drawing.
        node.label.setAttribute("text-anchor", "middle");
        const top = y - icon / 2 - 8 - node.lines * lineH;
        const bottom = y + icon / 2 + node.lines * lineH + 4;
        const above = (Math.sin(a) < -0.3 && top >= 0) || bottom > H;
        ly = above ? -8 - (node.lines - 1) * lineH : icon + lineH;
        lx = icon / 2;
        if (x - node.width / 2 < 4) {
          lx += 4 - (x - node.width / 2);
        } else if (x + node.width / 2 > W - 4) {
          lx += W - 4 - (x + node.width / 2);
        }
      }
      node.label.setAttribute("x", String(lx));
      node.label.setAttribute("y", String(ly));
      node.placeT.setAttribute("x", String(lx));
      node.placeT.setAttribute("dy", "1.2em");
    });
    const hidden = cards.length - shown.length;
    net.more.textContent = hidden > 0 ? "and " + plural(hidden, "more box", "more boxes") + " on the cards below" : "";
    net.more.setAttribute("y", String(H - 10));
  }

  function svgSize(svg, W, H) {
    svg.setAttribute("viewBox", "0 0 " + W + " " + H);
  }

  // flash marks a box that finished a call, for a moment.
  function flash(box) {
    const node = net.nodes.get(box);
    if (!node) {
      return;
    }
    node.g.classList.add("flash");
    window.clearTimeout(node.flashTimer);
    node.flashTimer = window.setTimeout(() => node.g.classList.remove("flash"), 1600);
  }

  function renderLoad() {
    const online = cards.filter((c) => c.status === "online");
    show("load-empty", online.length === 0);
    const items = online.map((c) => {
      const li = document.createElement("li");
      li.dataset.box = c.name;
      const row = document.createElement("div");
      row.className = "load-row";
      if (finite(c.slots) && c.slots > 0 && c.slots <= 16) {
        const meter = document.createElement("span");
        meter.className = "slots";
        meter.setAttribute("aria-hidden", "true");
        for (let i = 0; i < c.slots; i++) {
          meter.append(span(finite(c.in_flight) && i < c.in_flight ? "slot used" : "slot", ""));
        }
        row.append(meter);
      }
      const text = finite(c.slots)
        ? n(c.in_flight) + " of " + num(c.slots) + " slots in use, " + n(c.queue) + " waiting"
        : n(c.in_flight) + " running, " + n(c.queue) + " waiting";
      row.append(span("load-text", text));
      li.append(span("label", c.name), row);
      return li;
    });
    $("loads").replaceChildren(...items);
    fit($("loads"), (k) => "and " + plural(k, "more box", "more boxes") + " online");
  }

  function renderTop() {
    const served = (c) => (c.usage && finite(c.usage.tokens_served) ? c.usage.tokens_served : 0);
    const ranked = cards.filter((c) => served(c) > 0)
      .sort((a, b) => served(b) - served(a) || (a.name < b.name ? -1 : 1))
      .slice(0, 5);
    show("top-empty", ranked.length === 0);
    $("tops").replaceChildren(...ranked.map((c, i) => {
      const li = document.createElement("li");
      li.dataset.box = c.name;
      const body = document.createElement("div");
      body.append(span("label", c.name), document.createElement("br"),
        span("", plural(c.usage.tokens_served, "token", "tokens") + ", " +
          (finite(c.usage.requests_served) ? plural(c.usage.requests_served, "call", "calls") : DASH + " calls")));
      li.append(span("rank", String(i + 1)), body);
      return li;
    }));
    fit($("tops"));
  }

  // ---- Recent Activity and Live Console ----

  let after = null; // the activity cursor: the last event id seen
  const recent = []; // newest last

  async function pollActivity() {
    for (let round = 0; round < 10; round++) {
      const first = after === null;
      const r = await call("GET", first ? "/api/activity?limit=" + PAGE : "/api/activity?after=" + after + "&limit=" + PAGE);
      const ok = r.ok && r.data && Array.isArray(r.data.events);
      health("activity", ok);
      if (!ok) {
        return;
      }
      const events = r.data.events.filter((e) => e && Number.isInteger(e.id)).sort((a, b) => a.id - b.id);
      // A box that came online since the last card refresh: its card holds the hardware the line names.
      if (events.some((e) => e.kind === "box_online" && !hardware(e.box))) {
        await pollBoxes();
      }
      const lines = events.map((e) => consoleLine(e)).filter(Boolean);
      appendConsole(lines, first);
      for (const e of events) {
        if (!first && e.kind === "call" && served(e) && typeof e.box === "string") {
          flash(e.box);
        }
        recent.push(e);
      }
      recent.splice(0, Math.max(0, recent.length - RECENT_MAX));
      if (Number.isInteger(r.data.next_after) && r.data.next_after >= 0) {
        after = r.data.next_after;
      }
      if (first || events.length < PAGE) {
        break;
      }
    }
    renderRecent();
  }

  // who is the box name, and " · <location>" when one was declared.
  function who(e) {
    const parts = [document.createTextNode(typeof e.box === "string" ? e.box : "")];
    const loc = typeof e.location === "string" ? e.location : ""; // bidi: shown below through place()
    if (loc) {
      parts.push(document.createTextNode(" · "), place(loc));
    }
    return parts;
  }

  function hardware(box) {
    const c = cards.find((x) => x.name === box);
    const h = c && c.hardware;
    if (!h) {
      return "";
    }
    const parts = [];
    if (h.chip) {
      parts.push(h.chip);
    }
    if (finite(h.memory_gb) && h.memory_gb > 0) {
      parts.push(num(h.memory_gb) + " GB");
    }
    return parts.length ? " (" + parts.join(", ") + ")" : "";
  }

  function served(e) {
    return e.status >= 200 && e.status < 300;
  }

  function tokens(e) {
    return finite(e.prompt_tokens) && finite(e.completion_tokens) ? e.prompt_tokens + e.completion_tokens : null;
  }

  // consoleLine writes one event as a terminal line, for example
  // "[11:42:17] call finished sevslaptop qwen4:35b-a3b 253 tokens 44.4 tok/s".
  function consoleLine(e) {
    const p = document.createElement("p");
    p.className = "line";
    p.dataset.kind = e.kind;
    p.dataset.id = String(e.id);
    const when = new Date(e.ts);
    p.append(span("t", "[" + (isNaN(when) ? "" : clock(when)) + "]"), " ");
    const model = typeof e.model === "string" ? e.model : "";
    switch (e.kind) {
      case "box_online":
        p.append(...who(e), " connected" + hardware(e.box));
        break;
      case "box_offline":
        p.append(...who(e), " offline");
        break;
      case "call":
        if (served(e)) {
          const t = tokens(e);
          p.append(["call finished", e.box, model, t === null ? "tokens not reported" : plural(t, "token", "tokens"),
            finite(e.tokens_per_second) ? num(e.tokens_per_second) + " tok/s" : ""].filter(Boolean).join(" "));
        } else {
          p.append(span("bad", ["call ended", e.box, model, "status " + e.status].filter(Boolean).join(" ")));
        }
        break;
      default:
        return null;
    }
    return p;
  }

  function appendConsole(lines, jump) {
    const box = $("live-console");
    const list = $("console-lines");
    const atEnd = box.scrollHeight - box.scrollTop - box.clientHeight < 48;
    list.append(...lines);
    while (list.childElementCount > CONSOLE_MAX) {
      list.firstElementChild.remove();
    }
    show("console-empty", list.childElementCount === 0);
    if (lines.length && (jump || atEnd)) {
      box.scrollTo({ top: box.scrollHeight, behavior: jump || reduceMotion.matches ? "auto" : "smooth" });
    }
  }

  function recentText(e) {
    switch (e.kind) {
      case "box_online":
        return [...who(e), " came online"];
      case "box_offline":
        return [...who(e), " went offline"];
      case "call": {
        if (!served(e)) {
          return [span("bad", "A call to " + e.box + " ended with status " + e.status)];
        }
        const t = tokens(e);
        return [e.box + (t === null ? " served a call; its engine reported no token counts" : " served " + plural(t, "token", "tokens"))];
      }
    }
    return null;
  }

  function renderRecent() {
    const items = [];
    for (const e of recent.slice().reverse()) {
      const parts = recentText(e);
      if (!parts) {
        continue;
      }
      const li = document.createElement("li");
      li.dataset.kind = e.kind;
      const when = new Date(e.ts);
      const t = document.createElement("time");
      if (!isNaN(when)) {
        t.dateTime = e.ts;
        t.textContent = clock(when);
      }
      const text = document.createElement("span");
      text.append(...parts);
      li.append(t, " ", text);
      items.push(li);
    }
    $("activity").replaceChildren(...items);
    // On the projector the list holds as many of the newest events as its window shows.
    fit($("activity"));
    show("activity-empty", items.length === 0);
  }

  // ---- Compute you can use: the cards, with Try it and Chat ----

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
    f.chat.setAttribute("aria-label", "Chat with " + name);
    const chatAddress = () => (entry.card && SAFE_ADDR.test(entry.card.address || "") ? entry.card.address : "");
    keyOnClick(f.chat,
      () => (consumerKey && chatAddress() ? chatAddress() + "/#k=" + encodeURIComponent(consumerKey) : ""),
      () => chatAddress() + "/");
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

  // hoursText reads hours_online, which the gateway rounds to a hundredth of an hour. A box that
  // never connected, or a card without the figure, shows a dash.
  function hoursText(c) {
    const h = c.hours_online;
    if (!finite(h) || (c.status !== "online" && !c.last_seen)) {
      return DASH;
    }
    if (h <= 0) {
      return "Under a minute";
    }
    if (h < 1) {
      const mins = Math.max(1, Math.round(h * 60));
      return plural(mins, "minute", "minutes");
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

  function engineText(e) {
    return e ? [e.name, e.version].filter(Boolean).join(" ") : "";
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

  function fillModels(ul, models) {
    const items = [];
    for (const md of models || []) {
      const li = document.createElement("li");
      li.append(span("", md.name || ""));
      const d = modelDetail(md);
      if (d) {
        li.append(span("detail", " (" + d + ")"));
      }
      items.push(li);
    }
    ul.replaceChildren(...items);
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
    const loc = typeof c.location === "string" ? c.location : ""; // bidi: shown below through place()
    show(f["place-fact"], loc !== "");
    if (f.place.textContent !== loc) {
      f.place.replaceChildren(place(loc));
    }
    setText(f.hardware, hardwareText(c.hardware) || "Not reported");
    setText(f.engine, engineText(c.engine) || "Not reported");
    const modelsKey = JSON.stringify(c.models || []);
    if (modelsKey !== entry.models) {
      entry.models = modelsKey;
      fillModels(f.models, c.models);
      const keep = f.model.value;
      const opts = (c.models || []).map((md) => {
        const o = document.createElement("option");
        o.value = md.name || "";
        o.textContent = md.name || "";
        return o;
      });
      f.model.replaceChildren(...opts);
      if (keep && (c.models || []).some((md) => md.name === keep)) {
        f.model.value = keep;
      }
    }
    setText(f.hours, hoursText(c));
    const u = c.usage || {};
    setText(f.served, finite(u.requests_served) && finite(u.tokens_served)
      ? plural(u.requests_served, "request", "requests") + ", " + plural(u.tokens_served, "token", "tokens")
      : DASH);
    setText(f.queue, finite(c.queue) && finite(c.in_flight) ? num(c.queue) + " waiting, " + num(c.in_flight) + " running" : DASH);
    setText(f.address, c.api_base || "");
    // Chat opens the box's messenger. Its plain address shows on hover; the key, when this page
    // holds one, joins the fragment only as the link is followed (see makeCard).
    if (SAFE_ADDR.test(c.address || "")) {
      if (f.chat.getAttribute("href") !== c.address + "/") {
        f.chat.setAttribute("href", c.address + "/");
      }
      show(f.chat, true);
    } else {
      show(f.chat, false);
    }
    f.note.textContent = consumerKey ? "" : "Get an API key on the home page to try this box.";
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
      say(f.meta, "Get an API key on the home page first.", true);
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
    // The call is in the ledger and the activity journal now; show it without waiting.
    ledgerPoller.now();
    activityPoller.now();
    statsPoller.now();
    boxesPoller.now();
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

  function count(v) {
    return v === null || v === undefined ? "none" : num(v);
  }

  function totalsRow(t, name, tag) {
    const tr = document.createElement("tr");
    const head = cell(tag || "td", name, "", "lead");
    if (tag === "th") {
      head.scope = "row";
    }
    tr.append(
      head,
      cell("td", n(t.requests_served), "Requests", "num"),
      cell("td", n(t.prompt_tokens), "Prompt tokens", "num"),
      cell("td", n(t.completion_tokens), "Completion tokens", "num"),
      cell("td", n(t.tokens_served), "Tokens", "num")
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
      const failed = finite(r.status) && (r.status < 200 || r.status >= 300);
      tr.append(
        tc,
        cell("td", r.box || "", "Box"),
        cell("td", r.model || "none", "Model", r.model ? "" : "none"),
        cell("td", r.key || "", "Key"),
        cell("td", count(r.prompt_tokens), "Prompt tokens", "num" + (r.prompt_tokens == null ? " none" : "")),
        cell("td", count(r.completion_tokens), "Completion tokens", "num" + (r.completion_tokens == null ? " none" : "")),
        cell("td", r.ttft_ms_including_queue == null ? "none" : secs(r.ttft_ms_including_queue), "First token", "num" + (r.ttft_ms_including_queue == null ? " none" : "")),
        cell("td", finite(r.duration_ms) ? secs(r.duration_ms) : DASH, "Duration", "num"),
        cell("td", finite(r.status) ? String(r.status) : DASH, "Status", "num" + (failed ? " failed" : ""))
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
    setText(err, "");
    renderLedger(r.data);
    $("ledger-updated").textContent = "Updated " + clock(new Date()) + ".";
  }

  // ---- Start ----

  function showKey() {
    show("key-held", !!consumerKey);
    show("key-missing", !consumerKey);
  }
  showKey();

  const statsPoller = poller(pollStats, EVERY);
  const boxesPoller = poller(pollBoxes, EVERY);
  const activityPoller = poller(pollActivity, EVERY);
  const ledgerPoller = poller(pollLedger, LEDGER_EVERY);

  let resizing = 0;
  window.addEventListener("resize", () => {
    window.cancelAnimationFrame(resizing);
    resizing = window.requestAnimationFrame(() => {
      net.key = "";
      renderNetwork();
      renderThroughput();
      renderRecent();
      renderLoad();
      renderTop();
    });
  });
  // A key pasted into the address of an open dashboard arrives as a fragment change.
  window.addEventListener("hashchange", () => {
    const key = takeKey();
    if (!key) {
      scrollToCard();
      return;
    }
    consumerKey = key;
    showKey();
    for (const entry of cardEls.values()) {
      if (entry.card) {
        updateCard(entry, entry.card);
      }
    }
  });

  statsPoller.start();
  boxesPoller.start(); // starts the activity poller after its first answer
  ledgerPoller.start();
  CT.siteInfo();
}
