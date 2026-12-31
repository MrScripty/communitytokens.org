// The page of one entry works without a script. This one adds Play here, for the game of ours that may
// play in the page (ADR 0066): it opens a window and loads the game there. Closing or rolling up that
// window ends the game, and bringing it back starts it again.
"use strict";

(function () {
  const button = document.querySelector("[data-play-here]");
  const arcade = window.CT.$("arcade");
  if (!button || !arcade) {
    return;
  }
  const screen = arcade.querySelector(".screen");
  const address = button.closest(".acts").querySelector("a").href;

  // window-buttons.js says so with a resize whenever a window changes its state.
  function fit() {
    if (arcade.hidden || screen.hidden) {
      screen.replaceChildren();
    } else if (!screen.firstChild) {
      screen.append(window.CT.liveFrame(address));
    }
  }

  window.addEventListener("resize", fit);
  button.addEventListener("click", () => {
    arcade.dispatchEvent(new CustomEvent("ct-window", { detail: "open" }));
    fit();
    arcade.scrollIntoView({ block: "center" });
    screen.firstChild.focus({ preventScroll: true });
  });
})();
