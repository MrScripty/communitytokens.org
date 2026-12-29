// The questions beside the paper: they stand open where they have a column of their own, and the one that
// somebody reads is marked. Everything on the page is there without a script.
"use strict";

(function () {
  const jump = document.querySelector(".jump");
  const wide = window.matchMedia("(min-width: 961px)");
  const fold = () => {
    jump.open = wide.matches;
  };
  fold();
  wide.addEventListener("change", fold);

  // A link to a part that lies folded opens what holds it. The rules open whole for whoever comes to read them.
  const reveal = () => {
    const to = location.hash.length > 1 ? document.getElementById(location.hash.slice(1)) : null;
    if (!to) {
      return;
    }
    const folded = to.closest(".more") || (to.id === "community-rules" && to.querySelector(".more"));
    if (folded && !folded.open) {
      folded.open = true;
      to.scrollIntoView({ block: "start", behavior: "instant" });
    }
  };
  reveal();
  window.addEventListener("hashchange", reveal);

  const links = [...jump.querySelectorAll(".row")];
  const parts = links.map((a) => document.getElementById(a.hash.slice(1)));
  // The question that somebody pressed stays marked until they scroll on themselves: two short answers fit on one
  // screen, and the last ones cannot reach its top.
  let pressed = null;
  jump.addEventListener("click", (e) => {
    const a = e.target.closest(".row");
    pressed = a ? parts[links.indexOf(a)] : null;
    window.CTFrame.mark();
  });
  for (const kind of ["wheel", "touchmove", "keydown", "pointerdown"]) {
    window.addEventListener(kind, () => {
      pressed = null;
    }, { passive: true, capture: true });
  }
  window.CTFrame.follow(() => {
    const now = pressed || window.CTFrame.front(parts) || parts[parts.length - 1];
    links.forEach((a, i) => {
      if (parts[i] === now) {
        a.setAttribute("aria-current", "true");
      } else {
        a.removeAttribute("aria-current");
      }
    });
  });
})();

// The gateway names the script that counts visits in its pages only while it counts (ADR 0087).
CT.show("visits-now", document.querySelector('script[src="/_/visits.js"]') !== null);
