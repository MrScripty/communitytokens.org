// The window for makers on /showcase, which showcase.js loads once somebody comes near it: the form in
// three steps, the box beside it that shows what is typed, and what became of the entries that a key
// sent. The gateway decides what it takes, and what it refuses leads back to the field it is about.
//
// The key stays in a field and in one variable. It leaves them in the Authorization header of a call
// to this gateway, and is forgotten when the page goes away.
"use strict";

(function () {
  const { $, num, call, announce, setText } = window.CT;
  const form = $("add-form");
  const yours = $("yours");
  const ENTRIES = "/api/showcase/entries";

  let key = ""; // the maker's key
  let step = 1;
  let busy = false; // a call that changes something is on its way
  let changing = null; // the version that the maker changes, or null for a new entry
  let picture = null; // the chosen picture in base64, once it was read and found good
  let reading = Promise.resolve(); // the picture that is being read

  const next = $("add-next");
  const back = $("add-back");
  const sets = [...form.querySelectorAll("fieldset")];
  const front = $("add-box").querySelector(".cover");
  const canvas = front.querySelector("canvas");

  // ---- Fields and their faults ----

  // One field for each word that the gateway's refusals start with: its step, its element, and what the
  // form calls it in a sentence.
  const FIELDS = {
    kind: { step: 1, el: $("add-game"), bad: $("add-link-bad"), called: "The kind" },
    address: { step: 1, el: $("add-link"), bad: $("add-link-bad"), called: "The link" },
    title: { step: 2, el: $("add-name"), bad: $("add-name-bad"), called: "The title" },
    name: { step: 2, el: $("add-slug"), bad: $("add-slug-bad"), called: "The name in the address" },
    line: { step: 2, el: $("add-line"), bad: $("add-line-bad"), called: "This line" },
    cover: { step: 2, el: $("add-picture"), bad: $("add-picture-bad"), called: "The picture" },
    by: { step: 2, el: $("add-by"), bad: $("add-by-bad"), called: "The name of who made it" },
    made: { step: 2, el: $("add-made"), bad: $("add-made-bad"), called: "This text" },
    key: { step: 3, el: $("add-key"), bad: $("add-key-bad"), called: "The key" },
    accept: { step: 3, el: $("add-accept"), bad: $("add-accept-bad"), called: "The tick" },
  };
  const NAME_RE = /^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$/;
  const KEY_RE = /^ctk_[!-~]+$/;
  const NEED_KEY = "Type your key. It starts with ctk_";

  const value = (field) => FIELDS[field].el.value.trim();
  const most = (field) => Number(FIELDS[field].el.dataset.most);
  // length counts a text as the gateway does: in characters, with one space for each run of them.
  const length = (text) => [...text.trim().replace(/\s+/g, " ")].length;

  // mark shows a fault under a field, or takes it away when words is "".
  function mark(el, bad, words) {
    setText(bad, words);
    bad.hidden = !words;
    if (words) {
      el.setAttribute("aria-invalid", "true");
    } else {
      el.removeAttribute("aria-invalid");
    }
  }

  const fault = (field, words) => mark(FIELDS[field].el, FIELDS[field].bad, words);

  // siteOf is the name of the site that a link opens, or "" when it names none that the public can reach.
  const siteOf = (link) => (link.match(/^https:\/\/([^\s/?#]+\.[^\s/?#.]+)(?=[/?#]|$)/i) || ["", ""])[1].toLowerCase();

  // faultOf is what is wrong with a field as it stands, or "".
  function faultOf(field) {
    const text = field === "accept" || field === "cover" || field === "kind" ? "" : value(field);
    const long = most(field) && length(text) > most(field);
    if (long) {
      return FIELDS[field].called + " must be " + num(most(field)) + " characters or fewer. This has " + num(length(text)) + ".";
    }
    const seen = /[\p{L}\p{N}\p{P}\p{S}]/u.test(text);
    switch (field) {
      case "address":
        if (/[^!-~]/.test(text)) { // a browser copies other letters, and spaces, in a form of ASCII signs
          return "Open your site and copy the link from the address bar.";
        }
        if (!/^https:\/\//i.test(text)) {
          return FIELDS.address.el.dataset.need;
        }
        return siteOf(text) ? "" : FIELDS.address.el.dataset.full;
      case "title":
        return seen ? "" : "Give it a title.";
      case "name":
        return $("add-slug-field").hidden || NAME_RE.test(text) ? "" : "Use 3 to 40 small letters, digits or hyphens, with a letter or a digit at each end.";
      case "line":
        return seen ? "" : "Say in a few words what it is.";
      case "cover":
        return picture ? "" : FIELDS.cover.bad.textContent || "Choose a picture for the front.";
      case "by":
        return seen ? "" : "Say who made it.";
      case "key":
        return KEY_RE.test(text) ? "" : NEED_KEY;
      case "accept":
        return FIELDS.accept.el.checked ? "" : "Tick this to send it.";
      default:
        return "";
    }
  }

  // check marks each fault in a step and takes the focus to the first. It reports whether the step is good.
  function check(n) {
    let first = null;
    for (const [field, f] of Object.entries(FIELDS)) {
      if (f.step === n && field !== "kind") {
        const words = faultOf(field);
        fault(field, words);
        first = first || (words ? f.el : null);
      }
    }
    if (first) {
      first.focus();
    }
    return !first;
  }

  // The key at the foot of a phone's keyboard says Next in the fields of the second step, so Enter leads to
  // the next field there. The button goes on to the next step, and so does Enter in the other two.
  form.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && !e.isComposing && step === 2 && e.target.type === "text") {
      const fields = [...sets[1].querySelectorAll("input, textarea")].filter((f) => !f.closest(".field[hidden]"));
      e.preventDefault();
      fields[fields.indexOf(e.target) + 1].focus();
    }
  });

  // needsName reports whether the gateway can make no name for the address out of the title, such as
  // "Go" or one in Russian letters.
  const needsName = () => value("title").toLowerCase().replace(/[^\p{Script=Latin}0-9]+/gu, "-").replace(/^-|-$/g, "").length < 3;

  // ---- The steps ----

  // begin brings the start of the step into sight. Whoever comes to change an entry first reads what the form
  // does with it. The reason for the change stands under the bar of the steps, so it is there in each one.
  function begin() {
    (changing && step === 1 ? $("add-lede") : form.querySelector(".steps")).scrollIntoView({ block: "start" });
  }

  function turn(n, focus) {
    step = n;
    sets.forEach((s, i) => {
      s.hidden = i + 1 !== n;
    });
    form.querySelectorAll(".meter i").forEach((m, i) => m.classList.toggle("full", i < n));
    setText($("add-step"), "Step " + n + " of 3");
    setText(next, n === 3 ? "Send it" : "Next");
    setText($("add-bad"), "");
    back.disabled = n === 1;
    form.classList.toggle("further", n > 1);
    if (focus) {
      // The step's name takes the focus, so a phone keeps its keyboard down until a field is pressed.
      begin();
      sets[n - 1].querySelector("legend").focus({ preventScroll: true });
    }
  }

  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    if (busy) {
      return;
    }
    if (step === 2) {
      busy = true;
      await reading;
      busy = false;
    }
    if (step === 2 && !changing && $("add-slug-field").hidden && value("title") && needsName()) {
      $("add-slug-field").hidden = false;
    }
    if (!check(step)) {
      return;
    }
    if (step < 3) {
      turn(step + 1, true);
    } else {
      send();
    }
  });
  back.addEventListener("click", () => {
    if (!busy) {
      turn(step - 1, true);
    }
  });

  for (const [field, f] of Object.entries(FIELDS)) {
    f.el.addEventListener("input", () => {
      if (field !== "cover") { // the picture has faults of its own, which reading it finds
        fault(field, "");
      }
    });
  }
  form.addEventListener("input", paint);
  // Somebody who types example.org/play means its https address.
  FIELDS.address.el.addEventListener("change", () => {
    const typed = value("address");
    if (/^[^\s:/]+\.[^\s:]+$/.test(typed)) {
      FIELDS.address.el.value = "https:" + "//" + typed;
      paint();
    }
  });
  FIELDS.name.el.addEventListener("change", () => {
    FIELDS.name.el.value = value("name").toLowerCase().replace(/[\s_]+/g, "-");
  });

  // ---- The box, as one types ----

  // spine is as many whole words of a title as the side of the box has room for.
  function spine(title) {
    let out = "";
    for (const w of title.split(/\s+/)) {
      if ([...(out + " " + w).trim()].length > 17) {
        break;
      }
      out = (out + " " + w).trim();
    }
    return out || [...title].slice(0, 16).join("");
  }

  // short is a site's name as its card has room for: a long one loses its beginning, as Site in entry_page.go
  // has it.
  function short(site) {
    const parts = site.split(".");
    let from = Math.max(0, parts.length - 2);
    while (from > 0 && parts.slice(from - 1).join(".").length <= 40) {
      from--;
    }
    return (from > 0 ? "..." : "") + parts.slice(from).join(".");
  }

  function paint() {
    const tag = $("add-tag");
    const title = value("title");
    const app = $("add-app").checked;
    const pool = $("add-pool").checked;
    setText(front.querySelector(".blank span"), app ? "Your app here" : "Your game here");
    setText($("add-box").querySelector(".spine b"), spine(title));
    setText(front.querySelector(".titled bdi"), title);
    front.querySelector(".blank").hidden = !!(title || picture);
    front.querySelector(".titled").hidden = !title || !!picture;
    canvas.hidden = !picture;
    $("add-box").classList.toggle("printed", !!(title || picture));
    $("add-box").classList.toggle("lit", pool);
    for (const strip of $("add-box").querySelectorAll(".lime, .halo")) {
      strip.hidden = !pool;
    }
    setText(tag.querySelector(".nm bdi"), title || (app ? "Your app" : "Your game"));
    setText(tag.querySelector(".ln bdi"), value("line") || "A few words about it.");
    setText(tag.querySelector(".btn span"), app ? "Open" : "Play");
    tag.querySelector(".btn").classList.toggle("off", !title || !!faultOf("address"));
    const site = faultOf("address") ? "" : siteOf(value("address"));
    setText(tag.querySelector(".site"), short(site));
    tag.querySelector(".site").hidden = !site;
    tag.querySelector(".costs").hidden = !$("add-paid").checked;
    for (const field of ["title", "line", "by", "made"]) {
      const n = length(value(field));
      const count = FIELDS[field].el.closest(".field").querySelector(".count");
      setText(count, n > most(field) * 0.66 ? num(n) + " of " + num(most(field)) : "");
      count.classList.toggle("over", n > most(field));
    }
  }

  // ---- The picture ----

  const MIB = 1 << 20;

  const SMALL = "This picture is smaller than the front, so a soft copy of it fills the rest. One of 720 by 960 pixels or more fills the front.";
  const HINT = $("add-picture-hint").textContent;
  const isSmall = (img) => img.naturalWidth < canvas.width || img.naturalHeight < canvas.height;

  // draw puts a picture on the front as the gateway cuts it: scaled down to fill the box and cut from the
  // middle. A smaller one keeps its size, on its own middle enlarged over the front, soft and darker
  // (coverGround in entry_cover.go).
  function draw(img) {
    const [W, H] = [canvas.width, canvas.height];
    const [w, h] = [img.naturalWidth, img.naturalHeight];
    const scale = isSmall(img) ? 1 : Math.max(W / w, H / h);
    const pen = canvas.getContext("2d");
    pen.imageSmoothingQuality = "high";
    if (isSmall(img)) {
      const [seenW, seenH] = [Math.min(w, W), Math.min(h, H)];
      const [cutW, cutH] = [Math.min(seenW, Math.max(1, seenH * W / H)), Math.min(seenH, Math.max(1, seenW * H / W))];
      const few = document.createElement("canvas");
      [few.width, few.height] = [9, 12];
      const soft = few.getContext("2d");
      soft.fillStyle = "#000080";
      soft.fillRect(0, 0, 9, 12);
      soft.imageSmoothingQuality = "high";
      soft.drawImage(img, (w - cutW) / 2, (h - cutH) / 2, cutW, cutH, 0, 0, 9, 12);
      pen.drawImage(few, 0, 0, W, H);
      pen.fillStyle = "rgb(0 0 0 / 0.45)";
      pen.fillRect(0, 0, W, H);
    }
    pen.fillStyle = "#000080"; // under the clear parts of a picture
    pen.fillRect((W - w * scale) / 2, (H - h * scale) / 2, w * scale, h * scale);
    pen.drawImage(img, (W - w * scale) / 2, (H - h * scale) / 2, w * scale, h * scale);
  }

  const dataOf = (file) => new Promise((done, fail) => {
    const r = new FileReader();
    r.onload = () => done(r.result);
    r.onerror = () => fail(r.error);
    r.readAsDataURL(file);
  });

  // read looks at a chosen file as the gateway will. It returns the picture in base64, or throws what is
  // wrong with it, for the maker. A file is judged by how it begins, since its name can say anything.
  async function read(file) {
    const { bytes, pixels } = FIELDS.cover.el.dataset;
    let head = "";
    let data = "";
    if (file.size > Number(bytes)) {
      throw new Error("The picture is over " + Number(bytes) / MIB + " MB. Save a smaller one. A JPEG is often smaller.");
    }
    try {
      head = [...new Uint8Array(await file.slice(0, 8).arrayBuffer())].map((b) => b.toString(16).padStart(2, "0")).join("");
      data = await dataOf(file);
    } catch (e) {
      throw new Error("The picture could not be read. Choose it again.", { cause: e });
    }
    const type = head === "89504e470d0a1a0a" ? "png" : head.startsWith("ffd8ff") ? "jpeg" : "";
    if (!type) {
      throw new Error("The picture must be a PNG or a JPEG.");
    }
    const code = data.slice(data.indexOf(",") + 1);
    const img = new Image();
    img.src = "data:image/" + type + ";base64," + code;
    try {
      await img.decode();
    } catch (e) {
      throw new Error("The picture is damaged. Save it again as a PNG or a JPEG.", { cause: e });
    }
    if (img.naturalWidth * img.naturalHeight > Number(pixels)) {
      throw new Error("The picture has more than " + Number(pixels) / 1e6 + " megapixels. Save a smaller one.");
    }
    return { code: code, img: img };
  }

  async function choose(file) {
    let got = null;
    let words = "";
    try {
      got = file ? await read(file) : null;
    } catch (e) {
      words = e.message;
    }
    if (FIELDS.cover.el.files[0] !== file) {
      return; // another one was chosen meanwhile
    }
    picture = got && got.code;
    if (got) {
      draw(got.img);
      announce("The picture is on the box." + (isSmall(got.img) ? " " + SMALL : ""));
    } else if (words) {
      FIELDS.cover.el.value = "";
      announce(words);
    }
    setText($("add-picture-hint"), got && isSmall(got.img) ? SMALL : HINT);
    fault("cover", words);
    paint();
  }
  FIELDS.cover.el.addEventListener("change", () => {
    reading = choose(FIELDS.cover.el.files[0]);
  });

  // ---- Sending ----

  // sentence writes a message of the gateway as a sentence.
  const sentence = (words) => words.charAt(0).toUpperCase() + words.slice(1) + (/[.!?]$/.test(words) ? "" : ".");
  // ofKey is a refusal of the key in words for its owner.
  const ofKey = (r) => (r.message === "invalid key" ? "This gateway does not know this key. Look at it again." : sentence(r.message));
  const badKey = (r) => r.status === 401 || r.status === 403;

  // refused shows why the gateway took no entry, at the field that it is about or over the buttons.
  function refused(r) {
    let field = "";
    let words = "";
    const own = r.message.match(/^(kind|address|title|name|line|cover|by|made|accept)\b/);
    if (badKey(r)) {
      [field, words] = ["key", ofKey(r)];
    } else if (own) {
      [field, words] = [own[1], FIELDS[own[1]].called + sentence(r.message).slice(own[1].length)];
    } else if (/^the (picture|entry is over)/.test(r.message)) {
      [field, words] = ["cover", sentence(r.message)];
    } else if (/^(this name is|you have an entry with|an approved entry keeps)/.test(r.message)) {
      [field, words] = ["name", sentence(r.message)];
    }
    if (!field) {
      const lost = r.data ? "" : " What you typed is still here. It may have arrived, and Sent one already? shows whether it did.";
      setText($("add-bad"), sentence(r.message) + lost);
      $("add-bad").scrollIntoView({ block: "nearest" }); // it pushed the button down, on a phone off the screen
      return;
    }
    if (field === "name") {
      $("add-slug-field").hidden = false;
    }
    if (FIELDS[field].step !== step) {
      turn(FIELDS[field].step, false);
    }
    fault(field, words);
    FIELDS[field].el.focus();
  }

  // wait marks a button while its call is on its way. A second press does nothing meanwhile.
  function wait(button, words) {
    const was = button.textContent;
    busy = true;
    button.setAttribute("aria-disabled", "true");
    setText(button, words);
    return () => {
      busy = false;
      button.removeAttribute("aria-disabled");
      setText(button, was);
    };
  }

  const ask = (method, path, body) => call(method, path, { headers: { Authorization: "Bearer " + key }, body: body });

  async function send() {
    const entry = {
      kind: $("add-app").checked ? "app" : "game", address: value("address"), title: value("title"), line: value("line"), by: value("by"),
      made: value("made"), pool: $("add-pool").checked, paid: $("add-paid").checked, accept: $("add-accept").checked, cover: picture,
    };
    if (!$("add-slug-field").hidden) {
      entry.name = value("name");
    }
    key = value("key");
    next.focus({ preventScroll: true }); // the fields rest while the entry is on its way
    sets[2].inert = true;
    form.classList.add("sending");
    setText($("add-bad"), "");
    announce("Sending.");
    const done = wait(next, "Sending");
    const r = changing ? await ask("PUT", ENTRIES + "/" + encodeURIComponent(changing.name), entry) : await ask("POST", ENTRIES, entry);
    done();
    sets[2].inert = false;
    form.classList.remove("sending");
    if (!r.ok || !r.data) {
      refused(r);
      return;
    }
    empty(); // the box beside it stays until the maker starts another
    await list(r.data);
  }

  // empty makes the form ready for a new entry.
  function empty() {
    form.reset();
    changing = null;
    picture = null;
    for (const field of Object.keys(FIELDS)) {
      fault(field, "");
    }
    $("add-slug-field").hidden = true;
    $("add-asked").hidden = true;
    setText($("add-picture-hint"), HINT);
    setText($("add-title"), "Add your game or app");
    setText($("add-lede"), LEDE);
    turn(1, false);
  }
  const LEDE = $("add-lede").textContent;

  // change opens the form with a version filled in. The gateway keeps no picture that could be sent
  // again, so the form asks for it. An entry that is gone is sent again under its name.
  function change(e, live, gone) {
    empty();
    changing = e;
    $(e.kind === "app" ? "add-app" : "add-game").checked = true;
    for (const [field, text] of [["address", e.address], ["title", e.title], ["line", e.line], ["by", e.by], ["made", e.made], ["name", e.name], ["key", key]]) {
      FIELDS[field].el.value = text;
    }
    $("add-pool").checked = e.claims_pool;
    $("add-paid").checked = e.paid;
    $("add-slug-field").hidden = live; // an approved entry keeps its name
    setText($("add-title"), gone ? "Send it again" : "Change your entry");
    setText($("add-lede"), (live ? "The box on the shelf stays as it is until we approve the change. " : "") + "The form asks for the picture again.");
    const answered = e.state === "ask" || e.state === "declined";
    setText($("add-asked").querySelector("b"), e.state === "declined" ? "Why we declined it" : "What to change");
    setText($("add-asked").querySelector("bdi"), answered ? e.reason : "");
    $("add-asked").hidden = !answered || !e.reason;
    paint();
    look(false);
  }

  // ---- What became of an entry ----

  // look shows what became of the entries, or the form again.
  function look(yes) {
    form.hidden = yes;
    yours.hidden = !yes;
    $("add").querySelector(".add-side").classList.toggle("idle", yes);
    if (yes) {
      const typed = changing || ["address", "title", "line", "by", "made"].some(value) || picture;
      $("yours-back").hidden = !typed && !!key;
      $("yours-new").hidden = !key || (!!typed && !changing);
      setText($("yours-back"), changing ? "Back to the change" : "Back to the form");
    }
    if (yes) {
      $("yours-title").scrollIntoView({ block: "start" });
    } else {
      begin();
    }
    (yes ? $("yours-title") : sets[step - 1].querySelector("legend")).focus({ preventScroll: true });
  }

  // askKey shows the field for the key in place of the list.
  function askKey(words) {
    key = "";
    $("yours-key").value = "";
    $("yours-ask").hidden = false;
    $("yours-list").replaceChildren();
    for (const id of ["yours-list", "yours-says", "yours-other", "yours-new"]) {
      $(id).hidden = true;
    }
    $("yours-back").hidden = false;
    setText($("yours-title"), "How yours is doing");
    setText($("yours-bad"), "");
    mark($("yours-key"), $("yours-key-bad"), words);
  }

  const day = (at) => {
    const d = new Date(at || "");
    return Number.isNaN(d.getTime()) ? "" : d.toLocaleDateString("en-GB", { day: "numeric", month: "long", year: "numeric" });
  };

  // SAYS is what each state means, by the class of its picture.
  const SAYS = {
    waiting: ["wait", "Waiting", () => "We have your link and will open it."],
    live: ["up", "On the shelf", (e) => "We checked it, and its box is up." + (e.claims_pool && !e.pool ? " The lime strip comes once we have seen it call community computers." : "")],
    ask: ["fix", "To change", (e) => e.reason],
    declined: ["off", "Declined", (e) => e.reason],
    removed: ["off", "Taken down", () => "It is gone, and you can send it again."],
  };

  // standing picks what a maker needs to know of one entry from all its versions, the newest first: the
  // answer to the last one sent, and the one on the shelf.
  function standing(versions) {
    const live = versions.find((e) => e.state === "live");
    const last = versions[0];
    if (last.state === "waiting" || last.state === "ask" || (last.state === "declined" && last.title)) {
      return live ? [last, live] : [last];
    }
    return live ? [live] : last.state === "removed" && last.title ? [last] : [];
  }

  // byName groups the versions by entry. One that was given another name before its approval counts under
  // the new name alone: its old one went in the moment the new one came.
  function byName(all) {
    const entries = new Map();
    for (const e of all) {
      if (e.state !== "removed" || !all.some((o) => o.name !== e.name && o.sent_at === e.decided_at)) {
        entries.set(e.name, [...(entries.get(e.name) || []), e]);
      }
    }
    return [...entries.values()].map(standing).filter((s) => s.length > 0);
  }

  function stateOf(e, change) {
    const [picture, name, says] = SAYS[e.state];
    const li = document.createElement("li");
    li.className = picture;
    const parts = ["i", "b", "bdi", "small"].map((tag) => document.createElement(tag));
    parts[1].textContent = name;
    parts[2].textContent = change && e.state === "waiting" ? "We have your change. The box on the shelf stays as it is until we approve it." : says(e);
    const [verb, at] = e.state === "waiting" ? ["Sent ", e.sent_at] : [{ live: "Since ", removed: "" }[e.state] ?? "Answered ", e.decided_at];
    parts[3].textContent = day(at) && verb + day(at);
    li.append(...parts);
    return li;
  }

  function card(shown) {
    const li = $("yours-entry").content.cloneNode(true).querySelector("li");
    const live = shown.find((e) => e.state === "live");
    const last = shown[0];
    const part = (what) => li.querySelector('[data-do="' + what + '"]');
    li.querySelector("h3 bdi").textContent = last.title;
    li.querySelector(".states").append(...shown.map((e) => stateOf(e, !!live && e !== live)));
    const gone = last.state === "removed" || (last.state === "declined" && !live);
    part("change").textContent = gone ? "Send it again" : "Change it";
    part("remove").hidden = gone;
    part("look").hidden = !live;
    if (live) {
      part("look").href = "/showcase/" + encodeURIComponent(live.name);
    }
    for (const what of ["change", "remove", "look", "yes", "keep"]) {
      part(what).append(quiet(" " + last.title));
    }
    li.querySelector(".sure p").textContent = live ? "Take it down? It leaves the shelf at once." : "Take it down? We then stop looking at it.";

    const sure = (yes) => {
      li.querySelector(".acts").hidden = yes;
      li.querySelector(".sure").hidden = !yes;
      part(yes ? "keep" : "remove").focus();
    };
    part("change").addEventListener("click", () => change(last, !!live, gone));
    part("remove").addEventListener("click", () => {
      sure(true);
      announce(li.querySelector(".sure p").textContent);
    });
    part("keep").addEventListener("click", () => sure(false));
    part("yes").addEventListener("click", async (e) => {
      if (busy || e.detail > 1) { // the second half of a double press on the button that stood here
        return;
      }
      const done = wait(part("yes"), "Taking it down");
      const r = await ask("DELETE", ENTRIES + "/" + encodeURIComponent(last.name));
      done();
      if (badKey(r)) {
        askKey(ofKey(r));
        $("yours-key").focus();
      } else if (!r.ok && r.status !== 404) { // with 404 it was gone already
        setText($("yours-bad"), sentence(r.message) + " It still stands.");
      } else {
        if (changing && changing.name === last.name) {
          empty();
        }
        await list(null, live ? "The shelf on this page shows it until you reload." : "");
      }
    });
    return li;
  }

  function quiet(words) {
    const s = document.createElement("span");
    s.className = "visually-hidden";
    s.textContent = words;
    return s;
  }

  // list reads the entries of the key and shows them. After a send, sent is the version that arrived. After
  // an entry was taken down, gone is what is left to say about it, or "".
  async function list(sent, gone) {
    const r = await ask("GET", "/api/showcase/mine");
    if (badKey(r)) {
      askKey(ofKey(r));
      if (!yours.hidden) {
        $("yours-key").focus();
      }
      return;
    }
    const all = r.ok && Array.isArray(r.data) ? r.data.filter((e) => e && e.name) : sent ? [sent] : null;
    setText($("yours-bad"), all ? "" : sentence(r.message));
    if (!all) {
      return;
    }
    const cards = byName(all).map(card);
    let says = cards.length === 0 ? "This key has sent no game and no app that stands or waits." : "";
    if (sent) {
      says = "A person opens it and tries it before its box goes on the shelf. Come back here with the same key to see the answer. The form has a button for that, Sent one already?";
    } else if (gone !== undefined) {
      says = gone;
    }
    setText($("yours-title"), sent ? "Thank you, it is here" : gone !== undefined ? "Taken down" : "How yours is doing");
    setText($("yours-says"), says);
    $("yours-says").hidden = !says;
    $("yours-ask").hidden = true;
    $("yours-other").hidden = false;
    $("yours-list").replaceChildren(...cards);
    $("yours-list").hidden = cards.length === 0;
    look(true);
  }

  $("add-sent").addEventListener("click", async () => {
    if (busy) {
      return;
    }
    if (!key) {
      askKey("");
      look(true);
      return;
    }
    const done = wait($("add-sent"), "Looking");
    await list(null);
    done();
    if (yours.hidden) { // the list did not load, or the key is no good now
      $("yours-ask").hidden = false;
      look(true);
    }
  });
  $("yours-ask").addEventListener("submit", async (e) => {
    e.preventDefault();
    const typed = $("yours-key").value.trim();
    const good = KEY_RE.test(typed);
    if (busy) {
      return;
    }
    mark($("yours-key"), $("yours-key-bad"), good ? "" : NEED_KEY);
    if (!good) {
      $("yours-key").focus();
      return;
    }
    key = typed;
    const done = wait($("yours-show"), "Looking");
    await list(null);
    done();
  });
  $("yours-key").addEventListener("input", () => mark($("yours-key"), $("yours-key-bad"), ""));
  $("yours-other").addEventListener("click", () => {
    FIELDS.key.el.value = "";
    askKey("");
    $("yours-key").focus();
  });
  $("yours-back").addEventListener("click", () => look(false));
  $("yours-new").addEventListener("click", () => {
    const same = key;
    empty();
    paint();
    FIELDS.key.el.value = same;
    look(false);
  });

  // The key goes with the page, also when the browser keeps the page for the Back button.
  window.addEventListener("pagehide", () => {
    FIELDS.key.el.value = "";
    askKey("");
  });

  paint();
  form.hidden = false;
  window.CTShowcase.rest([$("add").querySelector(".add-side")]);
})();
