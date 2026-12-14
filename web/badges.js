// The badges page: every badge in the library with its image, its kind, how a box comes to hold
// it, and the code that shows it on a producer's own site; then the icon library by group. The badges come
// from /api/badges and the icons from the icon manifest. Every value goes into the page as text
// (textContent), and every image address is checked against the site's own paths first.
"use strict";

document.addEventListener("DOMContentLoaded", () => {
  const { $, BOX_RE, setText, say, call } = CT;
  const ID_RE = /^[a-z0-9]+(-[a-z0-9]+)*$/;
  const BADGE_IMG = /^\/img\/badges\/[a-z0-9-]+(@[24]x)?\.png$/;
  const ICON_IMG = /^\/img\/icons\/[a-z0-9-]+-24\.png$/;
  const SOURCE_IMG = /^\/img\/icons\/[a-z0-9-]+\.png$/;
  const KINDS = { rule: "Rule badge", admin: "Foundation badge" };
  // The badges are listed in two groups, rule badges then the Foundation's. The emblem heads the
  // Foundation's: its own picture, 120 by 130 pixels, and the words it shows.
  const GROUP_HEADINGS = { rule: "Rule badges", admin: "Foundation badges" };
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
    embedFor.replaceChildren(
      document.createTextNode("Each code links to the verified hero profile of " + box + ". "),
      (() => {
        const a = el("a", "button", "Open " + box + " hero profile");
        a.href = "/hero/" + encodeURIComponent(box);
        return a;
      })()
    );
  } else {
    setText(embedFor, "To show a badge on your own site, copy its code and put your box's name in place of " + PLACEHOLDER + ". Each badge links to that box's verified hero profile.");
  }

  function el(tag, cls, text) {
    const e = document.createElement(tag);
    if (cls) {
      e.className = cls;
    }
    if (text !== undefined) {
      e.textContent = text;
    }
    return e;
  }

  // attr makes a value safe inside a double-quoted attribute of the code a producer pastes.
  function attr(s) {
    return s.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;");
  }

  // embedCode is a link to the box's verified hero profile around the badge's 88x31 image,
  // on the site's own address, with the label as the image's text.
  function embedCode(b) {
    const site = location.origin;
    return '<a href="' + attr(site + "/hero/" + (box || PLACEHOLDER)) + '"><img src="' + attr(site + b.image) +
      '" width="88" height="31" alt="' + attr(b.label) + '"></a>';
  }

  function validBadge(b) {
    return !!b && ID_RE.test(b.id) && typeof b.label === "string" && typeof b.how_earned === "string" &&
      Object.prototype.hasOwnProperty.call(KINDS, b.kind) && [b.image, b.image_2x, b.image_4x].every((p) => BADGE_IMG.test(p)) &&
      (b.picture === undefined || CT.validPicture(b.picture));
  }

  // badgeEntry is one badge: its image at twice its size (the 4x on dense screens), its label,
  // kind and how_earned sentence, and its code with a Copy button.
  function badgeEntry(b) {
    const entry = el("article", "badge-entry");
    entry.id = b.id;
    const img = el("img", "badge-big");
    img.src = b.image_2x;
    img.srcset = b.image_2x + " 1x, " + b.image_4x + " 2x";
    img.width = 176;
    img.height = 62;
    img.alt = "";
    const text = el("div", "badge-text");
    const kind = el("p", "badge-kind");
    kind.append(el("span", "src", KINDS[b.kind]));
    text.append(el("h3", "", b.label), kind, el("p", "badge-how", b.how_earned));
    const embed = el("div", "embed");
    const row = el("div", "copyable");
    const code = el("code", "code", embedCode(b));
    code.id = "embed-" + b.id;
    const copy = el("button", "copy", "Copy");
    copy.type = "button";
    copy.dataset.copy = code.id;
    copy.setAttribute("aria-label", "Copy the code for " + b.label);
    row.append(code, copy);
    embed.append(el("p", "label", "Code for your site"), row);
    entry.append(img, text, embed);
    // A badge with supplied art shows it large beside its row.
    if (b.picture) {
      entry.classList.add("has-art");
      const cell = el("div", "badge-art-cell");
      cell.append(CT.picture(b.picture, "badge-art"));
      entry.append(cell);
    }
    return entry;
  }

  // group is one kind of badge under its heading; the Foundation's group opens with the EoW emblem.
  function group(kind, list) {
    const section = el("section", "badge-group");
    section.id = "group-" + kind;
    const head = el("div", "group-head");
    if (kind === "admin") {
      head.append(CT.picture(EMBLEM, "group-emblem"));
    }
    const h = el("h3", "", GROUP_HEADINGS[kind]);
    h.id = "group-" + kind + "-title";
    section.setAttribute("aria-labelledby", h.id);
    head.append(h);
    section.append(head, el("div", "group-entries"));
    section.lastChild.append(...list.map(badgeEntry));
    return section;
  }

  // choose marks the badge or modality sticker the address names (#<id>) and scrolls to it.
  function choose() {
    for (const e of document.querySelectorAll(".badge-entry.chosen, .sticker-entry.chosen")) {
      e.classList.remove("chosen");
    }
    let id = "";
    try {
      id = decodeURIComponent(location.hash.slice(1));
    } catch (e) {
      return;
    }
    const entry = ID_RE.test(id) ? document.getElementById(id) : null;
    if (entry && (entry.classList.contains("badge-entry") || entry.classList.contains("sticker-entry"))) {
      entry.classList.add("chosen");
      entry.scrollIntoView({ block: "start" });
    }
  }

  function stickerEntry(s) {
    const entry = el("article", "sticker-entry");
    entry.id = s.id;
    const img = el("img", "badge-big");
    img.src = s.image_2x;
    const img4 = s.image_4x && BADGE_IMG.test(s.image_4x) ? s.image_4x : s.image_2x;
    img.srcset = s.image_2x + " 1x, " + img4 + " 2x";
    img.width = 176;
    img.height = 62;
    img.alt = s.alt;
    img.title = s.alt + ": " + s.description;
    const text = el("div", "badge-text");
    const kind = el("p", "badge-kind");
    kind.append(el("span", "src", "Modality sticker"));
    if (Array.isArray(s.capabilities) && s.capabilities.length > 0) {
      kind.append(document.createTextNode(" · " + s.capabilities.join(", ")));
    }
    text.append(el("h3", "", s.label), kind, el("p", "badge-how", s.description));
    const embed = el("div", "embed");
    const row = el("div", "copyable");
    const code = el("code", "code", embedCode({ id: s.id, label: s.alt, image: s.image }));
    code.id = "embed-" + s.id;
    const copy = el("button", "copy", "Copy");
    copy.type = "button";
    copy.dataset.copy = code.id;
    copy.setAttribute("aria-label", "Copy the code for " + s.label + " sticker");
    row.append(code, copy);
    embed.append(el("p", "label", "Code for your site"), row);
    entry.append(img, text, embed);
    return entry;
  }

  async function loadStickers() {
    const listEl = $("sticker-list");
    if (!listEl) {
      return;
    }
    const r = await call("GET", "/api/stickers");
    if (!r.ok || !Array.isArray(r.data)) {
      say($("stickers-error"), r.message || "The modality stickers did not load.", true);
      return;
    }
    say($("stickers-error"), "", false);
    const valid = r.data.filter(CT.validSticker);
    listEl.replaceChildren(...valid.map(stickerEntry));
    document.fonts.ready.then(choose);
  }

  async function loadBadges() {
    const r = await call("GET", "/api/badges");
    if (!r.ok || !Array.isArray(r.data)) {
      say($("badges-error"), r.message || "The badges did not load.", true);
      return;
    }
    say($("badges-error"), "", false);
    const valid = r.data.filter(validBadge);
    $("badge-list").replaceChildren(...Object.keys(KINDS).map((kind) => [kind, valid.filter((b) => b.kind === kind)])
      .filter(([, list]) => list.length > 0).map(([kind, list]) => group(kind, list)));
    // The fonts set the heights above the entry, so it is scrolled to once they are in.
    document.fonts.ready.then(choose);
  }

  async function loadIcons() {
    const r = await call("GET", "/img/icons/icons.json");
    if (!r.ok || !Array.isArray(r.data)) {
      say($("icons-error"), r.message || "The icon library did not load.", true);
      return;
    }
    const byGroup = new Map();
    for (const ic of r.data) {
      if (!ic || !ID_RE.test(ic.id) || typeof ic.group !== "string" || typeof ic.alt !== "string" || !ICON_IMG.test(ic.master)) {
        continue;
      }
      if (!byGroup.has(ic.group)) {
        byGroup.set(ic.group, []);
      }
      byGroup.get(ic.group).push(ic);
    }
    const sections = [];
    for (const [group, heading] of GROUPS) {
      const list = byGroup.get(group);
      if (!list) {
        continue;
      }
      const section = el("section", "icon-group");
      const h = el("h3", "", heading);
      h.id = "icons-" + group;
      section.setAttribute("aria-labelledby", h.id);
      const ul = el("ul", "icon-list");
      for (const ic of list) {
        const img = el("img");
        img.alt = "";
        let pic = img;
        if (group === "marks" && SOURCE_IMG.test(ic.source)) {
          // A mark shows its full logo at 96 pixels, the 192-pixel source serving dense screens.
          const small = ic.source.replace(/\.png$/, "-96");
          img.src = small + ".png";
          img.srcset = small + ".png 1x, " + ic.source + " 2x";
          img.width = 96;
          img.height = 96;
          const webp = document.createElement("source");
          webp.type = "image/webp";
          webp.srcset = small + ".webp 1x, " + ic.source.replace(/\.png$/, ".webp") + " 2x";
          pic = document.createElement("picture");
          pic.append(webp, img);
        } else {
          img.src = ic.master;
          img.width = 24;
          img.height = 24;
        }
        const li = el("li");
        li.append(pic, el("p", "icon-alt", ic.alt), el("p", "icon-id", ic.id));
        ul.append(li);
      }
      section.append(h, ul);
      sections.push(section);
    }
    $("icon-groups").replaceChildren(...sections);
  }

  window.addEventListener("hashchange", choose);
  loadBadges();
  loadStickers();
  loadIcons();
  CT.siteInfo();
});
