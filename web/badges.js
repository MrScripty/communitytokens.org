// The badges page: every badge of the library in a lit case, the ones for the first day in front, the stickers, and
// the code that shows a picked one on a producer's own site; then the icon library by group. The badges come from
// /api/badges, the stickers from /api/stickers and the icons from the icon manifest. Every value goes into the
// page as text (textContent), and every image address is checked against the site's own paths first.
"use strict";

document.addEventListener("DOMContentLoaded", () => {
  const { $, BOX_RE, setText, say, call, announce } = window.CT;
  const { el, ID_RE, BADGE_IMG, KINDS, validBadge, gem, art, pinned, shelf } = window.CTCases;
  const ICON_IMG = /^\/img\/icons\/[a-z0-9-]+-24\.png$/;
  const SOURCE_IMG = /^\/img\/icons\/[a-z0-9-]+\.png$/;
  const DAY_RE = /^\d{4}-\d{2}-\d{2}$/;

  // What a computer can hold on the day it joins, and what its owner does for each. The gateway lists a
  // badge for the day of joining from its first day on, and once its last day is over it lies on its shelf.
  const FIRST_DAY = new Map([
    ["genesis-member", "Join in time. A computer that joins later cannot get it."],
    ["first-light", "Join by the day on its tag, and it is yours from the first minute."],
    ["compute-provider", "Leave your computer on. The first question from somebody else brings it."],
    ["gpu-contributor", "Join with a Mac, or with a computer that has an NVIDIA graphics card."],
  ]);

  // The shelves of the other rule badges, by what brings them. A rule badge that is new in the library stands on a last
  // shelf of its own until it has a place here.
  const SHELVES = [
    { name: "From the first days", line: "For the computers that were here at the start.",
      badges: ["genesis-member", "first-light"] },
    { name: "Kinds of work", line: "One finished piece of work for somebody else brings each of these.",
      badges: ["image-generator", "video-generator", "voice-generator", "transcribe-bot"] },
    { name: "Steady work", line: "For hours online, calls answered and answers that come fast.",
      badges: ["network-node", "public-ai-supporter", "ai-worker", "speed-tuner", "clean-streak", "uptime-hero"] },
    { name: "Strong machines", line: "For what the computer is made of, once it has answered a call.",
      badges: ["memory-contributor", "cuda-runner", "multi-gpu-operator"] },
    { name: "Good company", line: "For friends who join too. The invite link of a box is on its Hero Profile.",
      badges: ["friend-bringer", "seed-recruiter", "network-weaver", "growth-ambassador"] },
  ];

  // The emblem heads the Foundation's case: its own picture, 120 by 130 pixels, and the words it shows.
  const EMBLEM = { png: "/img/badges/art/eow-emblem.png", png_2x: "/img/badges/art/eow-emblem@2x.png",
    webp: "/img/badges/art/eow-emblem.webp", webp_2x: "/img/badges/art/eow-emblem@2x.webp", width: 120, height: 130, alt: "EoW" };
  // The design's groups, in its order, with the heading each takes.
  const GROUPS = [["mascots", "Mascots"], ["compute", "Compute"], ["servers", "Servers"], ["network", "Network"],
    ["contribution", "Contribution"], ["status", "Status"], ["people", "People"], ["data", "Data"], ["tools", "Tools"],
    ["marks", "Marks"]];
  // The code stands in this for the box's name until the producer puts theirs in.
  const PLACEHOLDER = "YOUR-BOX";

  // The box the codes link to: ?box=<name> when the page was opened from that box's card or site.
  const asked = new URLSearchParams(location.search).get("box") || "";
  const box = asked.length <= 63 && BOX_RE.test(asked) ? asked : "";
  const embedFor = $("embed-for");
  if (box) {
    const a = el("a", "btn sm", "Open " + box + " hero profile");
    a.href = "/hero/" + encodeURIComponent(box);
    embedFor.append("Each code links to the verified hero profile of " + box + ". ", a);
  } else {
    setText(embedFor, "To show a badge on your own site, copy its code and put your box's name in place of " + PLACEHOLDER + ". Each badge links to that box's verified hero profile.");
  }

  // dayOf is a day such as 2026-12-31 in words.
  function dayOf(day) {
    return new Date(day + "T00:00:00Z").toLocaleDateString("en-GB", { timeZone: "UTC", day: "numeric", month: "long", year: "numeric" });
  }

  // attr makes a value safe inside a double-quoted attribute of the code a producer pastes.
  function attr(s) {
    return s.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;");
  }

  // embedCode is a link to the box's verified hero profile around the badge's 88x31 image, on the site's own
  // address, with the label as the image's text.
  function embedCode(image, label) {
    const site = location.origin;
    return '<a href="' + attr(site + "/hero/" + (box || PLACEHOLDER)) + '"><img src="' + attr(site + image) +
      '" width="88" height="31" alt="' + attr(label) + '"></a>';
  }

  // ---- The picked badge and its code ----

  // items are what one can pick, by id: a badge's or a sticker's name, kind, words, image and code.
  const items = new Map();
  const holder = $("holder");
  const side = holder.parentElement;
  const small = window.matchMedia("(max-width: 1100px)");
  let picked = ""; // the id of the item in the holder
  let chosen = false; // somebody picked it, or the address names it
  let away = true; // the holder is out of sight by this script, and by nobody's Close

  // place marks the picked badge and puts the holder where that badge has it: beside the cases on a wide screen,
  // and under the badge itself on a small one, in the case in front, and in a window that fills the screen.
  function place() {
    if (holder.classList.contains("is-max")) {
      return; // it moves once it is back in its size, which the resize tells
    }
    const entry = picked ? $(picked) : null;
    const wanted = !!entry && (chosen || !small.matches);
    if (wanted && away) {
      holder.hidden = false;
      away = false;
    } else if (!wanted && !away && !holder.hidden) {
      holder.hidden = true;
      away = true;
    }
    if (wanted && (small.matches || entry.closest("#first-day, .is-max"))) {
      if (entry.nextElementSibling !== holder) {
        entry.after(holder);
      }
      holder.inert = false; // it stood behind the window that fills the screen
    } else if (holder.parentElement !== side) {
      side.append(holder);
    }
    for (const b of document.querySelectorAll("[data-pick]")) {
      const on = wanted && b.dataset.pick === picked;
      b.setAttribute("aria-pressed", String(on));
      b.closest(".pinned").classList.toggle("chosen", on);
    }
  }

  // show writes the item into the holder.
  function show(id) {
    const it = items.get(id);
    picked = id;
    const lit = el("div", "held-badge");
    lit.append(gem(it, { grand: true, near: true }));
    const name = el("h3", "", it.label + " ");
    name.append(el("span", "src", it.kindWords));
    const code = el("code", "code");
    code.id = "embed-" + id;
    code.tabIndex = 0;
    const [before, after] = it.code.split("/hero/" + PLACEHOLDER);
    if (after === undefined) {
      code.textContent = it.code;
    } else { // what the producer has to change stands out
      code.append(before + "/hero/", el("mark", "", PLACEHOLDER), after);
    }
    const copy = el("button", "btn copy", "Copy");
    copy.type = "button";
    copy.dataset.copy = code.id;
    copy.setAttribute("aria-label", "Copy the code for " + it.named);
    const acts = el("div", "acts");
    acts.append(copy);
    const says = el("div", "held-words");
    says.append(name, el("p", "", it.words), code, acts);
    $("held").replaceChildren(lit, says);
  }

  // pick is somebody's choice. The badge they pressed keeps its place on the screen when the holder leaves a place
  // above it, then the code comes into sight under it, and the focus stays on the badge.
  function pick(id, button) {
    const entry = $(id);
    const scroller = entry.closest(".is-max > .window-body") || document.scrollingElement;
    const was = entry.getBoundingClientRect().top;
    const shut = !away && (holder.hidden || holder.classList.contains("is-min"));
    chosen = true;
    show(id);
    place();
    if (shut) {
      holder.dispatchEvent(new CustomEvent("ct-window", { detail: "open" }));
      button.focus({ preventScroll: true });
    }
    scroller.scrollBy({ top: entry.getBoundingClientRect().top - was, behavior: "instant" });
    if (holder.parentElement !== side) { // as much of the code as fits under the badge's label
      const foot = document.querySelector("nav.task").getBoundingClientRect().top;
      const more = Math.min(holder.getBoundingClientRect().bottom + 16 - foot, entry.querySelector(".label").getBoundingClientRect().top - 16);
      if (more > 0) {
        scroller.scrollBy({ top: more });
      }
    }
    announce("The code for " + items.get(id).named + " is ready.");
  }

  document.addEventListener("click", (e) => {
    const entry = e.target instanceof Element ? e.target.closest(".pinned") : null;
    const button = entry && entry.querySelector("[data-pick]");
    if (!button || e.target.closest("a")) {
      return;
    }
    const marked = window.getSelection();
    if (!button.contains(e.target) && marked && !marked.isCollapsed && entry.contains(marked.anchorNode)) {
      return; // somebody marks the words of the label
    }
    pick(button.dataset.pick, button);
  });

  small.addEventListener("change", place);
  window.addEventListener("resize", place); // also when a window fills the screen or comes back

  // choose picks the badge or modality sticker the address names (#<id>) and scrolls to it. Any other address
  // leaves what was picked.
  function choose() {
    let id = "";
    try {
      id = decodeURIComponent(location.hash.slice(1));
    } catch (e) {
      return;
    }
    if (ID_RE.test(id) && items.has(id)) {
      chosen = true;
      show(id);
      place();
      $(id).scrollIntoView({ block: "start" });
    }
  }

  // ---- The cases ----

  // entry is one badge or sticker in its case, as somebody can pick it.
  function entry(it, o) {
    items.set(it.id, it);
    const button = el("button", "", it.label);
    button.type = "button";
    button.dataset.pick = it.id;
    button.title = "Show the code for your site";
    button.setAttribute("aria-pressed", "false");
    const name = document.createDocumentFragment();
    const cue = el("span", "cue", "Code");
    cue.setAttribute("aria-hidden", "true");
    name.append(button, cue);
    return pinned(it, { ...o, name: name });
  }

  function badgeEntry(b, o) {
    const lines = [el("p", "badge-kind visually-hidden", KINDS[b.kind]), el("p", "badge-how", b.how_earned)];
    if (o.todo) {
      lines.push(el("p", "todo", o.todo));
    }
    if (DAY_RE.test(b.last_day)) {
      lines.push(el("p", "dated", b.over ? "Its last day was " + dayOf(b.last_day) : "Until " + dayOf(b.last_day)));
    }
    return entry({ ...b, named: b.label, kindWords: KINDS[b.kind], words: b.how_earned, code: embedCode(b.image, b.label) },
      { ...o, cls: "badge-entry", lines: lines });
  }

  function stickerEntry(s) {
    const can = Array.isArray(s.capabilities) ? s.capabilities.join(", ") : "";
    const kind = el("p", "badge-kind");
    kind.append(el("span", "visually-hidden", "Modality sticker" + (can ? " · " : "")));
    if (can) {
      kind.append(el("span", "src", can));
    }
    const li = entry({ ...s, named: s.label + " sticker", kindWords: "Modality sticker", words: s.description, code: embedCode(s.image, s.alt) },
      { cls: "sticker-entry", lines: [kind, el("p", "badge-how", s.description)] });
    const img = li.querySelector("img");
    img.alt = s.alt;
    img.title = s.alt + ": " + s.description;
    return li;
  }

  // came writes what a request brought into its window, or says why it brought nothing and offers to ask again.
  function came(what, r, missing) {
    const good = r.ok && Array.isArray(r.data);
    say($(what + "-error"), good ? "" : r.words || missing, !good);
    document.querySelector('[data-again="' + what + '"]').hidden = good;
    return good;
  }

  // keep shows a window of the page and its button in the taskbar, or takes both away.
  function keep(id, on) {
    const part = document.querySelector('nav.task [data-window="' + id + '"]');
    if (part.hidden === on) { // it changes, so a window that somebody closed stays closed
      part.hidden = !on;
      $(id).hidden = !on;
    }
  }

  async function loadBadges() {
    const r = await call("GET", "/api/badges");
    const good = came("badges", r, "The badges did not load.");
    $("first-case").hidden = !good;
    const all = good ? r.data.filter(validBadge) : [];
    const granted = all.filter((b) => b.kind === "admin");
    const inFront = [...FIRST_DAY.keys()].map((id) => all.find((b) => b.id === id && b.kind === "rule" && b.over !== true)).filter(Boolean);
    const rules = all.filter((b) => b.kind === "rule" && !inFront.includes(b));
    const byId = new Map(rules.map((b) => [b.id, b]));
    const shelves = SHELVES.map((s) => ({ ...s, list: s.badges.map((id) => byId.get(id)).filter(Boolean) }));
    const placed = new Set(shelves.flatMap((s) => s.list));
    shelves.push({ name: "New in the library", line: "The gateway awards these too.", list: rules.filter((b) => !placed.has(b)) });
    keep("badges-window", rules.length > 0);
    keep("group-admin", granted.length > 0);
    if (!good) {
      return;
    }
    $("first-case").replaceChildren(...shelf(inFront.map((b) => badgeEntry(b, { grand: true, near: true, todo: FIRST_DAY.get(b.id) }))));
    $("badge-list").replaceChildren(...shelves.filter((s) => s.list.length > 0)
      .flatMap((s) => shelf(s.list.map((b) => badgeEntry(b, { h: "h4" })), s.name, s.line)));
    $("foundation-list").replaceChildren(art(EMBLEM, "group-emblem"), ...shelf(granted.map((b) => badgeEntry(b, {}))));
    if (!picked && rules.length > 0) { // the holder beside the cases starts with the first of them
      show($("badge-list").querySelector("[data-pick]").dataset.pick);
    }
    place();
    window.CTFrame.mark(); // the taskbar marks the part in front once the cases are full
    // The fonts set the heights above the entry, so it is scrolled to once they are in.
    document.fonts.ready.then(choose);
  }

  async function loadStickers() {
    const r = await call("GET", "/api/stickers");
    const list = $("sticker-list");
    list.hidden = !came("stickers", r, "The modality stickers did not load.");
    if (list.hidden) {
      return;
    }
    list.replaceChildren(...r.data.filter(window.CT.validSticker).map(stickerEntry));
    window.CTFrame.mark();
    if (location.hash.startsWith("#modality-")) {
      document.fonts.ready.then(choose);
    }
  }

  // iconEntry is one icon in the drawer: at four times its size, or a mark's full logo at 96 pixels.
  function iconEntry(ic, mark) {
    const img = el("img");
    img.loading = "lazy";
    img.alt = "";
    img.width = 96;
    img.height = 96;
    let pic = img;
    if (mark && SOURCE_IMG.test(ic.source)) {
      const less = ic.source.replace(/\.png$/, "-96");
      const webp = document.createElement("source");
      webp.type = "image/webp";
      pic = document.createElement("picture");
      pic.append(webp, img);
      webp.srcset = less + ".webp 1x, " + ic.source.replace(/\.png$/, ".webp") + " 2x";
      img.srcset = less + ".png 1x, " + ic.source + " 2x";
      img.src = less + ".png";
    } else {
      img.src = ic.master;
    }
    const li = el("li");
    const bin = el("span", "bin");
    bin.append(pic);
    li.dataset.icon = ic.id;
    const name = ic.id.replaceAll("-", " ");
    li.append(bin, el("p", "icon-name", name[0].toUpperCase() + name.slice(1)), el("p", "icon-alt visually-hidden", ic.alt));
    return li;
  }

  async function loadIcons() {
    const r = await call("GET", "/img/icons/icons.json");
    const drawer = $("icon-groups");
    drawer.hidden = !came("icons", r, "The icon library did not load.");
    if (drawer.hidden) {
      return;
    }
    const good = r.data.filter((ic) => ic && ID_RE.test(ic.id) && typeof ic.group === "string" && typeof ic.alt === "string" && ICON_IMG.test(ic.master));
    drawer.replaceChildren(...GROUPS.map(([group, heading]) => [group, heading, good.filter((ic) => ic.group === group)])
      .filter(([, , list]) => list.length > 0).map(([group, heading, list]) => {
        const section = el("section", "icon-group");
        const h = el("h3", "", heading);
        h.id = "icons-" + group;
        section.setAttribute("aria-labelledby", h.id);
        section.dataset.n = Math.min(list.length, 6);
        const ul = el("ul", "icon-list");
        ul.setAttribute("role", "list");
        ul.append(...list.map((ic) => iconEntry(ic, group === "marks")));
        section.append(h, ul);
        return section;
      }));
    window.CTFrame.mark();
  }

  // On a phone the drawer stands shut, since it is as long as the rest of the page.
  if (window.matchMedia("(max-width: 700px)").matches) {
    $("drawer-fold").open = false;
  }

  const loads = { badges: loadBadges, stickers: loadStickers, icons: loadIcons };
  for (const b of document.querySelectorAll("[data-again]")) {
    b.addEventListener("click", async () => {
      b.disabled = true;
      await loads[b.dataset.again]();
      b.disabled = false;
      const title = b.closest(".window").querySelector("h2");
      if (b.hidden) { // the focus goes with the button, so it moves to what came
        title.tabIndex = -1;
        title.focus({ preventScroll: true });
      } else {
        b.focus({ preventScroll: true });
      }
    });
  }

  window.addEventListener("hashchange", choose);
  loadBadges();
  loadStickers();
  loadIcons();
});
