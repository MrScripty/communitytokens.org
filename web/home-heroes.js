// The heroes on the landing page (ADR 0083): the hero of the day on the roof, and a window for every
// computer of the network, lit while it is online and dark while it is offline, with a free one at the end.
// /api/heroes says which computers have a window, what each one looks like and whose day it is. The names,
// the places and who is online come with the boxes that app.js reads for the map. All of it goes into the
// page as text.
"use strict";

(function () {
  const { $, BOX_RE, num, show, setText, call, poller, svgEl, figure } = window.CT;
  const { rest } = window.CTFrame;
  const HEROES_EVERY = 60000;
  const FOUNDING_UNTIL = "2026-12-31"; // the last day of the Genesis Member badge, in Vancouver
  const DAY_RE = /^\d{4}-\d{2}-\d{2}$/;
  const part = $("the-heroes");
  const list = $("windows");
  const free = list.querySelector(".free");
  const wall = part.querySelector(".wall");
  const day = $("hero-day");
  const scene = day.querySelector(".signal");
  const [caped, besideHero] = [".caped", ".beside-it"].map((s) => scene.querySelector(s));

  // What stands in a room is what its computer did, by the first of these that is true. Computers that did
  // the same take its rooms in turn. In the first and third room the thing stands at the right.
  const ROOMS = [
    { did: (u) => u.videos_generated > 0, rooms: [["/img/figures/room-videos-1.webp", "/img/figures/room-videos-1-dark.webp"], ["/img/figures/room-videos-2.webp", "/img/figures/room-videos-2-dark.webp"]] },
    { did: (u) => u.images_generated > 0, rooms: [["/img/figures/room-pictures-1.webp", "/img/figures/room-pictures-1-dark.webp"], ["/img/figures/room-pictures-2.webp", "/img/figures/room-pictures-2-dark.webp"], ["/img/figures/room-pictures-3.webp", "/img/figures/room-pictures-3-dark.webp"]] },
    { did: (u) => u.audio_seconds > 0, rooms: [["/img/figures/room-sounds-1.webp", "/img/figures/room-sounds-1-dark.webp"], ["/img/figures/room-sounds-2.webp", "/img/figures/room-sounds-2-dark.webp"]] },
    { did: (u) => u.requests_served >= 1000, rooms: [["/img/figures/room-books-1.webp", "/img/figures/room-books-1-dark.webp"], ["/img/figures/room-books-2.webp", "/img/figures/room-books-2-dark.webp"], ["/img/figures/room-books-3.webp", "/img/figures/room-books-3-dark.webp"]] },
    { did: () => true, rooms: [["/img/figures/room-plain-1.webp", "/img/figures/room-plain-1-dark.webp"], ["/img/figures/room-plain-2.webp", "/img/figures/room-plain-2-dark.webp"], ["/img/figures/room-plain-3.webp", "/img/figures/room-plain-3-dark.webp"], ["/img/figures/room-plain-4.webp", "/img/figures/room-plain-4-dark.webp"]] },
  ];
  const LAUREL = "/img/figures/laurel.webp"; // on the wall of a founding member

  let view = null; // the last good answer of /api/heroes
  let cards = null; // the boxes of the last good /api/boxes, by name
  let missed = false; // whether a read of either failed

  const words = (v) => (typeof v === "string" ? v.trim() : "");
  const isBox = (v) => !!v && typeof v === "object" && typeof v.name === "string" && v.name.length <= 32 && BOX_RE.test(v.name);
  const awake = (card) => card.status === "online";

  function el(tag, cls, ...inside) {
    const e = document.createElement(tag);
    e.className = cls;
    e.append(...inside);
    return e;
  }

  function img(cls, width, height) {
    const i = el("img", cls);
    i.loading = "lazy"; // before it has an address
    i.alt = "";
    i.width = width;
    i.height = height;
    return i;
  }

  // draw gives a picture its address, "" for none.
  function draw(i, address) {
    show(i, address !== "");
    if (address && i.getAttribute("src") !== address) {
      i.src = address;
    }
  }

  // write puts what somebody typed into its <bdi>, so letters that run from right to left stay in it.
  function write(at, text) {
    if (at.firstElementChild === null) {
      at.append(document.createElement("bdi"));
    }
    setText(at.firstElementChild, text);
  }

  // ---- The windows ----

  const windows = new Map(); // the name of a box -> its window

  function newWindow(name) {
    const w = { room: img("interior", 138, 108), laurel: img("laurel", 28, 26), pet: img("pet", 768, 84), beside: img("pet beside-it", 768, 84),
      name: el("b", ""), called: el("small", "called", name), place: el("small", "at"), said: el("span", "visually-hidden") };
    const a = el("a", "", el("span", "flat", w.room, w.laurel, w.pet, w.beside), el("span", "sill"), el("span", "nameplate", w.name, w.said, w.called, w.place));
    a.href = "/hero/" + encodeURIComponent(name);
    w.li = el("li", "", a);
    w.li.dataset.box = name;
    windows.set(name, w);
    rest([w.li]);
    return w;
  }

  function drawWindow(entry, card, turn) {
    const w = windows.get(entry.name) || newWindow(entry.name);
    const on = awake(card);
    const f = figure({ name: entry.name, kind: entry.kind, hardware: card.hardware });
    const what = ROOMS.findIndex((r) => r.did(card.usage || {}));
    const n = turn[what] % ROOMS[what].rooms.length;
    turn[what] += 1;
    draw(w.room, ROOMS[what].rooms[n][on ? 0 : 1]);
    draw(w.laurel, (Array.isArray(card.badges) ? card.badges : []).some((b) => b && b.id === "genesis-member") ? LAUREL : "");
    draw(w.pet, on ? f.awake : f.asleep);
    draw(w.beside, f.character ? f.character.strip : "");
    for (const [cls, is] of [["on", on], ["off", !on], ["to-right", n % 2 === 1], ["two", f.character !== null]]) {
      w.li.classList.toggle(cls, is);
    }
    write(w.name, words(card.display_name) || entry.name);
    // The map calls a computer by the name of its box, so the window says it too where its title is another.
    const plain = (s) => s.toLowerCase().replace(/[^a-z0-9]/g, "");
    show(w.called, plain(words(card.display_name) || entry.name) !== plain(entry.name));
    write(w.place, words(card.location));
    show(w.place, words(card.location) !== "");
    setText(w.said, on ? ", awake" : ", asleep");
    return w.li;
  }

  function drawWindows(entries) {
    const turn = ROOMS.map(() => 0);
    const lis = entries.map((e) => drawWindow(e, cards.get(e.name), turn));
    for (const [name, w] of windows) {
      if (!lis.includes(w.li)) {
        w.li.remove();
        windows.delete(name);
      }
    }
    lis.forEach((li, i) => {
      if (list.children[i] !== li) {
        list.insertBefore(li, list.children[i]);
      }
    });
    const on = entries.filter((e) => awake(cards.get(e.name))).length;
    setText($("awake-now"), (entries.length > 0 ? num(on) + " awake, " + num(entries.length - on) + " asleep, " : "") + "1 window free");
    setText(free.querySelector(".nameplate b"), "Window " + num(entries.length + 1));
    show("room-key", entries.length > 0);
    hang();
  }

  // hang runs the lime cable along the wall over each row, from the first lit window to the last and always
  // past the wire in the middle. Where the windows slide, it goes from end to end.
  const cables = part.querySelector(".cables");
  function hang() {
    const slides = getComputedStyle(wall).overflowX === "auto" && list.scrollWidth > wall.clientWidth;
    const rows = new Map(); // the top of a row -> the middles of its lit windows
    for (const li of list.children) {
      const lit = rows.get(li.offsetTop) || [];
      rows.set(li.offsetTop, lit);
      if (li.classList.contains("on")) {
        lit.push(li.offsetLeft + li.offsetWidth / 2);
      }
    }
    const middle = wall.clientWidth / 2;
    cables.setAttribute("width", list.scrollWidth);
    cables.setAttribute("height", list.scrollHeight);
    cables.replaceChildren(...[...rows].filter((r) => r[1].length > 0).map(([top, lit]) => {
      const from = slides ? 0 : Math.min(middle, ...lit) - 3;
      const to = slides ? list.scrollWidth : Math.max(middle, ...lit) + 3;
      return svgEl("rect", { x: from, y: top + 8, width: to - from, height: 6 }, "cable");
    }));
  }
  new ResizeObserver(hang).observe(list);
  document.fonts.ready.then(hang);

  // ---- The hero of the day ----

  // dateOf writes a day of the answer, with its year where that is another than the hero's own day has.
  function dateOf(d, today) {
    const at = DAY_RE.test(d) ? new Date(d + "T00:00:00Z") : null;
    if (!at || Number.isNaN(at.getTime())) {
      return "";
    }
    return at.toLocaleDateString("en-GB", { timeZone: "UTC", day: "numeric", month: "long", ...(d.slice(0, 4) === today.slice(0, 4) ? {} : { year: "numeric" }) });
  }

  // A visitor whom a friend sent keeps the friend's invitation, as app.js reads it.
  const ref = (new URLSearchParams(location.search).get("ref") || "").trim().toLowerCase();
  const invited = ref.length >= 3 && isBox({ name: ref });

  function drawHero(h, card) {
    show(day, !!h);
    if (!h) {
      return;
    }
    const f = figure({ name: h.name, kind: h.kind, hardware: card.hardware });
    const on = awake(card);
    const one = (s) => day.querySelector(s);
    draw(caped, on ? f.caped : f.capedAsleep);
    draw(besideHero, f.character ? f.character.strip : "");
    scene.classList.toggle("broad", f.kind === "station"); // its case takes the whole of its step
    scene.setAttribute("aria-label", "A roof in Vancouver at night. A lamp throws the smiling face of a computer onto the clouds. Beside the lamp stands today's hero in a red cape, " +
      (on ? "awake." : "asleep.") + (f.character ? " " + f.character.words[0].toUpperCase() + f.character.words.slice(1) + " stands with it." : ""));
    const name = words(h.display_name) || h.name;
    write(one("h3"), name);
    one("h3").classList.toggle("long", name.length > 18);
    const place = document.createElement("bdi");
    place.textContent = words(h.location);
    const since = h.about === "joined" ? "" : dateOf(words(h.joined), view.day); // that line says it itself
    const where = document.createElement("p");
    where.append("A " + f.words, ...(place.textContent ? [" in ", place] : []), "." + (since ? " Here since " + since + "." : ""));
    if (one(".where").textContent !== where.textContent) {
      one(".where").replaceChildren(...where.childNodes);
    }
    setText(one(".deed"), words(h.line));
    one(".meet").href = "/hero/" + encodeURIComponent(h.name);
    one(".share").href = invited ? "#share-your-computer" : "/?ref=" + encodeURIComponent(h.name) + "#share-your-computer";
    const time = one("time");
    setText(time, dateOf(view.day, view.day));
    show(time, time.textContent !== "");
    time.dateTime = view.day;
  }

  // ---- The reads ----

  // Until both answers have come the section shows the free window alone, and a line says when one is missing.
  function drawAll() {
    if (!view || !cards) {
      if (missed) {
        setText($("awake-now"), "The computers did not load. Trying again.");
        came();
      }
      return;
    }
    const seen = new Set();
    drawWindows(view.boxes.filter((e) => isBox(e) && cards.has(e.name) && !seen.has(e.name) && seen.add(e.name)));
    const h = view.hero;
    drawHero(isBox(h) && cards.has(h.name) ? h : null, isBox(h) ? cards.get(h.name) : null);
    show("founding", DAY_RE.test(view.day) && view.day <= FOUNDING_UNTIL);
    came();
  }

  window.addEventListener("ct-boxes", (ev) => {
    if (ev.detail) {
      cards = new Map(ev.detail.map((c) => [c.name, c]));
    } else {
      missed = true;
    }
    drawAll();
  });

  poller(async () => {
    const r = await call("GET", "/api/heroes");
    if (r.ok && r.data && Array.isArray(r.data.boxes)) {
      view = { day: words(r.data.day), hero: r.data.hero, boxes: r.data.boxes };
    } else {
      missed = true;
    }
    drawAll();
  }, HEROES_EVERY).start();

  // came ends the wait. The section grows then, so whoever came by an address that names a part of the page
  // is taken there once more, unless they have pressed something, moved by hand or came back to a place they had left.
  // The figures may come ahead of the fonts, which change the height of what stands above, so the last time is when
  // those are there.
  const [entry] = performance.getEntriesByType("navigation");
  let moved = !!entry && entry.type !== "navigate";
  let whole = false; // the section has everything
  for (const type of ["wheel", "touchmove", "keydown", "pointerdown"]) {
    window.addEventListener(type, () => (moved = true), { passive: true, once: true });
  }
  // Chrome may be on its own smooth way to that part. It adds what it went in the meantime to the place where land
  // puts the page, a frame later, so the last time waits two frames more.
  const frame = () => new Promise(requestAnimationFrame);
  function land() {
    const to = !moved && location.hash.length > 1 ? document.getElementById(location.hash.slice(1)) : null;
    if (to && to.compareDocumentPosition(list) & (Node.DOCUMENT_POSITION_PRECEDING | Node.DOCUMENT_POSITION_CONTAINED_BY)) {
      to.scrollIntoView({ block: "start", behavior: "instant" });
    }
  }
  function came() {
    const waited = part.classList.contains("waits");
    part.classList.remove("waits");
    const full = view !== null && cards !== null;
    if (!whole && (waited || full)) {
      land();
    }
    if (full && !whole) {
      whole = true;
      document.fonts.ready.then(frame).then(frame).then(() => {
        land();
        moved = true;
      });
    }
  }

  rest([part, day, free, part.querySelector(".plinth")]);
})();
