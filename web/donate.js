// The donation page: ask the gateway for its settings. common.js shows the Stripe button and the
// footer line when a payment link is set, and the email line when it is not.
"use strict";

CT.siteInfo();

// The picture of the hall comes when it is less than a screen away.
(function () {
  const frame = document.querySelector(".framed");
  const near = new IntersectionObserver((list) => {
    if (list.some((e) => e.isIntersecting)) {
      frame.classList.add("near");
      near.disconnect();
    }
  }, { rootMargin: "80%" });
  near.observe(frame);
})();

// Money and compute stand side by side on a wide screen, so the frame's rule for the taskbar, the last part
// that has begun, cannot tell them apart. The one that fills the screen is marked, or the one that the
// address names.
(function () {
  const money = document.getElementById("support-give");
  const compute = document.getElementById("give-compute");
  const links = [...document.querySelectorAll('.task .parts a[href^="#"]')];

  function chosen() {
    const full = [money, compute].find((w) => w.classList.contains("is-max"));
    if (full) {
      return full;
    }
    const level = Math.abs(money.getBoundingClientRect().top - compute.getBoundingClientRect().top) < 2;
    const first = links.some((a) => a.hash === "#support-give" && a.getAttribute("aria-current") === "true");
    return level && first && window.location.hash === "#give-compute" ? compute : null;
  }

  window.CTFrame.follow(() => {
    const now = chosen();
    if (now) {
      links.forEach((a) => a.setAttribute("aria-current", String(a.hash === "#" + now.id)));
    }
  });
  window.addEventListener("hashchange", window.CTFrame.mark);
})();
