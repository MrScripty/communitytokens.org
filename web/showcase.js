// The shelves of /showcase. What we and other makers have on them is in the page when it arrives. This script
// filters it with the tabs, and stands the stories and guides that volunteers published among the books, from
// /api/showcase. A story opens in a window of its own: its preview in a sandbox, and its credits.
"use strict";

(function () {
  const { $, num, plural, call, setText, announce } = window.CT;

  // ---- The tabs ----

  const TABS = { all: "Everything", games: "Games", apps: "Apps", books: "Books", media: "Creative media" };
  // What each tab shows of the first shelf, by data-shelf. The note about the lime strip fills the row beside
  // the few, and the empty box ("room") stands wherever a maker's box may. The books have a shelf of their own.
  const SHOWS = { all: ["games", "apps", "media", "note", "room"], games: ["games", "room"], apps: ["apps", "note", "room"], media: ["media", "note", "room"], books: [] };
  const FRONTS = { games: "Your game here", apps: "Your app here" }; // on the empty box; it says creation on the other tabs
  // What a shelf with none on it says over the empty box.
  const WAITS = { games: "This shelf waits for its first game.", apps: "This shelf waits for its first app.", media: "This shelf waits for its first song, film or picture." };
  const tabs = [...document.querySelectorAll("[data-show]")];
  const boxes = [...$("play").children];
  const count = (tab) => document.querySelector('[data-show="' + tab + '"] span');
  // How many stand on each shelf of all pages, as the gateway counted them. A number that it did not give stays
  // unknown (NaN), and so does every sum with it.
  const counted = (text) => (text ? Number(text) : NaN);
  const tally = { games: counted(count("games").textContent), apps: counted(count("apps").textContent), media: counted(count("media").textContent), books: counted(count("books").dataset.makers) };
  const turns = [...document.querySelectorAll(".turn")]; // the links to the pages before and after

  // keep is an address of the shelves that opens on tab.
  function keep(address, tab) {
    const url = new URL(address);
    if (tab === "all") {
      url.searchParams.delete("show");
    } else {
      url.searchParams.set("show", tab);
    }
    return url.href;
  }

  function show(tab) {
    for (const b of tabs) {
      b.setAttribute("aria-pressed", String(b.dataset.show === tab));
    }
    const none = Object.hasOwn(WAITS, tab) && !boxes.some((b) => b.dataset.shelf === tab);
    for (const b of boxes) {
      b.hidden = !SHOWS[tab].includes(b.dataset.shelf) || (none && b.dataset.shelf === "note"); // the empty box alone
    }
    if ($("room-for")) {
      setText($("room-for"), FRONTS[tab] || "Your creation here");
    }
    setText($("empty"), none && tally[tab] > 0 ? "They stand on another page of the shelves." : none ? WAITS[tab] : "");
    $("empty").hidden = !none;
    $("games").hidden = tab === "books";
    $("stories").hidden = tab !== "all" && tab !== "books";
    for (const a of turns) {
      a.href = keep(a.href, tab);
    }
  }

  // The address keeps the tab, so a link leads to it: /showcase?show=games.
  function choose(tab) {
    show(tab);
    window.history.replaceState(null, "", keep(window.location.href, tab));
  }

  for (const b of tabs) {
    b.addEventListener("click", () => {
      choose(b.dataset.show);
      const n = b.querySelector("span").textContent;
      announce(TABS[b.dataset.show] + (n ? ": " + n : "") + "." + ($("empty").hidden ? "" : " " + $("empty").textContent));
    });
  }
  // The books had a tab called stories once, and links to it go on working.
  const asked = (new URLSearchParams(window.location.search).get("show") || "").replace(/^stories$/, "books");
  if (Object.hasOwn(TABS, asked)) {
    show(asked);
  }
  // The taskbar leads to the books from any tab.
  document.querySelector('.task a[href="#stories"]').addEventListener("click", () => {
    if ($("stories").hidden) {
      choose("all");
    }
  });

  // ---- The books ----

  // The stories with a cover and a line of their own, by their id. Any other book stands in cloth.
  const COVERS = {
    "echo-thousand-lights": ["/img/showcase/book-echo-180.webp", "A picture story from the Salish Sea."],
    "pnw-field-guide": ["/img/showcase/book-fieldguide-180.webp", "Public art in six Vancouver neighbourhoods."],
    "resilience-kit": ["/img/showcase/book-resilience-180.webp", "Emergency posters to print for the fridge."],
    "civic-brief": ["/img/showcase/book-civicbrief-180.webp", "How Vancouver council voted, item by item."],
    "community-portfolio": ["/img/showcase/book-chronicles-180.webp", "A photo archive of community events."],
    "photo-archive-200": ["/img/showcase/book-photos-180.webp", "Computers side by side describe 200 photos."],
    "warden": ["/img/showcase/book-warden-180.webp", "The horned knight watches the box."],
    "warden-qwen-image-demo": ["/img/showcase/book-painted-180.webp", "Three sample pictures made on the box warden."],
    "icon-library": ["/img/showcase/book-icons-180.webp", "Pixel icons in the style of a 1990s desktop."],
  };
  const WIDTHS = [120, 180, 240, 360];

  const safePath = (path) => (typeof path === "string" && path.startsWith("/api/showcase/") ? path : "");
  const words = (v) => (typeof v === "string" ? v.trim() : "");

  // normalizeRole takes off a bracket or a comma that a shortened role was left with.
  function normalizeRole(role) {
    let r = words(role);
    const open = r.lastIndexOf("(");
    if (open !== -1 && r.indexOf(")", open) === -1) {
      r = r.slice(0, open);
    }
    return r.replace(/[\s(,:;-]+$/, "");
  }

  // creditsOf is who made a story: its nodes, or in an older one the box of its code and of its images.
  function creditsOf(item) {
    const nodes = Array.isArray(item.nodes) && item.nodes.length > 0 ? item.nodes : [
      { box: item.code_box, model: item.code_model, role: "code" },
      { box: item.image_box, model: item.image_model, role: "images" },
    ];
    return nodes.filter((n) => n && words(n.box)).map((n) => ({ box: words(n.box), model: words(n.model), role: normalizeRole(n.role) }));
  }

  const boxesOf = (credits) => new Set(credits.map((c) => c.box.toLowerCase())).size;
  const titleOf = (item) => words(item.title) || String(item.id);

  // breakable lets a name such as ResilienceKit.exe break between its words on a narrow card.
  function breakable(title) {
    return title.split(/(?<=[a-z])(?=[A-Z])|(?=\.exe$)/).flatMap((part, i) => (i === 0 ? [part] : [document.createElement("wbr"), part]));
  }

  function book(item) {
    const slot = $("book").content.cloneNode(true).querySelector(".slot");
    const [cover, line] = Object.hasOwn(COVERS, item.id) ? COVERS[item.id] : ["", words(item.summary)];
    const count = boxesOf(creditsOf(item));
    slot.dataset.book = item.id;
    const img = slot.querySelector(".cover img");
    img.hidden = !cover;
    if (cover) {
      img.sizes = "(max-width: 700px) 120px, 180px";
      img.srcset = WIDTHS.map((w) => cover.replace("180", w) + " " + w + "w").join(", ");
      img.src = cover;
    }
    const cloth = slot.querySelector(".cloth");
    cloth.hidden = !!cover;
    cloth.textContent = titleOf(item);
    const band = slot.querySelector(".cover .band");
    band.hidden = count === 0;
    band.querySelector("[data-boxes]").textContent = num(count);
    band.querySelector(".more").textContent = count === 1 ? " computer" : " computers";
    const link = slot.querySelector("h3 a");
    link.append(...breakable(titleOf(item)));
    link.href = safePath(item.preview_url);
    link.addEventListener("click", (e) => {
      if (!e.metaKey && !e.ctrlKey && !e.shiftKey) { // else the browser opens the preview in a tab of its own
        e.preventDefault();
        read(item);
      }
    });
    slot.querySelector(".tag p").textContent = line;
    return slot;
  }

  // ---- One story, opened ----

  const reader = $("reader");
  const made = $("reader-made");

  function credit(c) {
    const li = document.createElement("li");
    const link = document.createElement("a");
    link.href = "/hero/" + encodeURIComponent(c.box);
    link.textContent = c.box;
    li.append(c.role ? c.role.charAt(0).toUpperCase() + c.role.slice(1) + ": " : "", link, c.model ? " (" + c.model + ")" : "");
    return li;
  }

  function preview(item) {
    const frame = document.createElement("iframe");
    frame.setAttribute("sandbox", "");
    frame.title = titleOf(item) + ", sandboxed preview";
    frame.src = safePath(item.preview_url) + "?t=" + encodeURIComponent(item.updated_at || "");
    return frame;
  }

  function read(item) {
    const credits = creditsOf(item);
    const saved = safePath(item.download_url);
    $("reader-title").textContent = titleOf(item);
    $("reader-line").textContent = words(item.summary);
    $("reader-open").href = safePath(item.preview_url);
    $("reader-save").hidden = !saved;
    $("reader-save").href = saved;
    made.querySelector("details").hidden = credits.length === 0;
    made.querySelector("summary").textContent = "Made by " + plural(boxesOf(credits), "community computer", "community computers");
    made.querySelector("ul").replaceChildren(...credits.map(credit));
    const day = new Date(item.updated_at || "");
    made.querySelector("p").textContent = [
      Number.isInteger(item.item_count) && item.item_count > 0 ? plural(item.item_count, "item", "items") : "",
      Number.isNaN(day.getTime()) ? "" : "Updated " + day.toLocaleDateString("en-GB", { day: "numeric", month: "long", year: "numeric" }),
    ].filter(Boolean).join(" · ");
    made.before(preview(item));
    reader.showModal();
  }

  reader.addEventListener("close", () => reader.querySelector("iframe").remove());
  reader.addEventListener("click", (e) => { // the Close button, or a press beside the window
    if (e.target === reader || e.target.closest(".tb-close")) {
      reader.close();
    }
  });

  // ---- Reading what is published ----

  const note = $("books-note");
  const again = note.querySelector("button");

  // say puts a line where the books would stand and says it aloud, with the button when another try may help.
  function say(text, retry) {
    setText(note.querySelector("p"), text);
    again.hidden = !retry;
    note.hidden = !text;
    if (text) {
      announce(text);
    }
  }

  // load reads the stories. After a press of Try again, the first of them takes the focus from the button.
  async function load(pressed) {
    const r = await call("GET", "/api/showcase");
    const held = document.activeElement === again;
    if (!r.ok || !Array.isArray(r.data)) {
      say("The stories and guides did not load.", true);
      return;
    }
    const list = r.data.filter((it) => it && it.id && safePath(it.preview_url));
    say(list.length === 0 && !$("authors") ? (tally.books > 0 ? "They stand on another page of the shelves." : "This shelf waits for its first book.") : "", false);
    const books = list.map(book);
    $("books").prepend(...books); // before the empty book
    window.CTShowcase.lean(books);
    window.CTShowcase.rest(books);
    const total = tally.books + list.length;
    for (const [tab, n] of [["books", total], ["all", total + tally.games + tally.apps + tally.media]]) {
      setText(count(tab), Number.isNaN(n) ? "" : num(n));
    }
    if (pressed && books.length > 0) {
      announce(plural(books.length, "story or guide is", "stories and guides are") + " on the shelf.");
      if (held) {
        books[0].querySelector("h3 a").focus();
      }
    }
  }

  again.addEventListener("click", () => load(true));
  const stories = load(false);

  // ---- The window for makers ----

  // Its style and its script come once somebody is about a screen away, so the first screen stays light.
  // Until both are there the window is empty and as high as it will be.
  const add = $("add");

  function fetched(tag, attrs) {
    return new Promise((done, fail) => {
      const el = document.createElement(tag);
      el.addEventListener("load", done);
      el.addEventListener("error", fail);
      document.head.append(Object.assign(el, attrs));
    });
  }

  // The help beside the form works without its script too: its button is a link to the reception desk.
  async function help() {
    await fetched("link", { rel: "stylesheet", href: "/showcase-help.css" });
    try {
      await fetched("script", { src: "/letter.js" });
      await fetched("script", { src: "/showcase-help.js" });
    } catch (e) {
      // the link stays a link
    }
  }

  async function open(body) {
    try {
      await Promise.all([
        fetched("link", { rel: "stylesheet", href: "/showcase-add.css" }),
        $("add-form") ? fetched("script", { src: "/showcase-add.js" }) : null,
        $("add-help") ? help() : null,
      ]);
    } catch (e) {
      const late = $("add-late");
      if (late) {
        late.hidden = false;
      }
    }
    body.inert = false;
    add.classList.remove("waits");
    window.dispatchEvent(new Event("resize"));
    if (window.location.hash === "#add") { // the books come after the page and push the window down
      add.scrollIntoView({ block: "start" });
      await stories;
      if (!add.contains(document.activeElement)) { // else somebody types already
        add.scrollIntoView({ block: "start" });
      }
    }
  }

  if (add) {
    const body = add.querySelector(".window-body");
    body.inert = true;
    add.classList.add("waits");
    const near = new IntersectionObserver((list) => {
      if (list.some((e) => e.isIntersecting)) {
        near.disconnect();
        open(body);
      }
    }, { rootMargin: "100%" });
    near.observe(add);
  }
})();
