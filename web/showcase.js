"use strict";

(function () {
  var listEl = document.getElementById("showcase-list");
  var statusEl = document.getElementById("showcase-status");
  var refreshBtn = document.getElementById("showcase-refresh");
  var lastKey = "";

  function el(tag, cls, text) {
    var node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text !== undefined && text !== null) node.textContent = String(text);
    return node;
  }

  function safePath(path) {
    return typeof path === "string" && path.startsWith("/api/showcase/") ? path : "";
  }

  function formatTime(iso) {
    if (!iso) return "";
    var d = new Date(iso);
    if (isNaN(d.getTime())) return "";
    return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
  }

  function renderMetaLine(label, value) {
    var span = el("span", "showcase-chip");
    span.append(el("strong", "", label + ": "), document.createTextNode(value));
    return span;
  }

  function renderNodeChip(n) {
    var span = el("span", "showcase-chip");
    if (n.role) {
      var roleLabel = n.role.charAt(0).toUpperCase() + n.role.slice(1);
      span.append(el("strong", "", roleLabel + ": "));
    }
    var link = document.createElement("a");
    link.href = "/hero/" + encodeURIComponent(n.box);
    link.textContent = n.box;
    span.append(link);
    if (n.model) {
      span.append(document.createTextNode(" (" + n.model + ")"));
    }
    return span;
  }

  function renderPortfolio(item) {
    var card = el("article", "showcase-card");

    var head = el("div", "showcase-card-head");
    var titleWrap = el("div", "showcase-card-title");
    titleWrap.append(el("h3", "", item.title || item.id));
    if (item.summary) {
      titleWrap.append(el("p", "showcase-summary", item.summary));
    }
    head.append(titleWrap);

    var actions = el("div", "showcase-actions");
    var previewPath = safePath(item.preview_url);
    var downloadPath = safePath(item.download_url);
    if (previewPath) {
      var openLink = el("a", "button", "Open preview");
      openLink.href = previewPath;
      openLink.target = "_blank";
      openLink.rel = "noopener noreferrer";
      actions.append(openLink);
    }
    if (downloadPath) {
      var dlLink = el("a", "button go", "Download HTML");
      dlLink.href = downloadPath;
      actions.append(dlLink);
    }
    head.append(actions);
    card.append(head);

    var provenance = el("div", "showcase-provenance");
    var nodes = Array.isArray(item.nodes) && item.nodes.length > 0 ? item.nodes : [];
    if (nodes.length > 0) {
      for (var i = 0; i < nodes.length; i++) {
        if (nodes[i] && nodes[i].box) {
          provenance.append(renderNodeChip(nodes[i]));
        }
      }
    } else {
      if (item.code_box) {
        provenance.append(renderNodeChip({ box: item.code_box, model: item.code_model || "", role: "code" }));
      }
      if (item.image_box) {
        provenance.append(renderNodeChip({ box: item.image_box, model: item.image_model || "", role: "images" }));
      }
    }
    if (typeof item.item_count === "number" && item.item_count > 0) {
      provenance.append(renderMetaLine("Items", item.item_count === 1 ? "1 item" : item.item_count + " items"));
    }
    var ts = formatTime(item.updated_at);
    if (ts) {
      provenance.append(renderMetaLine("Updated", ts));
    }
    card.append(provenance);

    if (previewPath) {
      var frame = document.createElement("iframe");
      frame.className = "showcase-frame";
      frame.setAttribute("sandbox", "");
      frame.title = (item.title || item.id) + " sandboxed preview";
      frame.src = previewPath + "?t=" + encodeURIComponent(item.updated_at || "");
      card.append(frame);
    }

    return card;
  }

  function loadShowcase(force) {
    if (!listEl || !statusEl) return;
    fetch("/api/showcase", { headers: { Accept: "application/json" } })
      .then(function (r) {
        if (!r.ok) throw new Error("HTTP " + r.status);
        return r.json();
      })
      .then(function (items) {
        if (!Array.isArray(items) || items.length === 0) {
          lastKey = "";
          statusEl.textContent = "Ready for community builds. Publish any self-contained HTML build via POST /api/showcase.";
          listEl.replaceChildren();
          return;
        }
        var key = items.map(function (it) { return it.id + "@" + it.updated_at + ":" + it.item_count; }).join("|");
        statusEl.textContent = items.length === 1
          ? "Showing 1 live community build (script-free sandbox)."
          : "Showing " + items.length + " live community builds (script-free sandbox).";
        if (!force && key === lastKey) return;
        lastKey = key;
        var nodes = items.map(renderPortfolio);
        listEl.replaceChildren.apply(listEl, nodes);
      })
      .catch(function () {
        statusEl.textContent = "Could not load the community showcase right now.";
      });
  }

  if (window.CT && typeof window.CT.siteInfo === "function") {
    window.CT.siteInfo();
  }
  if (refreshBtn) {
    refreshBtn.addEventListener("click", function () { loadShowcase(true); });
  }
  loadShowcase(true);
  setInterval(function () { loadShowcase(false); }, 15000);
})();
