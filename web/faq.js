// The booth of questions (ADR 0095): one book of answers lies open at a time, the sign of its stand is held down, and a word
// is looked up in all of them. Without this script every book lies open and the signs are links to them.
"use strict";

(function () {
  const { $, setText, announce, plural } = window.CT;
  for (const el of document.querySelectorAll("[data-site-host]")) { // a key works on the gateway that made it
    el.textContent = window.location.host.replace(/^www\./, "");
  }
  const books = [...document.querySelectorAll(".book")];
  const questions = [...document.querySelectorAll(".q[id]")];
  const doors = [...document.querySelectorAll('.stands a, .task .parts a[href^="#"]')];
  const findable = "onbeforematch" in document.body; // the browser's own search opens what is hidden until found
  let open = null;

  // mark holds down the signs that lead to the open book, there and in the taskbar.
  function mark() {
    for (const a of doors) {
      a.setAttribute("aria-current", String(a.hash === "#" + open.dataset.book));
    }
  }

  function show(book) {
    if (book === open) {
      return;
    }
    open = book;
    for (const b of books) {
      if (b === book) {
        b.removeAttribute("hidden");
      } else {
        b.setAttribute("hidden", findable ? "until-found" : "");
      }
    }
    mark();
  }

  // turnTo opens the book that holds the element of this id, and the longer answer when it is a question.
  function turnTo(id) {
    const el = id ? $(id) : null;
    const book = el && el.closest(".book");
    if (!book) {
      return null;
    }
    show(book);
    if (el.matches(".q")) {
      el.querySelector("details").open = true;
    }
    return el;
  }

  for (const b of books) {
    b.addEventListener("beforematch", () => show(b));
  }

  // The book is open before the browser goes to the place that a link names, and a keyboard or a screen reader
  // goes on from the question.
  for (const q of questions) {
    q.querySelector("h3").tabIndex = -1;
  }
  document.addEventListener("click", (e) => {
    const a = e.target.closest('a[href^="#"]:not(.hash)');
    if (!a || e.metaKey || e.ctrlKey || e.shiftKey) {
      return;
    }
    const el = turnTo(a.hash.slice(1));
    if (el && el.matches(".q")) {
      window.setTimeout(() => el.querySelector("h3").focus({ preventScroll: true }));
    }
  }, true);
  window.addEventListener("hashchange", () => {
    const el = turnTo(window.location.hash.slice(1));
    if (el) {
      el.scrollIntoView();
    } else if (!window.location.hash) { // back at the address without a question
      show(books[0]);
    }
  });

  show(books[0]);
  const first = turnTo(window.location.hash.slice(1));
  if (first) {
    first.scrollIntoView({ behavior: "instant" });
  }
  window.CTFrame.follow(mark); // the frame marks the part in front, and here that is the open book
  window.CTFrame.rest(document.querySelectorAll(".pic, .stands"));

  // ---- The link of a question ----

  for (const a of document.querySelectorAll(".hash")) {
    const words = a.firstChild;
    a.addEventListener("click", async (e) => {
      if (e.metaKey || e.ctrlKey || e.shiftKey) {
        return;
      }
      e.preventDefault();
      window.history.replaceState(null, "", a.hash);
      let said = "Link copied";
      try {
        await window.navigator.clipboard.writeText(window.location.origin + window.location.pathname + a.hash); // without what came along after a "?"
      } catch (err) {
        said = "See the address bar"; // it stands there, and can be copied by hand
      }
      announce(said);
      words.data = said;
      window.setTimeout(() => { words.data = "Copy link"; }, 2500);
    });
  }

  // ---- Find a question ----

  const form = $("find");
  const word = $("find-word");
  const rows = $("find-rows");
  const plain = (s) => " " + s.normalize("NFD").replace(/[\u0300-\u036f]/g, "").toLowerCase().replace(/['\u2019]/g, "").replace(/[^a-z0-9]+/g, " ").trim();
  const small = new Set("a an and are at be can do does for from has have how i if in is it many me much my of on or so the there this to we what when where which who why will with you your".split(" "));
  const texts = questions.map((q) => {
    const name = q.querySelector("h3").textContent;
    return { id: q.id, name: name, asked: plain(name + " " + q.dataset.words), all: plain(name + " " + q.dataset.words + " " + q.textContent) };
  });

  // wordsOf are the words that count, without the s of a plural. A search of small words alone takes them all.
  function wordsOf(text) {
    const words = plain(text).trim().split(" ").filter(Boolean);
    const main = words.filter((w) => !small.has(w));
    return (main.length > 0 ? main : words).map((w) => (w.length > 3 ? w.replace(/s$/, "") : w));
  }

  function find() {
    const words = wordsOf(word.value);
    const has = (s) => words.every((w) => s.includes(" " + w));
    let found = [];
    if (words.length > 0) {
      const about = texts.filter((t) => has(t.asked)); // what the question is about comes first
      found = about.concat(texts.filter((t) => !about.includes(t) && has(t.all)));
      if (found.length === 0) { // each word alone, and a word that few questions share counts more
        const marks = new Map(texts.map((t) => [t, 0]));
        for (const w of words) {
          const those = texts.filter((t) => t.asked.includes(" " + w));
          for (const t of those) {
            marks.set(t, marks.get(t) + 1 / those.length);
          }
        }
        found = texts.filter((t) => marks.get(t) > 0).sort((a, b) => marks.get(b) - marks.get(a));
      }
    }
    rows.replaceChildren(...found.map((t) => {
      const li = document.createElement("li");
      const a = document.createElement("a");
      a.href = "#" + t.id;
      a.textContent = t.name;
      li.append(a);
      return li;
    }));
    rows.hidden = found.length === 0;
    rows.scrollTop = 0;
    setText($("find-count"), words.length === 0 ? "" : found.length > 0 ? plural(found.length, "answer", "answers") + " found." : "We found none with that word. Try another.");
  }

  word.addEventListener("input", find);
  form.addEventListener("submit", (e) => {
    e.preventDefault();
    find();
    const a = rows.querySelector("a");
    if (a) {
      a.focus();
    }
  });
  rows.addEventListener("click", () => { // the answer opens, and the list makes way for it
    word.value = "";
    find();
  });
  form.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && !rows.hidden) {
      word.value = "";
      find();
      word.focus();
    }
  });
})();
