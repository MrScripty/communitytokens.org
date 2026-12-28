// The drawn parts of the landing page: the lime wire from the gateway on the map to the sign, the shelf
// that slides on a phone, and the ways in the Start menu that lead to this same page. app.js has the
// figures and the forms.
"use strict";

(function () {
  const { $, setText } = window.CT;
  const { rests, rest } = window.CTShowcase;
  const one = (sel) => document.querySelector(sel);

  rest(document.querySelectorAll(".night, .strung, .how, .fork, .between"));

  // ---- The wire ----

  // Three drawings make one wire: behind the computers of the map, over the counts under it, and over the
  // city to the sign. The rest of the way down the page is straight, and home.css has it.
  const win = $("network-window");
  const body = win.querySelector(".window-body");
  const net = $("net");
  const base = one(".net-base");
  const night = one(".night");
  const opening = one(".opening");
  const sign = $("games-title");
  const [inMap, overCounts, toSign] = [net, base, night].map((part) => part.querySelector(":scope > .lead"));
  const UNDER = 12; // px that the wire goes on past the foot of the window, over the shadow there
  const DROP = 20; // and from the foot of the windows to its turn towards the sign

  function put(svg, d) {
    for (const path of svg.querySelectorAll("path")) {
      path.setAttribute("d", d);
    }
  }

  function clamp(rect, x, y) {
    rect.setAttribute("x", x - rect.getAttribute("width") / 2);
    rect.setAttribute("y", y);
  }

  function draw() {
    const city = night.getBoundingClientRect();
    const s = sign.getBoundingClientRect();
    const end = Math.round(s.left + s.width / 2 - city.left);
    const top = Math.round(s.top - city.top);
    let x = end; // with the window closed the wire comes down from the head of the page
    let from = 0;
    if (!win.hidden) {
      const w = win.getBoundingClientRect();
      x = Math.round(w.left + w.width / 2 - city.left);
      from = Math.round(w.bottom - city.top) - UNDER;
    }
    if (!win.hidden && !body.hidden) {
      const m = net.getBoundingClientRect();
      const gateway = one("#net-svg .gateway"); // with its name, under which the wire begins
      const g = (gateway || net).getBoundingClientRect();
      const b = base.getBoundingClientRect();
      const middle = Math.round(g.left + g.width / 2 - m.left - net.clientLeft);
      const foot = Math.round(b.height);
      const at = Math.round(m.left + net.clientLeft + middle - b.left);
      put(inMap, "M" + middle + " " + Math.round((gateway ? g.bottom + 1 : g.top + g.height / 2) - m.top - net.clientTop) + "V" + Math.ceil(m.height));
      put(overCounts, "M" + at + " -1V" + (foot + UNDER));
      const [upper, lower] = overCounts.querySelectorAll("rect");
      clamp(upper, at, 14);
      clamp(lower, at, foot - 34);
      x = Math.round(m.left + net.clientLeft + middle - city.left);
    }
    const turn = Math.round(opening.getBoundingClientRect().bottom - city.top) + DROP;
    put(toSign, "M" + x + " " + from + (Math.abs(x - end) < 2 ? "" : "V" + Math.min(turn, top - 13) + "H" + end) + "V" + (top + 4));
    clamp(toSign.querySelector("rect"), end, top - 9);
  }

  draw();
  const sizes = new ResizeObserver(draw);
  for (const part of [win, base, opening, sign, night]) {
    sizes.observe(part);
  }
  window.addEventListener("resize", draw); // app.js lays the map out again first, and window-buttons.js says so too
  window.addEventListener("ct-map", draw);
  document.fonts.ready.then(draw);

  // ---- The shelf on a phone ----

  const shop = one(".store .shop");
  const slots = [...shop.querySelectorAll(".slot")];
  const boxes = slots.filter((s) => !s.classList.contains("room-for")).length;
  const turns = [...document.querySelectorAll("[data-slide]")];
  // first is the number of the box that is first in sight.
  const first = () => Math.max(0, slots.findIndex((s) => s.offsetLeft + s.offsetWidth > shop.scrollLeft + 24));

  function place() {
    const k = first();
    const last = shop.scrollLeft + shop.clientWidth > shop.scrollWidth - 8;
    setText($("shelf-at"), k < boxes ? k + 1 + " of " + boxes : "Yours");
    for (const b of turns) {
      b.disabled = b.dataset.slide < 0 ? shop.scrollLeft < 8 : last;
    }
  }

  for (const b of turns) {
    b.addEventListener("click", () => {
      const to = slots[Math.min(slots.length - 1, Math.max(0, first() + Number(b.dataset.slide)))];
      shop.scrollTo({ left: to.offsetLeft, behavior: rests() ? "instant" : "smooth" });
    });
  }
  shop.addEventListener("scroll", place, { passive: true });
  window.addEventListener("resize", place);
  place();

  // ---- The Start menu ----

  // A way to a part of this same page leaves the menu open, so it closes here. Written as the page's own
  // links are, it also brings back a window that was closed (window-buttons.js).
  const menu = $("menu");
  for (const a of menu.querySelectorAll('a[href^="/#"]')) {
    a.setAttribute("href", a.hash);
    a.addEventListener("click", () => menu.hidePopover());
  }
})();
