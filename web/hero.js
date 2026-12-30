// The heroes. /hero is the directory: the figure of every shared computer on a shelf. /hero/<box> is the page of
// one: its room, its record, what it did, its badges, and the code that shows them on its owner's site
// (CommunityBadges.exe). YourBox.exe is in own-box.js. Every value goes into the page as text (textContent), and
// every address of an image is checked against the site's own folders before use.
"use strict";

document.addEventListener("DOMContentLoaded", () => {
  const { $, BOX_RE, num, plural, setText, say, call, announce, dayOf, place, fewBadges, CARD_BADGES } = CT;
  const { el, ID_RE, BADGE_IMG, KINDS, pinned, shelf } = window.CTCases;
  const { furnish, Room } = window.CTRooms;
  const { rest, mark } = window.CTFrame;
  const DASH = "–"; // a figure the card lacks
  const words = (v) => (typeof v === "string" ? v.trim() : "");
  const list = (v) => (Array.isArray(v) ? v : []);
  const finite = (v) => typeof v === "number" && Number.isFinite(v);
  const figure = (v) => (finite(v) ? num(v) : DASH);
  const isBox = (c) => !!c && typeof c.name === "string" && BOX_RE.test(c.name);
  const nameOf = (c) => words(c.display_name) || c.name;
  const heroPath = (box) => "/hero/" + encodeURIComponent(box);

  // The covers of the stories that have one, as on the shelves of the Showcase. Any other stands in cloth.
  const COVERS = {
    "echo-thousand-lights": "/img/showcase/book-echo-180.webp",
    "pnw-field-guide": "/img/showcase/book-fieldguide-180.webp",
    "resilience-kit": "/img/showcase/book-resilience-180.webp",
    "civic-brief": "/img/showcase/book-civicbrief-180.webp",
    "community-portfolio": "/img/showcase/book-chronicles-180.webp",
    "photo-archive-200": "/img/showcase/book-photos-180.webp",
    "warden": "/img/showcase/book-warden-180.webp",
    "warden-qwen-image-demo": "/img/showcase/book-painted-180.webp",
    "icon-library": "/img/showcase/book-icons-180.webp",
  };

  function attr(s) {
    return String(s).replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;");
  }

  // both writes names as people say them: A, B and C.
  const both = (names) => (names.length < 2 ? names.join("") : names.slice(0, -1).join(", ") + " and " + names[names.length - 1]);

  function requestedBox() {
    const m = /^\/hero\/([a-z0-9][a-z0-9-]{1,30}[a-z0-9])$/.exec(location.pathname);
    if (m && BOX_RE.test(m[1])) {
      return m[1];
    }
    const q = new URLSearchParams(location.search).get("box") || "";
    return q.length >= 3 && q.length <= 32 && BOX_RE.test(q) ? q : "";
  }

  function validBadge(b) {
    return !!b && ID_RE.test(b.id) && typeof b.label === "string" && typeof b.how_earned === "string" &&
      BADGE_IMG.test(b.image) && BADGE_IMG.test(b.image_2x);
  }

  // small is a badge or a sticker at 88 by 31.
  function small(s, alt, title) {
    const img = el("img");
    img.loading = "lazy"; // ahead of the address
    img.src = s.image;
    img.srcset = s.image_2x + " 2x";
    img.width = 88;
    img.height = 31;
    img.alt = alt;
    if (title) {
      img.title = title;
    }
    return img;
  }

  // ---- Which of the two pages ----

  const box = requestedBox();
  const sign = $("hero-wordmark");
  const directoryPart = document.querySelector('.task a[href="#directory-window"]');
  const sharePart = document.querySelector('.task a[href="/#share-your-computer"]');
  const profileFloors = ["profile", "deeds", "treasures", "owner"].map($);
  const profileParts = profileFloors.map((f) => document.querySelector('.task a[href="#' + (f.id === "owner" ? "own-window" : f.id) + '"]'));

  // nameSign writes the neon sign. A long name takes a smaller letter.
  function nameSign(name) {
    setText(sign, name);
    sign.dir = "auto";
    sign.classList.toggle("long", name.length > 16);
    sign.classList.toggle("longest", name.length > 32);
  }

  // open shows the directory, or the page of one computer. Its lower floors wait for the record.
  function open(profile, loaded) {
    $("heroes").hidden = profile;
    profileFloors.forEach((f, i) => {
      f.hidden = !profile || (i > 0 && !loaded);
      profileParts[i].hidden = f.hidden;
    });
    $("profile").classList.toggle("waits", profile && !loaded);
    directoryPart.hidden = profile;
    const at = profile ? $("home-lintel") : $("shop-lintel");
    if (sign.parentElement !== at) {
      at.prepend(sign);
    }
    if (profile) {
      $("profile").setAttribute("aria-labelledby", sign.id);
    }
    mark();
  }

  // notice says above the shelf that something is missing, and how to go on.
  function notice(title, line, more, again) {
    setText($("notice-title"), title);
    say($("hero-error"), line, true);
    setText($("notice-more"), more);
    $("hero-again").hidden = !again;
    $("notice-share").hidden = again;
    $("notice-all").href = again ? "/hero" : "#directory-window";
    $("hero-notice").hidden = false;
  }

  // ---- The directory ----

  const shelfList = $("hero-dir-list");
  const free = shelfList.querySelector(".free");
  const tabs = [...document.querySelectorAll("[data-which]")];
  let which = "all";
  let stand = null; // the cards on the shelf, null before the list came

  function toy(card, room, view) {
    const entry = view.entries.get(card.name);
    const today = view.today === card.name;
    const li = el("li", "hero-dir-item " + (card.status === "online" ? "on" : "off"));
    li.dataset.side = side(card.name);
    li.dataset.status = CT.stateOf(card.status);
    const a = el("a", "hero-dir-card");
    a.href = heroPath(card.name);

    const who = el("span", "who");
    who.append(place(nameOf(card)));
    const pane = el("span");
    Room(pane, false)(card, room, entry && entry.kind, today);
    const carton = el("span", "carton");
    carton.append(who, pane);
    if (today) {
      carton.append(el("span", "today", "Hero of the day"));
    }
    const toyBox = el("span", "toy");
    toyBox.append(el("i", "spot"), carton);

    const state = el("span", "state");
    state.append(el("span", "mark " + CT.MARKS[li.dataset.status], CT.STATES[li.dataset.status]));
    const deed = el("span", "deed", entry ? words(entry.line) : "");
    deed.hidden = deed.textContent === "";
    const sub = el("span", "hero-dir-sub", "@" + card.name);
    if (whereOf(card, view)) {
      sub.append(" · ", place(whereOf(card, view)));
    }
    const strip = el("span", "hero-dir-badges");
    strip.append(...CT.stickersOf(card).map((s) => small(s, s.alt, s.alt + ": " + s.description)));
    const few = fewBadges(list(card.badges).filter(validBadge), CARD_BADGES);
    strip.append(...few.shown.map((b) => small(b, b.label)));
    if (few.more > 0) { // the whole card links to the profile, which shows them all
      strip.append(el("span", "badge-more", "+" + few.more + " more"));
    }
    const ticket = el("span", "ticket");
    ticket.append(state, deed, sub, strip);
    a.append(toyBox, ticket);
    li.append(a);
    return li;
  }

  // side is the colour of the carton. It comes from the box's name, so a box keeps its colour.
  function side(name) {
    let h = 19;
    for (const c of name) {
      h = (h * 145 + c.charCodeAt(0)) % 9973;
    }
    return String(h % 8 + 1);
  }

  // show filters the shelf by the chosen tab, and says it when the tab leaves the shelf empty.
  function show() {
    for (const b of tabs) {
      b.setAttribute("aria-pressed", String(b.dataset.which === which));
    }
    free.hidden = which !== "all" || (stand === null && $("directory-error").textContent !== "");
    if (stand === null) {
      settle();
      return;
    }
    const seen = stand.filter((li) => {
      li.hidden = which !== "all" && CT.MARKS[li.dataset.status] !== which; // a paused computer is under All alone
      return !li.hidden;
    });
    const paused = stand.some((li) => li.dataset.status === "paused") ? " or paused" : "";
    setText($("shelf-note"), stand.length === 0 ? "The first computer that joins gets its place here." :
      seen.length > 0 ? "" : which === "on" ? "Every computer is offline" + paused + " now." : "Every computer is online" + paused + " now.");
    settle();
  }

  // settle gives the free place whatever is left of the last row, and it stands in the middle of that, so the shelf has
  // no hole at its end however many computers there are.
  function settle() {
    const across = getComputedStyle(shelfList).gridTemplateColumns.split(" ").length;
    const before = stand ? stand.filter((li) => !li.hidden).length : 0;
    free.dataset.span = String(across - before % across);
  }
  window.addEventListener("resize", settle);

  for (const b of tabs) {
    b.addEventListener("click", () => {
      which = b.dataset.which;
      show();
      if (stand) {
        announce(plural(stand.filter((li) => !li.hidden).length, "computer", "computers") + ".");
      }
      mark();
    });
  }

  // loadDirectory puts every computer on the shelf. The list is read once, so what somebody reads stays.
  async function loadDirectory() {
    const [r, h] = await Promise.all([call("GET", "/api/boxes"), call("GET", "/api/heroes")]);
    const good = r.ok && Array.isArray(r.data);
    say($("directory-error"), good ? "" : r.words || "The heroes did not load. Press Try again.", !good);
    $("directory-again").hidden = good;
    if (!good) {
      setText($("shelf-note"), "");
      show();
      return false;
    }
    const cards = r.data.filter(isBox);
    const view = heroesOf(h);
    const rooms = roomsOf(cards, view);
    stand = cards.map((c) => toy(c, rooms.get(c.name), view));
    shelfList.replaceChildren(...stand, free);
    rest([...stand, free]);
    const counted = (state) => cards.filter((c) => CT.stateOf(c.status) === state).length;
    for (const [tab, n] of [["all", cards.length], ["on", counted("online")], ["off", counted("offline")]]) {
      setText(document.querySelector('[data-which="' + tab + '"] span'), num(n));
    }
    show();
    mark();
    return true;
  }

  $("directory-again").addEventListener("click", async () => {
    const b = $("directory-again");
    b.disabled = true;
    const good = await loadDirectory();
    b.disabled = false;
    const title = $("directory-title");
    title.tabIndex = -1;
    (good ? title : b).focus({ preventScroll: true });
  });

  // heroesOf is the answer of /api/heroes: the entries by name in the order the computers joined, the name of the
  // day's hero, and the hero itself. An answer that failed gives none of it.
  function heroesOf(r) {
    const d = r.ok && r.data ? r.data : {};
    const hero = isBox(d.hero) ? d.hero : null;
    return { entries: new Map(list(d.boxes).filter(isBox).map((e) => [e.name, e])), today: hero ? hero.name : "", hero: hero };
  }

  // whereOf is a computer's place as its owner typed it. The gateway keeps the place of the day's hero back when its
  // name or its line tells of a chip (ADR 0083).
  const whereOf = (card, view) => words((view.today === card.name ? view.hero : card).location); // bidi: shown through place()

  // roomsOf furnishes the rooms in the order the computers joined, as the landing page does. A computer that is not
  // on that list has its room after them.
  function roomsOf(cards, view) {
    const byName = new Map(cards.map((c) => [c.name, c]));
    return furnish([...[...view.entries.keys()].filter((n) => byName.has(n)).map((n) => byName.get(n)), ...cards.filter((c) => !view.entries.has(c.name))]);
  }

  // ---- The page of one computer ----

  const drawRoom = Room($("room"), true);
  let shown = null; // {card, room, kind, today} once the profile is there

  // drawStatuses shows the box's status, in its room too, and beside it what its owner shares of their own. Chat
  // with this box is there while the box is online.
  function drawStatuses(card) {
    const online = card.status === "online";
    const state = CT.stateOf(card.status);
    const back = state === "paused" ? CT.backText(card.next_change) : "";
    setText($("hero-status"), "Box: " + state + (back ? ". " + back + "." : ""));
    $("hero-status").className = "hero-status mark " + CT.MARKS[state];
    const owner = CTPresence.statusOf(card.owner_status);
    setText($("hero-owner"), owner ? "Owner: " + owner : "");
    $("hero-owner").className = "hero-status mark " + (owner === "online" ? "on" : "away");
    $("hero-owner").hidden = owner === "";
    const chatLink = $("hero-chat-link");
    if (online) { // the site's messenger with this box chosen, where nobody needs a key
      chatLink.href = "/messenger?box=" + encodeURIComponent(card.name);
      chatLink.hidden = false;
    } else {
      if (document.activeElement === chatLink) {
        $("hero-dash-link").focus({ preventScroll: true });
      }
      chatLink.hidden = true;
    }
    if (shown && shown.room) {
      const f = drawRoom(Object.assign({}, shown.card, { status: card.status }), shown.room, shown.kind, shown.today);
      $("room").setAttribute("aria-label", "The room of " + nameOf(shown.card) + ": a " + f.words + ", " + (online ? "awake and smiling" : "asleep") +
        (f.character ? ", and " + f.character.words + " beside it." : "."));
    }
  }

  // The two statuses, and what goes with them, stay current while the page is open. When the card does not load,
  // the owner's goes blank: they may have left since. A box that left the network is offline.
  const statuses = CT.poller(async () => {
    const r = await call("GET", "/api/boxes/" + encodeURIComponent(box));
    if (r.ok && r.data) {
      drawStatuses(r.data);
    } else if (r.status === 404) {
      drawStatuses({ name: box });
    } else {
      $("hero-owner").hidden = true;
    }
  }, 5000);
  CTPresence.onChange(() => {
    if (shown) {
      statuses.now();
    }
  });

  function tile(label, value, detail) {
    const wrap = el("div", "hero-stat");
    wrap.append(el("dt", "", label), el("dd", "hero-stat-val", value));
    if (detail) {
      wrap.append(el("dd", "hero-stat-sub", detail));
    }
    return wrap;
  }

  function formatHours(h) {
    if (!finite(h) || h < 0) {
      return DASH;
    }
    return h > 0 && h < 1 ? Math.max(1, Math.round(h * 60)) + " min" : num(Math.round(h * 10) / 10).replace(/^([\d,]+)$/, "$1.0") + " h";
  }

  // drawCard fills HeroProfile.exe.
  function drawCard(card, view, founding, vouchers) {
    const label = nameOf(card);
    document.title = label + " · Hero Profile · Community Tokens";
    nameSign(label);
    setText($("hero-title-of"), "- " + card.name);
    setText($("hero-name"), label);
    $("hero-name").classList.toggle("long", label.length > 32);

    const entry = view.entries.get(card.name);
    const line = entry ? words(entry.line) : "";
    setText($("hero-line"), line);
    $("hero-line").hidden = line === "";
    $("hero-today").hidden = view.today !== card.name;

    const f = founding.find((row) => row && row.box === card.name);
    const joined = window.CT.joinedOf(card).badge;
    const facts = ["@" + card.name];
    if (f) {
      facts.push("Founding Hero #" + f.rank);
      if (f.class) {
        facts.push(place(f.class));
      }
    } else if (joined && joined.id !== "genesis-member") { // a founder whose row did not come has no number to say
      facts.push(joined.label + " Hero");
    }
    if (whereOf(card, view)) {
      facts.push(place(whereOf(card, view)));
    }
    $("hero-meta").replaceChildren(...facts.flatMap((x, i) => (i === 0 ? [x] : [" · ", x])));
    $("hero-shields").replaceChildren(...list(f && f.badges).filter((b) => b && b.shield && CT.validPicture(b.shield)).map((b) => CT.picture(b.shield, "lb-shield")));
    setText($("hero-desc"), words(card.description));
    $("hero-why").hidden = !words(card.description);

    if (vouchers.length > 0) {
      setText($("hero-vouch-line"), "Peer vouched by: " + vouchers.join(", "));
    } else if (card.vouches > 0) {
      setText($("hero-vouch-line"), "Peer vouched by " + plural(card.vouches, "box", "boxes"));
    } else {
      setText($("hero-vouch-line"), "Somebody shares this computer with the community.");
    }

    // What this box can handle at the moment.
    const stickers = CT.stickersOf(card).map((s) => {
      const li = el("li");
      const a = el("a");
      a.href = "/badges?box=" + encodeURIComponent(card.name) + "#" + s.id;
      a.append(small(s, s.alt, s.alt + ": " + s.description));
      li.append(a);
      return li;
    });
    $("hero-stickers").replaceChildren(...stickers);
    $("hero-stickers").hidden = stickers.length === 0;

    const u = card.usage || {};
    $("hero-stats").replaceChildren(
      tile("Calls served", figure(u.requests_served)),
      tile("Tokens served", figure(u.tokens_served), u.equivalent_tokens > 0 ? "+ " + num(u.equivalent_tokens) + " eq. media tokens" : ""),
      tile("Hours online", formatHours(card.hours_online), card.vouched_only ? "Vouched keys only" : "Open community box"),
      tile("Peer vouches", figure(vouchers.length || card.vouches), vouchers.length ? vouchers.join(", ") : "Community trust"));

    $("hero-dash-link").href = "/dashboard#" + encodeURIComponent(card.name);
    setText($("hero-address"), location.origin + heroPath(card.name));
    const share = "/?ref=" + encodeURIComponent(card.name) + "#share-your-computer";
    $("hero-share").href = share;
    sharePart.href = share;
    setText(sharePart.querySelector(".long"), "Share yours too");
  }

  // drawParts fills ComputerParts.exe. It stands apart from the name and the place (ADR 0083).
  function drawParts(card) {
    const hw = card.hardware || {};
    const main = hw.memory_gb ? num(hw.memory_gb) + " GB memory" : words(hw.chip) || "Community computer";
    const more = [];
    if (words(hw.chip) && hw.memory_gb) more.push(words(hw.chip));
    if (words(hw.gpu) && words(hw.gpu) !== words(hw.chip)) more.push(words(hw.gpu));
    if (hw.gpu_cores) more.push(num(hw.gpu_cores) + " GPU cores");
    if (words(hw.os)) more.push(words(hw.os));
    $("hero-hardware").replaceChildren(el("b", "", main), ...(more.length ? [" ", el("span", "", more.join(" · "))] : []));

    const models = list(card.models).filter((m) => m && words(m.name));
    if (models.length === 0) {
      $("hero-models").replaceChildren(el("p", "", "This computer lists no model yet."));
    } else {
      const heads = ["Model", "Parameters", "Quantization", "Context"];
      const table = el("table", "grid stack");
      const head = el("tr");
      head.append(...heads.map((h) => {
        const th = el("th", "", h);
        th.scope = "col";
        return th;
      }));
      const thead = el("thead");
      thead.append(head);
      const body = el("tbody");
      body.append(...models.map((m) => {
        const tr = el("tr");
        const context = m.context_length > 0 ? num(m.context_length) + " tokens" : DASH;
        [words(m.name), words(m.parameters) || DASH, words(m.quantization) || DASH, context].forEach((value, i) => {
          const c = el(i === 0 ? "th" : "td", i === 0 ? "lead" : "", value);
          if (i === 0) {
            c.scope = "row";
          } else {
            c.dataset.label = heads[i];
          }
          tr.append(c);
        });
        return tr;
      }));
      table.append(thead, body);
      const wrap = el("div", "table-wrap");
      wrap.setAttribute("role", "region");
      wrap.setAttribute("aria-label", "Shared models");
      wrap.tabIndex = 0;
      wrap.append(table);
      $("hero-models").replaceChildren(wrap);
    }
    const caps = list(card.capabilities).map(words).filter(Boolean);
    if (card.allow_tools) {
      caps.push("tools");
    }
    const engine = words(card.engine && card.engine.name);
    setText($("hero-caps"), [engine ? "Engine: " + engine + "." : "", caps.length ? "Capabilities: " + caps.join(", ") + "." : ""].filter(Boolean).join(" "));
    $("hero-caps").hidden = $("hero-caps").textContent === "";
  }

  // ---- HeroStory.exe: what it made, the pages it helped make and its days ----

  function made(u) {
    const some = [];
    const add = (n, icon, one, many) => {
      if (finite(n) && n > 0) {
        some.push([n, icon, n === 1 ? one : many]);
      }
    };
    add(u.images_generated, "/img/icons/picture-24.png", "picture painted", "pictures painted");
    add(u.videos_generated, "/img/icons/film-frame-24.png", "video made", "videos made");
    const s = u.audio_seconds;
    if (finite(s) && s >= 3600) {
      add(Math.floor(s / 3600), "/img/icons/sound-wave-24.png", "hour of sound", "hours of sound");
    } else if (finite(s) && s >= 60) {
      add(Math.floor(s / 60), "/img/icons/sound-wave-24.png", "minute of sound", "minutes of sound");
    }
    return some.map(([n, icon, what]) => {
      const li = el("li");
      const img = el("img");
      img.loading = "lazy";
      img.src = icon;
      img.width = 48;
      img.height = 48;
      img.alt = "";
      li.append(img, el("b", "", num(n)), " ", el("span", "", what));
      return li;
    });
  }

  // days is what the record tells, one line for each day: the day it joined, and the badges it received.
  function days(card, held) {
    const byDay = new Map(); // the day in words -> {at, lines, badges}
    const on = (ts) => {
      const day = dayOf(ts);
      if (day && !byDay.has(day)) {
        byDay.set(day, { at: Date.parse(ts), lines: [], badges: [] });
      }
      return byDay.get(day);
    };
    const joined = on(card.enrolled_at);
    if (joined) {
      joined.lines.push("Joined the network.");
    }
    for (const b of held) {
      const day = on(b.awarded_at);
      if (day) {
        day.badges.push(b.label);
      }
    }
    return [...byDay].sort((a, b) => a[1].at - b[1].at).map(([day, d]) => {
      const li = el("li");
      if (d.badges.length > 0) {
        d.lines.push("Received the " + both(d.badges) + (d.badges.length === 1 ? " badge." : " badges."));
      }
      li.append(el("b", "", day), " ", el("span", "", d.lines.join(" ")));
      return li;
    });
  }

  // did is a node's part in a page. Its publisher wrote the role, so a plain verb alone is taken at its word.
  const did = (role) => ({ reads: "Read it aloud", writes: "Wrote for it", paints: "Painted the pictures" })[words(role)] || "Helped make it";

  function works(r, card) {
    const since = Date.parse(card.enrolled_at);
    return (r.ok ? list(r.data) : []).filter((it) => it && typeof it.preview_url === "string" && it.preview_url.startsWith("/api/showcase/") &&
      !(Date.parse(it.updated_at) < since)).flatMap((it) => { // a page older than the box names an earlier holder of its name
      const nodes = list(it.nodes).length > 0 ? it.nodes : [{ box: it.code_box }, { box: it.image_box }];
      const mine = nodes.find((n) => n && words(n.box) === card.name);
      if (!mine) {
        return [];
      }
      const title = words(it.title) || String(it.id);
      const a = el("a");
      a.href = it.preview_url;
      const cover = Object.hasOwn(COVERS, it.id) ? COVERS[it.id] : "";
      if (cover) {
        const img = el("img", "cover");
        img.loading = "lazy";
        img.srcset = cover.replace("180", "120") + " 1x, " + cover.replace("180", "240") + " 2x";
        img.src = cover;
        img.width = 120;
        img.height = 160;
        img.alt = "";
        a.append(img);
      } else {
        a.append(el("span", "cover cloth"));
      }
      const says = el("span", "says");
      const name = el("b");
      name.append(...title.split(/(?=\.[a-z]{2})/i).flatMap((part, i) => (i === 0 ? [part] : [el("wbr"), part]))); // a narrow line breaks ahead of .exe
      says.append(name, " ", el("span", "", did(mine.role)));
      a.append(says);
      const li = el("li");
      li.append(a);
      return [li];
    });
  }

  function drawStory(card, held, stories) {
    const parts = [[$("hero-made"), $("hero-made"), made(card.usage || {})],
      [$("hero-works"), $("hero-works").querySelector("ul"), works(stories, card)],
      [$("hero-days-part"), $("hero-days"), days(card, held)]];
    let any = false;
    for (const [part, ul, items] of parts) {
      ul.replaceChildren(...items);
      part.hidden = items.length === 0;
      any = any || items.length > 0;
    }
    $("story-window").hidden = !any;
  }

  // ---- HeroBadges.exe and CommunityBadges.exe ----

  function heldBadge(b, box, libEntry) {
    const known = libEntry || {};
    const a = el("a", "", b.label);
    a.href = "/badges?box=" + encodeURIComponent(box) + "#" + b.id;
    a.setAttribute("aria-label", b.label + " details");
    const kind = el("p", "badge-kind");
    kind.append(el("span", "src", KINDS[known.kind] || "Verified badge"));
    const day = dayOf(b.awarded_at);
    if (day) {
      kind.append(" ", el("span", "nowrap", "Awarded " + day));
    }
    return pinned({ id: b.id, image_2x: b.image_2x, image_4x: BADGE_IMG.test(known.image_4x) ? known.image_4x : "",
      picture: CT.validPicture(known.picture) ? known.picture : null },
    { id: "held-" + b.id, cls: "badge-entry", name: a, lines: [kind, el("p", "badge-how", b.how_earned)] });
  }

  function drawBadges(card, held, library) {
    const label = nameOf(card);
    $("hero-badges-intro").replaceChildren(place(label), held.length
      ? " holds " + num(held.length) + (held.length === 1 ? " verified Community Tokens badge." : " verified Community Tokens badges.")
      : " has joined and is ready for its first Community Tokens badge.");
    const byId = new Map(library.filter((b) => b && ID_RE.test(b.id)).map((b) => [b.id, b]));
    $("hero-badges-list").replaceChildren(...(held.length ? shelf(held.map((b) => heldBadge(b, card.name, byId.get(b.id))))
      : [el("p", "case-note", "The first badge comes by itself, once this computer has done enough for one.")]));
  }

  const unpicked = new Set(); // the badges that the owner left out of the code, which a new drawing keeps
  let embed = null; // {box, name, held}

  // drawEmbed writes the footer's preview and its code, which stands on other people's sites.
  function drawEmbed() {
    const picked = embed.held.filter((b) => !unpicked.has(b.id));
    $("embed-copy").disabled = picked.length === 0;
    if (!picked.length) {
      $("embed-preview").replaceChildren(el("p", "empty", "Select at least one badge above."));
      setText($("embed-bundle"), "");
      return;
    }
    const strip = el("div", "embed-strip");
    strip.append(...picked.map((b) => small(b, b.label)));
    $("embed-preview").replaceChildren(strip);
    const site = location.origin;
    const to = '<a href="' + attr(site + heroPath(embed.box)) + '"';
    const img = (b) => '<img src="' + attr(site + b.image) + '" width="88" height="31" alt="' + attr(b.label) + '">';
    const aria = embed.name + " on Community Tokens (" + picked.length + (picked.length === 1 ? " badge" : " badges") + ")";
    setText($("embed-bundle"), $("embed-single-link").checked
      ? to + ' aria-label="' + attr(aria) + '">' + picked.map(img).join("") + "</a>"
      : picked.map((b) => to + ">" + img(b) + "</a>").join("\n"));
  }

  function drawPicks(card, held) {
    $("hero-embed-window").hidden = held.length === 0;
    embed = { box: card.name, name: nameOf(card), held: held };
    $("embed-checks").replaceChildren(...held.map((b) => {
      const label = el("label", "tick embed-check");
      const tick = el("input");
      tick.type = "checkbox";
      tick.checked = !unpicked.has(b.id);
      tick.value = b.id;
      label.append(tick, el("span", "", b.label));
      return label;
    }));
    drawEmbed();
  }
  $("embed-checks").addEventListener("change", (e) => {
    if (e.target.checked) {
      unpicked.delete(e.target.value);
    } else {
      unpicked.add(e.target.value);
    }
    drawEmbed();
  });
  $("embed-single-link").addEventListener("change", drawEmbed);

  // ---- Edit profile (PATCH /api/boxes/{name}) ----

  const panel = $("hero-edit-panel");
  const fields = [["edit-display-name", "display_name"], ["edit-location", "location"], ["edit-description", "description"]];

  function edit(on) {
    panel.hidden = !on;
    $("hero-edit-toggle").setAttribute("aria-expanded", String(on));
    $("edit-owner-key").value = "";
    say($("edit-owner-key-message"), "", false);
    say($("edit-status"), "", false);
    if (on) {
      for (const [id, field] of fields) {
        $(id).value = words(shown.card[field]);
      }
      $("edit-owner-key").focus();
    } else {
      $("hero-edit-toggle").focus({ preventScroll: true });
    }
  }
  $("hero-edit-toggle").addEventListener("click", () => edit(panel.hidden));
  $("edit-cancel").addEventListener("click", () => edit(false));

  window.addEventListener("pagehide", () => { // Back would show the page with the key in it
    $("edit-owner-key").value = "";
  });

  panel.addEventListener("submit", async (e) => {
    e.preventDefault();
    const status = $("edit-status");
    const key = $("edit-owner-key").value.trim();
    say($("edit-owner-key-message"), key ? "" : "Paste this box's owner key first.", !key);
    if (!key) {
      say(status, "", false);
      $("edit-owner-key").focus();
      return;
    }
    for (const [id] of fields) {
      if (/ctk_/i.test($(id).value)) {
        say(status, "This looks like your owner key. Its place is the first field: everyone can read this one.", true);
        $(id).focus();
        status.scrollIntoView({ block: "nearest", behavior: "instant" });
        return;
      }
    }
    $("edit-save").disabled = true;
    say(status, "Saving...", false);
    const r = await call("PATCH", "/api/boxes/" + encodeURIComponent(box), {
      headers: { Authorization: "Bearer " + key },
      body: Object.fromEntries(fields.map(([id, field]) => [field, $(id).value.trim()])),
    });
    $("edit-save").disabled = false;
    if (!r.ok) {
      say(status, r.status === 0 ? "Cannot reach the server. Check the connection and try again." : r.data && r.words ? r.words : "Your changes are not saved yet. Try again in a minute.", true);
      return;
    }
    edit(false);
    announce("Saved.");
    await loadHero();
  });

  $("hero-invite").addEventListener("click", () => CT.inviteFriend());

  // ---- The heroes next door ----

  function drawNeighbours(card, cards, view) {
    const byName = new Map(cards.map((c) => [c.name, c]));
    const row = [...view.entries.keys()].filter((n) => byName.has(n));
    const at = row.indexOf(card.name);
    $("next-door").hidden = at < 0 || row.length < 3;
    if (!$("next-door").hidden) {
      for (const [id, n] of [["hero-before", at - 1], ["hero-after", at + 1]]) {
        const next = byName.get(row[(n + row.length) % row.length]);
        $(id).href = heroPath(next.name);
        setText($(id).querySelector("bdi"), nameOf(next));
      }
    }
  }

  // loadHero reads the computer and everything about it, and draws its page. The first time it goes where the
  // address leads, once all that stands above has its height.
  async function loadHero() {
    const [cardRes, board, badgeRes, vouchRes, heroRes, boxesRes, stories] = await Promise.all([
      call("GET", "/api/boxes/" + encodeURIComponent(box)),
      call("GET", "/api/leaderboard"),
      call("GET", "/api/badges"),
      call("GET", "/api/vouches?subject_type=box&subject_id=" + encodeURIComponent(box)),
      call("GET", "/api/heroes"),
      call("GET", "/api/boxes"),
      call("GET", "/api/showcase"),
    ]);
    if (cardRes.status === 404) {
      open(false);
      $("shopfront").hidden = false; // the answer before this one may have hidden it
      nameSign("Heroes");
      notice("Who lives here?", "We found no hero called " + box + ".",
        "The name may have a typo, or that computer has left the network. Every hero of today stands on the shelf below, and there is a place for yours.", false);
      loadDirectory();
      return;
    }
    if (!cardRes.ok || !isBox(cardRes.data)) {
      if (!shown) { // a page that is there already stays
        open(false);
        $("shopfront").hidden = true;
        directoryPart.hidden = true;
        notice("The line is busy", cardRes.words || "The hero profile did not load. Try again in a minute.", "This page is about " + box + ". The computer itself may be well.", true);
        nameSign(box);
      }
      return;
    }

    const card = cardRes.data;
    const view = heroesOf(heroRes);
    const others = boxesRes.ok && Array.isArray(boxesRes.data) ? boxesRes.data.filter(isBox) : [];
    const held = list(card.badges).filter(validBadge);
    const vouchers = vouchRes.ok && vouchRes.data ? list(vouchRes.data.vouchers).filter((v) => typeof v === "string" && v) : [];
    const first = !shown;
    const entry = view.entries.get(card.name);
    shown = { card: card, room: roomsOf(others, view).get(card.name) || furnish([card]).get(card.name), kind: entry && entry.kind, today: view.today === card.name };
    $("hero-notice").hidden = true;
    $("hero-wait").hidden = true;
    $("hero-profile").hidden = false;
    drawCard(card, view, board.ok && board.data ? list(board.data.founding) : [], vouchers);
    drawStatuses(card);
    drawParts(card);
    drawStory(card, held, stories);
    drawBadges(card, held, badgeRes.ok ? list(badgeRes.data) : []);
    drawPicks(card, held);
    drawNeighbours(card, others, view);
    CT.ownBox(card.name);
    open(true, true);
    if (first) {
      window.setTimeout(() => statuses.start(), 5000);
      document.fonts.ready.then(arrive);
    }
  }

  // arrive goes to the part that the address names, which was hidden until now. The box's card in the dashboard
  // leads to the invite.
  function arrive() {
    if (location.hash === "#edit-profile") { // the letters to owners lead here, and so does the last step of joining
      edit(true);
      const question = $("edit-description");
      question.closest(".field").scrollIntoView({ block: "center", behavior: "instant" });
      question.focus({ preventScroll: true });
      return;
    }
    let to = null;
    try {
      to = document.getElementById(decodeURIComponent(location.hash.slice(1)));
    } catch (e) {
      return;
    }
    if (to && to.id === "invite-a-friend") {
      CT.inviteFriend();
    } else if (to && to.closest(".floor") && to.getClientRects().length > 0) {
      to.scrollIntoView({ block: "start", behavior: "instant" });
    }
  }

  window.addEventListener("hashchange", () => { // the address from a letter, put into a tab that shows the page
    if (shown && location.hash === "#edit-profile") {
      arrive();
    }
  });

  $("hero-again").addEventListener("click", async () => {
    const b = $("hero-again");
    b.disabled = true;
    await loadHero();
    b.disabled = false;
    const to = shown ? $("hero-title") : b.hidden ? $("notice-title") : b;
    if (to !== b) {
      to.tabIndex = -1;
    }
    to.focus({ preventScroll: true });
  });

  if (box) {
    nameSign(box);
    open(true, false);
    loadHero();
  } else {
    document.title = "Heroes · Community Tokens";
    open(false);
    loadDirectory();
  }
});
