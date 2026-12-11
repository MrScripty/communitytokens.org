"""Draws the explainer's diagram as docs/demo/explainer-diagram.png, the same flow as the Mermaid
chart in docs/demo/explainer.md, for the one-page DOCX.

The figure is drawn at its print size (7.2 x 2.49 inches at 300 dpi) so the labels print at 7 to 8.5
points. DejaVu Sans ships with matplotlib, and the PNG carries no timestamp or version, so the same
matplotlib draws the same bytes. The committed PNG was drawn with matplotlib 3.10.3 on Python
3.13.3; another matplotlib version can differ in its bytes:

    python3 docs/demo/diagram.py
"""

from pathlib import Path

import matplotlib

matplotlib.use("Agg")
import matplotlib.pyplot as plt  # noqa: E402
from matplotlib.patches import FancyArrowPatch, FancyBboxPatch  # noqa: E402

OUT = Path(__file__).with_name("explainer-diagram.png")

# The Foundation's palette: ink, surface, muted and the Foundation red, used for the call's path.
INK = "#1c1814"
SURFACE = "#efe8dc"
MUTED = "#6b6158"
ACCENT = "#9a1c1d"

plt.rcParams.update({"font.family": "DejaVu Sans", "svg.hashsalt": "communitytokens"})

W, H = 11.0, 3.8  # data units; 7.2 x 2.49 inches
fig = plt.figure(figsize=(7.2, 2.49), dpi=300)
ax = fig.add_axes((0, 0, 1, 1))
ax.set_xlim(0, W)
ax.set_ylim(0, H)
ax.axis("off")


def box(cx, cy, w, h, title, lines):
    ax.add_patch(FancyBboxPatch((cx - w / 2, cy - h / 2), w, h, boxstyle="round,pad=0,rounding_size=0.14",
                                linewidth=0.9, edgecolor=INK, facecolor=SURFACE))
    text = [title] + lines
    step = 0.25
    top = cy + step * (len(text) - 1) / 2
    for i, line in enumerate(text):
        ax.text(cx, top - i * step, line, ha="center", va="center", color=INK,
                fontsize=8.5 if i == 0 else 7.2, fontweight="bold" if i == 0 else "normal")


def arrow(x1, y1, x2, y2, color=INK, dashed=False):
    ax.add_patch(FancyArrowPatch((x1, y1), (x2, y2), arrowstyle="-|>", mutation_scale=9, linewidth=1.0,
                                 color=color, linestyle=(0, (3, 2)) if dashed else "solid", shrinkA=0, shrinkB=0))


def label(x, y, lines, ha="center", color=INK):
    ax.text(x, y, "\n".join(lines), ha=ha, va="center", color=color, fontsize=7.0, linespacing=1.15)


# The producer's computer: a dashed boundary around the agent and the engine.
ax.add_patch(FancyBboxPatch((7.75, 0.08), 3.17, 3.64, boxstyle="round,pad=0,rounding_size=0.18",
                            linewidth=0.9, edgecolor=MUTED, facecolor="none", linestyle=(0, (4, 3))))
ax.text(9.335, 3.5, "Producer's computer: opens no port", ha="center", va="center", color=MUTED,
        fontsize=7.0, style="italic")

box(0.98, 2.55, 1.9, 1.15, "Consumer", ["phone, laptop", "or code,", "with a key"])
box(4.5, 2.55, 3.0, 1.45, "Gateway", ["one server in Canada,", "answers every box's name,",
                                    "checks the key and limits,", "relays the call"])
box(9.335, 2.55, 2.6, 0.85, "ct-agent", ["holds the box token,", "relays to the engine"])
box(9.335, 0.6, 2.6, 0.85, "Local engine", ["Ollama, LM Studio, vLLM,", "or llama.cpp's llama-server"])
box(4.5, 0.6, 3.0, 0.85, "Ledger", ["one row per answered call,", "no prompt or answer text"])
box(0.98, 0.6, 1.9, 0.85, "Dashboard", ["cards, ledger,", "live console"])

# Consumer to gateway, and the call's path down the agent's own connection, in red.
arrow(1.93, 2.55, 3.0, 2.55, color=ACCENT)
label(2.465, 2.8, ["HTTPS"])
label(2.465, 2.3, ["OpenAI API"])

arrow(8.035, 2.75, 6.0, 2.75)
label(6.88, 3.12, ["outbound WebSocket", "on HTTPS 443"])
arrow(6.0, 2.35, 8.035, 2.35, color=ACCENT, dashed=True)
label(6.88, 1.98, ["each call goes down", "that connection"], color=ACCENT)

arrow(9.335, 2.125, 9.335, 1.025, color=ACCENT)
label(9.45, 1.58, ["127.0.0.1 only"], ha="left")

arrow(4.5, 1.825, 4.5, 1.025)
label(4.62, 1.43, ["token counts"], ha="left")

arrow(3.0, 0.6, 1.93, 0.6)
label(2.465, 0.82, ["public"])

fig.savefig(OUT, dpi=300, facecolor="white", metadata={"Software": None})
print(f"wrote {OUT}")
