"use strict";
// The one script of ours in the frame that counts visits (ADR 0087). The gateway writes it into the frame's
// document, whose policy knows it by its hash. The document has an origin of its own, and so has no
// cookies and no storage. Google's script loads once the page around has said what it is.
(function () {
  const id = document.documentElement.dataset.id;
  const layer = (window.dataLayer = window.dataLayer || []);
  function gtag() {
    layer.push(arguments); // Google's script tells its commands from other values by this shape
  }
  let told = false;

  // Google's script sends nothing for a visitor whose number it cannot write down, and here the browser
  // refuses it every cookie. So it gets a notepad in their place, which lives in this document's memory
  // and goes with it. The sandbox stays as it was: the two lines change what the script reads, and the
  // browser keeps the document's origin apart whatever they say.
  const notes = new Map();
  Object.defineProperty(window, "origin", { value: location.origin });
  Object.defineProperty(document, "cookie", {
    get: () => [...notes].map((n) => n.join("=")).join("; "),
    set: (line) => {
      const [, name, value] = /^([^=;]*)=([^;]*)/.exec(line) || [];
      if (name) {
        notes.set(name.trim(), value.trim());
      }
    },
  });

  function begin(page) {
    told = true;
    gtag("consent", "default", { ad_storage: "denied", ad_user_data: "denied", ad_personalization: "denied" });
    gtag("set", "ads_data_redaction", true);
    gtag("js", new Date());
    const about = {
      page_location: page.page, page_title: page.title, page_referrer: page.from,
      client_id: page.visit, session_id: page.visit.split(".")[1],
      allow_google_signals: false, allow_ad_personalization_signals: false,
    };
    for (const [name, word] of [["campaign_source", page.source], ["campaign_medium", page.medium], ["campaign_name", page.campaign]]) {
      if (word) {
        about[name] = word;
      }
    }
    gtag("config", id, about);
    const google = document.createElement("script");
    google.async = true;
    google.src = "https://www.googletagmanager.com/gtag/js?id=" + id;
    document.head.append(google);
  }

  window.addEventListener("message", (ev) => {
    if (ev.source !== window.parent || ev.origin !== location.origin) {
      return;
    }
    if (!told && ev.data.page) {
      begin(ev.data);
    } else if (told && ev.data.event) {
      gtag("event", ev.data.event);
    }
  });
})();
