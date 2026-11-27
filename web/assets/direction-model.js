// Direction model: the style layer over clean text.
//
// Pure JS, no DOM, no fetch, no dependencies. Classic script: exports window.Direction, and module.exports under node so `node --test` can load it.
// Offsets are Unicode code points (Array.from), never UTF-16 indices, to match the uses[].start/end of POST /api/style/parse.
(function (global) {
  "use strict";

  let seq = 0;
  const newId = () => "b" + ++seq;

  const cps = (s) => Array.from(s);
  const cpLen = (s) => {
    let n = 0;
    for (const _ of s) n++;
    return n;
  };

  const idxCache = new WeakMap();
  function index(vocab) {
    if (!vocab) return new Map();
    let m = idxCache.get(vocab);
    if (!m) {
      m = new Map();
      (vocab.tags || []).forEach((t, i) => m.set(t.name, { tag: t, order: i }));
      idxCache.set(vocab, m);
    }
    return m;
  }
  const groupOf = (vocab, name) => {
    const info = index(vocab).get(name);
    return info ? info.tag.group : undefined;
  };
  const orderOf = (vocab, name) => {
    const info = index(vocab).get(name);
    return info ? info.order : Number.MAX_SAFE_INTEGER;
  };
  const sortTags = (list, vocab) => list.slice().sort((a, b) => orderOf(vocab, a.name) - orderOf(vocab, b.name));

  // ---------------------------------------------------------------- validate

  function bandLabel(b, i) {
    const first = (b.tags || [])[0];
    return first ? 'band "' + first.name + '" at ' + b.start + "-" + b.end : "band " + (i + 1) + " at " + b.start + "-" + b.end;
  }

  function validate(doc, vocab) {
    const msgs = [];
    const idx = index(vocab);
    const len = cpLen(doc.text || "");
    const byKind = new Map();
    (doc.bands || []).forEach((b, i) => {
      const label = bandLabel(b, i);
      if (!Number.isInteger(b.start) || !Number.isInteger(b.end) || b.start < 0 || b.end > len || b.start >= b.end)
        msgs.push(label + ": " + b.start + "-" + b.end + " is not a range of the text (0-" + len + ", start before end).");
      if (!byKind.has(b.kind)) byKind.set(b.kind, []);
      byKind.get(b.kind).push(b);
      let emotions = 0;
      (b.tags || []).forEach((t) => {
        const info = idx.get(t.name);
        if (!info) {
          msgs.push('Tag "' + t.name + '" (' + label + ") is not in the vocabulary.");
          return;
        }
        if (info.tag.scope === "line")
          msgs.push('Tag "' + t.name + '" is a whole-line setting: it belongs to the line controls, never to a band.');
        if (info.tag.group === "emotion") emotions++;
        const s = t.strength;
        if (typeof s !== "number" || !Number.isFinite(s) || s === 0 || Math.abs(s) > 3)
          msgs.push('Strength of "' + t.name + '" on ' + label + " must be a number greater than 0 and at most 3.");
        else if (s < 0 && !info.tag.bipolar)
          msgs.push('Tag "' + t.name + '" on ' + label + " cannot be negative; it is not bipolar.");
      });
      if (emotions > 2) msgs.push(label + " has " + emotions + " emotions; a band carries at most two emotions.");
    });
    for (const list of byKind.values()) {
      let unsorted = false;
      for (let i = 1; i < list.length; i++) if (list[i].start < list[i - 1].start) unsorted = true;
      if (unsorted) {
        msgs.push("Bands must be sorted by start.");
        continue;
      }
      for (let i = 1; i < list.length; i++)
        if (list[i].start < list[i - 1].end) {
          msgs.push(bandLabel(list[i - 1], i - 1) + " overlaps " + bandLabel(list[i], i) + "; bands of one kind never overlap.");
          break;
        }
    }
    return msgs;
  }

  // ---------------------------------------------------------------- flatten + serialize

  // A highlight's emotion replaces the sentence's there; everything else (delivery, mood, style) adds,
  // and the highlight's strength wins for a tag both bands carry.
  function mergeFor(covering, vocab) {
    const sent = covering.find((b) => b.kind === "sentence");
    const range = covering.find((b) => b.kind === "range");
    let list = sent ? sent.tags.map((t) => ({ name: t.name, strength: t.strength })) : [];
    if (range) {
      if (range.tags.some((t) => groupOf(vocab, t.name) === "emotion"))
        list = list.filter((t) => groupOf(vocab, t.name) !== "emotion");
      range.tags.forEach((t) => {
        const at = list.findIndex((x) => x.name === t.name);
        if (at >= 0) list[at] = { name: t.name, strength: t.strength };
        else list.push({ name: t.name, strength: t.strength });
      });
    }
    return sortTags(list, vocab);
  }

  function flatten(doc, vocab) {
    const chars = cps(doc.text || "");
    const bounds = new Set([0, chars.length]);
    (doc.bands || []).forEach((b) => {
      bounds.add(b.start);
      bounds.add(b.end);
    });
    const cuts = [...bounds].filter((x) => x >= 0 && x <= chars.length).sort((a, b) => a - b);
    const pieces = [];
    for (let i = 0; i < cuts.length - 1; i++) {
      const start = cuts[i];
      const end = cuts[i + 1];
      if (end <= start) continue;
      const covering = (doc.bands || []).filter((b) => b.start <= start && end <= b.end);
      pieces.push({ start, end, text: chars.slice(start, end).join(""), tags: mergeFor(covering, vocab) });
    }
    return pieces;
  }

  const escapeText = (t) => t.replace(/</g, "\\<");
  const tagStr = (t) => (t.strength === 1 ? t.name : t.name + ":" + String(t.strength));

  function serialize(doc, vocab) {
    let out = "";
    for (const p of flatten(doc, vocab)) {
      if (!p.tags.length) {
        out += escapeText(p.text);
        continue;
      }
      let body = escapeText(p.text);
      for (let i = p.tags.length - 1; i >= 0; i--) {
        const ts = tagStr(p.tags[i]);
        body = "<" + ts + ">" + body + "</" + p.tags[i].name + ">"; // a closing tag never carries a strength (the node warns)
      }
      out += body;
    }
    return out;
  }

  // ---------------------------------------------------------------- parseTagText (local mirror of the node's parser, for tests and round trips)

  const tagBody = /^(\/?)([A-Za-z][A-Za-z0-9_-]*)?(?::([+-]?[0-9]*\.?[0-9]+))?$/;

  function parseTagText(text, vocab) {
    const idx = index(vocab);
    const inArr = cps(text);
    const out = [];
    const uses = [];
    const warnings = [];
    const stack = [];
    for (let i = 0; i < inArr.length; i++) {
      const c = inArr[i];
      if (c === "\\" && inArr[i + 1] === "<") {
        out.push("<");
        i++;
        continue;
      }
      if (c !== "<") {
        out.push(c);
        continue;
      }
      let end = -1;
      for (let j = i + 1; j < inArr.length && j <= i + 40; j++) {
        if (inArr[j] === ">") {
          end = j;
          break;
        }
        if (inArr[j] === "<") break;
      }
      if (end < 0) {
        out.push(c);
        continue;
      }
      const m = tagBody.exec(inArr.slice(i + 1, end).join(""));
      if (!m) {
        out.push(c);
        continue;
      }
      const closing = m[1] === "/";
      const name = m[2] || "";
      if (closing) {
        if (!stack.length) warnings.push("</" + bodyText(m) + "> closes nothing");
        else stack.pop().end = out.length;
        i = end;
        continue;
      }
      if (!name) {
        warnings.push("<> is not a tag; the text is kept as written");
        out.push(c);
        continue;
      }
      const info = idx.get(name);
      if (!info) {
        out.push(c);
        continue;
      }
      const u = { name, strength: m[3] ? parseFloat(m[3]) : 1, scope: info.tag.scope, start: out.length, end: -1, open: false };
      uses.push(u);
      if (info.tag.scope === "line") u.end = out.length;
      else stack.push(u);
      i = end;
      continue;
    }
    for (const u of uses)
      if (u.end < 0) {
        u.end = out.length;
        u.open = true;
      }
    const spoken = out.join("");
    return { spoken, has_tags: uses.length > 0, uses, warnings };
  }

  const bodyText = (m) => (m[2] || "") + (m[3] || "");

  // ---------------------------------------------------------------- parseToDoc

  function parseToDoc(parseResult, vocab) {
    const idx = index(vocab);
    const doc = { text: parseResult.spoken, bands: [] };
    const byRange = new Map();
    (parseResult.uses || []).forEach((u) => {
      const info = idx.get(u.name);
      if (!info || info.tag.scope === "line") return;
      const end = u.end;
      if (!(end > u.start)) return;
      const key = u.start + ":" + end;
      let b = byRange.get(key);
      if (!b) {
        b = { id: newId(), kind: "range", start: u.start, end, tags: [] };
        byRange.set(key, b);
        doc.bands.push(b);
      }
      if (!b.tags.some((t) => t.name === u.name)) b.tags.push({ name: u.name, strength: u.strength });
    });
    doc.bands.forEach((b) => (b.tags = sortTags(b.tags, vocab)));
    doc.bands.sort((a, b) => a.start - b.start || a.end - b.end);
    return doc;
  }

  function normalizeDoc(doc, vocab) {
    const bands = (doc.bands || []).map((b) => ({
      id: b.id,
      kind: b.kind,
      start: b.start,
      end: b.end,
      tags: vocab ? sortTags(b.tags, vocab) : b.tags.map((t) => ({ ...t })),
    }));
    bands.sort((a, b) => a.start - b.start || a.end - b.end || (a.kind < b.kind ? -1 : a.kind > b.kind ? 1 : 0));
    return { text: doc.text, bands };
  }

  // ---------------------------------------------------------------- rebase

  function rebase(doc, oldText, newText) {
    const o = cps(oldText);
    const n = cps(newText);
    let p = 0;
    while (p < o.length && p < n.length && o[p] === n[p]) p++;
    let s = 0;
    while (s < o.length - p && s < n.length - p && o[o.length - 1 - s] === n[n.length - 1 - s]) s++;
    const rStartOld = p;
    const rEndOld = o.length - s;
    const rStartNew = p;
    const delta = n.length - o.length;
    const map = (x) => (x <= rStartOld ? x : x >= rEndOld ? x + delta : rStartNew);
    const bands = [];
    for (const b of doc.bands) {
      const kept = Math.max(0, Math.min(b.end, rStartOld) - b.start) + Math.max(0, b.end - Math.max(b.start, rEndOld));
      if (kept <= 0) continue;
      const start = map(b.start);
      const end = map(b.end);
      if (end - start <= 0) continue;
      bands.push({ id: b.id, kind: b.kind, start, end, tags: b.tags.map((t) => ({ ...t })) });
    }
    return { text: newText, bands };
  }

  // ---------------------------------------------------------------- splitSentences

  const SENTENCE_RE = /[^.!?。！？\s][^.!?。！？]*[.!?。！？]*/gu;

  function splitSentences(text, locale) {
    const len = cpLen(text);
    if (len === 0) return [{ start: 0, end: 0 }];
    if (typeof Intl !== "undefined" && Intl.Segmenter) {
      try {
        const seg = new Intl.Segmenter(locale, { granularity: "sentence" });
        const out = [];
        for (const s of seg.segment(text)) {
          if (s.segment_type && s.segment_type !== "sentence") continue;
          const start = cpLen(text.slice(0, s.index));
          const end = start + cpLen(s.segment);
          if (end > start) out.push({ start, end });
        }
        if (out.length) return out;
        return [{ start: 0, end: len }];
      } catch (err) {
        // a locale the runtime's ICU data refuses: fall back to the regex below
      }
    }
    const out = [];
    let lastEnd = 0;
    for (const m of text.matchAll(SENTENCE_RE)) {
      const start = cpLen(text.slice(0, m.index));
      const end = start + cpLen(m[0]);
      out.push({ start, end });
      lastEnd = end;
    }
    if (!out.length) return [{ start: 0, end: len }];
    if (lastEnd < len) out.push({ start: lastEnd, end: len });
    return out;
  }

  // ---------------------------------------------------------------- upsertRange + setSentenceTags

  const sameTags = (a, b) => a.length === b.length && a.every((t, i) => t.name === b[i].name && t.strength === b[i].strength);

  function upsertRange(doc, start, end, tags) {
    const len = cpLen(doc.text);
    const s = Math.max(0, Math.min(start, len));
    const e = Math.min(end, len);
    if (!(e > s)) return { text: doc.text, bands: (doc.bands || []).map((b) => ({ ...b })) };
    const rest = [];
    for (const b of doc.bands || []) {
      if (b.kind !== "range" || b.end <= s || b.start >= e) {
        rest.push({ ...b });
        continue;
      }
      if (b.start < s) rest.push({ id: b.id, kind: b.kind, start: b.start, end: s, tags: b.tags.map((t) => ({ ...t })) });
      if (b.end > e) rest.push({ id: newId(), kind: b.kind, start: e, end: b.end, tags: b.tags.map((t) => ({ ...t })) });
    }
    const list = tags || [];
    if (list.length)
      rest.push({ id: newId(), kind: "range", start: s, end: e, tags: list.map((t) => ({ name: t.name, strength: t.strength })) });
    rest.sort((a, b) => a.start - b.start || a.end - b.end);
    const merged = [];
    for (const b of rest) {
      const prev = merged[merged.length - 1];
      if (prev && prev.kind === b.kind && prev.end === b.start && sameTags(prev.tags, b.tags)) prev.end = b.end;
      else merged.push(b);
    }
    return { text: doc.text, bands: merged };
  }

  function setSentenceTags(doc, idx, tags) {
    const spans = splitSentences(doc.text);
    const copy = () => ({ text: doc.text, bands: (doc.bands || []).map((b) => ({ ...b })) });
    if (!(typeof idx === "number" && idx >= 0 && idx < spans.length)) return copy();
    const sp = spans[idx];
    const bands = (doc.bands || []).filter((b) => !(b.kind === "sentence" && b.start === sp.start && b.end === sp.end));
    if (tags && tags.length)
      bands.push({ id: newId(), kind: "sentence", start: sp.start, end: sp.end, tags: tags.map((t) => ({ name: t.name, strength: t.strength })) });
    bands.sort((a, b) => a.start - b.start || a.end - b.end);
    return { text: doc.text, bands };
  }

  // The largest strength the node accepts for a tag: its ceiling as a multiple of its calibrated default (happy 1.5, lively 2), at most 3. UI sliders use it.
  function maxStrength(tag) {
    if (!tag || !(tag.default > 0) || !(tag.ceiling > 0)) return 3;
    return Math.min(3, Math.round((tag.ceiling / tag.default) * 100) / 100);
  }

  const Direction = {
    validate,
    serialize,
    parseToDoc,
    rebase,
    splitSentences,
    upsertRange,
    setSentenceTags,
    flatten,
    maxStrength,
    normalizeDoc,
    parseTagText,
  };

  if (typeof module !== "undefined" && module.exports) module.exports = Direction;
  if (typeof window !== "undefined") window.Direction = Direction;
})(typeof window !== "undefined" ? window : globalThis);
