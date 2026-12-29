// Help beside the form for makers on /showcase (ADR 0089): a message to the community team, which the maker reads and
// changes before it leaves. It is written from what the form shows, by a short list: the kind of work, its link and
// the step. No other field is read, and letter.js leaves out what looks like a key wherever it was typed.
"use strict";

(function () {
  const { $, setText } = window.CT;
  const form = $("add-form");
  const box = $("help-letter");
  const text = $("help-text");
  let written = ""; // the message as it was written last, to tell whether the maker changed it

  // kind is what the maker chose, in the words on the button or in the list that they chose from.
  function kind() {
    const el = form.querySelector('input[name="kind"]:checked, select[name="kind"], input[name="category"]:checked, select[name="category"]');
    const from = el && (el.selectedOptions ? el.selectedOptions[0] : el.closest("label") || (el.labels && el.labels[0]));
    return from ? from.textContent.trim() : "";
  }

  // link is the address of the work, when it is one. One with somebody's login or a key in it stays out.
  function link() {
    const typed = $("add-link").value.trim();
    const whole = /^[^\s:/]+\.[^\s:]+$/.test(typed) ? "https:" + "//" + typed : typed;
    return /^https?:\/\/[^\s/?#@]+\.[^\s/?#@]+([/?#]\S*)?$/i.test(whole) && window.CT.withoutSecrets(whole) === whole ? whole : "";
  }

  function step() {
    const at = form.hidden ? null : form.querySelector("fieldset[data-step]:not([hidden]) legend");
    return (at || $("yours-title")).textContent.trim().replace(": ", ", ");
  }

  function write() {
    const lines = [["What it is", kind()], ["Its link", link()], ["Where I am in the form", step()]].filter((l) => l[1]).map((l) => l.join(": "));
    return "Hello, I need help showcasing my creation.\n\n" + lines.join("\n") + "\n\nMy question: ";
  }

  const refresh = window.CT.letter(box, () => ({ subject: "Help with showcasing my creation", body: text.value.trim() }));

  $("help-open").addEventListener("click", (e) => {
    e.preventDefault();
    if (!text.value.trim() || text.value === written) {
      written = write();
      text.value = written;
    }
    refresh();
    box.showModal();
  });
  $("help-open").removeAttribute("target");
  $("help-open").setAttribute("role", "button");
  $("help-open").setAttribute("aria-haspopup", "dialog");
  $("help-open").addEventListener("keydown", (e) => {
    if (e.key === " ") {
      e.preventDefault();
      e.currentTarget.click();
    }
  });
  text.addEventListener("input", refresh);
  $("help-close").addEventListener("click", () => box.close());
  box.addEventListener("click", (e) => { // a press beside the window
    if (e.target === box) {
      box.close();
    }
  });
  window.addEventListener("pagehide", () => {
    text.value = "";
    written = "";
    setText(box.querySelector("[data-says]"), "");
  });
})();
