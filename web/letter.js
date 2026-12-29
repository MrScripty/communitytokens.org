// A letter to the community's human team (ADR 0089). The page sends nothing: a letter becomes a mail link,
// which opens the visitor's own mail program, or a copy for wherever they read their email. The reception desk
// (sysop.js) and the help in the form for makers (showcase-help.js) write theirs with it.
//
// CT.letter(root, compose) wires the parts it finds in root: the link [data-mail], the buttons
// [data-take="letter"] and [data-take="address"], the line [data-told], the line [data-guard] that tells of a key
// left out, and the address in [data-address]. root's data-to is the address, which the server writes there.
// compose gives the subject and the body as they stand, and the function that comes back reads them again.
"use strict";

(function () {
  const { setText } = window.CT;

  // Every secret of ours begins so (ADR 0005), and an invite link carries its code behind invite=. A whole one also
  // counts where it hangs on another word, and so does the code in the command for joining, which has no prefix.
  const SECRET = /\bct[kist](?:_|%5f)[\w%-]+|ct[kist](?:_|%5f)[a-z2-7]{16,}|\binvite=[^\s&]+|\b[a-z2-7]{52}\b/gi;
  const clean = (text) => text.replace(SECRET, "[key left out]");

  // Some systems open a mail link of about 2000 letters at most, and a letter outside the Latin alphabet takes
  // six of them or more. A longer message goes by the clipboard.
  const MOST = 1900;
  const PASTE = "Paste your message here.";

  const code = (text) => encodeURIComponent(text.replace(/[\ud800-\udfff]/gu, "").replace(/\r?\n/g, "\r\n"));

  async function copy(text) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch (e) {
      return false; // refused, or an address without https
    }
  }

  function letter(root, compose) {
    const part = (what) => root.querySelector("[data-" + what + "]");
    const mail = part("mail");
    const to = root.dataset.to;
    if ("registerProtocolHandler" in navigator) { // mail may be a web page here, which would take the place of this one
      mail.target = "_blank";
      mail.rel = "noopener";
    }
    const says = (words) => setText(part("told"), words);

    function now() {
      const { subject, body } = compose();
      const text = clean(body);
      const head = "mailto:" + to + "?subject=" + code(clean(subject));
      const link = head + "&body=" + code(text);
      const long = link.length > MOST;
      return { subject: clean(subject), text: text, cut: text !== body, long: long, link: long ? head + "&body=" + code(PASTE) : link };
    }

    function refresh() {
      const l = now();
      mail.href = l.link;
      part("guard").hidden = !l.cut;
      says("");
    }

    mail.addEventListener("click", async () => {
      const l = now();
      if (l.long) {
        says(await copy(l.text) ? "Your message is long, so we copied it. Paste it into the email that opens, and press Send there."
          : "Your message is too long for the link. Copy it by hand, and paste it into the email that opens.");
      } else {
        says("If your email app opened, read the message there and press Send. If it did not, press Copy the message.");
      }
    });

    root.querySelector('[data-take="letter"]').addEventListener("click", async () => {
      const l = now();
      says(await copy("To: " + to + "\nSubject: " + l.subject + "\n\n" + l.text) ? "Copied. Paste it into a new email to " + to + "."
        : "Your browser did not let us copy it. Select your message, copy it by hand, and send it to " + to + ".");
    });

    root.querySelector('[data-take="address"]').addEventListener("click", async () => {
      if (await copy(to)) {
        says("Copied: " + to);
      } else {
        window.getSelection().selectAllChildren(part("address"));
        says("Your browser did not let us copy it. The address is selected, so you can copy it by hand.");
      }
    });

    refresh();
    return refresh;
  }

  window.CT.letter = letter;
  window.CT.withoutSecrets = clean;
})();
