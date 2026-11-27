import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const here = path.dirname(fileURLToPath(import.meta.url));
const Direction = require("../assets/direction-model.js");
const vocab = JSON.parse(readFileSync(path.join(here, "vocab.fixture.json"), "utf8"));

const API = [
  "validate", "serialize", "parseToDoc", "rebase",
  "splitSentences", "upsertRange", "setSentenceTags", "flatten",
];

const tags = (...pairs) => pairs.map(([name, strength]) => ({ name, strength }));
const band = (id, kind, start, end, tg) => ({ id, kind, start, end, tags: tg });
const doc = (text, ...bs) => ({ text, bands: bs });

// strips ids so bands can be compared structurally
const noIds = (d) => ({
  text: d.text,
  bands: d.bands.map((b) => ({ kind: b.kind, start: b.start, end: b.end, tags: b.tags.map((t) => ({ ...t })) })),
});

test("the module loads in node and exports the exact API", () => {
  for (const name of API) assert.equal(typeof Direction[name], "function", name + " is missing");
});

// ---------------------------------------------------------------- validate

test("validate accepts a well-formed doc", () => {
  const d = doc(
    "Hello there. I am fine.",
    band("s1", "sentence", 0, 12, tags(["happy", 1])),
    band("r1", "range", 14, 20, tags(["sad", 1.5], ["whisper", 1]))
  );
  assert.deepEqual(Direction.validate(d, vocab), []);
});

test("validate rejects overlapping bands of one kind", () => {
  const d = doc("Hello there.",
    band("r1", "range", 0, 5, tags(["happy", 1])),
    band("r2", "range", 4, 8, tags(["sad", 1])));
  const msgs = Direction.validate(d, vocab);
  assert.equal(msgs.length, 1);
  assert.match(msgs[0], /overlap/i);
});

test("validate allows touching bands and bands of different kinds over the same range", () => {
  const d = doc("Hello there.",
    band("s1", "sentence", 0, 5, tags(["happy", 1])),
    band("s2", "sentence", 5, 12, tags(["sad", 1])),
    band("r1", "range", 0, 12, tags(["whisper", 1])));
  assert.deepEqual(Direction.validate(d, vocab), []);
});

test("validate rejects more than two emotion tags on a band", () => {
  const d = doc("Hi.", band("r1", "range", 0, 3, tags(["happy", 1], ["sad", 1], ["angry", 1])));
  const msgs = Direction.validate(d, vocab);
  assert.equal(msgs.length, 1);
  assert.match(msgs[0], /two emotions/i);
});

test("validate counts only the emotion group towards the two-emotion cap", () => {
  const d = doc("Hi.", band("r1", "range", 0, 3, tags(["happy", 1], ["excited", 1], ["whisper", 1], ["valence", 1])));
  assert.deepEqual(Direction.validate(d, vocab), []);
});

test("validate rejects unknown tag names", () => {
  const d = doc("Hi.", band("r1", "range", 0, 3, tags(["grumpy", 1])));
  const msgs = Direction.validate(d, vocab);
  assert.equal(msgs.length, 1);
  assert.match(msgs[0], /grumpy/);
  assert.match(msgs[0], /vocabulary/i);
});

test("validate rejects a line-scope tag on a band", () => {
  const d = doc("Hi.", band("r1", "range", 0, 3, tags(["age", 1])));
  const msgs = Direction.validate(d, vocab);
  assert.equal(msgs.length, 1);
  assert.match(msgs[0], /age/);
  assert.match(msgs[0], /whole[- ]line|line/i);
});

test("validate enforces the strength bounds of the data model", () => {
  const bad = [0, 3.5, -1, NaN];
  for (const s of bad) {
    const d = doc("Hi.", band("r1", "range", 0, 3, tags(["happy", s])));
    assert.equal(Direction.validate(d, vocab).length, 1, "strength " + s + " must be rejected");
  }
});

test("validate allows a negative strength only on a bipolar tag", () => {
  assert.deepEqual(Direction.validate(doc("Hi.", band("r1", "range", 0, 3, tags(["valence", -1]))), vocab), []);
  const msgs = Direction.validate(doc("Hi.", band("r1", "range", 0, 3, tags(["whisper", -1]))), vocab);
  assert.equal(msgs.length, 1);
  assert.match(msgs[0], /whisper/);
});

test("validate rejects empty or out-of-range bands and unsorted bands", () => {
  const d = doc("Hi.", band("r1", "range", 1, 1, tags(["happy", 1])));
  assert.equal(Direction.validate(d, vocab).length, 1);
  const d2 = doc("Hi.", band("r1", "range", 0, 99, tags(["happy", 1])));
  assert.equal(Direction.validate(d2, vocab).length, 1);
  const d3 = doc("Hello.",
    band("r1", "range", 2, 4, tags(["happy", 1])),
    band("r2", "range", 0, 2, tags(["sad", 1])));
  const msgs = Direction.validate(d3, vocab);
  assert.equal(msgs.length, 1);
  assert.match(msgs[0], /sorted/i);
});

// ---------------------------------------------------------------- flatten

test("flatten: a lone sentence band splits the text at its edges", () => {
  const d = doc("Hello there. I am fine.", band("s1", "sentence", 0, 12, tags(["happy", 1])));
  const p = Direction.flatten(d, vocab);
  assert.deepEqual(p.map((x) => x.text), ["Hello there.", " I am fine."]);
  assert.deepEqual(p[0].tags, tags(["happy", 1]));
  assert.deepEqual(p[1].tags, []);
  assert.equal(p[0].start, 0);
  assert.equal(p[0].end, 12);
});

test("flatten: a highlight inside a sentence band splits it and replaces its emotion", () => {
  const d = doc("Hello there. I am fine.",
    band("s1", "sentence", 0, 12, tags(["happy", 1])),
    band("r1", "range", 6, 11, tags(["sad", 1.5])));
  const p = Direction.flatten(d, vocab);
  assert.deepEqual(p.map((x) => x.text), ["Hello ", "there", ".", " I am fine."]);
  assert.deepEqual(p[1].tags, tags(["sad", 1.5])); // happy replaced, not blended
  assert.deepEqual(p[2].tags, tags(["happy", 1])); // the sentence resumes after the highlight
});

test("flatten: delivery tags from both bands are united and the highlight's strength wins", () => {
  const d = doc("Hello there. I am fine.",
    band("s1", "sentence", 0, 12, tags(["happy", 1], ["whisper", 1])),
    band("r1", "range", 6, 11, tags(["loud", 1], ["whisper", 2])));
  const p = Direction.flatten(d, vocab);
  assert.deepEqual(p.map((x) => x.text), ["Hello ", "there", ".", " I am fine."]);
  assert.deepEqual(p[0].tags, tags(["happy", 1], ["whisper", 1]));
  assert.deepEqual(p[1].tags, tags(["happy", 1], ["whisper", 2], ["loud", 1])); // delivery adds; vocab order
});

test("flatten: a highlight's emotion replaces the sentence emotion even with a blend", () => {
  const d = doc("abcdef",
    band("s1", "sentence", 0, 6, tags(["happy", 1])),
    band("r1", "range", 2, 4, tags(["sad", 1], ["angry", 2])));
  const p = Direction.flatten(d, vocab);
  assert.deepEqual(p.map((x) => x.tags.length), [1, 2, 1]);
  assert.deepEqual(p[1].tags, tags(["sad", 1], ["angry", 2]));
});

test("flatten: mood and style tags add rather than replace", () => {
  const d = doc("abcdef",
    band("s1", "sentence", 0, 6, tags(["happy", 1])),
    band("r1", "range", 2, 4, tags(["valence", -1])));
  const p = Direction.flatten(d, vocab);
  assert.deepEqual(p[1].tags, tags(["happy", 1], ["valence", -1]));
});

test("flatten: a stacked band on its own is a single piece with all its tags", () => {
  const d = doc("ab", band("r1", "range", 0, 2, tags(["happy", 1], ["whisper", 1])));
  const p = Direction.flatten(d, vocab);
  assert.equal(p.length, 1);
  assert.deepEqual(p[0].tags, tags(["happy", 1], ["whisper", 1]));
});

test("flatten: untouched text is a tagless piece and pieces cover the text in order", () => {
  const d = doc("abcdef", band("r1", "range", 1, 3, tags(["happy", 1])));
  const p = Direction.flatten(d, vocab);
  assert.deepEqual(p.map((x) => x.text), ["a", "bc", "def"]);
  assert.deepEqual(p[0].tags, []);
  let cursor = 0;
  for (const piece of p) {
    assert.equal(piece.start, cursor);
    assert.equal(piece.text, Array.from(d.text).slice(piece.start, piece.end).join(""));
    cursor = piece.end;
  }
  assert.equal(cursor, Array.from(d.text).length);
});

// ---------------------------------------------------------------- serialize

test("serialize: plain text stays plain", () => {
  assert.equal(Direction.serialize(doc("Hello there."), vocab), "Hello there.");
});

test("serialize: strength 1 is omitted, others are written", () => {
  const d = doc("Hello there. I am fine.",
    band("s1", "sentence", 0, 12, tags(["happy", 1])),
    band("s2", "sentence", 13, 23, tags(["sad", 1.5])));
  assert.equal(Direction.serialize(d, vocab), "<happy>Hello there.</happy> <sad:1.5>I am fine.</sad>");
});

test("serialize: stacked tags on the identical range", () => {
  const d = doc("x", band("r1", "range", 0, 1, tags(["happy", 1], ["whisper", 1])));
  assert.equal(Direction.serialize(d, vocab), "<happy><whisper>x</whisper></happy>");
});

test("serialize: a negative strength is written with its sign", () => {
  const d = doc("x", band("r1", "range", 0, 1, tags(["valence", -1])));
  assert.equal(Direction.serialize(d, vocab), "<valence:-1>x</valence>");
});

test("serialize: the plan's worked example round-trips through parse", () => {
  const d = doc("text", band("r1", "range", 0, 4, tags(["happy", 1], ["whisper", 1])));
  const out = Direction.serialize(d, vocab);
  assert.equal(out, "<happy><whisper>text</whisper></happy>");
  const p = Direction.parseTagText(out, vocab);
  assert.equal(p.spoken, "text");
});

test("serialize: a literal < is escaped as the grammar requires", () => {
  const out = Direction.serialize(doc("a<b"), vocab, );
  assert.equal(out, "a\\<b");
  const p = Direction.parseTagText(out, vocab);
  assert.equal(p.spoken, "a<b");
});

test("serialize: a band over text containing < keeps the escape inside the tags", () => {
  const d = doc("a<b", band("r1", "range", 0, 3, tags(["happy", 1])));
  const out = Direction.serialize(d, vocab);
  assert.equal(out, "<happy>a\\<b</happy>");
  assert.equal(Direction.parseTagText(out, vocab).spoken, "a<b");
});

test("serialize: a backslash before a tag is kept and does not eat the tag", () => {
  const out = Direction.serialize(doc("see 5 \\ happy", band("r1", "range", 8, 13, tags(["happy", 1]))), vocab);
  const p = Direction.parseTagText(out, vocab);
  assert.equal(p.spoken, "see 5 \\ happy");
  assert.equal(p.uses.length, 1);
});

// ------------------------------------------------------- parseToDoc + round trip

test("parseToDoc: builds range bands from uses, merging identical ranges", () => {
  const pr = {
    spoken: "Hello there.",
    uses: [
      { name: "happy", strength: 1, scope: "span", start: 0, end: 12 },
      { name: "whisper", strength: 2, scope: "span", start: 0, end: 12 },
      { name: "sad", strength: 1.5, scope: "span", start: 6, end: 11 },
    ],
    warnings: [],
  };
  const d = Direction.parseToDoc(pr, vocab);
  assert.equal(d.text, "Hello there.");
  assert.equal(d.bands.length, 2);
  for (const b of d.bands) assert.equal(b.kind, "range");
  const whole = d.bands.find((b) => b.start === 0 && b.end === 12);
  assert.deepEqual(whole.tags, tags(["happy", 1], ["whisper", 2]));
  const inner = d.bands.find((b) => b.start === 6 && b.end === 11);
  assert.deepEqual(inner.tags, tags(["sad", 1.5]));
  // the nested wire shape is legal text but an invalid doc: validate flags it so the UI can fix it
  const msgs = Direction.validate(d, vocab);
  assert.equal(msgs.length, 1);
  assert.match(msgs[0], /overlap/i);
});

test("parseToDoc: line-scope uses are not turned into bands", () => {
  const pr = {
    spoken: "Hi.",
    uses: [{ name: "age", strength: 1, scope: "line", start: 0, end: 0 }],
    warnings: [],
  };
  const d = Direction.parseToDoc(pr, vocab);
  assert.deepEqual(d.bands, []);
});

test("parseToDoc: an unclosed tag runs to the end of the spoken text", () => {
  const pr = {
    spoken: "Hello there.",
    uses: [{ name: "happy", strength: 1, scope: "span", start: 6, end: 12, open: true }],
    warnings: [],
  };
  const d = Direction.parseToDoc(pr, vocab);
  assert.deepEqual(d.bands.map((b) => [b.start, b.end]), [[6, 12]]);
});

test("round trip law: spoken text survives serialization untouched", () => {
  const docs = [
    doc("plain text only"),
    doc("Hello there. I am fine.",
      band("s1", "sentence", 0, 12, tags(["happy", 1])),
      band("s2", "sentence", 13, 23, tags(["sad", 2]))),
    doc("Hello there.",
      band("s1", "sentence", 0, 12, tags(["happy", 1], ["whisper", 1])),
      band("r1", "range", 6, 11, tags(["loud", 1], ["whisper", 2]))),
    doc("a<b and c", band("r1", "range", 0, 5, tags(["valence", -1]))),
    doc("こんにちは。元気ですか。",
      band("s1", "sentence", 0, 6, tags(["happy", 2])),
      band("r1", "range", 9, 12, tags(["whisper", 1.5]))),
  ];
  for (const d of docs) {
    const p = Direction.parseTagText(Direction.serialize(d, vocab), vocab);
    assert.equal(p.spoken, d.text, JSON.stringify(d.text));
    assert.deepEqual(Direction.validate(p, vocab), []);
  }
});

test("round trip law: doc -> serialize -> parseToDoc flattens to the same pieces", () => {
  const d = doc("Hello there. I am fine.",
    band("s1", "sentence", 0, 12, tags(["happy", 1])),
    band("s2", "sentence", 13, 23, tags(["sad", 1.5])),
    band("r1", "range", 6, 11, tags(["sad", 2], ["loud", 1])));
  const back = Direction.parseToDoc(Direction.parseTagText(Direction.serialize(d, vocab), vocab), vocab);
  assert.deepEqual(Direction.normalizeDoc(back).text, d.text);
  assert.deepEqual(Direction.flatten(back, vocab), Direction.flatten(d, vocab));
});

test("round trip law: a doc of disjoint range bands comes back equal", () => {
  const d = doc("abcdef",
    band("r1", "range", 0, 2, tags(["happy", 1])),
    band("r2", "range", 4, 6, tags(["sad", 2.5], ["whisper", 1])));
  const back = Direction.parseToDoc(Direction.parseTagText(Direction.serialize(d, vocab), vocab), vocab);
  assert.deepEqual(noIds(Direction.normalizeDoc(back)), noIds(Direction.normalizeDoc(d)));
});

test("parseTagText: a whole-text band serializes as one whole-line tag", () => {
  const d = doc("abcdef", band("s1", "sentence", 0, 6, tags(["happy", 1])));
  const p = Direction.parseTagText(Direction.serialize(d, vocab), vocab);
  const happy = p.uses.find((u) => u.name === "happy");
  assert.deepEqual([happy.start, happy.end], [0, 6]);
});

// ---------------------------------------------------------------- rebase

const only = (d) => d.bands.map((b) => [b.id, b.start, b.end]);

test("rebase: no change keeps the doc", () => {
  const d = doc("Hello there.", band("r1", "range", 6, 11, tags(["happy", 1])));
  assert.deepEqual(only(Direction.rebase(d, d.text, d.text)), [["r1", 6, 11]]);
});

test("rebase: insert before a band shifts it", () => {
  const d = doc("abcdef", band("r1", "range", 2, 5, tags(["happy", 1])));
  assert.deepEqual(only(Direction.rebase(d, d.text, "XY" + d.text)), [["r1", 4, 7]]);
});

test("rebase: insert at the left edge extends the band, at the right edge does not", () => {
  const d = doc("bcde", band("r1", "range", 0, 4, tags(["happy", 1])));
  assert.deepEqual(only(Direction.rebase(d, "bcde", "a" + "bcde")), [["r1", 0, 5]]);
  assert.deepEqual(only(Direction.rebase(d, "bcde", "bcde" + "f")), [["r1", 0, 4]]);
});

test("rebase: insert inside a band extends it", () => {
  const d = doc("abcdef", band("r1", "range", 2, 5, tags(["happy", 1])));
  assert.deepEqual(only(Direction.rebase(d, d.text, "ab" + "XY" + "cdef")), [["r1", 2, 7]]);
});

test("rebase: insert after a band leaves it alone", () => {
  const d = doc("abcdef", band("r1", "range", 2, 5, tags(["happy", 1])));
  assert.deepEqual(only(Direction.rebase(d, d.text, "abcdef" + "XYZ")), [["r1", 2, 5]]);
});

test("rebase: delete a band's whole content drops it", () => {
  const d = doc("abcdef", band("r1", "range", 2, 5, tags(["happy", 1])));
  const out = Direction.rebase(d, "abcdef", "ab" + "f");
  assert.deepEqual(out.bands, []);
  assert.equal(out.text, "abf");
});

test("rebase: delete across the start shrinks and shifts", () => {
  const d = doc("abcdef", band("r1", "range", 2, 5, tags(["happy", 1]))); // "cde"
  assert.deepEqual(only(Direction.rebase(d, "abcdef", "a" + "def")), [["r1", 1, 3]]); // "de" survives
});

test("rebase: delete across the end shrinks", () => {
  const d = doc("abcdef", band("r1", "range", 2, 6, tags(["happy", 1])));
  assert.deepEqual(only(Direction.rebase(d, "abcdef", "abcde")), [["r1", 2, 5]]);
});

test("rebase: delete inside a band shrinks it by the gap", () => {
  const d = doc("abcdef", band("r1", "range", 1, 6, tags(["happy", 1])));
  assert.deepEqual(only(Direction.rebase(d, "abcdef", "a" + "ef")), [["r1", 1, 3]]);
});

test("rebase: replace all text drops every band", () => {
  const d = doc("aaaa", band("r1", "range", 0, 4, tags(["happy", 1])));
  const out = Direction.rebase(d, "aaaa", "bbbbbb");
  assert.deepEqual(out.bands, []);
  assert.equal(out.text, "bbbbbb");
});

test("rebase: emptying the text drops every band", () => {
  const d = doc("abc", band("r1", "range", 0, 3, tags(["happy", 1])));
  assert.deepEqual(Direction.rebase(d, "abc", "").bands, []);
});

test("rebase: bands keep their ids and tags and the input doc is unchanged", () => {
  const d = doc("abcdef", band("r1", "range", 2, 5, tags(["happy", 1.5])));
  const out = Direction.rebase(d, d.text, "1" + d.text);
  assert.equal(d.bands.length, 1); // input untouched
  assert.equal(out.bands[0].id, "r1");
  assert.deepEqual(out.bands[0].tags, tags(["happy", 1.5]));
});

test("rebase: an edit inside one of two adjacent bands leaves the other untouched", () => {
  const d = doc("abcdef",
    band("r1", "range", 0, 3, tags(["happy", 1])),
    band("r2", "range", 3, 6, tags(["sad", 1])));
  assert.deepEqual(only(Direction.rebase(d, "abcdef", "ab" + "XY" + "cdef")), [["r1", 0, 5], ["r2", 5, 8]]);
});

// ---------------------------------------------------------------- splitSentences

test("splitSentences: english (each sentence keeps its trailing space)", () => {
  const text = "Hello there. How are you? Fine!";
  assert.deepEqual(Direction.splitSentences(text, "en-US"), [
    { start: 0, end: 13 },
    { start: 13, end: 26 },
    { start: 26, end: 31 },
  ]);
});

test("splitSentences: japanese offsets are code points", () => {
  const text = "こんにちは。元気ですか。";
  const got = Direction.splitSentences(text, "ja");
  assert.deepEqual(got, [{ start: 0, end: 6 }, { start: 6, end: 12 }]);
});

test("splitSentences: the fallback (locale the segmenter refuses) splits japanese too", () => {
  const text = "こんにちは。元気ですか。";
  const got = Direction.splitSentences(text, "@@invalid");
  assert.deepEqual(got, [{ start: 0, end: 6 }, { start: 6, end: 12 }]);
});

test("splitSentences: text with no terminator is one sentence", () => {
  assert.deepEqual(Direction.splitSentences("no end mark", "en-US"), [{ start: 0, end: 11 }]);
  assert.deepEqual(Direction.splitSentences("", "en-US"), [{ start: 0, end: 0 }]);
});

// ---------------------------------------------------------------- upsertRange

test("upsertRange: a disjoint band is added and bands stay sorted", () => {
  const d = doc("abcdef", band("r1", "range", 0, 2, tags(["happy", 1])));
  const out = Direction.upsertRange(d, 3, 5, tags(["sad", 1]));
  assert.deepEqual(only(out), [["r1", 0, 2], [out.bands[1].id, 3, 5]]);
  assert.deepEqual(Direction.validate(out, vocab), []);
});

test("upsertRange: a new band cuts an overlapping one in two", () => {
  const d = doc("abcdefgh", band("r1", "range", 0, 8, tags(["happy", 1])));
  const out = Direction.upsertRange(d, 3, 5, tags(["sad", 1]));
  assert.deepEqual(out.bands.map((b) => [b.start, b.end]), [[0, 3], [3, 5], [5, 8]]);
  assert.deepEqual(out.bands[1].tags, tags(["sad", 1]));
  assert.deepEqual(Direction.validate(out, vocab), []);
});

test("upsertRange: a new band replaces one it fully covers", () => {
  const d = doc("abcdef",
    band("r1", "range", 1, 3, tags(["happy", 1])),
    band("r2", "range", 3, 5, tags(["sad", 1])));
  const out = Direction.upsertRange(d, 1, 5, tags(["angry", 1]));
  assert.deepEqual(out.bands.map((b) => [b.start, b.end]), [[1, 5]]);
  assert.deepEqual(out.bands[0].tags, tags(["angry", 1]));
});

test("upsertRange: a band it fully covers is gone even when others survive", () => {
  const d = doc("abcdefgh",
    band("r1", "range", 2, 4, tags(["happy", 1])),
    band("r2", "range", 0, 8, tags(["sad", 1])));
  const out = Direction.upsertRange(d, 1, 6, tags(["angry", 1]));
  assert.deepEqual(out.bands.map((b) => [b.start, b.end]), [[0, 1], [1, 6], [6, 8]]);
});

test("upsertRange: empty tags clears the range it covers", () => {
  const d = doc("abcdefgh", band("r1", "range", 0, 8, tags(["happy", 1])));
  const out = Direction.upsertRange(d, 2, 4, []);
  assert.deepEqual(out.bands.map((b) => [b.start, b.end]), [[0, 2], [4, 8]]);
});

test("upsertRange: touching neighbours merge so no seam is left", () => {
  const d = doc("abcdef", band("r1", "range", 0, 2, tags(["happy", 1])));
  const out = Direction.upsertRange(d, 2, 4, tags(["happy", 1]));
  assert.deepEqual(out.bands.map((b) => [b.start, b.end, b.tags]), [[0, 4, tags(["happy", 1])]]);
});

test("upsertRange: never touches sentence bands and yields a valid doc", () => {
  const d = doc("Hello there. I am fine.",
    band("s1", "sentence", 0, 12, tags(["happy", 1])),
    band("r1", "range", 14, 18, tags(["sad", 1])));
  const out = Direction.upsertRange(d, 6, 20, tags(["loud", 1]));
  assert.ok(out.bands.some((b) => b.kind === "sentence" && b.start === 0 && b.end === 12));
  assert.deepEqual(Direction.validate(out, vocab), []);
});

test("upsertRange: an empty or inverted range changes nothing", () => {
  const d = doc("abc", band("r1", "range", 0, 3, tags(["happy", 1])));
  assert.deepEqual(only(Direction.upsertRange(d, 2, 2, tags(["sad", 1]))), [["r1", 0, 3]]);
});

test("upsertRange: new bands get unique ids and the input doc is untouched", () => {
  const d = doc("abcdef", band("r1", "range", 0, 8 - 2, tags(["happy", 1])));
  const out = Direction.upsertRange(d, 1, 4, tags(["sad", 1]));
  const ids = out.bands.map((b) => b.id);
  assert.equal(new Set(ids).size, ids.length);
  assert.equal(d.bands.length, 1);
});

// ---------------------------------------------------------------- setSentenceTags

test("setSentenceTags sets, replaces and clears a sentence mood", () => {
  const text = "Hello there. I am fine.";
  const d = doc(text);
  const s1 = Direction.setSentenceTags(d, 0, tags(["happy", 1]));
  assert.deepEqual(s1.bands.map((b) => [b.kind, b.start, b.end, b.tags]), [["sentence", 0, 13, tags(["happy", 1])]]);
  const s2 = Direction.setSentenceTags(s1, 0, tags(["sad", 2]));
  assert.deepEqual(s2.bands.map((b) => [b.kind, b.start, b.end, b.tags]), [["sentence", 0, 13, tags(["sad", 2])]]);
  const cleared = Direction.setSentenceTags(s2, 0, []);
  assert.deepEqual(cleared.bands, []);
});

test("setSentenceTags: an out-of-range index is a no-op", () => {
  const d = doc("Hello there.");
  assert.deepEqual(Direction.setSentenceTags(d, 5, tags(["happy", 1])).bands, []);
  assert.deepEqual(Direction.setSentenceTags(d, -1, tags(["happy", 1])).bands, []);
});

test("setSentenceTags: the band follows the sentence split of the doc's text", () => {
  const text = "こんにちは。元気ですか。";
  const d = Direction.setSentenceTags(doc(text), 1, tags(["happy", 2]));
  assert.deepEqual(d.bands.map((b) => [b.start, b.end]), [[6, 12]]);
  assert.equal(Direction.serialize(d, vocab), "こんにちは。<happy:2>元気ですか。</happy>");
});

// ---------------------------------------------------------------- japanese end to end

test("japanese: bands, serialize and parse use code-point offsets", () => {
  const text = "こんにちは。元気ですか。";
  let d = doc(text);
  d = Direction.setSentenceTags(d, 0, tags(["happy", 2]));
  d = Direction.upsertRange(d, 8, 11, tags(["whisper", 1.5])); // ですか
  const out = Direction.serialize(d, vocab);
  assert.equal(out, "<happy:2>こんにちは。</happy>元気<whisper:1.5>ですか</whisper>。");
  const p = Direction.parseTagText(out, vocab);
  assert.equal(p.spoken, text);
  const cs = Array.from(text);
  const whisper = p.uses.find((u) => u.name === "whisper");
  assert.equal(cs.slice(whisper.start, whisper.end).join(""), "ですか");
});

test("serialize never puts a strength on a closing tag (the node warns about it)", () => {
  let d = doc("Hello there. More text here.");
  d = Direction.setSentenceTags(d, 0, tags(["happy", 2], ["whisper", 1.5]));
  assert.doesNotMatch(Direction.serialize(d, vocab), /<\/[a-z]+:/);
});

test("maxStrength is the ceiling as a multiple of the default, at most 3", () => {
  const by = (n) => vocab.tags.find((t) => t.name === n);
  assert.equal(Direction.maxStrength(by("happy")), 1.5);
  assert.equal(Direction.maxStrength(by("lively")), 2);
  assert.equal(Direction.maxStrength({ default: 1, ceiling: 50 }), 3);
  assert.equal(Direction.maxStrength(undefined), 3);
});
