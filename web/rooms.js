// The rooms behind the windows of the computers: what stands in one is what its computer did, and the same
// computer has the same room on the landing page (home-heroes.js) and on the pages of the heroes. A room is lit
// while its computer is online and dark while it is offline (ADR 0083).
"use strict";

(function () {
  const { figure } = window.CT;

  // As in home-heroes.js, which TestHeroRooms compares: the first of these that is true. Computers that did the
  // same take its rooms in turn, in the order they joined. In the first and third room the thing stands at the right.
  const ROOMS = [
    { did: (u) => u.videos_generated > 0, rooms: [["/img/figures/room-videos-1.webp", "/img/figures/room-videos-1-dark.webp"], ["/img/figures/room-videos-2.webp", "/img/figures/room-videos-2-dark.webp"]] },
    { did: (u) => u.images_generated > 0, rooms: [["/img/figures/room-pictures-1.webp", "/img/figures/room-pictures-1-dark.webp"], ["/img/figures/room-pictures-2.webp", "/img/figures/room-pictures-2-dark.webp"], ["/img/figures/room-pictures-3.webp", "/img/figures/room-pictures-3-dark.webp"]] },
    { did: (u) => u.audio_seconds > 0, rooms: [["/img/figures/room-sounds-1.webp", "/img/figures/room-sounds-1-dark.webp"], ["/img/figures/room-sounds-2.webp", "/img/figures/room-sounds-2-dark.webp"]] },
    { did: (u) => u.requests_served >= 1000, rooms: [["/img/figures/room-books-1.webp", "/img/figures/room-books-1-dark.webp"], ["/img/figures/room-books-2.webp", "/img/figures/room-books-2-dark.webp"], ["/img/figures/room-books-3.webp", "/img/figures/room-books-3-dark.webp"]] },
    { did: () => true, rooms: [["/img/figures/room-plain-1.webp", "/img/figures/room-plain-1-dark.webp"], ["/img/figures/room-plain-2.webp", "/img/figures/room-plain-2-dark.webp"], ["/img/figures/room-plain-3.webp", "/img/figures/room-plain-3-dark.webp"], ["/img/figures/room-plain-4.webp", "/img/figures/room-plain-4-dark.webp"]] },
  ];
  const LAUREL = "/img/figures/laurel.webp"; // on the wall of a founding member

  // furnish gives each card its room, by the name of its box: {lit, dark, right}. cards are in the order in which
  // the computers joined.
  function furnish(cards) {
    const turn = ROOMS.map(() => 0);
    return new Map(cards.map((card) => {
      const what = ROOMS.findIndex((r) => r.did(card.usage || {}));
      const n = turn[what] % ROOMS[what].rooms.length;
      turn[what] += 1;
      const [lit, dark] = ROOMS[what].rooms[n];
      return [card.name, { lit: lit, dark: dark, right: n % 2 === 1 }];
    }));
  }

  function img(cls, width, height, near) {
    const i = document.createElement("img");
    i.className = cls;
    if (!near) {
      i.loading = "lazy"; // before it has an address
    }
    i.alt = "";
    i.width = width;
    i.height = height;
    return i;
  }

  // put gives a picture its address, "" for none.
  function put(i, address) {
    i.hidden = address === "";
    if (address && i.getAttribute("src") !== address) {
      i.src = address;
    }
  }

  // Room fills the element at with a room and whoever is in it. near is for one on the first screen.
  function Room(at, near) {
    const interior = img("interior", 138, 108, near);
    const laurel = img("laurel", 28, 26, near);
    const pet = img("pet", 768, 84, near);
    const beside = img("pet beside-it", 768, 84, near);
    for (const i of [interior, laurel, pet, beside]) {
      i.hidden = true;
    }
    at.classList.add("room");
    at.append(interior, laurel, pet, beside);
    // draw shows the card in its room. kind is the gateway's word for the computer, when it gave one, and caped is
    // for the hero of the day. It returns the figure.
    return function draw(card, room, kind, caped) {
      const on = card.status === "online";
      const f = figure({ name: card.name, kind: kind, hardware: card.hardware });
      put(interior, on ? room.lit : room.dark);
      put(laurel, (Array.isArray(card.badges) ? card.badges : []).some((b) => b && b.id === "genesis-member") ? LAUREL : "");
      pet.className = caped ? "caped" : "pet";
      put(pet, caped ? (on ? f.caped : f.capedAsleep) : on ? f.awake : f.asleep);
      put(beside, f.character ? f.character.strip : "");
      for (const [cls, is] of [["on", on], ["off", !on], ["to-right", room.right], ["two", f.character !== null], ["broad", f.kind === "station"]]) {
        at.classList.toggle(cls, is);
      }
      return f;
    };
  }

  window.CTRooms = { furnish: furnish, Room: Room };
})();
