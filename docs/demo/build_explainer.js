// Builds docs/demo/explainer.docx, the one-page explainer, from docs/demo/explainer.md in the
// Foundation's one-pager style (the December 2026 one-pagers: Georgia and Arial standing in for the
// site's Instrument Serif and Instrument Sans, ink, muted and sigil-red tokens, US Letter).
//
// The Mermaid chart in the markdown becomes docs/demo/explainer-diagram.png, drawn by
// docs/demo/diagram.py at print size. The markdown is read as written: "# " is the title, the first
// paragraph the lede, "## " a section, "- " a bullet, "|" rows a table; **bold** and `code` inline.
//
// Built with docx 9.16.2 (npm), the version docs/demo/package.json pins, on Node 22. Install it
// outside the repo and run from the repo root with it on NODE_PATH:
//   python3 docs/demo/diagram.py
//   npm install --prefix "$TMPDIR/ct-docx" docx@9.16.2
//   NODE_PATH="$TMPDIR/ct-docx/node_modules" node docs/demo/build_explainer.js
// Check the page count with LibreOffice:
//   soffice --headless --convert-to pdf --outdir /tmp docs/demo/explainer.docx

const fs = require("fs");
const path = require("path");
const {
  Document, Packer, Paragraph, TextRun, ExternalHyperlink, ImageRun, Table, TableRow, TableCell,
  WidthType, BorderStyle, AlignmentType, LevelFormat, VerticalAlign, TableLayoutType, ShadingType, Footer,
} = require("docx");

const HERE = __dirname;
const REPO = path.resolve(HERE, "../..");
const SRC = path.join(HERE, "explainer.md");
const OUT = path.join(HERE, "explainer.docx");

const INK = "1C1814", INK_SOFT = "4A433B", MUTED = "6B6158", ACCENT = "9A1C1D", RULE = "E2D9C8", SURFACE = "EFE8DC";
const SERIF = "Georgia", SANS = "Arial", MONO = "Courier New";
const BODY = 17; // half-points: 8.5 pt, as in the Foundation's one-pagers
const MARGIN = 760;
const CONTENT_W = 12240 - 2 * MARGIN;
const LICENCE = "https://creativecommons.org/licenses/by-nc-nd/4.0/";

// inline turns **bold** and `code` into runs.
function inline(text, size = BODY, color = INK) {
  const out = [];
  const re = /(\*\*[^*]+\*\*|`[^`]+`)/g;
  let last = 0;
  for (const m of text.matchAll(re)) {
    if (m.index > last) out.push(new TextRun({ text: text.slice(last, m.index), font: SANS, size, color }));
    const t = m[0];
    if (t.startsWith("**")) out.push(new TextRun({ text: t.slice(2, -2), font: SANS, size, color, bold: true }));
    else out.push(new TextRun({ text: t.slice(1, -1), font: MONO, size: size - 1, color }));
    last = m.index + t.length;
  }
  if (last < text.length) out.push(new TextRun({ text: text.slice(last), font: SANS, size, color }));
  return out;
}

const para = (text, opts = {}) => new Paragraph({
  children: inline(text, opts.size, opts.color),
  spacing: { before: opts.before ?? 0, after: opts.after ?? 60, line: opts.line ?? 245 },
});

const bullet = (text) => new Paragraph({
  children: inline(text),
  numbering: { reference: "dots", level: 0 },
  spacing: { before: 0, after: 30, line: 240 },
});

const heading = (text) => new Paragraph({
  children: [new TextRun({ text, font: SERIF, size: 22, color: INK })],
  spacing: { before: 100, after: 45 },
  border: { bottom: { style: BorderStyle.SINGLE, size: 4, color: RULE, space: 2 } },
  keepNext: true,
});

const none = { style: BorderStyle.NONE, size: 0, color: "FFFFFF" };
const noBorders = { top: none, bottom: none, left: none, right: none };
const hair = { style: BorderStyle.SINGLE, size: 4, color: RULE };

function table(rows) {
  const widths = [1900, CONTENT_W - 1900];
  return new Table({
    width: { size: CONTENT_W, type: WidthType.DXA },
    columnWidths: widths,
    layout: TableLayoutType.FIXED,
    borders: { top: hair, bottom: hair, left: none, right: none, insideHorizontal: hair, insideVertical: none },
    rows: rows.map((cells, r) => new TableRow({
      children: cells.map((c, i) => new TableCell({
        width: { size: widths[i], type: WidthType.DXA },
        margins: { top: 30, bottom: 30, left: 80, right: 80 },
        shading: r === 0 ? { type: ShadingType.CLEAR, color: "auto", fill: SURFACE } : undefined,
        children: [new Paragraph({
          children: r === 0 ? [new TextRun({ text: c, font: SANS, size: BODY, color: INK, bold: true })] : inline(c),
          spacing: { after: 0, line: 240 },
        })],
      })),
    })),
  });
}

function image(file, width, height, name) {
  return new ImageRun({ type: "png", data: fs.readFileSync(file), transformation: { width, height },
    altText: { name, title: name, description: name } });
}

// ---- Read the markdown ----

const lines = fs.readFileSync(SRC, "utf8").split("\n");
const body = [];
let title = "";
let lede = "";
let buf = [];
let rows = [];
const flush = () => {
  if (buf.length) {
    const text = buf.join(" ");
    if (!lede) lede = text;
    else body.push(para(text));
    buf = [];
  }
  if (rows.length) {
    body.push(table(rows));
    rows = [];
  }
};
for (let i = 0; i < lines.length; i++) {
  const l = lines[i];
  if (l.startsWith("```mermaid")) {
    flush();
    while (i < lines.length && lines[i].trim() !== "```") i++;
    body.push("DIAGRAM");
  } else if (l.startsWith("# ")) {
    flush();
    title = l.slice(2).trim();
  } else if (l.startsWith("## ")) {
    flush();
    body.push(heading(l.slice(3).trim()));
  } else if (l.startsWith("- ")) {
    flush();
    body.push(bullet(l.slice(2).trim()));
  } else if (l.startsWith("|")) {
    if (buf.length) flush();
    const cells = l.split("|").slice(1, -1).map((c) => c.trim());
    if (!cells.every((c) => /^-+$/.test(c))) rows.push(cells);
  } else if (l.trim() === "") {
    flush();
  } else {
    buf.push(l.trim());
  }
}
flush();

// The diagram goes in at its print size, 7.2 x 2.49 inches (96 px to the inch in docx).
const diagram = new Paragraph({
  alignment: AlignmentType.CENTER,
  spacing: { before: 40, after: 40 },
  children: [image(path.join(HERE, "explainer-diagram.png"), 691, 239,
    "Diagram: a consumer calls a box over HTTPS; the gateway in Canada checks the key, relays the call down the outbound WebSocket that ct-agent opened from the producer's computer, and writes token counts to the public ledger the dashboard shows")],
});

// ---- Masthead, title and lede ----

const masthead = new Table({
  width: { size: CONTENT_W, type: WidthType.DXA },
  columnWidths: [700, 6320, 3700],
  layout: TableLayoutType.FIXED,
  borders: { ...noBorders, insideHorizontal: none, insideVertical: none },
  rows: [new TableRow({
    children: [
      new TableCell({
        width: { size: 700, type: WidthType.DXA }, borders: noBorders, verticalAlign: VerticalAlign.CENTER,
        children: [new Paragraph({ children: [image(path.join(REPO, "web/img/economyofwisdom-logo.png"), 34, 34, "Economy of Wisdom Foundation logo")] })],
      }),
      new TableCell({
        width: { size: 6320, type: WidthType.DXA }, borders: noBorders, verticalAlign: VerticalAlign.CENTER,
        children: [
          new Paragraph({ children: [new TextRun({ text: "Economy of Wisdom Foundation", font: SERIF, size: 24, color: INK })], spacing: { after: 0 } }),
          new Paragraph({ children: [new TextRun({ text: "economyofwisdom.org", font: SANS, size: 15, color: MUTED })], spacing: { after: 0 } }),
        ],
      }),
      new TableCell({
        width: { size: 3700, type: WidthType.DXA }, borders: noBorders, verticalAlign: VerticalAlign.CENTER,
        children: [new Paragraph({
          alignment: AlignmentType.RIGHT,
          spacing: { after: 0 },
          children: [
            new TextRun({ text: "communitytokens.org  ", font: SANS, size: 15, color: MUTED }),
            image(path.join(REPO, "web/img/logo.png"), 34, 34, "Community Tokens logo: a pixel computer whose screen shows a green token"),
          ],
        })],
      }),
    ],
  })],
});

const children = [
  masthead,
  new Paragraph({ border: { bottom: { style: BorderStyle.SINGLE, size: 6, color: INK, space: 1 } }, spacing: { after: 80 } }),
  new Paragraph({ children: [new TextRun({ text: "Vancouver AI Meetup, 16 December 2026", font: SANS, size: 17, color: ACCENT })], spacing: { after: 10 } }),
  new Paragraph({ children: [new TextRun({ text: title, font: SERIF, size: 36, color: INK })], spacing: { after: 40 } }),
  para(lede, { size: 18, color: INK_SOFT, after: 20 }),
  ...body.map((b) => (b === "DIAGRAM" ? diagram : b)),
];

const footer = new Footer({
  children: [
    new Paragraph({
      border: { top: { style: BorderStyle.SINGLE, size: 4, color: RULE, space: 4 } },
      spacing: { after: 0 },
      children: [new TextRun({ text: "Community Tokens, an initiative under the Economy of Wisdom Foundation", font: SANS, size: 14, color: INK_SOFT })],
    }),
    new Paragraph({
      spacing: { after: 0 },
      children: [
        new TextRun({ text: "© 2026 Economy of Wisdom Foundation · Licensed under ", font: SANS, size: 14, color: MUTED }),
        new ExternalHyperlink({ link: LICENCE, children: [new TextRun({ text: "CC BY-NC-ND 4.0", font: SANS, size: 14, color: ACCENT, underline: {} })] }),
      ],
    }),
  ],
});

const doc = new Document({
  creator: "Economy of Wisdom Foundation",
  title,
  description: "Licensed under CC BY-NC-ND 4.0",
  styles: { default: { document: { run: { font: SANS, size: BODY, color: INK } } } },
  numbering: {
    config: [{
      reference: "dots",
      levels: [{
        level: 0, format: LevelFormat.BULLET, text: "•", alignment: AlignmentType.LEFT,
        style: { paragraph: { indent: { left: 260, hanging: 180 } }, run: { color: ACCENT } },
      }],
    }],
  },
  sections: [{
    properties: { page: { size: { width: 12240, height: 15840 }, margin: { top: 620, bottom: 700, left: MARGIN, right: MARGIN, footer: 360 } } },
    footers: { default: footer },
    children,
  }],
});

Packer.toBuffer(doc).then((buf) => {
  fs.writeFileSync(OUT, buf);
  console.log(`wrote ${path.relative(REPO, OUT)} (${buf.length} bytes)`);
});
