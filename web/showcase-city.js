// The opening of /showcase: lights that go out and on in the city, and the house, which replays who was
// thinking on which kind of computer on the day that its window names. The moments are in the page,
// written from entries.json: each room with a name has its turn and the seat of its computer.
"use strict";

(function () {
  const { rests } = window.CTShowcase;
  const HOLD = 7000; // each moment stays long enough to be read
  const one = (sel) => document.querySelector(sel);

  // ---- The lights ----

  const ctx = one(".lights").getContext("2d");
  const lights = window.CTCityLights;
  const out = new Set();

  function flick() {
    const i = Math.floor(Math.random() * lights.length);
    if (out.delete(i)) {
      ctx.clearRect(...lights[i]);
    } else {
      out.add(i);
      ctx.fillStyle = "#17173f";
      ctx.fillRect(...lights[i]);
    }
  }

  window.setInterval(() => {
    if (!rests() && window.scrollY < window.innerHeight) {
      flick();
      flick();
    }
  }, 420);

  // ---- The house and its wire ----

  const house = document.getElementById("house");
  const body = house.querySelector(".window-body");
  const frame = house.querySelector(".rooms");
  const rooms = [...house.querySelectorAll(".room[data-who]")].sort((a, b) => a.dataset.turn - b.dataset.turn);
  const seats = [...house.querySelectorAll("[data-seat]")].filter((s) => s.tagName === "LI");
  const now = document.getElementById("now");
  const sign = document.getElementById("sign");
  const inside = house.querySelector(".wire"); // from the computer to the room and out under the window
  const outside = one(".to-sign"); // over the city and into the sign of the shop
  const CLEAR = 24; // the least that the outer wire keeps from the sign on its way down
  let at = 0;
  let soon = 0;

  const seatOf = (room) => seats.find((s) => s.dataset.seat === room.dataset.seat);

  function line(svg, trunk, branch) {
    const put = (cls, d) => {
      const path = svg.querySelector(cls);
      if (path) {
        path.setAttribute("d", d);
      }
    };
    put(".edge", trunk + branch);
    put(".trunk", trunk);
    put(".branch", branch);
    put(".spark", trunk);
  }

  // toSign draws the outer wire from the foot of the window, x of the screen, to the edge of the sign.
  function toSign(x) {
    const o = outside.getBoundingClientRect();
    const s = sign.getBoundingClientRect();
    const end = Math.round(s.right - o.left);
    const down = Math.max(Math.round(x - o.left), end + CLEAR);
    line(outside, "M" + down + " " + Math.round(house.getBoundingClientRect().bottom - o.top) + "V" + Math.round(s.top + s.height / 2 - o.top) + "H" + end, "");
  }

  function draw() {
    // On a low screen the sign is still under the taskbar, and the wire waits until one scrolls to it.
    const covered = sign.getBoundingClientRect().top > window.innerHeight - one(".task").offsetHeight - 8;
    outside.classList.toggle("below", house.hidden || covered);
    if (house.hidden || house.classList.contains("is-max")) {
      return;
    }
    const h = house.getBoundingClientRect();
    if (body.hidden) { // rolled up to its title bar
      toSign(h.left + h.width / 2);
      return;
    }
    const left = h.left + house.clientLeft;
    const top = h.top + house.clientTop;
    const seat = seatOf(rooms[at]);
    const pc = seat.querySelector(".pc").getBoundingClientRect();
    const r = rooms[at].getBoundingClientRect();
    const f = frame.getBoundingClientRect();
    const x = Math.round(pc.left - left + pc.width / 2);
    // The wire starts under the computer, or under its words where those stand below it.
    const stacked = getComputedStyle(seat).flexDirection === "column";
    const under = Math.round((stacked ? seat.getBoundingClientRect().bottom - 7 : pc.bottom + 1) - top);
    if (r.width > f.width * 0.8) { // one room shows
      line(inside, "M" + x + " " + under + "V" + (Math.round(r.top - top) + 4), "");
      return;
    }
    const middle = Math.round(f.left - left + f.width / 2);
    const exit = house.clientWidth - 8; // along the window's edge, clear of the words
    const door = r.left < f.left + 9 ? r.right - 3 : r.left + 3;
    line(inside, "M" + x + " " + under + "V" + Math.round(f.top - top + 5) + "H" + middle + "V" + Math.round(f.bottom - top - 1) + "H" + exit + "V" + Math.round(h.bottom - top),
      "M" + middle + " " + Math.round(r.top - top + r.height / 2) + "H" + Math.round(door - left));
    toSign(left + exit);
  }

  function moment() {
    const room = rooms[at];
    const seat = seatOf(room);
    for (const s of seats) {
      s.toggleAttribute("data-on", s === seat);
    }
    for (const r of rooms) {
      r.toggleAttribute("data-on", r === room);
      r.removeAttribute("data-got");
    }
    window.CT.setText(now, room.dataset.line);
    draw();
    const got = () => {
      room.dataset.got = room.dataset.brings;
    };
    window.clearTimeout(soon);
    if (rests()) {
      got();
      return;
    }
    soon = window.setTimeout(got, 2600);
    for (const wire of [inside, outside]) { // a spark runs along the wire
      wire.classList.remove("runs");
      wire.getBoundingClientRect();
      wire.classList.add("runs");
    }
  }

  moment();
  window.setInterval(() => {
    if (!rests() && !house.closest(".away")) {
      at = (at + 1) % rooms.length;
      moment();
    }
  }, HOLD);
  window.addEventListener("resize", draw); // window-buttons.js says so with one too, whenever the window changes
  window.addEventListener("scroll", draw, { passive: true });
  window.addEventListener("load", draw);
  document.fonts.ready.then(draw);
})();
