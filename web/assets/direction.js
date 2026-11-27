// Direction: the sentence-rows UI over the style layer,
// extended by the highlight bands.
//
// Classic script. Builds window.DirectionUI with textForSend() and mounts "Direction" rows under the
// Generate textarea once the vocabulary is known (window.StyleUI.ready()). The model lives in
// direction-model.js (window.Direction); the vocabulary and the steerability test are reused from
// style.js through window.StyleUI, never copied. Pure helpers (no DOM) are exported through
// module.exports under node so `node --test` can load them (web/test/direction-ui.test.mjs).
(function (global) {
  "use strict";

  let model = null;
  if (typeof require === "function" && typeof module !== "undefined" && module.exports) {
    try { model = require("./direction-model.js"); } catch (_) { model = null; }
  }
  const M = () => model || global.Direction;

  // ---------------------------------------------------------------- pure helpers (tested in node)

  const finite = (x) => typeof x === "number" && Number.isFinite(x);

  // "x1.0" for 1, "x0.25" for 0.25: one decimal for quarter-steps that need none, two where needed.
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

  // Groups for a mood select, in the palette's order, line-scope tags excluded (age is never a band).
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

  // A slider never goes past the tag's own ceiling (Direction.maxStrength), and never below the step floor.
  function capStrength(v, max) {
    const cap = finite(max) && max > 0 ? Math.min(3, max) : 3;
    const n = finite(v) ? v : 1;
    return Math.min(cap, Math.max(0.25, n));
  }

  // The slider max as a multiple of the 0.25 step, floored so the largest step stays reachable.
  function sliderMax(max) {
    const cap = finite(max) && max > 0 ? Math.min(3, max) : 3;
    return Math.max(0.25, Math.floor(cap * 4) / 4);
  }

  // Node parse warnings carry no offsets; attribute one to a row only when exactly one row's tag names
  // appear in it, otherwise show it as a line-wide warning. A heuristic, visible either way.
  function assignWarnings(warnings, rowTagNames) {
    const byRow = (rowTagNames || []).map(() => []);
    const rest = [];
    for (const w of warnings || []) {
      const text = String(w);
      const hits = [];
      rowTagNames.forEach((names, i) => {
        if ((names || []).some((n) => n && text.includes(n))) hits.push(i);
      });
      if (hits.length === 1) byRow[hits[0]].push(text);
      else rest.push(text);
    }
    return { byRow, rest };
  }

  function tagsForSpan(doc, span) {
    const sp = trimSpanEnd(doc.text, span);
    const at = (b) => b.kind === "sentence" && ((b.start === span.start && b.end === span.end) || (b.start === sp.start && b.end === sp.end));
    const b = (doc.bands || []).find(at);
    return b ? b.tags.map((t) => ({ name: t.name, strength: t.strength })) : [];
  }

  // Nit (1) of the wave-2 review: a sentence band must not carry the whitespace after the
  // sentence, or the closing tag lands after it ("<happy>text. </happy>"). Trim the band's end
  // (and start) at build time; the serialiser (in the model file) stays untouched.
  function trimSpanEnd(text, span) {
    const cps = Array.from(text || "");
    let s = span.start;
    let e = span.end;
    while (e > s && /\s/.test(cps[e - 1])) e--;
    while (s < e && /\s/.test(cps[s])) s++;
    return { start: s, end: e };
  }

  // A parsed tag that covers exactly one sentence is a sentence mood, not a highlight (rows show it).
  function tagSentenceSpans(doc, spans) {
    const key = new Set((spans || []).map((s) => s.start + ":" + s.end));
    return {
      text: doc.text,
      bands: (doc.bands || []).map((b) => {
        if (b.kind !== "range" || !key.has(b.start + ":" + b.end)) return b;
        const t = trimSpanEnd(doc.text, b);
        return Object.assign({}, b, { kind: "sentence", start: t.start, end: t.end });
      }),
    };
  }

  // Merge freshly parsed tag text into an existing doc: keep the rows' moods (identity rebase when the
  // clean text did not change), then lay the parsed tags down as range bands. A parsed band that sits
  // exactly on an existing sentence band replaces that band's tags instead of duplicating it.
  function applyParsedTags(oldDoc, parsedResult, vocab) {
    const D = M();
    const spoken = parsedResult.spoken;
    const rebased = D.rebase(oldDoc, oldDoc.text, spoken);
    const parsedDoc = D.parseToDoc(parsedResult, vocab);
    const parsedSpans = new Set(parsedDoc.bands.map((b) => b.start + ":" + b.end));
    let doc = { text: rebased.text, bands: rebased.bands.filter((b) => !(b.kind === "sentence" && parsedSpans.has(b.start + ":" + b.end))) };
    for (const b of parsedDoc.bands) doc = D.upsertRange(doc, b.start, b.end, b.tags);
    doc = tagSentenceSpans(doc, D.splitSentences(doc.text));
    doc.bands.sort((a, b) => a.start - b.start || a.end - b.end);
    return doc;
  }

  // Full replace after "Edit as tags": the tag text is the truth (it was seeded with serialize(doc),
  // so untouched rows round trip; deletions and new tags land as written).
  function docFromTagText(parsedResult, vocab) {
    const D = M();
    const doc = D.parseToDoc(parsedResult, vocab);
    return tagSentenceSpans(doc, D.splitSentences(doc.text));
  }

  // The mini-doc for one sentence's preview: its text plus every band clamped to it.
  function miniDoc(doc, span) {
    const sub = Array.from(doc.text || "").slice(span.start, span.end).join("");
    const bands = [];
    for (const b of doc.bands || []) {
      const s = Math.max(b.start, span.start);
      const e = Math.min(b.end, span.end);
      if (e <= s) continue;
      bands.push({ id: b.id, kind: b.kind === "range" ? "range" : "sentence", start: s - span.start, end: e - span.start, tags: b.tags.map((t) => ({ name: t.name, strength: t.strength })) });
    }
    return { text: sub, bands };
  }

  // ---- highlight bands (pure logic for the mirror strip and the band editor) ----

  // A textarea selection is UTF-16 indices; the model speaks code points. A boundary that lands
  // inside one code point (between the halves of a surrogate pair) rounds to that code point —
  // browsers never leave a selection split there, so this is belt and braces.
  function codePointRange(text, selStart, selEnd) {
    const n = (text || "").length;
    const a = Math.max(0, Math.min(n, Math.floor(selStart)));
    const b = Math.max(0, Math.min(n, Math.floor(selEnd)));
    if (!(b > a)) return null;
    const cps = Array.from(text || "");
    const before = Array.from((text || "").slice(0, a)).length;
    const after = Array.from((text || "").slice(b)).length;
    return { start: before, end: cps.length - after };
  }

  // "happy x1.5 + whisper": every band shows this as text, so colour is never the only signal.
  function tagLabel(tags) {
    return (tags || []).map((t) => (t.strength === 1 ? t.name : t.name + " " + strengthLabel(t.strength))).join(" + ");
  }

  // The mirror strip's segments: the same disjoint pieces the serialiser emits (so the strip shows
  // the merged truth of sentence bands plus highlights), each with its tag groups (for colour and
  // underline classes) and its text label.
  function renderPieces(doc, vocab) {
    return M().flatten(doc, vocab).map((p) => ({
      start: p.start,
      end: p.end,
      text: p.text,
      label: tagLabel(p.tags),
      groups: [...new Set(p.tags.map((t) => groupOf(vocab, t.name)).filter(Boolean))].sort(),
    }));
  }

  // The editor opens with these: the first tag is primary (mood select), and a second emotion is
  // editable as the blend — matching the sentence rows' blend semantics.
  function primaryTags(tags, vocab) {
    const list = (tags || []).map((t) => ({ name: t.name, strength: t.strength }));
    if (!list.length) return { primary: null, blend: null };
    const blend = list.length > 1 && groupOf(vocab, list[1].name) === "emotion" ? list[1] : null;
    return { primary: list[0], blend };
  }

  function tagsAt(doc, start, end) {
    const b = (doc.bands || []).find((x) => x.kind === "range" && x.start === start && x.end === end);
    return b ? b.tags.map((t) => ({ name: t.name, strength: t.strength })) : [];
  }

  // Commit the editor's tags: by id when the band still exists (its text was edited around it and
  // rebase moved it), else by range through Direction.upsertRange, which cuts or replaces every
  // range band it covers. Empty tags delete: the id is dropped and upsertRange with [] clears the
  // range. The new band never carries leading/trailing whitespace (nit 1 again).
  function commitHighlight(doc, anchor, tags, vocab) {
    const list = sortTagsFor((tags || []).map((t) => ({ name: t.name, strength: t.strength })), vocab);
    const band = anchor && anchor.id ? (doc.bands || []).find((b) => b.id === anchor.id && b.kind === "range") : null;
    if (band && !(anchor.start != null && (anchor.start !== band.start || anchor.end !== band.end))) {
      const bands = doc.bands.filter((b) => b.id !== band.id);
      if (list.length) bands.push({ id: band.id, kind: "range", start: band.start, end: band.end, tags: list });
      bands.sort((a, b) => a.start - b.start || a.end - b.end);
      return { text: doc.text, bands };
    }
    const D = M();
    if (!list.length) return D.upsertRange(doc, anchor.start, anchor.end, []);
    const t = trimSpanEnd(doc.text, { start: anchor.start, end: anchor.end });
    if (!(t.end > t.start)) return { text: doc.text, bands: (doc.bands || []).map((b) => ({ ...b })) };
    return D.upsertRange(doc, t.start, t.end, list);
  }

  function sortTagsFor(list, vocab) {
    const order = ((vocab && vocab.tags) || []).map((t) => t.name);
    return list.slice().sort((a, b) => order.indexOf(a.name) - order.indexOf(b.name));
  }

  // When the sent text is the raw textarea value instead of the serialised layer: not mounted, tag
  // editing, nothing directed yet, the doc is invalid (the raw value is the least-surprising fallback),
  // or tag characters were typed into the plain text and the layer has not caught up with them yet.
  function sendUsesRaw(st) {
    return !st.mounted || !!st.tagEdit || !st.hasBands || !!st.invalid || !!st.typedTags;
  }

  const Pure = {
    strengthLabel, truncateLabel, moodGroups, groupOf, capStrength, sliderMax,
    assignWarnings, tagsForSpan, tagSentenceSpans, applyParsedTags, docFromTagText, miniDoc, sendUsesRaw,
    trimSpanEnd, codePointRange, tagLabel, renderPieces, primaryTags, tagsAt, commitHighlight,
  };
  if (typeof module !== "undefined" && module.exports) module.exports = Pure;

  if (typeof document === "undefined") return;

  // ---------------------------------------------------------------- the UI (browser only)

  const debounce = (fn, ms) => { let t; return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); }; };

  function initUI() {
    const ta = document.getElementById("gen-text");
    if (!ta || !global.StyleUI) return;
    global.StyleUI.ready().then((supported) => { if (supported) mount(ta); });
  }

  function mount(ta) {
    const D = global.Direction;
    const StyleUI = global.StyleUI;
    const vocab = () => ({ tags: StyleUI.tags() });
    let doc = { text: ta.value, bands: [] };
    let tagEdit = false;
    let parseSeq = 0;
    let rowWarns = [];
    let nodeWarns = [];
    let rowErrs = [];

    // ---- the mirror strip under the textarea, the selection control and the band editor.
    // They sit between the textarea and the Direction section because the strip mirrors the
    // textarea's own text; they mount only when style direction is supported, like the rows.

    const mirror = el("div", { class: "dir-mirror", hidden: "" });
    const mirrorHint = el("div", { class: "dir-sel-hint", hidden: "" });
    const selText = el("span", { class: "dir-sel-text" });
    const addSelBtn = el("button", { type: "button", class: "btn btn-ghost btn-sm", text: "Add mood to selection" });
    mirrorHint.append(selText, addSelBtn);
    const bandEd = el("div", { class: "dir-band-editor", hidden: "" });

    const host = el("div", { id: "direction", class: "direction", hidden: "" });
    const title = el("div", { class: "direction-title", text: "Direction" });
    const noteEl = el("div", { class: "dir-note", hidden: "" });
    const rowsHost = el("div", { class: "dir-rows" });
    const warnsHost = el("div", { class: "dir-warns", "aria-live": "polite", hidden: "" });

    const tagText = el("textarea", { class: "dir-tagtext", readonly: "", rows: "3", "aria-label": "Serialised tag text (read-only)" });
    const copyBtn = el("button", { type: "button", class: "btn btn-ghost btn-sm", text: "Copy" });
    const editToggle = el("input", { type: "checkbox", id: "dir-edit-tags" });
    const toggleLabel = el("label", { for: "dir-edit-tags" }, editToggle, " Edit as tags");
    const advHint = el("span", { class: "sub", text: "The tag text is what gets sent while rows are set. Typing tags here or in the text converts them back to rows." });
    const adv = el("details", { class: "dir-adv" },
      el("summary", { text: "Advanced: tag text" }),
      tagText,
      el("div", { class: "dir-adv-tools" }, copyBtn, toggleLabel),
      advHint,
    );
    host.append(el("div", { class: "direction-head" }, title), noteEl, rowsHost, warnsHost, adv);
    ta.insertAdjacentElement("afterend", host);
    // Each insertion goes directly after the textarea, so the chain runs in reverse.
    ta.insertAdjacentElement("afterend", bandEd);
    ta.insertAdjacentElement("afterend", mirrorHint);
    ta.insertAdjacentElement("afterend", mirror);

    function currentVoice() {
      const id = document.getElementById("gen-voice")?.value || "";
      const voices = (typeof state !== "undefined" && state.voices) || [];
      return voices.find((x) => x.id === id) || null;
    }
    function voiceLocale() {
      const v = currentVoice();
      if (!v) return undefined;
      const key = (v.language || "").trim().toLowerCase();
      return typeof LANG_ISO !== "undefined" && LANG_ISO[key] ? LANG_ISO[key] : undefined;
    }
    function spans() {
      return D.splitSentences(doc.text, voiceLocale()).filter((s) => s.end > s.start);
    }
    function steerable() { return StyleUI.steerable(currentVoice()); }

    // ---- serialisation helpers

    function invalidMsgs() { return D.validate(doc, vocab()); }
    function serialized() { return D.serialize(doc, vocab()); }
    function advancedText() { return doc.bands.length ? serialized() : ta.value; }
    function sendText() { return doc.bands.length && !invalidMsgs().length ? serialized() : ta.value; }

    // ---- rendering

    function renderRows() {
      const sp = spans();
      const ok = steerable();
      noteEl.hidden = ok || !currentVoice();
      if (!ok) noteEl.textContent = "This voice cannot be steered: moods here are not applied. Pick a cloned (premium) voice in the Voice list.";
      const list = [];
      sp.forEach((s, i) => list.push(rowEl(doc.text, s, i, ok)));
      rowsHost.replaceChildren(...list);
      host.hidden = false;
      renderMirror();
      updateSelHint();
      if (tagEdit) {
        rowsHost.setAttribute("aria-hidden", "true");
        for (const c of rowsHost.children) for (const ctl of c.querySelectorAll("select,input,button")) ctl.disabled = true;
      } else rowsHost.removeAttribute("aria-hidden");
      syncAdvanced();
      drawWarns();
    }

    function rowEl(text, s, i, ok) {
      const cps = Array.from(text).slice(s.start, s.end).join("");
      const tags = tagsForSpan(doc, s);
      const primary = tags[0] || null;
      const blend = tags[1] || null;

      const sent = el("span", { class: "dir-sent", title: cps, text: (i + 1) + ". " + truncateLabel(cps, 46) });

      const sel = el("select", { class: "dir-mood", "aria-label": "Mood for sentence " + (i + 1) });
      sel.append(el("option", { value: "", text: "Inherit" }));
      for (const g of moodGroups(vocab(), StyleUI.groupOrder().filter((g) => g !== "line"), StyleUI.groupLabel)) {
        const og = el("optgroup", { label: g.label });
        for (const t of g.tags) og.append(el("option", { value: t.name, text: t.label || t.name, title: t.description || "" }));
        sel.append(og);
      }
      sel.value = primary ? primary.name : "";

      const out = el("output", { class: "dir-out", text: strengthLabel(primary ? primary.strength : 1) });
      const pTag = ((vocab().tags || []).find((t) => t.name === (primary && primary.name)) || null);
      const slider = el("input", {
        type: "range", class: "dir-str", min: "0.25", max: String(sliderMax(pTag ? D.maxStrength(pTag) : 3)), step: "0.25",
        value: String(primary ? capStrength(primary.strength, sliderMax(pTag ? D.maxStrength(pTag) : 3)) : 1),
        "aria-label": "Intensity of the mood for sentence " + (i + 1),
      });
      if (!primary) slider.disabled = true;

      const controls = [sel, slider, out];

      const canBlend = primary && groupOf(vocab(), primary.name) === "emotion" && !blend;
      const blendBtn = el("button", { type: "button", class: "btn btn-ghost btn-sm", text: "Blend", disabled: !canBlend || !ok ? "" : null });
      controls.push(blendBtn);

      if (blend) {
        const bTag = (vocab().tags || []).find((t) => t.name === blend.name) || null;
        const bSel = el("select", { class: "dir-mood", "aria-label": "Blend emotion for sentence " + (i + 1) });
        const emotions = moodGroups(vocab(), ["emotion"], StyleUI.groupLabel)[0];
        for (const t of (emotions ? emotions.tags : []).filter((t) => t.name !== (primary && primary.name)))
          bSel.append(el("option", { value: t.name, text: t.label || t.name, title: t.description || "" }));
        bSel.value = blend.name;
        const bOut = el("output", { class: "dir-out", text: strengthLabel(blend.strength) });
        const bSlider = el("input", {
          type: "range", class: "dir-str", min: "0.25", max: String(sliderMax(bTag ? D.maxStrength(bTag) : 3)), step: "0.25",
          value: String(capStrength(blend.strength, sliderMax(bTag ? D.maxStrength(bTag) : 3))),
          "aria-label": "Intensity of the blend for sentence " + (i + 1),
        });
        const bOff = el("button", { type: "button", class: "btn-icon", "aria-label": "Remove the blend from sentence " + (i + 1), text: "✕" });
        controls.push(el("span", { class: "dir-blend-sep", "aria-hidden": "true", text: "+" }), bSel, bSlider, bOut, bOff);
        bSel.addEventListener("change", () => {
          if (!bSel.value) return;
          setRowTags(i, [primary, { name: bSel.value, strength: 1 }]);
        });
        bSlider.addEventListener("input", () => {
          bOut.textContent = strengthLabel(+bSlider.value);
          commitTags(i, [primary, { name: blend.name, strength: capStrength(+bSlider.value, sliderMax(bTag ? D.maxStrength(bTag) : 3)) }]);
        });
        bOff.addEventListener("click", () => setRowTags(i, [primary]));
      }

      const clearBtn = el("button", { type: "button", class: "btn btn-ghost btn-sm", text: "Clear", disabled: !tags.length || !ok ? "" : null });
      const prevBtn = el("button", { type: "button", class: "btn btn-ghost btn-sm dir-preview-btn", text: "▶", "aria-label": "Preview sentence " + (i + 1) + " with its mood", title: "Preview this sentence with its mood", disabled: !ok ? "" : null });
      controls.push(el("span", { class: "dir-row-actions" }, clearBtn, prevBtn));

      const controlsWrap = el("div", { class: "dir-controls" }, ...controls);
      const warnEl = el("div", { class: "dir-row-warns", hidden: (rowWarns[i] || []).length ? null : "" });
      for (const w of rowWarns[i] || []) warnEl.append(el("div", { class: "dir-warn", text: w }));

      const row = el("div", { class: "dir-row" }, sent, controlsWrap, warnEl);

      sel.addEventListener("change", () => {
        if (!sel.value) { setRowTags(i, []); return; }
        const t = (vocab().tags || []).find((x) => x.name === sel.value);
        setRowTags(i, [{ name: sel.value, strength: primary && primary.name === sel.value ? primary.strength : 1 }]);
      });
      slider.addEventListener("input", () => {
        out.textContent = strengthLabel(+slider.value);
        if (primary) commitTags(i, [{ name: primary.name, strength: capStrength(+slider.value, sliderMax(pTag ? D.maxStrength(pTag) : 3)) }, ...(blend ? [blend] : [])]);
      });
      blendBtn.addEventListener("click", () => {
        const emotions = moodGroups(vocab(), ["emotion"], StyleUI.groupLabel)[0];
        const next = (emotions ? emotions.tags : []).find((t) => t.name !== primary.name);
        if (!next) return;
        setRowTags(i, [primary, { name: next.name, strength: 1 }]);
      });
      clearBtn.addEventListener("click", () => setRowTags(i, []));
      prevBtn.addEventListener("click", () => previewSentence(i, prevBtn));

      return row;
    }

    // Rows are addressed by their own span, not by setSentenceTags' index: the model splits with the
    // runtime default locale, the rows with the voice's — the index could land on another sentence.
    function applyRowTags(span, tags) {
      const sp = trimSpanEnd(doc.text, span);
      const at = (b) => b.kind === "sentence" && ((b.start === span.start && b.end === span.end) || (b.start === sp.start && b.end === sp.end));
      const bands = doc.bands.filter((b) => !at(b));
      if (tags && tags.length)
        bands.push({ id: "r" + ++rowSeq, kind: "sentence", start: sp.start, end: sp.end, tags: tags.map((t) => ({ name: t.name, strength: t.strength })) });
      bands.sort((a, b) => a.start - b.start || a.end - b.end);
      doc = { text: doc.text, bands };
    }
    let rowSeq = 0;

    // A structural change (mood, blend, clear): rebuild the rows.
    function setRowTags(i, tags) {
      const s = spans()[i];
      if (!s) return;
      applyRowTags(s, tags);
      renderRows();
      scheduleParse();
    }
    // A strength change only: keep the DOM (a dragged slider must not be replaced mid-drag).
    function commitTags(i, tags) {
      const s = spans()[i];
      if (!s) return;
      applyRowTags(s, tags);
      syncAdvanced();
      scheduleParse();
    }

    function syncAdvanced() {
      tagText.value = advancedText();
      rowErrs = doc.bands.length ? invalidMsgs() : [];
      drawWarns();
    }

    function drawWarns() {
      const kids = rowErrs.concat(nodeWarns).map((w) => el("div", { class: "dir-warn", text: w }));
      warnsHost.replaceChildren(...kids);
      warnsHost.hidden = kids.length === 0;
    }

    // ---- parse warnings from the node

    async function refreshWarnings() {
      const text = sendText();
      const mine = ++parseSeq;
      if (!text.includes("<")) { nodeWarns = []; rowWarns = []; clearRowWarnBoxes(); drawWarns(); return; }
      let d;
      try {
        const r = await fetch("/api/style/parse", {
          method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ text, voice: document.getElementById("gen-voice")?.value || "" }),
        });
        if (!r.ok) { let m = "the node did not answer"; try { const j = await r.json(); m = (j.error && (j.error.message || j.error)) || m; } catch (_) {} throw new Error(m); }
        d = await r.json();
      } catch (e) {
        if (mine !== parseSeq) return;
        nodeWarns = ["Could not check the tag text with the node: " + e.message];
        drawWarns();
        return;
      }
      if (mine !== parseSeq) return;
      const names = spans().map((s) => tagsForSpan(doc, s).map((t) => t.name));
      const ws = (d.warnings || []).slice();
      if (d.has_tags && !steerable()) ws.push("This voice cannot be steered: the tags are removed and not applied.");
      const assigned = assignWarnings(ws, names);
      rowWarns = assigned.byRow;
      nodeWarns = assigned.rest;
      for (let i = 0; i < rowsHost.children.length; i++) {
        const box = rowsHost.children[i].querySelector(".dir-row-warns");
        if (!box) continue;
        box.replaceChildren(...(rowWarns[i] || []).map((w) => el("div", { class: "dir-warn", text: w })));
        box.hidden = (rowWarns[i] || []).length === 0;
      }
      drawWarns();
    }
    function clearRowWarnBoxes() {
      for (const row of rowsHost.children) {
        const box = row.querySelector(".dir-row-warns");
        if (box) { box.replaceChildren(); box.hidden = true; }
      }
    }
    const scheduleParse = debounce(refreshWarnings, 450);

    // ---- textarea edits

    const renderSoon = debounce(renderRows, 180);

    ta.addEventListener("input", () => {
      if (tagEdit) { scheduleParse(); return; }
      const nv = ta.value;
      if (nv.includes("<") && doc.bands.length) { convertSoon(nv); return; }
      doc = D.rebase(doc, doc.text, nv);
      renderSoon();
      scheduleParse();
    });
    document.getElementById("gen-voice")?.addEventListener("change", () => { renderRows(); scheduleParse(); });

    // Tags typed in the plain text while rows hold moods: parse them on the node and fold them into
    // the layer instead of leaving two sources of truth. On failure the typed tags stay as they are
    // and the raw text is what gets sent — said out loud, never swallowed.
    const convertSoon = debounce(convertTypedTags, 550);
    let converting = false;
    async function convertTypedTags() {
      if (tagEdit || converting || !ta.value.includes("<")) return;
      converting = true;
      let d;
      try {
        const r = await fetch("/api/style/parse", {
          method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ text: ta.value, voice: document.getElementById("gen-voice")?.value || "" }),
        });
        if (!r.ok) { let m = "the node did not answer"; try { const j = await r.json(); m = (j.error && (j.error.message || j.error)) || m; } catch (_) {} throw new Error(m); }
        d = await r.json();
      } catch (e) {
        converting = false;
        wideWarns = ["Typed tags are kept as typed (they will be sent) because the node could not parse them: " + e.message];
        drawWarns();
        return;
      }
      converting = false;
      if (!d.has_tags) { doc = D.rebase(doc, doc.text, ta.value); renderRows(); scheduleParse(); return; }
      const lineUses = (d.uses || []).filter((u) => u.scope === "line");
      if (lineUses.length) {
        nodeWarns = ["Whole-line tags (" + lineUses.map((u) => u.name).join(", ") + ") cannot become a row, so the text is sent exactly as typed; set whole-line settings with the voice style editor instead."];
        drawWarns();
        return;
      }
      doc = applyParsedTags(doc, d, vocab());
      if (ta.value !== d.spoken) {
        const sel0 = ta.selectionStart, sel1 = ta.selectionEnd;
        ta.value = d.spoken;
        try { ta.setSelectionRange(Math.min(sel0, d.spoken.length), Math.min(sel1, d.spoken.length)); } catch (_) {}
      }
      doc = { text: ta.value, bands: doc.bands };
      renderRows();
      scheduleParse();
    }
    function note(msg) {
      const b = document.getElementById("banner-host");
      if (b && typeof banner === "function") banner("warn", msg);
    }

    // ---- Advanced: tag text

    copyBtn.addEventListener("click", async () => {
      const text = advancedText();
      copyBtn.disabled = true;
      try {
        if (navigator.clipboard && navigator.clipboard.writeText) await navigator.clipboard.writeText(text);
        else { tagText.removeAttribute("readonly"); tagText.select(); document.execCommand("copy"); tagText.setAttribute("readonly", ""); }
        copyBtn.textContent = "Copied";
        setTimeout(() => { copyBtn.textContent = "Copy"; copyBtn.disabled = false; }, 1200);
      } catch (_) {
        note("Copy failed — select the tag text and copy it manually.");
        copyBtn.disabled = false;
      }
    });

    editToggle.addEventListener("change", async () => {
      if (editToggle.checked) {
        tagEdit = true;
        ta.value = sendText();
        renderRows();
        scheduleParse();
        return;
      }
      const text = ta.value;
      editToggle.checked = true; // stay on until the conversion actually lands
      let d;
      try {
        const r = await fetch("/api/style/parse", {
          method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ text, voice: document.getElementById("gen-voice")?.value || "" }),
        });
        if (!r.ok) { let m = "the node did not answer"; try { const j = await r.json(); m = (j.error && (j.error.message || j.error)) || m; } catch (_) {} throw new Error(m); }
        d = await r.json();
      } catch (e) {
        note("Could not switch back to rows: " + e.message + " The text stays editable as tag text.");
        return;
      }
      const lineUses = (d.uses || []).filter((u) => u.scope === "line");
      if (lineUses.length) {
        nodeWarns = ["Whole-line tags (" + lineUses.map((u) => u.name).join(", ") + ") cannot become a row. Remove them or set them with the voice style editor, then switch back."];
        drawWarns();
        return;
      }
      doc = docFromTagText(d, vocab());
      doc = { text: d.spoken, bands: doc.bands };
      ta.value = doc.text;
      tagEdit = false;
      renderRows();
      scheduleParse();
    });

    // ---- one-sentence preview through the existing style-preview route

    async function previewSentence(i, btn) {
      const v = currentVoice();
      if (!v) { note("Pick a voice first."); return; }
      const s = spans()[i];
      if (!s) return;
      const mini = miniDoc(doc, s);
      const errs = D.validate(mini, vocab());
      if (errs.length) { note("Fix the rows first: " + errs[0]); return; }
      const text = D.serialize(mini, vocab());
      btn.disabled = true;
      const prev = btn.textContent;
      btn.textContent = "…";
      try {
        const r = await fetch("/api/style/preview", {
          method: "POST", headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ voice: v.id, text }),
        });
        if (!r.ok) { let m = "preview failed"; try { const j = await r.json(); m = (j.error && (j.error.message || j.error)) || m; } catch (_) {} throw new Error(m); }
        const url = URL.createObjectURL(await r.blob());
        if (typeof stopAudio === "function") stopAudio();
        const audio = new Audio(url);
        if (typeof state !== "undefined") { state.activeAudio = audio; state.activeVoiceId = v.id; }
        audio.addEventListener("ended", () => {
          URL.revokeObjectURL(url);
          if (typeof state !== "undefined" && state.activeAudio === audio) { state.activeAudio = null; state.activeVoiceId = null; }
        });
        await audio.play();
      } catch (e) {
        note("Preview failed: " + e.message);
      } finally {
        btn.textContent = prev;
        btn.disabled = !steerable();
      }
    }

    // ---- mirror strip, selection control, band editor

    function renderMirror() {
      if (tagEdit || !ta.value) { mirror.hidden = true; mirror.replaceChildren(); return; }
      const segs = [];
      for (const p of renderPieces(doc, vocab())) {
        if (!p.label) { segs.push(document.createTextNode(p.text)); continue; }
        const btn = el("button", {
          type: "button", class: "dir-band" + p.groups.map((g) => " g-" + g).join(""),
          text: p.text, title: p.label,
          "aria-label": "Edit mood band (" + p.label + ") on: " + truncateLabel(p.text, 60),
        });
        btn.addEventListener("click", () => openBandEditor(p));
        segs.push(btn);
      }
      mirror.replaceChildren(...segs);
      mirror.hidden = false;
    }

    function updateSelHint() {
      const r = !tagEdit && !converting ? codePointRange(ta.value, ta.selectionStart, ta.selectionEnd) : null;
      if (!r) { mirrorHint.hidden = true; return; }
      const spoken = Array.from(ta.value).slice(r.start, r.end).join("");
      if (!spoken.trim()) { mirrorHint.hidden = true; return; }
      selText.textContent = "Selection: " + truncateLabel(spoken, 46);
      const v = currentVoice();
      addSelBtn.disabled = !v || !steerable();
      addSelBtn.title = !v ? "Pick a voice first." : !steerable() ? "This voice cannot be steered." : "";
      mirrorHint.hidden = false;
    }

    ta.addEventListener("selectionchange", updateSelHint);
    ta.addEventListener("keyup", updateSelHint);
    ta.addEventListener("mouseup", updateSelHint);
    ta.addEventListener("blur", () => setTimeout(updateSelHint, 0));
    addSelBtn.addEventListener("click", () => {
      const r = codePointRange(ta.value, ta.selectionStart, ta.selectionEnd);
      if (!r) { note("Select the words to direct first."); return; }
      openBandEditor({ start: r.start, end: r.end, text: Array.from(ta.value).slice(r.start, r.end).join(""), label: "", id: null });
    });

    let editor = null;
    let edSeq = 0;

    function closeBandEditor() {
      editor = null;
      bandEd.hidden = true;
      bandEd.replaceChildren();
    }

    function openBandEditor(piece) {
      // A mirror segment may be a piece of a larger band (a sentence boundary cut it): anchor on
      // the whole band when one covers the piece, on the piece itself for a fresh selection.
      const band = doc.bands.find((b) => b.kind === "range" && b.start <= piece.start && piece.end <= b.end);
      const anch = { id: band ? band.id : null, start: band ? band.start : piece.start, end: band ? band.end : piece.end, text: doc.text };
      const seed = tagsAt(doc, anch.start, anch.end);
      closeBandEditor();
      const eid = "dir-band-" + ++edSeq;
      let tags = seed.map((t) => ({ name: t.name, strength: t.strength }));
      let uid = 0;
      for (const t of tags) t._u = ++uid;
      const text = Array.from(doc.text).slice(anch.start, anch.end).join("");

      const title = el("div", { class: "dir-band-title", text: seed.length ? "Edit highlight" : "Add mood to selection" });
      const quote = el("div", { class: "dir-band-quote", text: truncateLabel(text, 120) });

      const sel = el("select", { class: "dir-mood", id: eid + "-mood", "aria-label": "Mood for the highlight" });
      sel.append(el("option", { value: "", text: "None" }));
      for (const g of moodGroups(vocab(), StyleUI.groupOrder().filter((g) => g !== "line"), StyleUI.groupLabel)) {
        const og = el("optgroup", { label: g.label });
        for (const t of g.tags) og.append(el("option", { value: t.name, text: t.label || t.name, title: t.description || "" }));
        sel.append(og);
      }
      const info = (name) => (vocab().tags || []).find((t) => t.name === name) || null;
      const findTag = (name) => tags.find((t) => t.name === name) || null;
      const prim = () => (tags.length ? tags[0] : null);
      const blendTag = () => {
        const p = prim();
        const b = tags.length > 1 && groupOf(vocab(), tags[1].name) === "emotion" && (!p || p.name !== tags[1].name) ? tags[1] : null;
        return b;
      };
      const without = (names) => { tags = tags.filter((t) => !names.includes(t.name)); };
      const setStrength = (name, s) => {
        const t = findTag(name);
        if (!t) return;
        const tg = info(name);
        t.strength = capStrength(s, sliderMax(tg ? D.maxStrength(tg) : 3));
      };

      const body = el("div", { class: "dir-band-controls" });
      const out = el("output", { class: "dir-out" });
      const slider = el("input", { type: "range", class: "dir-str", min: "0.25", max: "3", step: "0.25", value: "1", "aria-label": "Intensity of the highlight mood", disabled: "" });
      const sliderLbl = el("label", { for: eid + "-mood", text: "Mood" });

      function ctrlRow(main, extra) {
        const row = el("div", { class: "dir-band-row" });
        for (const c of [sliderLbl, main, slider, out, ...(extra || [])]) if (c) row.append(c);
        return row;
      }

      const blendBtn = el("button", { type: "button", class: "btn btn-ghost btn-sm", text: "Blend" });
      const chipsWrap = el("div", { class: "dir-chips" });

      function setPrimary(name) {
        const g = groupOf(vocab(), name);
        tags = tags.filter((t) => t.name !== name && (g ? groupOf(vocab(), t.name) !== g : true));
        tags.unshift({ name, strength: 1, _u: ++uid });
      }

      function renderBody() {
        const p = prim();
        sel.value = p ? p.name : "";
        body.replaceChildren();
        const pTag = p ? info(p.name) : null;
        const max = sliderMax(pTag ? D.maxStrength(pTag) : 3);
        slider.max = String(max);
        slider.value = String(p ? capStrength(p.strength, max) : 1);
        slider.disabled = !p;
        out.textContent = strengthLabel(p ? p.strength : 1);
        const rows = [ctrlRow(sel, [blendBtn])];
        const bl = blendTag();
        if (p && groupOf(vocab(), p.name) === "emotion" && !bl) blendBtn.hidden = false;
        else blendBtn.hidden = true;
        if (bl) {
          const bTag = info(bl.name);
          const bSel = el("select", { class: "dir-mood", "aria-label": "Blend emotion for the highlight" });
          const emotions = moodGroups(vocab(), ["emotion"], StyleUI.groupLabel)[0];
          for (const t of (emotions ? emotions.tags : []).filter((t) => t.name !== p.name))
            bSel.append(el("option", { value: t.name, text: t.label || t.name, title: t.description || "" }));
          bSel.value = bl.name;
          const bOut = el("output", { class: "dir-out", text: strengthLabel(bl.strength) });
          const bMax = sliderMax(bTag ? D.maxStrength(bTag) : 3);
          const bSlider = el("input", { type: "range", class: "dir-str", min: "0.25", max: String(bMax), step: "0.25", value: String(capStrength(bl.strength, bMax)), "aria-label": "Intensity of the blend" });
          bSel.addEventListener("change", () => {
            if (!bSel.value) return;
            without([bSel.value]);
            tags[1] = { name: bSel.value, strength: 1, _u: ++uid };
            renderBody();
          });
          bSlider.addEventListener("input", () => {
            bOut.textContent = strengthLabel(+bSlider.value);
            setStrength(bl.name, +bSlider.value);
          });
          const bOff = el("button", { type: "button", class: "btn-icon", "aria-label": "Remove the blend", text: "✕" });
          bOff.addEventListener("click", () => { without([bl.name]); renderBody(); });
          rows.push(el("div", { class: "dir-band-row" }, el("span", { class: "dir-blend-sep", "aria-hidden": "true", text: "+" }), bSel, bSlider, bOut, bOff));
        }
        const pg = p ? groupOf(vocab(), p.name) : null;
        chipsWrap.replaceChildren();
        for (const g of moodGroups(vocab(), StyleUI.groupOrder().filter((g) => g !== "line" && g !== pg), StyleUI.groupLabel)) {
          chipsWrap.append(el("span", { class: "dir-chip-group-label", text: g.label }));
          for (const t of g.tags) {
            const on = findTag(t.name);
            const chip = el("button", { type: "button", class: "btn btn-ghost btn-sm dir-chip" + (on ? " on" : ""), text: t.label || t.name, "aria-pressed": on ? "true" : "false", title: t.description || "" });
            chip.addEventListener("click", () => {
              if (findTag(t.name)) without([t.name]);
              else tags.push({ name: t.name, strength: 1, _u: ++uid });
              renderBody();
            });
            chipsWrap.append(chip);
          }
        }
        if (chipsWrap.children.length) rows.push(chipsWrap);
        for (const r of rows) body.append(r);
        applyBtn.disabled = (!tags.length && !seed.length) || !steerable();
        removeBtn.hidden = !seed.length;
      }

      sel.addEventListener("change", () => {
        if (!sel.value) { tags = tags.slice(1); renderBody(); return; }
        const p = prim();
        const keep = p && p.name === sel.value ? p.strength : 1;
        setPrimary(sel.value);
        tags[0].strength = keep;
        renderBody();
      });
      slider.addEventListener("input", () => {
        out.textContent = strengthLabel(+slider.value);
        const p = prim();
        if (p) setStrength(p.name, +slider.value);
      });
      blendBtn.addEventListener("click", () => {
        const p = prim();
        if (!p) return;
        const emotions = moodGroups(vocab(), ["emotion"], StyleUI.groupLabel)[0];
        const next = (emotions ? emotions.tags : []).find((t) => t.name !== p.name);
        if (!next) return;
        tags.splice(1, 0, { name: next.name, strength: 1, _u: ++uid });
        renderBody();
      });

      const applyBtn = el("button", { type: "button", class: "btn btn-primary btn-sm", text: seed.length ? "Apply" : "Add" });
      const removeBtn = el("button", { type: "button", class: "btn btn-coral btn-sm", text: "Remove" });
      const cancelBtn = el("button", { type: "button", class: "btn btn-ghost btn-sm", text: "Cancel" });
      applyBtn.addEventListener("click", () => {
        if (!editor) return;
        if (doc.text !== anch.text) {
          closeBandEditor();
          note("The band moved while you typed, so the edit was dropped. Click the band again.");
          return;
        }
        const list = tags.map((t) => ({ name: t.name, strength: t.strength }));
        if (!list.length && !seed.length) return;
        doc = commitHighlight(doc, anch, list, vocab());
        const errs = D.validate(doc, vocab());
        renderRows();
        closeBandEditor();
        scheduleParse();
        if (errs.length) note("Highlight applied, but the layer is not valid: " + errs[0]);
      });
      removeBtn.addEventListener("click", () => {
        if (!editor) return;
        if (doc.text !== anch.text) {
          closeBandEditor();
          note("The band moved while you typed, so the removal was dropped. Click the band again.");
          return;
        }
        doc = commitHighlight(doc, anch, [], vocab());
        renderRows();
        closeBandEditor();
        scheduleParse();
      });
      cancelBtn.addEventListener("click", closeBandEditor);

      bandEd.append(title, quote, body, el("div", { class: "dir-band-tools" }, applyBtn, removeBtn, cancelBtn));
      editor = { anch, id: eid };
      bandEd.hidden = false;
      renderBody();
      sel.focus();
    }

    // ---- what Generate sends

    global.DirectionUI = {
      textForSend() {
        const st = {
          mounted: true, tagEdit,
          hasBands: doc.bands.length > 0,
          invalid: doc.bands.length > 0 && invalidMsgs().length > 0,
          typedTags: !tagEdit && doc.bands.length > 0 && ta.value.includes("<"),
        };
        if (sendUsesRaw(st)) {
          if (st.invalid) note("The direction rows are not valid, so the plain text is sent instead: " + invalidMsgs()[0]);
          return ta.value.trim();
        }
        const out = serialized().trim();
        return out || ta.value.trim();
      },
    };

    renderRows();
    refreshWarnings();
  }

  initUI();
})(typeof window !== "undefined" ? window : globalThis);
