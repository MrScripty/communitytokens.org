// The reception desk at /sysop: the topic of a message gives its subject and a hint on what helps us answer.
// /sysop#feedback, or another topic's name, opens the page with that topic chosen.
"use strict";

(function () {
  const { $, setText } = window.CT;
  const BEFORE = new Map([["fault", "feedback"]]); // the names that older links give a topic
  const form = $("letter");
  const text = $("letter-text");
  const topic = () => form.querySelector('[name="topic"]:checked');

  const refresh = window.CT.letter(form, () => ({
    subject: "Message to the Sysop: " + topic().closest("label").querySelector("span").textContent,
    body: text.value.trim(),
  }));

  function show() {
    setText($("letter-hint"), topic().dataset.hint);
    refresh();
  }

  function choose() {
    const name = window.location.hash.slice(1);
    const asked = $("topic-" + (BEFORE.get(name) || name));
    if (asked) {
      asked.checked = true;
    }
    show();
  }

  form.addEventListener("submit", (e) => e.preventDefault());
  form.addEventListener("change", show);
  text.addEventListener("input", refresh);
  window.addEventListener("hashchange", choose);
  window.addEventListener("pageshow", show); // a page that comes back may bring its words along
  choose();
})();
