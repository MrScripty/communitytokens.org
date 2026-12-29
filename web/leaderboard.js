// The leaderboard: the podium, the Hall of Fame of founding players and the Top Contributors board, all from
// /api/leaderboard, read every 5 seconds while the page is in view, and a machine for every computer of
// /api/heroes with its name and status from /api/boxes. Every value goes into the page as text, every image
// address is checked against the site's own paths first, and a refresh changes what changed: one that fails
// leaves the page as it was.
"use strict";

document.addEventListener("DOMContentLoaded", () => {
  const { $, BOX_RE, num, setText, say, call, poller, figure } = CT;
  const REFRESH = 5000;
  const PLAYERS_EVERY = 30000;
  const ID_RE = /^[a-z0-9]+(-[a-z0-9]+)*$/;
  const ICON_IMG = /^\/img\/icons\/[a-z0-9-]+-24\.png$/;
  // The cups on the first three rows.
  const PLACES = [
    ["gold", "First place, gold", "/img/arcade/cup-gold.webp"],
    ["silver", "Second place, silver", "/img/arcade/cup-silver.webp"],
    ["bronze", "Third place, bronze", "/img/arcade/cup-bronze.webp"],
  ];

  function el(tag, cls, ...inside) {
    const e = document.createElement(tag);
    if (cls) {
      e.className = cls;
    }
    e.append(...inside);
    return e;
  }

  function img(cls, src, width, height, alt) {
    const i = el("img", cls);
    i.width = width;
    i.height = height;
    i.alt = alt;
    i.src = src;
    return i;
  }

  // cell is a part of a table that says what it is itself: on a phone the rows are laid out as slips, and some
  // browsers then no longer take them for a table.
  function cell(tag, role, cls, ...inside) {
    const e = el(tag, cls, ...inside);
    e.setAttribute("role", role);
    return e;
  }

  const count = (n) => Number.isInteger(n) && n >= 0;
  const text = (s) => typeof s === "string";
  const isBox = (name) => text(name) && name.length <= 63 && BOX_RE.test(name);

  function validBadge(b) {
    return !!b && ID_RE.test(b.id) && text(b.label) && ICON_IMG.test(b.icon) && (b.shield === undefined || CT.validPicture(b.shield));
  }

  function validFounding(r) {
    return !!r && count(r.rank) && r.rank >= 1 && isBox(r.box) &&
      text(r.display_name) && text(r.class) && Array.isArray(r.badges) && r.badges.every(validBadge);
  }

  function validContributor(r) {
    return !!r && count(r.rank) && r.rank >= 1 && isBox(r.box) &&
      text(r.display_name) && count(r.calls) && count(r.tokens) && typeof r.hours_online === "number" && r.hours_online >= 0;
  }

  const two = (n) => String(n).padStart(2, "0");

  // ---- The computers ----

  // The word for a box's status, "" for one that an older gateway leaves out.
  const wordOf = (status) => ({ online: "Online", offline: "Offline" })[status] || "";

  // pets are the figure of a box's computer (ADR 0083), lit while it is online, and whoever stands beside it.
  function pets(box, status, more) {
    const f = figure({ name: box, ...more });
    const out = [img("pet", status === "online" ? f.awake : f.asleep, 768, 84, "")];
    if (f.character) {
      out.push(img("beside-it pet", f.character.strip, 768, 84, ""));
    }
    return out;
  }

  // player is who holds a row: the computer, its name with the link to its profile, and its status in a word.
  function player(r, shields) {
    const seat = el("span", "seat" + (r.status === "online" ? "" : " asleep"), ...pets(r.box, r.status, { hardware: r.hardware }));
    seat.setAttribute("aria-hidden", "true");
    const link = el("a", "lb-name hero-link", r.display_name || r.box);
    link.href = "/hero/" + encodeURIComponent(r.box);
    link.dir = "auto";
    const id = el("span", "lb-id", link);
    if (wordOf(r.status)) {
      id.append(el("span", "mark " + (r.status === "online" ? "on" : "off"), wordOf(r.status)));
    }
    return holder(seat, id, ...shields);
  }

  function holder(...inside) {
    const th = cell("th", "rowheader", "", el("span", "lb-who", ...inside));
    th.scope = "row";
    return th;
  }

  // ---- The rows ----

  // hallRow is one place in the Hall of Fame: a founding player, or "Awaiting player" when no box
  // holds the place yet. The first three have a cup.
  function hallRow(place, r) {
    const rank = cell("td", "cell", "lb-rank", el("span", "", two(place)));
    let cls = "lb-row";
    if (place <= PLACES.length) {
      const [name, alt, src] = PLACES[place - 1];
      cls += " place-" + name;
      rank.append(img("lb-mark " + name, src, 16, 16, alt));
    }
    if (!r) {
      return cell("tr", "row", cls + " lb-open", rank, holder(el("span", "seat"), el("span", "lb-id", el("span", "lb-name", "---"))),
        cell("td", "cell", "lb-class", "Awaiting player"), cell("td", "cell", "lb-badges"));
    }
    const icons = el("span", "lb-icons");
    const few = CT.fewBadges(r.badges, CT.ROW_BADGES);
    for (const b of few.shown) {
      const i = img("", b.icon, 24, 24, b.label);
      i.title = b.label;
      icons.append(i);
    }
    if (few.more > 0) {
      icons.append(CT.moreBadges(r.box, few.more, "+" + few.more));
    }
    // A badge with a small picture of its artwork, EoW Founder's gold shield, shows it beside the name.
    const shields = r.badges.filter((b) => b.shield).map((b) => CT.picture(b.shield, "lb-shield"));
    const title = cell("td", "cell", "lb-class", r.class);
    title.dir = "auto";
    return cell("tr", "row", cls, rank, player(r, shields), title, cell("td", "cell", "lb-badges", icons));
  }

  function contributorRow(r) {
    return cell("tr", "row", "lb-row", cell("td", "cell", "lb-rank", two(r.rank)), player(r, []),
      score(num(r.calls), r.calls === 1 ? "call" : "calls"),
      score(num(r.tokens), r.tokens === 1 ? "token" : "tokens"),
      score(r.hours_online.toFixed(1) + " h", "online"));
  }

  // A figure carries its unit as text: shown on narrow screens, where the names of the columns are
  // hidden, and read by screen readers everywhere.
  function score(value, unit) {
    return cell("td", "cell", "lb-figure num", value, el("span", "lb-unit", " " + unit));
  }

  // morph makes old read as fresh does. What has not changed stays, so the focus, a selection and the step of a
  // figure hold. A part of old is the one of fresh when both have the same tag and the same first class.
  const kindOf = (n) => n.nodeName + " " + ((n.classList && n.classList[0]) || "");
  function morph(old, fresh) {
    if (old.classList && old.classList.contains("away")) {
      fresh.classList.add("away"); // the frame's mark for what nobody sees
    }
    if (old.isEqualNode(fresh)) {
      return;
    }
    if (old.nodeType === Node.TEXT_NODE) {
      old.data = fresh.data;
      return;
    }
    for (const a of [...old.attributes]) {
      if (!fresh.hasAttribute(a.name)) {
        old.removeAttribute(a.name);
      }
    }
    for (const a of fresh.attributes) {
      if (old.getAttribute(a.name) !== a.value) {
        old.setAttribute(a.name, a.value);
      }
    }
    const left = [...old.childNodes];
    const parts = [...fresh.childNodes].map((n) => {
      const i = left.findIndex((o) => kindOf(o) === kindOf(n));
      if (i < 0) {
        return n;
      }
      const [same] = left.splice(i, 1);
      morph(same, n);
      return same;
    });
    left.forEach((n) => n.remove());
    parts.forEach((n, i) => {
      if (old.childNodes[i] !== n) {
        old.insertBefore(n, old.childNodes[i] || null);
      }
    });
  }

  // fill puts rows, each [key, row], in a list. A key that is there already keeps its row. The focus follows a
  // row that moves; from a row that leaves it goes to title.
  const lists = new Map(); // the id of a list -> its rows by key
  function fill(id, title, rows) {
    const list = $(id);
    const kept = lists.get(id) || new Map();
    lists.set(id, kept);
    const active = list.contains(document.activeElement) ? document.activeElement : null;
    const held = active && active.closest(".lb-row, .cab");
    const keys = new Set(rows.map(([key]) => key));
    for (const [key, r] of kept) {
      if (!keys.has(key)) {
        r.remove();
        kept.delete(key);
      }
    }
    rows.forEach(([key, fresh], i) => {
      if (kept.has(key)) {
        morph(kept.get(key), fresh);
      } else {
        kept.set(key, fresh);
      }
      const r = kept.get(key);
      if (list.children[i] !== r) {
        list.insertBefore(r, list.children[i] || null);
      }
    });
    if (active && active !== document.activeElement) {
      let to = active.isConnected ? active : held.querySelector("a");
      if (!held.isConnected || !to) {
        to = $(title);
        to.tabIndex = -1;
      }
      to.focus({ preventScroll: true });
    }
  }

  // ---- The podium ----

  // The first three founding players stand on the steps. The table has their names and links too, so Tab and a
  // screen reader pass the podium by.
  function podium(founding) {
    for (const step of $("podium").querySelectorAll(".step")) {
      const r = founding[step.dataset.place - 1];
      const old = step.querySelector("a");
      setText(step.querySelector(".step-name"), r ? r.display_name || r.box : "");
      step.classList.toggle("free", !r);
      if (!r) {
        if (old) {
          old.remove();
        }
        continue;
      }
      const a = el("a", r.status === "online" ? "winner" : "winner asleep", ...pets(r.box, r.status, { hardware: r.hardware }));
      a.href = "/hero/" + encodeURIComponent(r.box);
      a.title = r.display_name || r.box;
      a.setAttribute("aria-label", a.title);
      a.tabIndex = -1;
      if (old) {
        morph(old, a);
      } else {
        step.prepend(a);
      }
    }
  }

  // ---- The boards ----

  // dayOf writes a day of the answer, "" for none.
  function dayOf(v) {
    const day = /^\d{4}-\d{2}-\d{2}$/.test(v) ? new Date(v) : NaN;
    return isNaN(day) ? "" : day.toLocaleDateString("en-GB", { day: "numeric", month: "long", year: "numeric", timeZone: "UTC" });
  }

  // offerOf is what a newcomer reads, in the status line and beside the button. Until the deadline that is the last
  // day to join as a founding player, and the next place. After it, it is the badge that a computer receives which
  // joins now, with its last day. Without one, and when the answer names no day, new computers are welcome.
  function offerOf(v, players) {
    if (v.recruitment_open === true) {
      const day = dayOf(v.founding_until);
      return { status: day ? "Join by " + day + " to be one of them" : "New computers welcome",
        line: "Place " + (players + 1) + " is free. Is it yours?", button: "Take place " + (players + 1) };
    }
    const j = v.joining;
    const day = j && text(j.label) && j.label ? dayOf(j.last_day) : "";
    return { status: day ? "Join by " + day + " for the " + j.label + " badge" : "New computers welcome",
      line: day ? "Join by " + day + ", and your computer wears the " + j.label + " badge." : "There is room for your computer.", button: "Share yours" };
  }

  const onBoards = new Map(); // the status of each box on the boards, which is newer than that of its card

  function draw(v) {
    const founding = v.founding.filter(validFounding);
    // After the deadline a free place can no longer be won, so the founding players alone have rows.
    const slots = v.recruitment_open ? Math.max(count(v.slots) ? v.slots : 0, founding.length, 7) : founding.length;
    const rows = [];
    for (let i = 0; i < slots; i++) {
      rows.push([founding[i] ? founding[i].box : i + 1, hallRow(i + 1, founding[i])]);
    }
    fill("hall-rows", "hall-title", rows);
    podium(founding);
    const offer = offerOf(v, founding.length);
    setText($("lb-status"), "Founding players: " + (count(v.founding_count) ? v.founding_count : founding.length) +
      " | " + offer.status);
    document.querySelector("#hall-window thead").hidden = slots === 0;
    const until = dayOf(v.founding_until);
    setText($("hall-empty"), until ? "Founding players joined by " + until + "." : "");
    $("hall-empty").hidden = slots > 0 || !until;
    setText(document.querySelector("#next-player p"), offer.line); // on the first screen of the page
    setText(document.querySelector("#next-player a"), offer.button);

    const top = v.contributors.filter(validContributor);
    fill("contrib-rows", "contrib-title", top.map((r) => [r.box, contributorRow(r)]));
    setText($("contrib-empty"), "A box appears here once it answers a call.");
    $("contrib-empty").hidden = top.length > 0;
    document.querySelector("#contrib-window thead").hidden = top.length === 0;

    onBoards.clear();
    [...founding, ...top].filter((r) => wordOf(r.status)).forEach((r) => onBoards.set(r.box, r.status));
    CTFrame.rest(document.querySelectorAll(".lb-row"));
    drawMachines();
  }

  poller(async () => {
    const r = await call("GET", "/api/leaderboard");
    if (!r.ok || !r.data || !Array.isArray(r.data.founding) || !Array.isArray(r.data.contributors)) {
      say($("board-error"), r.words || "The leaderboard did not load. The page tries again every few seconds.", true);
      return;
    }
    say($("board-error"), "", false);
    draw(r.data);
  }, REFRESH).start();

  // ---- The machines ----

  // /api/heroes says which computers the site features (the steward can take one off), in the order they joined,
  // with a line of praise that the gateway made from what it counted. The names and who is online come with the cards.
  const free = document.querySelector("#machines .cab-free");
  let heroes = null; // the boxes of the last good /api/heroes
  let cards = null; // the cards of the last good /api/boxes, by name

  // lineOf is a line that may break in a name such as ResilienceKit.exe, after the dot.
  function lineOf(line) {
    const parts = line.split(/(?<=\w\.)(?=\w)/);
    return el("bdi", "", ...parts.flatMap((p, i) => (i > 0 ? [document.createElement("wbr"), p] : [p])));
  }

  function machine(h) {
    const card = cards.get(h.name);
    const status = onBoards.get(h.name) || card.status;
    const name = el("bdi", "", (text(card.display_name) && card.display_name.trim()) || h.name);
    const head = el("span", "cab-name", name);
    head.title = name.textContent; // a long name ends in dots
    const a = el("a", "", head, el("span", "visually-hidden", status === "online" ? ", awake. " : ", asleep. "),
      el("span", "cab-screen", ...pets(h.name, status, { kind: h.kind, hardware: card.hardware })), el("span", "cab-panel"),
      el("span", "cab-line", lineOf(text(h.line) ? h.line : "")));
    if (name.textContent.toLowerCase() !== h.name) {
      a.append(el("span", "visually-hidden", " Box name: "), el("span", "cab-box", h.name)); // the maps know it by this one
    }
    a.href = "/hero/" + encodeURIComponent(h.name);
    const li = el("li", "cab " + (status === "online" ? "on" : "off"), a);
    li.dataset.box = h.name;
    return li;
  }

  function drawMachines() {
    if (!heroes || !cards) {
      return;
    }
    const seen = new Set();
    const list = heroes.filter((h) => h && isBox(h.name) && cards.has(h.name) && !seen.has(h.name) && seen.add(h.name));
    fill("machines", "players-sign", [...list.map((h) => [h.name, machine(h)]), ["", free]]);
    CTFrame.rest(document.querySelectorAll("#machines > li"));
    const on = document.querySelectorAll("#machines > [data-box].on").length;
    setText($("players-now"), (list.length > 0 ? num(on) + " awake, " + num(list.length - on) + " asleep, " : "") + "1 machine free");
    setText(free.querySelector(".cab-name"), "Machine " + num(list.length + 1));
    $("players").classList.remove("waits");
  }

  poller(async () => {
    const [h, b] = await Promise.all([call("GET", "/api/heroes"), call("GET", "/api/boxes")]);
    if (h.ok && h.data && Array.isArray(h.data.boxes)) {
      heroes = h.data.boxes;
    }
    if (b.ok && Array.isArray(b.data)) {
      cards = new Map(b.data.filter((c) => c && isBox(c.name)).map((c) => [c.name, c]));
    }
    if (!heroes || !cards) {
      setText($("players-now"), "The computers did not load. Trying again.");
      $("players").classList.remove("waits");
    }
    drawMachines();
  }, PLAYERS_EVERY).start();
});
