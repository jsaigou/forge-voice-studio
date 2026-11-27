"use strict";

(function (global) {
  // el() is app.js's global helper (loaded first, top-level `const` in a
  // classic script is visible to later classic scripts in the same
  // document) - reused rather than redeclared so this file doesn't
  // maintain its own copy of the CSP-safe style/onclick handling.

  // The direction model is reused for validating and serialising a line's tag layer,
  // exactly like direction.js does (required under node, window.Direction in
  // the browser).
  let model = null;
  if (typeof require === "function" && typeof module !== "undefined" && module.exports) {
    try { model = require("./direction-model.js"); } catch (_) { model = null; }
  }
  const M = () => model || global.Direction;
  const cpLen = (s) => Array.from(s).length;

  // ---------------------------------------------------------------- pure helpers (tested in node: web/test/direction-integration.test.mjs)

  // Mirrors internal/batch/batch.go parseScript: the regex and the trim, so a
  // line the browser treats as a turn is exactly a line the backend renders.
  const SPEAKER_LINE = /^\[(\w+)\]\s*(.*)$/;

  function parseScriptLines(script) {
    return String(script == null ? "" : script).split("\n").map((raw, index) => {
      const trimmed = raw.trim();
      const m = trimmed ? SPEAKER_LINE.exec(trimmed) : null;
      return { index, raw, speaker: m ? m[1] : null, text: m ? m[2] : "" };
    });
  }

  // A tag-shaped "<" (`<letter` or `</`) as the node's parser sees it. A bare
  // "less than" in the text is safe: the serialiser escapes it and the node
  // reads it back literally.
  const TYPED_TAG = /<[A-Za-z/]/;
  const lineHasTags = (text) => TYPED_TAG.test(String(text == null ? "" : text));

  function serializeLineTags(text, tags, vocab) {
    const list = (tags || []).map((t) => ({ name: t.name, strength: t.strength }));
    if (!list.length) return { ok: true, text, msgs: [] };
    const msgs = [];
    if (TYPED_TAG.test(text)) msgs.push("This line already has tag text: clear it, or clear the line mood.");
    const D = M();
    if (!D) return { ok: false, text, msgs: msgs.concat("The direction model is not loaded.") };
    const len = cpLen(text);
    if (len > 0) {
      const doc = { text, bands: [{ id: "line", kind: "sentence", start: 0, end: len, tags: list }] };
      msgs.push(...D.validate(doc, vocab));
      if (!msgs.length) return { ok: true, text: D.serialize(doc, vocab), msgs: [] };
    } else {
      msgs.push("The line has no text to direct.");
    }
    return { ok: false, text, msgs };
  }

  function buildScript(lines, moods, vocab) {
    const errors = [];
    let directed = false;
    const out = (lines || []).map((l, i) => {
      const tags = (moods || [])[i] || [];
      if (!l.speaker || !tags.length) return l.raw;
      const r = serializeLineTags(l.text, tags, vocab);
      if (!r.ok) { errors.push({ index: i, speaker: l.speaker, msgs: r.msgs }); return l.raw; }
      directed = true;
      return "[" + l.speaker + "] " + r.text;
    });
    if (errors.length) return { ok: false, script: null, errors, directed: false };
    return { ok: true, script: out.join("\n"), directed };
  }

  const orderOf = (vocab, name) => {
    const i = ((vocab && vocab.tags) || []).findIndex((t) => t.name === name);
    return i < 0 ? Number.MAX_SAFE_INTEGER : i;
  };
  const sortLineTags = (list, vocab) => list.slice().sort((a, b) => orderOf(vocab, a.name) - orderOf(vocab, b.name));

  // One line's node parse result (the shape of POST /api/style/parse, the same
  // uses[] offsets parseToDoc reads) mapped onto a line mood. A tag that
  // covers the whole trimmed line becomes the mood; anything a row cannot hold
  // (partial spans, line-scope tags, unknown names, more than two emotions)
  // keeps the line exactly as typed, with a visible reason - never swallowed.
  function rowTagsFromParse(parsed, vocab) {
    const spoken = (parsed && parsed.spoken) || "";
    const len = cpLen(spoken);
    const asTyped = (why) => ({ tags: [], cleanText: spoken, keepAsTyped: true, why });
    if (!parsed || !parsed.has_tags) return { tags: [], cleanText: spoken, keepAsTyped: false, why: "" };
    const uses = parsed.uses || [];
    const lineUses = uses.filter((u) => u.scope === "line");
    if (lineUses.length)
      return asTyped("Whole-line tags (" + [...new Set(lineUses.map((u) => u.name))].join(", ") + ") are not a line mood: the line is sent exactly as typed.");
    const spanUses = uses.filter((u) => u.scope !== "line");
    if (!spanUses.length) return asTyped("Those tags are not in the vocabulary: the line is sent exactly as typed.");
    let tags = [];
    let partial = false;
    let empty = false;
    for (const u of spanUses) {
      if (!(u.end > u.start)) { empty = true; continue; }
      if (u.start === 0 && u.end === len) {
        if (!tags.some((t) => t.name === u.name)) tags.push({ name: u.name, strength: u.strength });
      } else partial = true;
    }
    if (partial) return asTyped("A tag covering only part of the line cannot become one line mood: the line is sent exactly as typed.");
    if (empty) return asTyped("A tag covers no text: the line is sent exactly as typed.");
    const D = M();
    if (!D) return asTyped("The direction model is not loaded.");
    const doc = { text: spoken, bands: [{ id: "line", kind: "sentence", start: 0, end: len, tags }] };
    const msgs = D.validate(doc, vocab);
    if (msgs.length) return asTyped("Those tags cannot be one line mood (" + msgs[0] + "); the line is sent exactly as typed.");
    return { tags: sortLineTags(tags, vocab), cleanText: spoken, keepAsTyped: false, why: "" };
  }

  // Moods survive textarea edits: a line keeps its mood when the same index
  // still holds the same speaker; an unmatched line may inherit an old line's
  // mood only when exactly one old line of that speaker is free. A renamed
  // speaker never inherits: no mood is silently applied to another voice.
  function reconcileMoods(oldLines, oldMoods, newLines) {
    const out = (newLines || []).map(() => []);
    const usedOld = new Set();
    const take = (ni, oi) => {
      if (oi == null || usedOld.has(oi)) return;
      const t = (oldMoods || [])[oi];
      if (t && t.length) out[ni] = t.map((x) => ({ name: x.name, strength: x.strength }));
      usedOld.add(oi);
    };
    (newLines || []).forEach((nl, ni) => {
      if (!nl.speaker) return;
      const ol = (oldLines || [])[ni];
      if (ol && ol.speaker === nl.speaker) take(ni, ni);
    });
    const oldFree = (oldLines || []).filter((ol, oi) => ol && ol.speaker && !usedOld.has(oi));
    (newLines || []).forEach((nl, ni) => {
      if (!nl.speaker || out[ni].length) return;
      const hits = oldFree.filter((ol) => ol.speaker === nl.speaker);
      if (hits.length === 1) take(ni, hits[0].index);
    });
    return out;
  }

  const finite = (x) => typeof x === "number" && Number.isFinite(x);

  // Same rules as direction.js's helpers (which wave 3 closed to D in
  // web/assets/direction.js): a slider never passes the tag's own ceiling and
  // never drops below the 0.25 step.
  function capStrength(v, max) {
    const cap = finite(max) && max > 0 ? Math.min(3, max) : 3;
    const n = finite(v) ? v : 1;
    return Math.min(cap, Math.max(0.25, n));
  }

  function sliderMax(max) {
    const cap = finite(max) && max > 0 ? Math.min(3, max) : 3;
    return Math.max(0.25, Math.floor(cap * 4) / 4);
  }

  function strengthLabel(v) {
    const n = Math.round((finite(v) ? v : 1) * 100) / 100;
    let s = String(n);
    if (!s.includes(".")) s += ".0";
    return "x" + s;
  }

  function truncateLabel(text, max) {
    const cps = Array.from(text || "");
    if (cps.length <= max) return cps.join("");
    return cps.slice(0, Math.max(1, max - 1)).join("") + "…";
  }

  function moodGroups(vocab, groupOrder, groupLabel) {
    const out = [];
    for (const g of groupOrder || []) {
      const tags = ((vocab && vocab.tags) || []).filter((t) => t.group === g && t.scope !== "line");
      if (!tags.length) continue;
      out.push({ group: g, label: groupLabel ? groupLabel(g) : g, tags });
    }
    return out;
  }

  function groupOf(vocab, name) {
    const t = ((vocab && vocab.tags) || []).find((x) => x.name === name);
    return t ? t.group : undefined;
  }

  const Pure = {
    parseScriptLines, lineHasTags, serializeLineTags, buildScript, rowTagsFromParse, reconcileMoods,
    capStrength, sliderMax, strengthLabel, truncateLabel, moodGroups, groupOf,
  };
  if (typeof module !== "undefined" && module.exports) module.exports = Pure;

  if (typeof document === "undefined") return;

  // ---------------------------------------------------------------- the browser

  const debounce = (fn, ms) => { let t; return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); }; };

  function initBatchPanel() {
    const generateSection = document.querySelector("#job-strip")?.closest("section");
    if (!generateSection) return;
    if (document.getElementById("batch-panel")) return;

    const scriptTa = el("textarea", { id: "batch-script", placeholder: "[aiden] Welcome back to the show.\n[cohost] Thanks — great to be here.\n[aiden] Today we're covering…", style: "min-height:120px" });
    moodNote = el("div", { class: "dir-note", hidden: "" });
    moodRowsHost = el("div", { class: "dir-rows" });
    moodHost = el("div", { class: "direction", id: "batch-direction", hidden: "" }, moodNote, moodRowsHost);

    const section = el("section", { class: "section" });
    section.id = "batch-panel";
    section.append(
      el("div", { class: "panel" },
        el("div", { class: "panel-title" }, "Batch"),
        scriptTa,
        moodHost,
        el("div", { class: "row" },
          field("Gap (ms)", el("input", { type: "number", id: "batch-gap", min: "0", step: "50", value: "400" })),
          field("Format", el("select", { id: "batch-format" },
            el("option", { value: "mp3", text: "MP3" }),
            el("option", { value: "wav", text: "WAV" }),
          )),
          el("div", { style: "display:flex;align-items:flex-end" },
            el("button", { class: "btn btn-primary", id: "batch-submit", type: "button", text: "Render" }),
          ),
        ),
        el("div", { class: "job-strip", id: "batch-jobs" }),
      ),
    );
    generateSection.after(section);

    document.getElementById("batch-submit").addEventListener("click", submitBatch);
    scriptTa.addEventListener("input", renderSoon);
    // batch.js runs before style.js (deferred scripts execute with readyState "interactive", so this init runs at once), so StyleUI may not exist yet: wait for it.
    let styleTries = 0;
    (function waitForStyleUI() {
      if (global.StyleUI) { global.StyleUI.ready().then((ok) => { styleChecked = true; styleReady = ok; renderMoodRows(); }); return; }
      if (++styleTries < 100) setTimeout(waitForStyleUI, 100);
      else { styleChecked = true; styleReady = false; renderMoodRows(); }
    })();
    let voiceTries = 0;
    (function watchVoices() {
      if (typeof state === "undefined" || !state.voices || !state.voices.length) {
        if (++voiceTries < 120) setTimeout(watchVoices, 500);
        return;
      }
      renderMoodRows();
    })();
  }

  async function submitBatch() {
    const raw = document.getElementById("batch-script").value.trim();
    if (!raw) return;
    renderMoodRows();
    let script = raw;
    if (lineMoods.some((t) => t && t.length)) {
      const built = buildScript(parsedLines, lineMoods, vocabOf());
      if (!built.ok) { banner("error", "Fix the line moods first: " + built.errors[0].msgs[0]); return; }
      script = built.script.trim();
    }
    // type=number + min=0 makes the field self-describing; clamp anyway for
    // hand-typed values the constraint doesn't block.
    const gap = Math.max(0, parseInt(document.getElementById("batch-gap").value, 10)) || 400;
    const format = document.getElementById("batch-format").value;
    const btn = document.getElementById("batch-submit");
    btn.disabled = true;
    const strip = document.getElementById("batch-jobs");
    const jobEl = el("div", { class: "job running", "aria-live": "polite" },
      el("span", { class: "state", text: "Rendering…" }),
      el("span", { class: "meta", text: "Submitting…" }),
    );
    strip.prepend(jobEl);
    try {
      const r = await fetch("/api/batch", {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ script, gap_ms: gap, format }),
      });
      const d = await r.json();
      if (!r.ok) throw new Error(d?.error?.message || r.statusText);
      pollBatch(d.job_id, jobEl, format);
    } catch (e) {
      jobEl.className = "job failed";
      jobEl.querySelector(".state").textContent = "Failed";
      jobEl.querySelector(".meta").textContent = e.message;
    } finally {
      btn.disabled = false;
    }
  }

  async function pollBatch(id, jobEl, format) {
    let lastKey = "";
    for (;;) {
      try {
        const r = await fetch(`/api/batch/${id}`);
        const j = await r.json();
        const key = `${j.state}|${j.done}|${j.turns}|${j.error || ""}`;
        if (key !== lastKey) {
          lastKey = key;
          jobEl.className = `job ${j.state}`;
          const state_ = jobEl.querySelector(".state");
          const meta = jobEl.querySelector(".meta");
          if (j.state === "complete") {
            state_.textContent = "Ready";
            meta.innerHTML = `<strong>${j.done}/${j.turns} turns</strong>`;
            jobEl.append(
              el("div", { class: "job-actions" },
                el("a", { class: "btn btn-ghost btn-sm", href: `/api/batch/${id}/audio`, download: `batch.${format}`, text: "Download" }),
                batchReuseButton(id),
                batchDeleteButton(id, jobEl),
              ),
              el("audio", { controls: "", src: `/api/batch/${id}/audio` }),
            );
          } else if (j.state === "failed") {
            state_.textContent = "Failed";
            meta.textContent = j.error || "failed";
            jobEl.append(el("div", { class: "job-actions" }, batchReuseButton(id), batchDeleteButton(id, jobEl)));
          } else {
            state_.textContent = "Rendering…";
            meta.innerHTML = `<strong>${j.done}/${j.turns} turns</strong>`;
          }
        }
        if (j.state === "complete" || j.state === "failed") break;
      } catch (_) { break; }
      await new Promise(res => setTimeout(res, 1500));
    }
  }

  function batchReuseButton(id) {
    const btn = el("button", { class: "btn btn-ghost btn-sm", type: "button", text: "Load back", title: "Load this script and its line moods back into the batch editor" });
    btn.addEventListener("click", async () => {
      btn.disabled = true;
      try {
        await reuseBatchScript(id);
      } catch (e) {
        banner("error", e.message);
      } finally {
        btn.disabled = false;
      }
    });
    return btn;
  }

  async function reuseBatchScript(id) {
    const r = await fetch(`/api/batch/${id}`);
    let j = null;
    try { j = await r.json(); } catch (_) {}
    if (!r.ok) throw new Error((j && j.error && (j.error.message || j.error)) || r.statusText || "load failed");
    const script = (j && j.script) || "";
    if (!script.trim()) throw new Error("This render has no script to load back.");
    const ta = document.getElementById("batch-script");
    if (!ta) throw new Error("The batch editor is not on screen.");
    const lines = parseScriptLines(script);
    lineWarns = lines.map(() => []);
    let stayedTyped = false;
    for (const l of lines) {
      if (!l.speaker || !lineHasTags(l.text)) continue;
      let d;
      try {
        d = await parseLineOnNode(l.text, l.speaker);
      } catch (e) {
        stayedTyped = true;
        lineWarns[l.index] = ["Could not check this line with the node: " + e.message + " Its tags stay in the text."];
        continue;
      }
      const res = rowTagsFromParse(d, vocabOf());
      if (res.keepAsTyped) { stayedTyped = true; lineWarns[l.index] = [res.why]; continue; }
      if (d.has_tags) {
        lineMoods[l.index] = res.tags;
        l.raw = "[" + l.speaker + "] " + res.cleanText;
        l.text = res.cleanText;
      }
    }
    ta.value = lines.map((l) => l.raw).join("\n");
    parsedLines = lines;
    renderMoodRows({ keepWarns: true });
    if (stayedTyped) banner("warn", "Some tags could not become line moods: they stay in the script and are sent exactly as typed.");
    ta.focus();
  }

  async function parseLineOnNode(text, voice) {
    const r = await fetch("/api/style/parse", {
      method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ text, voice }),
    });
    if (!r.ok) {
      let m = "the node did not answer";
      try { const j2 = await r.json(); m = (j2.error && (j2.error.message || j2.error)) || m; } catch (_) {}
      throw new Error(m);
    }
    return r.json();
  }

  function batchDeleteButton(id, jobEl) {
    const btn = el("button", { class: "btn-icon icon-delete job-delete", type: "button", title: "Delete this render", "aria-label": "Delete this render" }, "✕");
    btn.addEventListener("click", async () => {
      btn.disabled = true;
      try {
        const r = await fetch(`/api/batch/${id}`, { method: "DELETE" });
        if (!r.ok) throw new Error("delete failed");
        jobEl.remove();
      } catch (e) {
        btn.disabled = false;
        banner("error", e.message);
      }
    });
    return btn;
  }

  // ---------------------------------------------------------------- per-line mood rows

  let moodHost = null;
  let moodNote = null;
  let moodRowsHost = null;
  let parsedLines = [];
  let lineMoods = [];
  let lineWarns = [];
  let styleChecked = false;
  let styleReady = false;

  const vocabOf = () => ({ tags: (global.StyleUI && global.StyleUI.tags()) || [] });

  const renderSoon = debounce(() => renderMoodRows(), 180);

  function renderMoodRows(opts) {
    if (!moodHost) return;
    const ta = document.getElementById("batch-script");
    if (!ta) return;
    if (!(opts && opts.keepWarns)) lineWarns = [];
    const newLines = parseScriptLines(ta.value);
    lineMoods = reconcileMoods(parsedLines, lineMoods, newLines);
    parsedLines = newLines;
    if (!newLines.some((l) => l.speaker)) { moodHost.hidden = true; return; }
    moodHost.hidden = false;
    if (!styleChecked) {
      moodNote.hidden = false;
      moodNote.textContent = "Checking whether the inference node supports style tags…";
      moodRowsHost.replaceChildren();
      return;
    }
    if (!styleReady) {
      moodNote.hidden = false;
      moodNote.textContent = "The inference node does not support style tags: line moods are not available.";
      moodRowsHost.replaceChildren();
      return;
    }
    moodNote.hidden = true;
    const rows = [];
    newLines.forEach((l, i) => { if (l.speaker) rows.push(moodRowEl(l, i)); });
    moodRowsHost.replaceChildren(...rows);
  }

  function moodRowEl(l, i) {
    const D = global.Direction;
    const voices = (typeof state !== "undefined" && state.voices) || [];
    const voice = voices.find((v) => v.id === l.speaker) || null;
    const steer = !!(voice && global.StyleUI.steerable(voice));
    let block = null;
    if (!l.text) block = "This line has no text yet.";
    else if (lineHasTags(l.text)) block = "This line already has tag text: remove it to use a line mood.";
    else if (!voice) block = "Speaker " + l.speaker + " is not a loaded voice: a line mood is applied to that speaker's voice.";
    else if (!steer) block = "That voice cannot be steered: moods are not applied. It is not a cloned (premium) voice.";
    const tags = lineMoods[i] || [];
    const primary = tags[0] || null;
    const blend = tags[1] || null;
    const n = parsedLines.slice(0, i).filter((x) => x.speaker).length;
    const StyleUI = global.StyleUI;

    const sent = el("span", { class: "dir-sent", title: "[" + l.speaker + "] " + l.text, text: (n + 1) + ". [" + l.speaker + "] " + truncateLabel(l.text, 40) });

    const sel = el("select", { class: "dir-mood", "aria-label": "Mood for line " + (n + 1) + " (" + l.speaker + ")" });
    sel.append(el("option", { value: "", text: "Inherit" }));
    for (const g of moodGroups(vocabOf(), StyleUI.groupOrder().filter((g) => g !== "line"), StyleUI.groupLabel)) {
      const og = el("optgroup", { label: g.label });
      for (const t of g.tags) og.append(el("option", { value: t.name, text: t.label || t.name, title: t.description || "" }));
      sel.append(og);
    }
    sel.value = primary ? primary.name : "";

    const pTag = ((vocabOf().tags || []).find((t) => t.name === (primary && primary.name)) || null);
    const pMax = pTag ? sliderMax(D.maxStrength(pTag)) : 3;
    const out = el("output", { class: "dir-out", text: strengthLabel(primary ? primary.strength : 1) });
    const slider = el("input", {
      type: "range", class: "dir-str", min: "0.25", max: String(pMax), step: "0.25",
      value: String(primary ? capStrength(primary.strength, pMax) : 1),
      "aria-label": "Intensity of the mood for line " + (n + 1),
    });
    if (!primary) slider.disabled = true;

    const controls = [sel, slider, out];
    const setLineTags = (t) => { lineMoods[i] = t; renderMoodRows({ keepWarns: true }); };

    const blendBtn = el("button", { type: "button", class: "btn btn-ghost btn-sm", text: "Blend", disabled: !primary || groupOf(vocabOf(), primary.name) !== "emotion" || blend ? "" : null });
    controls.push(blendBtn);

    if (blend) {
      const bTag = (vocabOf().tags || []).find((t) => t.name === blend.name) || null;
      const bMax = bTag ? sliderMax(D.maxStrength(bTag)) : 3;
      const bSel = el("select", { class: "dir-mood", "aria-label": "Blend emotion for line " + (n + 1) });
      const emotions = moodGroups(vocabOf(), ["emotion"], StyleUI.groupLabel)[0];
      for (const t of (emotions ? emotions.tags : []).filter((t) => t.name !== (primary && primary.name)))
        bSel.append(el("option", { value: t.name, text: t.label || t.name, title: t.description || "" }));
      bSel.value = blend.name;
      const bOut = el("output", { class: "dir-out", text: strengthLabel(blend.strength) });
      const bSlider = el("input", {
        type: "range", class: "dir-str", min: "0.25", max: String(bMax), step: "0.25",
        value: String(capStrength(blend.strength, bMax)),
        "aria-label": "Intensity of the blend for line " + (n + 1),
      });
      const bOff = el("button", { type: "button", class: "btn-icon", "aria-label": "Remove the blend from line " + (n + 1), text: "✕" });
      controls.push(el("span", { class: "dir-blend-sep", "aria-hidden": "true", text: "+" }), bSel, bSlider, bOut, bOff);
      bSel.addEventListener("change", () => { if (bSel.value) setLineTags([primary, { name: bSel.value, strength: 1 }]); });
      bSlider.addEventListener("input", () => {
        bOut.textContent = strengthLabel(+bSlider.value);
        lineMoods[i] = [primary, { name: blend.name, strength: capStrength(+bSlider.value, bMax) }];
      });
      bOff.addEventListener("click", () => setLineTags([primary]));
    }

    const clearBtn = el("button", { type: "button", class: "btn btn-ghost btn-sm", text: "Clear", disabled: !tags.length ? "" : null });
    const prevBtn = el("button", { type: "button", class: "btn btn-ghost btn-sm", text: "▶", "aria-label": "Preview line " + (n + 1) + " with its mood", title: "Preview this line with its mood" });
    controls.push(clearBtn, prevBtn);

    if (block) {
      for (const c of controls) c.disabled = true;
      sel.title = block;
    }

    const warnEl = el("div", { class: "dir-row-warns", hidden: (lineWarns[i] || []).length ? null : "" });
    for (const w of lineWarns[i] || []) warnEl.append(el("div", { class: "dir-warn", text: w }));

    const row = el("div", { class: "dir-row" }, sent, el("div", { class: "dir-controls" }, ...controls), warnEl);

    sel.addEventListener("change", () => {
      if (!sel.value) { setLineTags([]); return; }
      setLineTags([{ name: sel.value, strength: primary && primary.name === sel.value ? primary.strength : 1 }]);
    });
    slider.addEventListener("input", () => {
      out.textContent = strengthLabel(+slider.value);
      if (primary) {
        lineMoods[i] = [{ name: primary.name, strength: capStrength(+slider.value, pMax) }, ...(blend ? [blend] : [])];
      }
    });
    blendBtn.addEventListener("click", () => {
      const emotions = moodGroups(vocabOf(), ["emotion"], StyleUI.groupLabel)[0];
      const next = (emotions ? emotions.tags : []).find((t) => t.name !== primary.name);
      if (next) setLineTags([primary, { name: next.name, strength: 1 }]);
    });
    clearBtn.addEventListener("click", () => setLineTags([]));
    prevBtn.addEventListener("click", () => previewLine(l, prevBtn));

    return row;
  }

  async function previewLine(l, btn) {
    const voices = (typeof state !== "undefined" && state.voices) || [];
    const voice = voices.find((v) => v.id === l.speaker);
    if (!voice) { banner("warn", "No voice is loaded for speaker " + l.speaker + "."); return; }
    const r = serializeLineTags(l.text, lineMoods[l.index] || [], vocabOf());
    if (!r.ok) { banner("error", "Fix this line first: " + r.msgs[0]); return; }
    if (!r.text.includes("<")) { banner("warn", "Give the line a mood first."); return; }
    btn.disabled = true;
    const prev = btn.textContent;
    btn.textContent = "…";
    try {
      const res = await fetch("/api/style/preview", {
        method: "POST", headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ voice: voice.id, text: r.text }),
      });
      if (!res.ok) { let m = "preview failed"; try { const j = await res.json(); m = (j.error && (j.error.message || j.error)) || m; } catch (_) {} throw new Error(m); }
      const url = URL.createObjectURL(await res.blob());
      if (typeof stopAudio === "function") stopAudio();
      const audio = new Audio(url);
      if (typeof state !== "undefined") { state.activeAudio = audio; state.activeVoiceId = voice.id; }
      audio.addEventListener("ended", () => {
        URL.revokeObjectURL(url);
        if (typeof state !== "undefined" && state.activeAudio === audio) { state.activeAudio = null; state.activeVoiceId = null; }
      });
      await audio.play();
    } catch (e) {
      banner("error", "Preview failed: " + e.message);
    } finally {
      btn.textContent = prev;
      btn.disabled = false;
    }
  }

  function initVoiceActions() {
    const grid = document.getElementById("voice-grid");
    if (!grid) return;
    grid.addEventListener("contextmenu", (e) => {
      const card = e.target.closest(".voice-card");
      // Kokoro (type-fast) voices are read-only built-ins from the inference
      // server, not registry entries - rename/backup/restore/delete don't
      // apply to them.
      if (!card || card.classList.contains("type-fast")) return;
      e.preventDefault();
      const nameEl = card.querySelector(".display-name");
      const idEl = card.querySelector(".voice-id");
      if (!idEl) return;
      const id = idEl.textContent.trim();
      showActionMenu(e.clientX, e.clientY, id, nameEl?.textContent || id);
    });
  }

  function showActionMenu(x, y, id, name) {
    document.querySelectorAll(".action-menu").forEach(m => m.remove());
    const menu = el("div", { class: "action-menu", style: `left:${x}px;top:${y}px` },
      el("button", { class: "btn btn-ghost btn-sm", text: "Rename", onclick: () => { menu.remove(); renameVoice(id, name); } }),
      el("button", { class: "btn btn-ghost btn-sm", text: "Backup", onclick: () => { menu.remove(); backupVoice(id); } }),
      el("button", { class: "btn btn-ghost btn-sm", text: "Restore", onclick: () => { menu.remove(); restoreVoice(id); } }),
      el("button", { class: "btn btn-coral btn-sm", text: "Delete", onclick: () => { menu.remove(); deleteVoice(id); } }),
    );
    document.body.append(menu);
    setTimeout(() => document.addEventListener("click", () => menu.remove(), { once: true }), 0);
  }
  // Exposed so the card's own visible "⋯" button (app.js) can open the same
  // menu without needing a right-click - the underlying rename/backup/
  // restore/delete actions are unchanged either way.
  window.openVoiceActionMenu = showActionMenu;

  async function renameVoice(id, name) {
    const host = document.getElementById("modal-host") || document.body;
    host.innerHTML = "";
    const close = () => { host.innerHTML = ""; };
    host.append(el("div", { class: "modal-backdrop", onclick: (e) => { if (e.target === e.currentTarget) close(); } },
      el("div", { class: "modal" },
        el("h3", { text: "Rename voice" }),
        el("div", { class: "sub", text: "This will break other consumers using the old ID." }),
        field("New ID", el("input", { type: "text", id: "rn-id", value: id })),
        field("New name", el("input", { type: "text", id: "rn-name", value: name })),
        el("div", { class: "modal-actions" },
          el("button", { class: "btn btn-ghost", text: "Cancel", onclick: close }),
          el("button", { class: "btn btn-primary", id: "rn-save", text: "Rename", onclick: async () => {
            const newID = document.getElementById("rn-id").value.trim().toLowerCase();
            const newName = document.getElementById("rn-name").value.trim();
            try {
              const d = await api(`/api/voices/${id}`, { method: "PATCH", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ id: newID, name: newName }) });
              close();
              await loadVoices();
              const failed = Readiness.deployFailures(d.deploy);
              const kept = Readiness.deployFailures(d.old_copies);
              if (failed.length) banner("error", `Renamed here, but the speech server does not have the new name. ${failed.join(" ")}`);
              else if (kept.length) banner("error", `Renamed, but the speech server still has the old name too. ${kept.join(" ")}`);
              else banner("ok", "Voice renamed.");
            } catch (e) { banner("error", e.message); }
          } }),
        ),
      ),
    ));
    openDialog(host.querySelector(".modal"), { onClose: close });
  }

  async function backupVoice(id) {
    try {
      await api(`/api/voices/${id}/backup`, { method: "POST" });
      banner("ok", "Backup created.");
    } catch (e) { banner("error", "Backup failed: " + e.message); }
  }

  async function restoreVoice(id) {
    const ok = await confirmDialog({ title: `Restore voice "${id}" from backup?`, confirmLabel: "Restore" });
    if (!ok) return;
    try {
      const d = await api(`/api/voices/${id}/restore`, { method: "POST" });
      await loadVoices();
      const failed = Readiness.deployFailures(d.deploy);
      if (failed.length) banner("error", `Restored here, but it could not be sent to the speech server. ${failed.join(" ")}`);
      else banner("ok", "Voice restored.");
    } catch (e) { banner("error", "Restore failed: " + e.message); }
  }

  async function deleteVoice(id) {
    const ok = await confirmDialog({
      title: `Delete voice "${id}"?`,
      message: "This removes it from all nodes.",
      confirmLabel: "Delete",
    });
    if (!ok) return;
    try {
      await removeVoice(id);
    } catch (e) { banner("error", e.message); }
  }

  function initRecordButton() {
    const cloneBtn = document.getElementById("clone-btn");
    if (!cloneBtn || document.getElementById("record-clone-btn")) return;
    const recBtn = el("button", { class: "btn btn-ghost btn-sm", id: "record-clone-btn", type: "button", text: "Record" });
    cloneBtn.after(recBtn);
    Readiness.syncCreate();
  }

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", () => { initBatchPanel(); initVoiceActions(); initRecordButton(); });
  } else {
    initBatchPanel(); initVoiceActions(); initRecordButton();
  }
  setTimeout(() => { initBatchPanel(); initVoiceActions(); initRecordButton(); }, 500);
})(typeof window !== "undefined" ? window : globalThis);
