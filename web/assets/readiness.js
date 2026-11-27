"use strict";

(function (root) {
  const CODES = {
    node_unconfigured: "No speech server is set. Open Setup and enter its address.",
    node_unreachable: "The speech server did not answer.",
    node_token_refused: "The speech server refused this app's token. Check the token in Setup.",
    node_error: "The speech server answered with an error.",
    speech_not_registered: "No speech engine is set up for this.",
    speech_not_installed: "No speech engine is installed for this on the speech server.",
    speech_files_missing: "Some of the engine's files are missing on the speech server.",
    speech_no_engine: "The speech server has no engine for this kind of voice.",
    speech_no_slot: "The engine has nowhere to run: the speech server needs a free engine slot.",
    speech_engine_disabled: "The engine for this is turned off.",
    speech_engine_stopped: "The engine for this was stopped.",
    speech_engine_failed: "The engine failed to start. Check its log in Forge.",
    speech_engine_starting: "The engine is starting.",
    speech_daemon_unreachable: "The speech server cannot reach Forge.",
    speech_resolver_unauthorized: "Forge refused the speech server's key. An administrator has to renew it.",
    speech_readiness_unsupported: "This speech server cannot say what it is able to do.",
    specialist_pool_full: "All engine slots are busy. Try again shortly.",
    speech_no_voice: "No voice was chosen.",
  };

  function explain(code, fallback) {
    if (code === "model_not_ready") return "The speech engine did not become ready in time" + (fallback ? ": " + fallback : ". Try again.");
    return CODES[code] || fallback || "Something went wrong.";
  }

  const CAPABILITY = {
    preset: { name: "Preset voices", what: "ready-made voices" },
    clone: { name: "Voice cloning", what: "a voice from a recording" },
    design: { name: "Voice design", what: "a voice from a description" },
  };

  function capability(id) {
    const r = state.readiness;
    return r ? (r.capabilities || []).find((c) => c.id === id) || null : null;
  }

  function usable(id) {
    const c = capability(id);
    return !c || c.usable;
  }

  function reason(id) {
    const c = capability(id);
    if (!c || c.usable) return "";
    return explain(c.code, "This is not available.");
  }

  function capabilityOf(v) {
    if (!v) return null;
    if (v.tier === "fast") return "preset";
    if (v.type === "clone") return "clone";
    if (v.type === "design") return "design";
    return null;
  }

  function stateLabel(c) {
    if (c.state === "starting") return "Starting";
    if (c.state === "unknown") return c.usable ? "Not confirmed" : "Unknown";
    return c.usable ? "Ready" : "Not available";
  }

  function openSetup() {
    const b = document.getElementById("setup-btn");
    if (b) b.click();
  }

  function renderChecklist() {
    const host = document.getElementById("readiness-host");
    if (!host) return;
    const r = state.readiness;
    host.replaceChildren();
    if (!r) return;
    const caps = r.capabilities || [];
    const missing = caps.filter((c) => !c.usable);
    const expiring = r.key_warning ? `The speech server's key expires in ${r.key_expires_in_days} days. Renew it in Forge before then.` : "";
    if (!missing.length && !expiring) return;

    let title = "Some features are not available yet";
    let lead = "";
    const wholeNode = r.node_state !== "ok";
    if (r.node_state === "unconfigured") {
      title = "Connect a speech server";
      lead = CODES.node_unconfigured;
    } else if (r.node_state === "unreachable") {
      title = "The speech server is not answering";
      lead = `Nothing answered at ${r.node_url}. Check that it is running and that the address is right.`;
    } else if (!missing.length) {
      title = "Speech needs attention soon";
    } else if (missing.length === caps.length) {
      title = "Speech is not set up yet";
      if (r.code) lead = explain(r.code);
    }

    const box = el("section", { class: "readiness", "aria-labelledby": "readiness-title" }, el("h2", { id: "readiness-title", text: title }));
    if (lead) box.append(el("p", { text: lead }));
    if (!wholeNode && missing.length) {
      const list = el("ul", { class: "readiness-list" });
      for (const c of caps) {
        const info = CAPABILITY[c.id] || { name: c.id, what: "" };
        list.append(el("li", { class: c.usable ? "ok" : "missing" },
          el("span", { class: "readiness-mark", "aria-hidden": "true", text: c.usable ? "✓" : "✕" }),
          el("span", { class: "readiness-name", text: info.name }),
          el("span", { class: "readiness-state", text: stateLabel(c) }),
          el("span", { class: "readiness-why", text: c.usable ? info.what : explain(c.code, "") }),
        ));
      }
      box.append(list);
    }
    if (expiring) box.append(el("p", { class: "readiness-warn", text: expiring }));

    const actions = el("div", { class: "readiness-actions" });
    if (wholeNode) actions.append(el("button", { class: "btn btn-primary btn-sm", type: "button", text: "Open Setup", onclick: openSetup }));
    if (r.node_state === "ok") {
      if (r.manage_url) {
        actions.append(el("a", { class: "btn btn-ghost btn-sm", href: r.manage_url, target: "_blank", rel: "noopener noreferrer", text: "Set up in Forge ↗" }));
      } else if (missing.length) {
        box.append(el("p", { text: "Engines are set up in Forge, under Settings → Voice & Speech." }));
      }
    }
    actions.append(el("button", { class: "btn btn-ghost btn-sm", type: "button", text: "Check again", onclick: () => refresh() }));
    box.append(actions);
    host.append(box);
  }

  function renderPill() {
    const pill = document.getElementById("node-pill");
    const r = state.readiness;
    if (!pill || !r) return;
    let kind = "";
    let text = r.node;
    if (r.node_state === "unconfigured") { kind = "down"; text = "no server"; }
    else if (r.node_state === "unreachable") { kind = "down"; text = `${r.node} · not answering`; }
    else if (!r.usable) { kind = "down"; text = `${r.node} · not ready`; }
    else if (r.report !== "reported") { kind = "busy"; text = `${r.node} · not confirmed`; }
    else if (!r.ready) { kind = "busy"; text = `${r.node} · partly ready`; }
    pill.hidden = false;
    pill.className = "node-pill" + (kind ? " " + kind : "");
    document.getElementById("node-pill-text").textContent = text;
  }

  function gate(button, why) {
    if (!button) return;
    button.disabled = !!why;
    button.title = why;
    if (why) button.setAttribute("aria-describedby", "create-note");
    else button.removeAttribute("aria-describedby");
  }

  function syncCreate() {
    const design = reason("design");
    const clone = reason("clone");
    gate(document.getElementById("describe-btn"), design);
    gate(document.getElementById("clone-btn"), clone);
    gate(document.getElementById("record-clone-btn"), clone);
    const note = document.getElementById("create-note");
    if (!note) return;
    const lines = [];
    if (design) lines.push("Describe: " + design);
    if (clone) lines.push("Clone and Record: " + clone);
    note.textContent = state.readiness && state.readiness.node_state === "ok" ? lines.join(" ") : "";
    note.hidden = !note.textContent;
  }

  function syncGenerate() {
    const button = document.getElementById("generate-btn");
    const note = document.getElementById("gen-note");
    const voice = state.voices.find((v) => v.id === $("#gen-voice").value);
    const id = capabilityOf(voice);
    const why = id ? reason(id) : "";
    if (button) button.disabled = !voice || !!why;
    if (note) {
      note.textContent = why;
      note.hidden = !why;
    }
  }

  function emptyVoicesText() {
    const design = usable("design");
    const clone = usable("clone");
    if (design && clone) return "No voices yet. Describe one or clone from audio to start.";
    if (clone) return "No voices yet. Clone one from audio to start.";
    if (design) return "No voices yet. Describe one to start.";
    return "No voices yet. Speech has to be set up before one can be made.";
  }

  function renderTiming() {
    const note = document.getElementById("timing-note");
    if (note) note.hidden = !(state.readiness && state.readiness.word_timing === "estimated");
  }

  function apply() {
    renderChecklist();
    renderPill();
    syncCreate();
    syncGenerate();
    renderTiming();
  }

  let last = "";
  async function refresh() {
    try {
      state.readiness = await api("/api/readiness");
    } catch (e) {
      banner("error", "Can't reach the studio server — " + e.message);
      return;
    }
    const now = JSON.stringify([state.readiness.node_state, (state.readiness.capabilities || []).map((c) => [c.id, c.usable])]);
    const changed = last && now !== last;
    last = now;
    apply();
    if (changed) await loadVoices();
  }

  function deployFailures(deploy) {
    return Object.entries(deploy || {})
      .filter(([, res]) => !res.ok)
      .map(([node, res]) => `${node}: ${explain(res.code, res.error)}`);
  }

  root.Readiness = { explain, usable, reason, capabilityOf, refresh, apply, syncCreate, syncGenerate, emptyVoicesText, deployFailures };
})(window);
