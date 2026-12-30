// The opening of a premiere (ADR 0101). The page is written as it looks at the end, and stands so without this
// script. The script runs in the head, ahead of the sheets: it sets the class play before anything is painted, so the
// end never flashes up first. The sheet moves everything by that class, and the opening is over when the class goes.
"use strict";

(function () {
  const root = document.documentElement;
  const calm = window.matchMedia("(prefers-reduced-motion: reduce)");

  // paused tells whether the visitor paused all motion on the site, as frame.js remembers it.
  function paused() {
    try {
      return window.localStorage.getItem("ct.showcase.paused.v1") === "1";
    } catch (e) {
      return false; // the browser keeps nothing
    }
  }

  const playing = () => root.classList.contains("play");

  // name writes what the button in the head does now. Whoever takes no motion has no such button (premiere.css).
  function name() {
    const b = document.querySelector(".skips");
    if (b) {
      b.textContent = playing() ? "Skip" : "Again";
      b.setAttribute("aria-label", playing() ? "Skip the opening" : "Again: play the opening");
    }
  }

  function end() {
    root.classList.remove("play");
    name();
  }

  function play() {
    window.scrollTo({ top: 0, behavior: "instant" });
    root.classList.add("play");
    name();
  }

  root.classList.add("js");
  root.classList.toggle("still", paused());
  root.classList.toggle("play", !calm.matches && !paused());

  // These listen from the first moment, also for a button that is still on its way.
  document.addEventListener("click", (e) => {
    if (e.target.closest(".skips")) {
      if (playing()) {
        end();
      } else {
        play();
      }
    } else if (playing() && e.target.closest(".skip")) {
      end();
    }
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && playing()) {
      end();
    }
  });
  document.addEventListener("focusin", (e) => {
    if (playing() && e.target instanceof Element && e.target.closest(".bill")) {
      end();
    }
  });
  calm.addEventListener("change", end);

  // The neon sign flickers once in the time of the whole opening, so its end is the end. A tab that opens in the
  // background plays when somebody first looks at it, as its clock starts then.
  document.addEventListener("animationend", (e) => {
    if (e.animationName === "tube" && playing()) {
      end();
    }
  });

  document.addEventListener("DOMContentLoaded", () => {
    name();
    document.querySelector(".task .parts a").setAttribute("aria-current", "true"); // the page has this one part
    // frame.js has turned the pause on or off by the time this one hears of the press.
    for (const b of document.querySelectorAll(".calm")) {
      b.addEventListener("click", () => {
        if (root.classList.contains("still")) {
          end();
        }
      });
    }
    window.CTFrame.rest([document.querySelector(".marquee")]);

    const copy = document.querySelector("[data-link]");
    copy.addEventListener("click", async () => {
      let said = "Link copied";
      try {
        await navigator.clipboard.writeText(copy.dataset.link);
      } catch (e) {
        said = "Copy it from the address bar"; // the browser keeps its clipboard to itself
      }
      copy.textContent = said;
      window.CT.announce(said + ".");
      window.setTimeout(() => {
        copy.textContent = "Copy the link";
      }, 4000);
    });
  });
})();
