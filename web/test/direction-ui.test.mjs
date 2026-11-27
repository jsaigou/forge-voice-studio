import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const Pure = require("../assets/direction.js");
const D = require("../assets/direction-model.js");
const vocab = JSON.parse(require("node:fs").readFileSync(new URL("./vocab.fixture.json", import.meta.url), "utf8"));

test("strengthLabel is xN.N with two decimals only when needed", () => {
  assert.equal(Pure.strengthLabel(1), "x1.0");
  assert.equal(Pure.strengthLabel(0.25), "x0.25");
  assert.equal(Pure.strengthLabel(1.5), "x1.5");
  assert.equal(Pure.strengthLabel(2.75), "x2.75");
  assert.equal(Pure.strengthLabel(undefined), "x1.0");
});

test("truncateLabel counts code points, not UTF-16 units", () => {
  assert.equal(Pure.truncateLabel("hello", 46), "hello");
  assert.equal(Pure.truncateLabel("😀".repeat(10), 5), "😀😀😀😀…");
  assert.equal(Pure.truncateLabel("hello", 1), "h…");
});

test("moodGroups follows the palette order and drops line-scope tags", () => {
  const order = ["emotion", "style", "mood", "delivery", "line"];
  const label = (g) => g.toUpperCase();
  const gs = Pure.moodGroups(vocab, order, label);
  assert.deepEqual(gs.map((g) => g.group), ["emotion", "style", "mood", "delivery"]);
  assert.deepEqual(gs.map((g) => g.label), ["EMOTION", "STYLE", "MOOD", "DELIVERY"]);
  assert.equal(gs[0].tags.length, 4);
  assert.ok(!gs.some((g) => g.tags.some((t) => t.scope === "line")));
});

test("slider max floors to the 0.25 step and respects the 3x model cap", () => {
  assert.equal(Pure.sliderMax(1.5), 1.5);
  assert.equal(Pure.sliderMax(2), 2);
  assert.equal(Pure.sliderMax(D.maxStrength({ default: 3, ceiling: 8 })), 2.5);
  assert.equal(Pure.sliderMax(2.9), 2.75);
  assert.equal(Pure.sliderMax(0.1), 0.25);
  assert.equal(Pure.sliderMax(undefined), 3);
  assert.equal(Pure.capStrength(5, 2), 2);
  assert.equal(Pure.capStrength(0, 2), 0.25);
  assert.equal(Pure.capStrength(1.25, 3), 1.25);
});

test("assignWarnings attributes a warning to the single matching row only", () => {
  const { byRow, rest } = Pure.assignWarnings(
    ["tag happy is provisional", "two tags overlap oddly here", "sad is provisional"],
    [["sad", "loud"], ["happy"], []],
  );
  assert.deepEqual(byRow[0], ["sad is provisional"]);
  assert.deepEqual(byRow[1], ["tag happy is provisional"]);
  assert.deepEqual(byRow[2], []);
  assert.deepEqual(rest, ["two tags overlap oddly here"]);
});

test("tagsForSpan reads the sentence band at exactly that span", () => {
  const doc = { text: "A. B.", bands: [{ id: "b1", kind: "sentence", start: 0, end: 2, tags: [{ name: "happy", strength: 1 }] }] };
  assert.deepEqual(Pure.tagsForSpan(doc, { start: 0, end: 2 }), [{ name: "happy", strength: 1 }]);
  assert.deepEqual(Pure.tagsForSpan(doc, { start: 3, end: 5 }), []);
});

test("a parsed tag covering exactly one sentence becomes a row, not a highlight", () => {
  const spans = D.splitSentences("I'm so happy for you. Really?");
  const doc = { text: "I'm so happy for you. Really?", bands: [{ id: "b1", kind: "range", start: 0, end: 22, tags: [{ name: "happy", strength: 1 }] }] };
  const out = Pure.tagSentenceSpans(doc, spans);
  assert.equal(out.bands[0].kind, "sentence");
  const stillRange = Pure.tagSentenceSpans({ text: "Really?", bands: [{ id: "b2", kind: "range", start: 0, end: 3, tags: [{ name: "em", strength: 1 }] }] }, D.splitSentences("Really?"));
  assert.equal(stillRange.bands[0].kind, "range");
});

test("applyParsedTags keeps untouched row moods and folds typed tags in", () => {
  const text = "First one. Second two.";
  const spans = D.splitSentences(text);
  const doc = {
    text,
    bands: [{ id: "b1", kind: "sentence", start: spans[1].start, end: spans[1].end, tags: [{ name: "loud", strength: 1 }] }],
  };
  const parsed = {
    spoken: text,
    has_tags: true,
    uses: [{ name: "em", strength: 2, scope: "span", start: spans[0].start, end: spans[0].end }],
    warnings: [],
  };
  const out = Pure.applyParsedTags(doc, parsed, vocab);
  const after = D.splitSentences(out.text);
  assert.deepEqual(Pure.tagsForSpan(out, after[0]), [{ name: "em", strength: 2 }], "the typed tag landed on row 1 as a row mood");
  assert.deepEqual(Pure.tagsForSpan(out, after[1]), [{ name: "loud", strength: 1 }], "row 2's loud mood survived the conversion");
  assert.deepEqual(D.validate(out, vocab), []);
});

test("applyParsedTags: a typed tag on a tagged sentence replaces that row's mood", () => {
  const text = "One more time. Again!";
  const spans = D.splitSentences(text);
  const doc = { text, bands: [{ id: "b1", kind: "sentence", start: spans[0].start, end: spans[0].end, tags: [{ name: "sad", strength: 1 }] }] };
  const parsed = {
    spoken: text,
    has_tags: true,
    uses: [{ name: "happy", strength: 1, scope: "span", start: spans[0].start, end: spans[0].end }],
    warnings: [],
  };
  const out = Pure.applyParsedTags(doc, parsed, vocab);
  assert.deepEqual(Pure.tagsForSpan(out, spans[0]), [{ name: "happy", strength: 1 }]);
  assert.equal(out.bands.filter((b) => b.tags.some((t) => t.name === "sad")).length, 0);
});

test("a full-replace conversion (Edit as tags off) drops what the user deleted", () => {
  const text = "One more time. Again!";
  const spans = D.splitSentences(text);
  const parsed = {
    spoken: text,
    has_tags: true,
    uses: [{ name: "happy", strength: 1, scope: "span", start: spans[0].start, end: spans[0].end }],
    warnings: [],
  };
  const doc = Pure.docFromTagText(parsed, vocab);
  assert.equal(doc.text, text);
  assert.equal(doc.bands.length, 1);
  assert.equal(doc.bands[0].kind, "sentence");
  assert.deepEqual(D.validate(doc, vocab), []);
});

test("miniDoc slices the text and clamps bands for one sentence's preview", () => {
  const text = "Alpha beta. Gamma done!";
  const spans = D.splitSentences(text);
  const doc = {
    text,
    bands: [
      { id: "b1", kind: "sentence", start: 0, end: 11, tags: [{ name: "happy", strength: 1 }] },
      { id: "b2", kind: "range", start: 12, end: 17, tags: [{ name: "em", strength: 2 }] },
      { id: "b3", kind: "sentence", start: 5, end: 14, tags: [{ name: "loud", strength: 1 }] },
    ],
  };
  const mini = Pure.miniDoc(doc, spans[1]);
  assert.equal(mini.text, "Gamma done!");
  const row = mini.bands.find((b) => b.id === "b3");
  assert.equal(row.kind, "sentence", "a sentence band clamped in stays a sentence band");
  const em = mini.bands.find((b) => b.id === "b2");
  assert.deepEqual([em.start, em.end], [0, 5]);
  const loud = mini.bands.find((b) => b.id === "b3");
  assert.deepEqual([loud.start, loud.end], [0, 2]);
  assert.deepEqual(D.validate(mini, vocab), []);
});

test("sendUsesRaw covers every raw-text fallback", () => {
  assert.equal(Pure.sendUsesRaw({ mounted: false }), true);
  assert.equal(Pure.sendUsesRaw({ mounted: true, tagEdit: true, hasBands: true }), true);
  assert.equal(Pure.sendUsesRaw({ mounted: true, hasBands: false }), true);
  assert.equal(Pure.sendUsesRaw({ mounted: true, hasBands: true, invalid: true }), true);
  assert.equal(Pure.sendUsesRaw({ mounted: true, hasBands: true, typedTags: true }), true);
  assert.equal(Pure.sendUsesRaw({ mounted: true, hasBands: true }), false);
});

test("direction.js loads under node without a DOM and exposes only pure logic", () => {
  for (const k of ["strengthLabel", "truncateLabel", "moodGroups", "capStrength", "sliderMax", "assignWarnings", "tagsForSpan", "tagSentenceSpans", "applyParsedTags", "docFromTagText", "miniDoc", "sendUsesRaw",
    "trimSpanEnd", "codePointRange", "tagLabel", "renderPieces", "primaryTags", "tagsAt", "commitHighlight"])
    assert.equal(typeof Pure[k], "function", k);
});

// ---------------------------------------------------------------- highlight bands

test("codePointRange converts a UTF-16 textarea selection to code-point offsets", () => {
  const t = "a😀b";
  assert.deepEqual(Pure.codePointRange(t, 1, 3), { start: 1, end: 2 });
  assert.deepEqual(Pure.codePointRange(t, 0, 4), { start: 0, end: 3 });
  assert.deepEqual(Pure.codePointRange("こんにちは。", 2, 5), { start: 2, end: 5 });
  assert.equal(Pure.codePointRange(t, 2, 2), null);
  assert.equal(Pure.codePointRange(t, 3, 1), null);
  assert.deepEqual(Pure.codePointRange("abc", -5, 99), { start: 0, end: 3 });
});

test("tagLabel writes every band as text with its strengths, xN.N style", () => {
  assert.equal(Pure.tagLabel([{ name: "happy", strength: 1 }]), "happy");
  assert.equal(Pure.tagLabel([{ name: "happy", strength: 1.5 }, { name: "whisper", strength: 1 }]), "happy x1.5 + whisper");
  assert.equal(Pure.tagLabel([]), "");
});

test("renderPieces mirrors the serialiser's pieces with groups and a text label", () => {
  const text = "The morning mist lifts. Later it clears.";
  const spans = D.splitSentences(text);
  let doc = { text, bands: [] };
  doc = D.setSentenceTags(doc, 0, [{ name: "happy", strength: 1 }]);
  doc = D.upsertRange(doc, 19, 23, [{ name: "whisper", strength: 1 }]);
  const pieces = Pure.renderPieces(doc, vocab);
  assert.ok(pieces.length >= 3);
  const tagged = pieces.filter((p) => p.label);
  assert.ok(tagged.length >= 2);
  const emo = tagged.find((p) => p.groups.length === 1 && p.groups[0] === "emotion");
  assert.ok(emo);
  assert.equal(Pure.tagLabel([{ name: "happy", strength: 1 }]), emo.label);
  const both = tagged.find((p) => p.groups.length === 2);
  assert.ok(both, "the piece under the sentence mood and the highlight shows both groups");
  assert.equal(both.label, "happy + whisper", "the merged tags are what the strip and the serialiser agree on");
  assert.ok(!pieces.some((p) => p.label && !p.text), "no empty labelled segments");
  assert.ok(pieces.every((p) => Number.isInteger(p.start) && p.end > p.start));
  assert.deepEqual(Pure.tagSentenceSpans({ text, bands: [{ id: "b1", kind: "range", start: 0, end: spans[0].end, tags: [{ name: "happy", strength: 1 }] }] }, spans).bands[0], { id: "b1", kind: "sentence", start: 0, end: spans[0].end - 1, tags: [{ name: "happy", strength: 1 }] });
});

test("primaryTags splits a band into the editor's primary and blend", () => {
  const p = Pure.primaryTags([{ name: "happy", strength: 1 }, { name: "sad", strength: 2 }, { name: "whisper", strength: 1 }], vocab);
  assert.equal(p.primary.name, "happy");
  assert.equal(p.blend.name, "sad");
  assert.equal(p.blend.strength, 2);
  assert.equal(Pure.primaryTags([{ name: "whisper", strength: 1 }], vocab).blend, null);
  assert.deepEqual(Pure.primaryTags([], vocab), { primary: null, blend: null });
});

test("trimSpanEnd drops the whitespace around a sentence band (nit: mist. </happy>)", () => {
  assert.deepEqual(Pure.trimSpanEnd("First one. Second two.", { start: 0, end: 11 }), { start: 0, end: 10 });
  assert.deepEqual(Pure.trimSpanEnd("no trailing space", { start: 0, end: 17 }), { start: 0, end: 17 });
  assert.deepEqual(Pure.trimSpanEnd("   x   ", { start: 0, end: 7 }), { start: 3, end: 4 });
  assert.deepEqual(Pure.trimSpanEnd("     ", { start: 0, end: 5 }), { start: 0, end: 0 });
});

test("a sentence band built from a parsed whole-sentence tag carries no trailing space", () => {
  const text = "The morning mist lifts. Later it clears.";
  const spans = D.splitSentences(text);
  const parsed = {
    spoken: text,
    has_tags: true,
    uses: [{ name: "happy", strength: 1, scope: "span", start: spans[0].start, end: spans[0].end }],
    warnings: [],
  };
  const doc = Pure.docFromTagText(parsed, vocab);
  assert.equal(doc.bands.length, 1);
  assert.equal(doc.bands[0].kind, "sentence");
  assert.equal(Array.from(text).slice(doc.bands[0].start, doc.bands[0].end).join(""), "The morning mist lifts.");
  assert.ok(!/\s<\/happy>/.test(D.serialize(doc, vocab)), "the closing tag does not land after a space");
  assert.equal(D.serialize(doc, vocab), "<happy>The morning mist lifts.</happy> Later it clears.");
});

test("a row mood set on a sentence builds the band without the inter-sentence space", () => {
  const text = "Alpha. Beta.";
  const spans = D.splitSentences(text);
  assert.ok(spans[0].end > 6, "the runtime split keeps the space inside sentence one");
  const doc = {
    text,
    bands: [{ id: "r1", kind: "sentence", start: Pure.trimSpanEnd(text, spans[0]).start, end: Pure.trimSpanEnd(text, spans[0]).end, tags: [{ name: "happy", strength: 1 }] }],
  };
  assert.deepEqual(Pure.tagsForSpan(doc, spans[0]), [{ name: "happy", strength: 1 }], "the row still finds its trimmed band");
  assert.equal(Pure.miniDoc(doc, spans[0]).bands[0].end, 6);
});

test("tagsAt reads the range band at exactly the given span", () => {
  const doc = { text: "abcd efgh", bands: [{ id: "b1", kind: "range", start: 5, end: 9, tags: [{ name: "whisper", strength: 1 }] }] };
  assert.deepEqual(Pure.tagsAt(doc, 5, 9), [{ name: "whisper", strength: 1 }]);
  assert.deepEqual(Pure.tagsAt(doc, 0, 4), []);
});

test("commitHighlight replaces by range, cuts overlaps, and drops trailing spaces", () => {
  const text = "one two three four";
  let doc = { text, bands: [{ id: "b1", kind: "range", start: 0, end: 7, tags: [{ name: "whisper", strength: 1 }] }] };
  doc = Pure.commitHighlight(doc, { id: null, start: 4, end: 9 }, [{ name: "happy", strength: 1 }], vocab);
  assert.deepEqual(D.validate(doc, vocab), []);
  const ranges = doc.bands.filter((b) => b.kind === "range");
  assert.deepEqual(ranges.map((b) => [b.start, b.end, b.tags[0].name]), [[0, 4, "whisper"], [4, 9, "happy"]]);
  doc = Pure.commitHighlight(doc, { id: null, start: 8, end: 14 }, [{ name: "loud", strength: 1 }], vocab);
  assert.deepEqual(D.validate(doc, vocab), []);
  assert.ok(doc.bands.some((b) => b.start === 8 && b.end === 13 && b.tags[0].name === "loud"), "the new band drops the trailing space");
  const anchored = doc.bands.find((b) => b.start === 8 && b.end === 13);
  doc = Pure.commitHighlight(doc, { id: anchored.id, start: anchored.start, end: anchored.end }, [{ name: "em", strength: 2 }], vocab);
  assert.ok(doc.bands.some((b) => b.id === anchored.id && b.tags[0].name === "em"), "an editor still anchored to the live band edits it in place");
  doc = Pure.commitHighlight(doc, { id: null, start: 3, end: 4 }, [], vocab);
  assert.ok(!doc.bands.some((b) => b.start === 0 && b.end === 4), "empty tags delete the band the selection touches");
  doc = Pure.commitHighlight({ text: "tail ", bands: [] }, { id: null, start: 0, end: 5 }, [{ name: "happy", strength: 1 }], vocab);
  assert.deepEqual([doc.bands[0].start, doc.bands[0].end], [0, 4], "the highlight never carries the trailing space");
});

test("commitHighlight edits the band by id at its rebased position, not the offsets it was opened at", () => {
  const before = "one two three";
  const doc = { text: before, bands: [{ id: "b1", kind: "range", start: 4, end: 7, tags: [{ name: "whisper", strength: 1 }] }] };
  const after = "say one two three";
  const moved = D.rebase(doc, before, after);
  const band = moved.bands.find((b) => b.id === "b1");
  assert.deepEqual([band.start, band.end], [8, 11]);
  const out = Pure.commitHighlight(moved, { id: "b1", start: band.start, end: band.end }, [{ name: "em", strength: 1 }], vocab);
  assert.equal(out.bands.length, 1);
  assert.equal(out.bands[0].tags[0].name, "em", "the edit landed on the moved band, not on fresh offsets");
  const stale = Pure.commitHighlight(moved, { id: "b1", start: 4, end: 7 }, [{ name: "em", strength: 1 }], vocab);
  assert.ok(stale.bands.length > 1, "an anchor whose offsets no longer match the band falls back to the range path");
});

test("commitHighlight sorts tags into vocabulary order", () => {
  const doc = { text: "abcd", bands: [] };
  const out = Pure.commitHighlight(doc, { id: null, start: 0, end: 4 }, [{ name: "whisper", strength: 1 }, { name: "happy", strength: 1 }], vocab);
  assert.deepEqual(out.bands[0].tags.map((t) => t.name), ["happy", "whisper"]);
});
