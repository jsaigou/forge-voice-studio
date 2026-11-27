"use strict";
(function () {
  const $ = (sel, root = document) => root.querySelector(sel);
  const el = (tag, attrs = {}, ...kids) => {
    const n = document.createElement(tag);
    for (const [k, v] of Object.entries(attrs)) {
      if (k === "class") n.className = v;
      else if (k === "text") n.textContent = v;
      else if (k === "html") n.innerHTML = v;
      else if (k.startsWith("on") && typeof v === "function") n.addEventListener(k.slice(2), v);
      else if (v !== null && v !== undefined) n.setAttribute(k, v);
    }
    for (const kid of kids) {
      if (kid == null) continue;
      n.append(kid.nodeType ? kid : document.createTextNode(kid));
    }
    return n;
  };

  async function api(path, opts = {}) {
    const r = await fetch(path, opts);
    if (r.status === 204) return null;
    const ct = r.headers.get("content-type") || "";
    if (ct.includes("application/json")) {
      const body = await r.json();
      if (!r.ok) throw new Error(body?.error?.message || r.statusText);
      return body;
    }
    if (!r.ok) throw new Error(r.statusText);
    return r;
  }

  function showSetupOverlay(cfg) {
    const close = () => { overlay.remove(); };
    const nodes = (cfg && cfg.nodes) || [];
    const defaultName = (cfg && cfg.default_node) || "default";
    let current = nodes.find(n => n.name === defaultName) || nodes[0] || { name: defaultName, url: "", configured: false, token_set: false };

    const urlInput = el("input", { type: "text", id: "setup-url", value: current.url || "", placeholder: "http://127.0.0.1:8082" });
    const tokenInput = el("input", { type: "password", id: "setup-token", placeholder: "Bearer token (optional)", "aria-describedby": "setup-token-note" });
    const tokenNote = el("div", { class: "setup-hint", id: "setup-token-note" });
    const noToken = el("input", { type: "checkbox", id: "setup-no-token" });
    const noTokenField = el("div", { class: "field field-check" }, noToken, el("label", { for: "setup-no-token", text: "This server needs no token (forget the stored one)" }));
    noToken.addEventListener("change", () => { tokenInput.disabled = noToken.checked; if (noToken.checked) tokenInput.value = ""; });
    const errBox = el("div", { class: "setup-error", hidden: "" });
    const connectBtn = el("button", { class: "btn btn-primary", type: "button", id: "setup-connect", text: "Save" });

    const nodeSelect = el("select", { id: "setup-node" });
    for (const n of nodes) nodeSelect.append(el("option", { value: n.name, text: n.name }));
    if (nodes.length === 0) nodeSelect.append(el("option", { value: defaultName, text: defaultName }));
    nodeSelect.value = current.name;

    function renderTokenNote() {
      noToken.checked = false;
      noTokenField.hidden = !current.token_set || !!current.from_env;
      urlInput.disabled = tokenInput.disabled = connectBtn.disabled = !!current.from_env;
      tokenNote.textContent = current.from_env
        ? "This node is set by the environment (VOICE_STUDIO_NODE_URL). Change it there and restart."
        : current.token_set
          ? "A token is stored — leave blank to keep it. A new address needs it entered again."
          : "";
    }
    nodeSelect.addEventListener("change", () => {
      current = nodes.find(n => n.name === nodeSelect.value) || { name: nodeSelect.value, url: "", configured: false, token_set: false };
      urlInput.value = current.url || "";
      tokenInput.value = "";
      renderTokenNote();
    });

    const infoBox = el("div", { class: "setup-info" },
      el("div", { text: "Provider: " + (cfg && cfg.provider ? cfg.provider : "—") }),
      el("div", { text: "Default node: " + defaultName }),
    );

    const nodeList = el("ul", { class: "setup-node-list" });
    for (const n of nodes) {
      nodeList.append(el("li", {},
        el("span", { class: "setup-node-name", text: n.name }),
        el("span", { class: n.configured ? "setup-node-url" : "setup-node-url off", text: n.configured ? n.url : "not configured" }),
      ));
    }

    const voicesHost = el("div", { class: "setup-voices" });

    renderTokenNote();

    async function deleteVoice(v) {
      const ok = await confirmDialog({
        title: `Delete voice "${v.name || v.id}"?`,
        message: "This removes it from all nodes.",
        confirmLabel: "Delete",
      });
      if (!ok) return;
      try {
        await removeVoice(v.id);
        close();
      } catch (e) {
        errBox.textContent = e.message;
        errBox.hidden = false;
      }
    }

    function previewEnglish(v) {
      const line = (v.previews || []).find((x) => isEnglish(x.language));
      if (line) playPreview(v, line);
      else playSample(v);
    }

    function buildVoiceSettings() {
      voicesHost.innerHTML = "";
      const voices = (typeof state !== "undefined" && state.voices) ? state.voices : [];
      if (!voices.length) {
        voicesHost.append(el("p", { class: "setup-hint", text: "No voices yet." }));
        return;
      }
      const hidden = (typeof state !== "undefined" && state.hidden) ? state.hidden : new Set();
      const sorted = [...voices].sort((a, b) => (a.name || a.id).localeCompare(b.name || b.id));
      for (const v of sorted) {
        const isHidden = hidden.has(v.id);
        const row = el("div", { class: "setup-voice-row" + (isHidden ? " hidden" : "") },
          el("span", { class: "setup-voice-name", text: v.name || v.id, title: v.id }),
          el("button", { class: "btn-icon setup-play", type: "button", title: "Preview (English)", "aria-label": "Play sample in English", text: "▶", onclick: (e) => { e.stopPropagation(); previewEnglish(v); } }),
          el("button", { class: "btn btn-ghost btn-sm", type: "button", text: isHidden ? "Show" : "Hide", onclick: () => { toggleHidden(v.id); buildVoiceSettings(); } }),
          v.builtin ? null : el("button", { class: "btn btn-coral btn-sm", type: "button", text: "Delete", onclick: () => deleteVoice(v) }),
        );
        voicesHost.append(row);
      }
    }
    buildVoiceSettings();

    const enginesHost = el("div", { class: "setup-engines", "aria-live": "polite" });
    const enginesHeading = el("h3", { class: "setup-engines-title", id: "setup-engines-title", text: "Speech engines" });
    const enginesSection = el("div", { class: "setup-engines-section", role: "group", "aria-labelledby": "setup-engines-title" }, enginesHeading, enginesHost);

    function engineStateText(e) {
      if (!e.enabled) return "Disabled";
      if (e.stopped) return "Stopped";
      return e.state ? e.state.charAt(0).toUpperCase() + e.state.slice(1) : "Idle";
    }

    function buildEngines(d) {
      enginesHost.innerHTML = "";
      if (!d || !d.available) {
        enginesHost.append(el("p", { class: "setup-hint", text: "This node does not report its engines." }));
        return;
      }
      const list = el("ul", { class: "setup-engine-list" });
      for (const e of d.engines) {
        list.append(el("li", { class: "setup-engine-row" + (e.enabled ? "" : " off") },
          el("span", { class: "setup-engine-name", text: e.label && e.label !== e.name ? e.label : e.name, title: e.name }),
          el("span", { class: "setup-engine-mode", text: e.mode }),
          el("span", { class: "setup-engine-state", text: engineStateText(e) }),
        ));
      }
      enginesHost.append(list);
      if (d.manage_url) {
        enginesHost.append(el("a", { class: "setup-engines-link", href: d.manage_url, target: "_blank", rel: "noopener noreferrer", text: "Manage engines in Forge ↗" }));
      }
    }

    api("/api/engines/status").then(buildEngines).catch(() => {
      enginesHost.innerHTML = "";
      enginesHost.append(el("p", { class: "setup-hint", text: "Engine status is unavailable right now." }));
    });

    const closeBtn = el("button", { class: "btn-icon setup-close", type: "button", title: "Close", "aria-label": "Close", text: "✕" });
    closeBtn.addEventListener("click", close);

    const tabButton = (key, label, selected) => el("button", {
      class: "tab" + (selected ? " active" : ""), id: "setup-tab-" + key, type: "button",
      role: "tab", "aria-selected": String(selected), "aria-controls": "setup-panel-" + key, "data-tab": key,
      text: label,
    });
    const tabButtons = [tabButton("connection", "Connection", true), tabButton("voices", "Voices", false), tabButton("samples", "Samples", false)];
    const tokenField = field("Token (optional)", tokenInput, "setup-field");
    tokenField.append(tokenNote);
    const connectionPanel = el("div", { class: "setup-panel", id: "setup-panel-connection", role: "tabpanel", "aria-labelledby": "setup-tab-connection" },
      el("p", { class: "setup-sub", text: "Point the studio at the inference node that renders speech." }),
      field("Node", nodeSelect, "setup-field"),
      field("Node URL", urlInput, "setup-field"),
      tokenField,
      noTokenField,
      infoBox,
      nodeList,
      enginesSection,
      errBox,
      el("div", { class: "setup-actions" }, connectBtn),
    );
    const voicesPanel = el("div", { class: "setup-panel", id: "setup-panel-voices", role: "tabpanel", "aria-labelledby": "setup-tab-voices", hidden: "" },
      el("p", { class: "setup-sub", text: "Hide a voice to remove it from the main page, or delete it entirely." }),
      voicesHost,
    );
    const samplesPanel = el("div", { class: "setup-panel", id: "setup-panel-samples", role: "tabpanel", "aria-labelledby": "setup-tab-samples", hidden: "" });
    const panels = { connection: connectionPanel, voices: voicesPanel, samples: samplesPanel };
    function switchSetupTab(which) {
      for (const t of tabButtons) {
        const on = t.dataset.tab === which;
        t.classList.toggle("active", on);
        t.setAttribute("aria-selected", String(on));
        panels[t.dataset.tab].hidden = !on;
      }
      if (which === "samples" && !samplesPanel.firstChild) samplesPanel.append(SamplesPanel.build());
    }
    for (const t of tabButtons) t.addEventListener("click", () => switchSetupTab(t.dataset.tab));
    const tabs = el("div", { class: "tabs", role: "tablist", "aria-label": "Setup sections" }, ...tabButtons);
    tabs.addEventListener("keydown", (e) => {
      if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
      e.preventDefault();
      const step = e.key === "ArrowRight" ? 1 : -1;
      const next = tabButtons[(tabButtons.indexOf(document.activeElement) + step + tabButtons.length) % tabButtons.length];
      next.focus();
      next.click();
    });

    const overlay = el("div", { class: "setup-overlay", onclick: (e) => { if (e.target === e.currentTarget) close(); } },
      el("div", { class: "setup-card setup-card-wide" },
        el("div", { class: "setup-head" },
          el("h2", { class: "setup-title", text: "Setup" }),
          closeBtn,
        ),
        tabs,
        connectionPanel,
        voicesPanel,
        samplesPanel,
      ),
    );
    document.body.append(overlay);
    connectBtn.addEventListener("click", onSubmit);
    openDialog($(".setup-card", overlay), { onClose: close, focus: urlInput });

    function onSubmit() {
      const url = urlInput.value.trim();
      const token = tokenInput.value.trim();
      if (!url) { showError("URL is required."); return; }
      connectBtn.disabled = true;
      api("/api/config", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ nodes: [{ name: nodeSelect.value, url, token, clear_token: noToken.checked }] }),
      }).then(() => {
        window.location.reload();
      }).catch((e) => {
        showError(e.message);
        connectBtn.disabled = false;
      });
    }

    function showError(msg) {
      errBox.textContent = msg;
      errBox.hidden = false;
    }
  }

  async function init() {
    const setupBtn = document.getElementById("setup-btn");
    if (setupBtn) {
      setupBtn.addEventListener("click", async () => {
        try {
          const d = await api("/api/config");
          showSetupOverlay(d);
        } catch (e) {
          showSetupOverlay(null);
        }
      });
    }

    const helpBtn = document.getElementById("help-btn");
    if (helpBtn) {
      helpBtn.addEventListener("click", showHelpOverlay);
    }

    try {
      const d = await api("/api/config");
      if (!d.configured) {
        showSetupOverlay(d);
      }
    } catch (e) { }
  }

  async function showHelpOverlay() {
    let speech = "http://127.0.0.1:8082";
    try {
      const cfg = await api("/api/config");
      const n = (cfg.nodes || []).find((x) => x.name === cfg.default_node && x.url);
      if (n) speech = n.url;
    } catch (e) { }
    const close = () => { overlay.remove(); };
    const overlay = el("div", { class: "setup-overlay", onclick: (e) => { if (e.target === e.currentTarget) close(); } },
      el("div", { class: "setup-card" },
        el("h2", { class: "setup-title", text: "Voice Studio" }),
        el("div", { class: "help-content" },
          el("h3", { text: "Voices" }),
          el("p", { text: "Use + Describe to create a voice from a text description, or + Clone to upload reference audio." }),
          el("h3", { text: "Generate" }),
          el("p", { text: "Type text, pick a voice, and click Generate. The job runs asynchronously — you'll see live status in the job strip below." }),
          el("p", { text: "Use ▶ next to the voice selector to preview a voice before generating." }),
          el("h3", { text: "Timeline" }),
          el("p", { text: "Click Open in timeline on any completed job to enter the production surface. The waveform shows word-level alignment — click words to seek, use the transport bar for cut/gap/trim operations. Clip blocks are buttons: Tab to one and press Enter to select it." }),
          el("p", { text: "Render stitches clips into a single output file. Source audio is preserved for further editing." }),
          el("h3", { text: "Shortcuts" }),
          el("p", { class: "mono", text: "Space — play/pause    C — cut at playhead    G — add gap    Del — delete selected clip    ← → — seek 2s" }),
          el("p", { class: "mono", text: "[ / ] — trim selected clip 100ms (Shift extends back)    Alt+← / Alt+→ — move selected clip    Esc — back to lobby" }),
          el("h3", { text: "API / Integration" }),
          el("p", { text: "Point other tools (Open Notebook, scripts, etc.) at the TTS server to synthesize speech or list voices." }),
          el("p", { class: "help-label", text: "Synthesize speech — POST /v1/audio/speech" }),
          el("pre", { class: "help-code" }, el("code", { text: `curl -X POST ${speech}/v1/audio/speech \\\n  -H "Content-Type: application/json" \\\n  -d '{"voice":"af_heart","input":"Hello world","language":"English"}'` })),
          el("p", { class: "help-label", text: "List voices — GET /v1/voices" }),
          el("pre", { class: "help-code" }, el("code", { text: `curl ${speech}/v1/voices` })),
          el("p", { text: "Always send the full language name (English, Spanish, Japanese, Portuguese…) matching the input text — omitting it defaults to English." }),
        ),
        el("div", { class: "setup-actions" },
          el("button", { class: "btn btn-primary", type: "button", text: "Close", onclick: close }),
        ),
      ),
    );
    document.body.append(overlay);
    openDialog($(".setup-card", overlay), { onClose: close });
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }
})();
