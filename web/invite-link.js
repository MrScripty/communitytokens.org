// An owner's invite is a link, /?ref=<box>#invite=<code> (ADR 0086). This script stands first on the landing
// page. It takes the code out of the address before another script can read it there, leaves the way to the
// share door in its place, and hands the code to app.js once.
"use strict";

(function () {
  let code = null; // what the link held, until app.js takes it
  let brought = false; // whether a link with an invite led here

  function read() {
    const m = /^#invite(?:=|%3d)(.*)$/i.exec(location.hash);
    if (!m) {
      return false;
    }
    brought = true;
    history.replaceState(null, "", location.pathname + location.search + "#share-your-computer");
    try {
      code = decodeURIComponent(m[1]).trim().toLowerCase();
    } catch (e) {
      code = "";
    }
    return true;
  }

  read();
  // A link opened in a tab that has the page already changes the address alone. The event holds that address
  // too, so the scripts after this one get another, once the code is out.
  window.addEventListener("hashchange", (ev) => {
    if (read()) {
      ev.stopImmediatePropagation();
      window.dispatchEvent(new Event("hashchange"));
    }
  });

  window.CTInvite = {
    brought: () => brought, // for the count of visits, which hears yes or no and never the code
    take() {
      const c = code;
      code = null;
      return c;
    },
  };
})();
