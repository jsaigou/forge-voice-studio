// Style: inline tags in the text and per-voice defaults for cloned voices.
//
// The grammar belongs to the node (forge-tts), and this file never re-implements it: the palette is built from the node's vocabulary, and what a piece of text means is
// whatever the node's parser says (POST /api/style/parse). If the node has no style support (an older forge-tts) every control here stays hidden and tagged text is left
// alone. The settings (age, pace, a baseline mood, a strength per tag) are stored on this server, per voice and globally, and travel with each generate request.
(function () {
  "use strict";
  const S = { supported: false, tags: [], by: {}, groups: [], seq: 0 };
  const GROUP_LABEL = { emotion: "Emotion", mood: "Mood", delivery: "Delivery", style: "Styles", line: "Whole line" };
  const GROUP_ORDER = ["emotion", "style", "mood", "delivery", "line"];
  const SAMPLE_LINE = "Hello there. It's lovely to finally meet you, how have you been?";

  // The steerability test, shared with the direction rows UI through window.StyleUI so it lives in one place.
  const steerableVoice = (voice) => !!(voice && voice.type === "clone" && voice.tier !== "fast");
  let resolveReady;
  const ready = new Promise((res) => { resolveReady = res; });

  const debounce = (fn, ms) => { let t; return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); }; };
  const num = (x) => (Number.isFinite(x) ? x : 0);

  async function loadVocabulary() {
    try {
      const r = await fetch("/api/style/vocabulary");
      if (!r.ok) return false; // 501: the node cannot parse tags
      const v = await r.json();
      S.tags = v.tags || [];
      S.by = {};
      for (const t of S.tags) { S.by[t.name] = t; for (const a of t.aliases || []) S.by[a] = t; }
      S.supported = S.tags.length > 0;
      return S.supported;
    } catch (_) { return false; }
  }

  // ---- the palette under the Generate textarea

  function insertTag(tag, strength) {
    const ta = document.getElementById("gen-text");
    const s = strength && strength !== 1 ? ":" + strength : "";
    if (tag.scope === "line") {
      const v = tag.bipolar ? (strength && strength !== 1 ? strength : 1) : 1;
      ta.value = `<${tag.name}:${v > 0 ? "+" : ""}${v}>` + ta.value;
      ta.focus();
    } else {
      const a = ta.selectionStart, b = ta.selectionEnd;
      const open = `<${tag.name}${s}>`, close = `</${tag.name}>`;
      if (a !== b) {
        ta.value = ta.value.slice(0, a) + open + ta.value.slice(a, b) + close + ta.value.slice(b);
        ta.setSelectionRange(a + open.length, b + open.length);
      } else {
        ta.value = ta.value.slice(0, a) + open + close + ta.value.slice(a);
        ta.setSelectionRange(a + open.length, a + open.length);
      }
      ta.focus();
    }
    ta.dispatchEvent(new Event("input", { bubbles: true }));
  }

  function mountPalette() {
    if (document.getElementById("style-bar")) return;
    const ta = document.getElementById("gen-text");
    if (!ta) return;
    const strength = el("input", { type: "number", id: "style-strength", min: "0.25", max: "3", step: "0.25", value: "1", "aria-label": "Strength of the next tag", style: "width:4.5em" });
    const groups = el("div", { class: "style-groups" });
    for (const g of GROUP_ORDER) {
      const tags = S.tags.filter((t) => t.group === g);
      if (!tags.length) continue;
      const row = el("div", { class: "style-group" }, el("span", { class: "style-group-label", text: GROUP_LABEL[g] || g }));
      for (const t of tags) {
        if (t.scope === "line" && t.bipolar) {
          for (const [lab, val] of [["younger", -1], ["older", 1]]) {
            row.append(el("button", { type: "button", class: "chip style-chip", title: `${t.description}. Applies to the whole line.`, text: lab, onclick: () => insertTag(t, val) }));
          }
          continue;
        }
        row.append(el("button", {
          type: "button", class: "chip style-chip" + (t.provisional ? " provisional" : ""),
          title: t.description + (t.provisional ? " (range not fully tested)" : ""), text: t.name,
          onclick: () => insertTag(t, num(parseFloat(strength.value)) || 1),
        }));
      }
      groups.append(row);
    }
    const bar = el("div", { id: "style-bar", class: "style-bar" },
      el("details", { class: "style-palette" },
        el("summary", { text: "Style tags" }),
        el("div", { class: "sub", text: "Select some text and click a tag to wrap it, or click with nothing selected to insert an empty pair. Strength 1 is the calibrated default." }),
        groups,
        el("div", { class: "style-tools" },
          el("label", { for: "style-strength", text: "Strength" }), strength,
          el("button", { type: "button", class: "btn btn-ghost btn-sm", text: "Voice style…", onclick: () => {
            const v = (window.state || state).voices.find((x) => x.id === document.getElementById("gen-voice").value);
            if (v && v.type === "clone") openStyleModal(v); else banner("warn", "Style settings are for cloned voices. Pick one in the Voice list.");
          } }),
          el("button", { type: "button", class: "btn btn-ghost btn-sm", text: "All voices…", onclick: () => openStyleModal(null) }),
        ),
      ),
      el("div", { id: "style-status", class: "style-status", "aria-live": "polite", hidden: "" }),
    );
    ta.insertAdjacentElement("afterend", bar);
    const refresh = debounce(updateStatus, 400);
    ta.addEventListener("input", refresh);
    document.getElementById("gen-voice")?.addEventListener("change", refresh);
  }

  async function updateStatus() {
    const box = document.getElementById("style-status");
    if (!box) return;
    const text = document.getElementById("gen-text").value;
    const vid = document.getElementById("gen-voice")?.value || "";
    const voice = ((window.state || state).voices || []).find((x) => x.id === vid);
    const steerable = steerableVoice(voice);
    if (!text.includes("<")) { box.hidden = true; box.replaceChildren(); return; }
    const mine = ++S.seq;
    let d;
    try {
      const r = await fetch("/api/style/parse", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ text, voice: vid }) });
      if (!r.ok) throw new Error("parse failed");
      d = await r.json();
    } catch (_) { return; }
    if (mine !== S.seq) return; // a newer edit has been parsed since
    const kids = [];
    if (d.has_tags) {
      const names = d.uses.map((u) => (u.strength !== 1 ? `${u.name}×${u.strength}` : u.name));
      kids.push(el("div", { class: "style-line", text: `${d.uses.length} tag${d.uses.length === 1 ? "" : "s"}: ${names.join(", ")}` }));
      kids.push(el("div", { class: "style-line sub", text: "Will be spoken as: " + (d.spoken.length > 160 ? d.spoken.slice(0, 160) + "…" : d.spoken) }));
    }
    if (d.has_tags && !steerable) {
      kids.push(el("div", { class: "style-warn", text: "This voice cannot be steered: the tags are removed from the text and not applied. Pick a cloned voice to use them." }));
    }
    for (const w of d.warnings || []) kids.push(el("div", { class: "style-warn", text: w }));
    box.replaceChildren(...kids);
    box.hidden = kids.length === 0;
  }

  // ---- the style editor

  const rowFor = (labelText, ...kids) => el("div", { class: "style-row" }, el("label", { text: labelText }), ...kids);

  async function openStyleModal(v) {
    if (!S.supported) { banner("warn", "This node does not support style tags yet."); return; }
    const isGlobal = !v;
    let cur = {};
    try {
      if (isGlobal) cur = (await api("/api/style/defaults")).defaults || {};
      else cur = (await api(`/api/voices/${encodeURIComponent(v.id)}/style`)).style || {};
    } catch (e) { banner("error", e.message); return; }
    cur = JSON.parse(JSON.stringify(cur));
    cur.mult = cur.mult || {};
    cur.disabled = cur.disabled || [];
    cur.base = cur.base || [];

    const host = document.getElementById("modal-host");
    host.innerHTML = "";
    let audio = null;
    const close = () => { if (audio) { audio.pause(); audio = null; } host.innerHTML = ""; };

    // age
    const ageOn = el("input", { type: "checkbox", id: "st-age-on", checked: cur.age != null ? "" : undefined });
    const ageRange = el("input", { type: "range", id: "st-age", min: "-1.5", max: "1.5", step: "0.25", value: String(cur.age ?? 0) });
    const ageOut = el("output", { for: "st-age", text: "" });
    const syncAge = () => { ageRange.disabled = !ageOn.checked; ageOut.textContent = (ageOn.checked ? (num(+ageRange.value) > 0 ? "+" : "") + (+ageRange.value).toFixed(2) : "voice as it is"); };
    ageOn.addEventListener("change", syncAge); ageRange.addEventListener("input", syncAge); syncAge();

    // pace
    const rateOn = el("input", { type: "checkbox", id: "st-rate-on", checked: cur.rate != null ? "" : undefined });
    const rateRange = el("input", { type: "range", id: "st-rate", min: "8", max: "22", step: "0.5", value: String(cur.rate ?? 14) });
    const rateOut = el("output", { for: "st-rate", text: "" });
    const syncRate = () => { rateRange.disabled = !rateOn.checked; rateOut.textContent = rateOn.checked ? (+rateRange.value).toFixed(1) + " bytes/s" : "engine default"; };
    rateOn.addEventListener("change", syncRate); rateRange.addEventListener("input", syncRate); syncRate();

    // baseline
    const baseTags = S.tags.filter((t) => t.scope === "span" && t.group !== "delivery");
    const baseSel = el("select", { id: "st-base-tag", "aria-label": "Baseline tag" }, ...baseTags.map((t) => el("option", { value: t.name, text: t.name })));
    const baseStr = el("input", { type: "range", id: "st-base-str", min: "0.25", max: "2", step: "0.25", value: "1", "aria-label": "Baseline strength" });
    const baseOut = el("output", { for: "st-base-str", text: "1.00" });
    baseStr.addEventListener("input", () => { baseOut.textContent = (+baseStr.value).toFixed(2); });
    const baseList = el("div", { class: "style-base-list" });
    const drawBase = () => {
      baseList.replaceChildren(...cur.base.map((b, i) => el("span", { class: "chip style-base-chip" },
        `${b.tag} ×${b.strength}`,
        el("button", { type: "button", class: "btn-icon", "aria-label": `Remove ${b.tag}`, text: "✕", onclick: () => { cur.base.splice(i, 1); drawBase(); } }))));
    };
    drawBase();
    const addBase = el("button", { type: "button", class: "btn btn-ghost btn-sm", text: "Add", onclick: () => {
      if (cur.base.length >= 3) { banner("warn", "A baseline can have up to 3 tags."); return; }
      cur.base = cur.base.filter((b) => b.tag !== baseSel.value);
      cur.base.push({ tag: baseSel.value, strength: +baseStr.value });
      drawBase();
    } });

    // per-tag strength
    const tagRows = el("div", { class: "style-tag-rows" });
    const multInputs = {};
    for (const g of GROUP_ORDER) {
      for (const t of S.tags.filter((x) => x.group === g)) {
        const off = el("input", { type: "checkbox", "aria-label": `Turn ${t.name} off`, checked: cur.disabled.includes(t.name) ? "" : undefined });
        const rng = el("input", { type: "range", min: "0", max: "2", step: "0.05", value: String(cur.mult[t.name] ?? 1), "aria-label": `Strength of ${t.name}` });
        const out = el("output", { text: "" });
        const sync = () => { rng.disabled = off.checked; out.textContent = off.checked ? "off" : "×" + (+rng.value).toFixed(2); };
        off.addEventListener("change", sync); rng.addEventListener("input", sync); sync();
        multInputs[t.name] = { off, rng };
        tagRows.append(el("div", { class: "style-tag-row" + (t.provisional ? " provisional" : "") }, el("span", { class: "style-tag-name", title: t.description, text: t.name }), rng, out, el("label", { class: "style-off" }, off, " off")));
      }
    }

    const collect = () => {
      const out = {};
      if (ageOn.checked) out.age = +ageRange.value;
      if (rateOn.checked) out.rate = +rateRange.value;
      if (cur.base.length) out.base = cur.base;
      const mult = {}, disabled = [];
      for (const [name, c] of Object.entries(multInputs)) {
        if (c.off.checked) disabled.push(name);
        else if (Math.abs(+c.rng.value - 1) > 1e-9) mult[name] = +(+c.rng.value).toFixed(2);
      }
      if (Object.keys(mult).length) out.mult = mult;
      if (disabled.length) out.disabled = disabled;
      return out;
    };

    // preview
    const cloneVoices = ((window.state || state).voices || []).filter((x) => x.type === "clone");
    const pvVoice = el("select", { id: "st-pv-voice", "aria-label": "Voice for the preview" }, ...cloneVoices.map((x) => el("option", { value: x.id, text: x.name || x.id })));
    const pvText = el("input", { type: "text", id: "st-pv-text", value: SAMPLE_LINE, "aria-label": "Line to preview" });
    const pvBtn = el("button", { type: "button", class: "btn btn-ghost btn-sm", text: "▶ Preview" });
    const pvNote = el("span", { class: "sub", text: "" });
    pvBtn.addEventListener("click", async () => {
      const vid = isGlobal ? pvVoice.value : v.id;
      if (!vid) { banner("warn", "There is no cloned voice to preview with."); return; }
      pvBtn.disabled = true; pvNote.textContent = "Generating…";
      try {
        const r = await fetch("/api/style/preview", { method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ voice: vid, text: pvText.value, style: collect(), global: isGlobal }) });
        if (!r.ok) { let m = "preview failed"; try { m = (await r.json()).error || m; } catch (_) {} throw new Error(m); }
        const url = URL.createObjectURL(await r.blob());
        if (audio) audio.pause();
        audio = new Audio(url);
        audio.addEventListener("ended", () => URL.revokeObjectURL(url));
        await audio.play();
        pvNote.textContent = "";
      } catch (e) { pvNote.textContent = ""; banner("error", e.message); } finally { pvBtn.disabled = false; }
    });

    const save = async () => {
      const style = collect();
      try {
        if (isGlobal) await api("/api/style/defaults", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ defaults: Object.keys(style).length ? style : null }) });
        else await api(`/api/voices/${encodeURIComponent(v.id)}/style`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ style: Object.keys(style).length ? style : null }) });
        close();
        banner("warn", isGlobal ? "Style defaults saved." : "Style saved for " + (v.name || v.id) + ".");
        if (typeof loadVoices === "function") await loadVoices();
      } catch (e) { banner("error", e.message); }
    };

    const rowAge = rowFor("Age", el("label", { class: "style-set" }, ageOn, " set"), ageRange, ageOut);
    const rowRate = rowFor("Pace", el("label", { class: "style-set" }, rateOn, " set"), rateRange, rateOut);
    host.append(el("div", { class: "modal-backdrop", onclick: (e) => { if (e.target === e.currentTarget) close(); } },
      el("div", { class: "modal style-modal" },
        el("h3", { text: isGlobal ? "Style defaults — all voices" : "Style — " + (v.name || v.id) }),
        el("div", { class: "sub", text: isGlobal
          ? "Applies to every cloned voice. A voice's own settings, and tags in the text, override these."
          : "Applies to this voice. It overrides the defaults for all voices; tags in the text override both. Kept here, never sent to the node's storage." }),
        rowAge,
        el("div", { class: "sub style-hint", text: "Younger ← → older. Up to ±1 is comfortable for most voices; further out some stop sounding like themselves. Age applies to the whole line." }),
        rowRate,
        el("div", { class: "sub style-hint", text: "Bytes of text per second. The model's natural pace is about 11–15. A tag that changes pace takes this over for that line." }),
        el("div", { class: "style-section", text: "Baseline mood" }),
        el("div", { class: "style-row" }, baseSel, baseStr, baseOut, addBase),
        baseList,
        el("div", { class: "sub style-hint", text: "Applied to every line unless a tag in the text names a different emotion for that part." }),
        el("details", { class: "style-strengths" }, el("summary", { text: "Strength per tag" }),
          el("div", { class: "sub", text: "×1 is the calibrated default. Lower a tag that does not suit this voice, or turn it off." }), tagRows),
        el("div", { class: "style-section", text: "Hear it" }),
        el("div", { class: "style-row" }, isGlobal ? pvVoice : el("span"), pvText, pvBtn),
        pvNote,
        el("div", { class: "modal-actions" },
          el("button", { class: "btn btn-ghost", type: "button", text: "Cancel", onclick: close }),
          el("button", { class: "btn btn-coral", type: "button", text: "Clear all", onclick: () => { close(); cur = {}; saveClear(isGlobal, v); } }),
          el("button", { class: "btn btn-primary", type: "button", text: "Save", onclick: save })),
      ),
    ));
    openDialog(host.querySelector(".modal"), { onClose: close, focus: ageOn });
  }

  async function saveClear(isGlobal, v) {
    try {
      if (isGlobal) await api("/api/style/defaults", { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ defaults: null }) });
      else await api(`/api/voices/${encodeURIComponent(v.id)}/style`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ style: null }) });
      banner("warn", "Style settings cleared.");
      if (typeof loadVoices === "function") await loadVoices();
    } catch (e) { banner("error", e.message); }
  }

  window.openStyleModal = openStyleModal;
  window.styleSupported = () => S.supported;
  /* window.StyleUI: the vocabulary and the steerability test, reused (never copied) by the direction rows UI. */
  window.StyleUI = {
    tags: () => S.tags,
    groupOrder: () => GROUP_ORDER,
    groupLabel: (g) => GROUP_LABEL[g] || g,
    steerable: steerableVoice,
    ready: () => ready,
  };

  (async function init() {
    const ok = await loadVocabulary();
    if (ok) { mountPalette(); updateStatus(); }
    resolveReady(ok);
  })();
})();
