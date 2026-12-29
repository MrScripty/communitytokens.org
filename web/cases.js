// The glass cases of badges: a badge on its cushion with a paper label under it, and the shelves of a case. The
// badges page fills its cases with them, and the sheet /cases.css draws them on any page that puts one up.
// Every value goes in as text, and every address of an image is checked against the site's own folders first.
"use strict";

(function () {
  const ID_RE = /^[a-z0-9]+(-[a-z0-9]+)*$/;
  const BADGE_IMG = /^\/img\/badges\/[a-z0-9-]+(@[24]x)?\.png$/;
  const KINDS = { rule: "Rule badge", admin: "Foundation badge" };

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

  function validBadge(b) {
    return !!b && ID_RE.test(b.id) && typeof b.label === "string" && typeof b.how_earned === "string" &&
      Object.hasOwn(KINDS, b.kind) && [b.image, b.image_2x, b.image_4x].every((p) => BADGE_IMG.test(p)) &&
      (b.picture === undefined || window.CT.validPicture(b.picture));
  }

  // gem is the badge's image: at twice its size, the 4x file on a dense screen, or the 4x file alone for a grand
  // one. A page that has many of them asks for each as somebody comes near.
  function gem(b, o) {
    const img = el("img", "badge-big");
    if (!o.near) {
      img.loading = "lazy"; // ahead of the address, or the browser fetches it at once
    }
    const large = b.image_4x || b.image_2x;
    if (o.grand) {
      img.src = large;
    } else {
      img.src = b.image_2x;
      img.srcset = b.image_2x + " 1x, " + large + " 2x";
    }
    img.width = 176;
    img.height = 62;
    img.alt = "";
    const wrap = el("span", "gem");
    wrap.append(img);
    return wrap;
  }

  // art is a supplied picture as CT.picture has it, and waits until somebody comes near.
  function art(p, cls) {
    const wrap = document.createElement("picture");
    const source = document.createElement("source");
    const img = el("img", cls);
    img.loading = "lazy";
    img.width = p.width;
    img.height = p.height;
    img.alt = p.alt;
    source.type = "image/webp";
    wrap.append(source, img);
    source.srcset = p.webp + " 1x, " + p.webp_2x + " 2x";
    img.srcset = p.png + " 1x, " + p.png_2x + " 2x";
    img.src = p.png;
    return wrap;
  }

  // pinned is one badge in a case, a list item: its image on a cushion, the supplied art when it has some, and the
  // label with name, an element that stands in the heading h, and lines, the elements under it. grand is for the
  // few that stand in front, near for those on the first screen.
  function pinned(b, o) {
    const entry = el("li", "pinned" + (o.cls ? " " + o.cls : "") + (o.grand ? " treasure" : ""));
    entry.id = o.id || b.id;
    const cushion = el("div", "cushion");
    cushion.append(gem(b, o));
    if (o.grand) {
      for (const at of ["one", "two", "three"]) {
        const spark = el("i", "spark " + at);
        spark.setAttribute("aria-hidden", "true");
        cushion.append(spark);
      }
    }
    entry.append(cushion);
    if (b.picture) {
      const cell = el("div", "badge-art-cell");
      cell.append(art(b.picture, "badge-art"));
      entry.append(cell);
      entry.classList.add("has-art");
    }
    const label = el("div", "label");
    const head = el(o.h || "h3", "");
    head.append(o.name);
    label.append(head, ...o.lines);
    entry.append(label);
    return entry;
  }

  // shelf is a row of a case: its brass name and the line that says what stands on it, both left out without a
  // name, and the badges, whose count sets the columns.
  function shelf(items, name, line) {
    const ul = el("ul", "velvet");
    ul.setAttribute("role", "list"); // Safari forgets a list without bullets
    ul.dataset.n = items.length;
    ul.append(...items);
    if (!name) {
      return [ul];
    }
    const head = el("div", "shelf-name");
    const h = el("h3", "", name);
    head.append(h, el("p", "", line));
    return [head, ul];
  }

  window.CTCases = { el: el, ID_RE: ID_RE, BADGE_IMG: BADGE_IMG, KINDS: KINDS, validBadge: validBadge, gem: gem, art: art, pinned: pinned, shelf: shelf };
})();
