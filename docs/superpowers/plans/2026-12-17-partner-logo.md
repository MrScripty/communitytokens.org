# Partner Logo Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The landing page's footer shows the BC + AI Ecosystem Association's logo beside the Economy of Wisdom Foundation's and names the partnership.

**Architecture:** The logo is the BC + AI press kit's colour file, scaled to 180 px and committed as a PNG and a lossless WebP under `web/img/partners/`, embedded in the gateway and served from the site. `LICENSE-ARTWORK` leaves that folder out of the artwork licence.

**Tech Stack:** HTML and CSS in `web/`, Go tests, ImageMagick 7.1.1-47 and cwebp 1.6.0 for the files.

**Spec:** Sev, 17 December 2026: "It's in partnerships with BCAI and we want to put their logo there as well", on the landing page, from <https://bc-ai.ca/press-kit>. ADR 0025 records the decision.

## Global Constraints

- The press kit's rules: the canonical name, BC + AI Ecosystem Association, on first reference; spaces around the plus; no recolouring, rotating, outlining, condensing or effects; clear space of the B's cap height; the wordmark at 14 px or more.
- Every resource loads from the site (CSP `img-src 'self'`, `TestNoThirdPartyRequests`).
- House prose on every visible word.
- `./check.sh` passes. `./check.sh browser` shows no failure beyond those `origin/main` has.

## Review Focus

1. `LICENSE-ARTWORK`, the README, CONTRIBUTING and the footer all say the partner logo sits outside CC BY-NC-ND 4.0.
2. The served PNG and WebP are the press kit's colour file, scaled, with no recolouring or effect (`TestPartnerLogo` pins both hashes).
3. The footer at 1920 × 1080 and 390 × 844: the logos side by side, then stacked; "BC + AI" on one line.

---

### Task 1: The BC + AI logo in the landing page's footer

**Files:**
- Create: `web/img/partners/bcai-logo.png`, `web/img/partners/bcai-logo.webp`, `web/partners_test.go`, `docs/adr/0025-partner-logos-sit-outside-the-artwork-licence.md`
- Modify: `web/index.html` (footer), `web/style.css` (footer), `web/web.go` (embed list), `web/web_test.go` (`links`), `LICENSE-ARTWORK`, `README.md`, `CONTRIBUTING.md`, `docs/docs_test.go`

- [ ] **Step 1:** Write `TestPartnerLogo`, add `https://bc-ai.ca/` to `links`, and pin the exception in `TestOpenSourceCommunityFiles`. Run `go test ./web/ ./docs/ -run 'TestPartnerLogo|TestOpenSourceCommunityFiles' -count=1`. Expected: FAIL, the footer, files, CSS and licence lines missing.
- [ ] **Step 2:** Fetch the press kit's colour file, check its SHA-256 against the press kit, and make the two files with ADR 0025's commands.
- [ ] **Step 3:** Add the footer markup, the CSS, the embed pattern, the licence exception and the README and CONTRIBUTING lines. Run the Step 1 command. Expected: PASS.
- [ ] **Step 4:** Run `./check.sh` and paste its last line. Run `./check.sh browser` on the branch and on `origin/main`, and compare the failures.
- [ ] **Step 5:** Commit: `feat(web): show the BC + AI logo in the landing page footer`.
