import test from "node:test";
import assert from "node:assert/strict";
import { createRequire } from "node:module";

const require = createRequire(import.meta.url);
const Batch = require("../assets/batch.js");
const D = require("../assets/direction-model.js");
const vocab = JSON.parse(require("node:fs").readFileSync(new URL("./vocab.fixture.json", import.meta.url), "utf8"));

test("batch.js loads under node without a DOM and exposes only pure logic", () => {
  for (const k of ["parseScriptLines", "serializeLineTags", "buildScript", "rowTagsFromParse", "reconcileMoods", "lineHasTags", "capStrength", "sliderMax", "moodGroups"])
    assert.equal(typeof Batch[k], "function", k);
});

test("parseScriptLines mirrors the backend's speaker-line rule", () => {
  const lines = Batch.parseScriptLines("[aiden] Welcome back.\n\nnot a speaker turn\n[co_host]  Padded text.  \n[co-host] hyphens never matched");
  assert.equal(lines.length, 5);
  assert.deepEqual(
    lines.map((l) => [l.index, l.speaker, l.text]),
    [
      [0, "aiden", "Welcome back."],
      [1, null, ""],
      [2, null, ""],
      [3, "co_host", "Padded text."],
      [4, null, ""],
    ],
  );
  assert.equal(lines[0].raw, "[aiden] Welcome back.");
  assert.equal(lines[3].raw, "[co_host]  Padded text.  ");
});

test("serializeLineTags wraps the whole trimmed line and omits strength 1", () => {
  const r = Batch.serializeLineTags("Hello there.", [{ name: "happy", strength: 1 }], vocab);
  assert.ok(r.ok);
  assert.equal(r.text, "<happy>Hello there.</happy>");
  const s = Batch.serializeLineTags("Hello there.", [{ name: "happy", strength: 1.5 }], vocab);
  assert.equal(s.text, "<happy:1.5>Hello there.</happy>");
  const n = Batch.serializeLineTags("Plain.", [], vocab);
  assert.ok(n.ok);
  assert.equal(n.text, "Plain.");
});

test("serializeLineTags stacks two tags on the whole line in vocabulary order", () => {
  const a = Batch.serializeLineTags("Go.", [{ name: "happy", strength: 1 }, { name: "whisper", strength: 1 }], vocab);
  const b = Batch.serializeLineTags("Go.", [{ name: "whisper", strength: 1 }, { name: "happy", strength: 1 }], vocab);
  assert.ok(a.ok && b.ok);
  assert.equal(a.text, "<happy><whisper>Go.</whisper></happy>");
  assert.equal(b.text, a.text);
});

test("serializeLineTags escapes literal angle brackets and rejects invalid moods", () => {
  const esc = Batch.serializeLineTags("A < B.", [{ name: "happy", strength: 1 }], vocab);
  assert.ok(esc.ok);
  assert.equal(esc.text, "<happy>A \\< B.</happy>");
  for (const bad of [
    [{ name: "nope", strength: 1 }],
    [{ name: "age", strength: 1 }],
    [{ name: "happy", strength: 1 }, { name: "sad", strength: 1 }, { name: "angry", strength: 1 }],
  ]) {
    const r = Batch.serializeLineTags("Text.", bad, vocab);
    assert.equal(r.ok, false, JSON.stringify(bad));
    assert.ok(r.msgs.length > 0);
  }
  const empty = Batch.serializeLineTags("", [{ name: "happy", strength: 1 }], vocab);
  assert.equal(empty.ok, false);
});

test("serializeLineTags refuses to stack a mood on a line that already has typed tags", () => {
  const r = Batch.serializeLineTags("Already <em>here</em>.", [{ name: "happy", strength: 1 }], vocab);
  assert.equal(r.ok, false);
  assert.ok(r.msgs.some((m) => /already/i.test(m)));
});

test("buildScript replaces only the lines carrying a mood and keeps [speaker] syntax untouched", () => {
  const script = "[aiden] One.\n\n[co_host]  Two.  ";
  const lines = Batch.parseScriptLines(script);
  const built = Batch.buildScript(lines, [[{ name: "happy", strength: 1 }], [], []], vocab);
  assert.ok(built.ok);
  assert.equal(built.script, "[aiden] <happy>One.</happy>\n\n[co_host]  Two.  ");
  assert.equal(built.directed, true);
  const outLines = built.script.split("\n");
  assert.equal(outLines.length, 3);
  assert.equal(outLines[1], "");
  assert.equal(outLines[2], "[co_host]  Two.  ");
  const openBrackets = (s) => (s.match(/\[/g) || []).length;
  assert.equal(openBrackets(built.script), openBrackets(script));
});

test("buildScript stays byte-identical when nothing is directed", () => {
  const script = "[aiden] One.\n[co_host] <em>Two.</em>";
  const lines = Batch.parseScriptLines(script);
  const built = Batch.buildScript(lines, [[], []], vocab);
  assert.ok(built.ok);
  assert.equal(built.script, script);
  assert.equal(built.directed, false);
});

test("buildScript reports per-line errors instead of sending something broken", () => {
  const lines = Batch.parseScriptLines("[aiden] fine one\n[bob] bad <typed> two");
  const built = Batch.buildScript(lines, [[{ name: "happy", strength: 1 }], [{ name: "happy", strength: 1 }]], vocab);
  assert.equal(built.ok, false);
  assert.equal(built.script, null);
  assert.equal(built.errors.length, 1);
  assert.equal(built.errors[0].index, 1);
  assert.equal(built.errors[0].speaker, "bob");
});

test("rowTagsFromParse: a whole-line tag becomes the line mood", () => {
  const r = Batch.rowTagsFromParse({ spoken: "Go now.", has_tags: true, uses: [{ name: "happy", strength: 1.5, scope: "span", start: 0, end: 7 }] }, vocab);
  assert.equal(r.keepAsTyped, false);
  assert.deepEqual(r.tags, [{ name: "happy", strength: 1.5 }]);
  assert.equal(r.cleanText, "Go now.");
});

test("rowTagsFromParse: code-point offsets, dedup, and vocabulary order", () => {
  const spoken = "こんにちは。";
  const r = Batch.rowTagsFromParse(
    { spoken, has_tags: true, uses: [
      { name: "whisper", strength: 1, scope: "span", start: 0, end: 6 },
      { name: "happy", strength: 1, scope: "span", start: 0, end: 6 },
      { name: "happy", strength: 1.5, scope: "span", start: 0, end: 6 },
    ] },
    vocab,
  );
  assert.equal(r.keepAsTyped, false);
  assert.deepEqual(r.tags, [{ name: "happy", strength: 1 }, { name: "whisper", strength: 1 }]);
});

test("rowTagsFromParse: partial, line-scope, unknown, and over-two-emotion tags stay as typed", () => {
  const cases = [
    { spoken: "Go now.", has_tags: true, uses: [{ name: "em", strength: 4, scope: "span", start: 3, end: 6 }] },
    { spoken: "Go now.", has_tags: true, uses: [{ name: "age", strength: 1, scope: "line", start: 0, end: 0 }] },
    { spoken: "Go <now>.", has_tags: true, uses: [] },
    { spoken: "Go now.", has_tags: true, uses: [
      { name: "happy", strength: 1, scope: "span", start: 0, end: 7 },
      { name: "sad", strength: 1, scope: "span", start: 0, end: 7 },
      { name: "angry", strength: 1, scope: "span", start: 0, end: 7 },
    ] },
  ];
  for (const parsed of cases) {
    const r = Batch.rowTagsFromParse(parsed, vocab);
    assert.equal(r.keepAsTyped, true, JSON.stringify(parsed.uses));
    assert.equal(r.tags.length, 0);
    assert.ok(typeof r.why === "string" && r.why.length > 0, "a visible reason");
  }
});

test("rowTagsFromParse passes through a line with no tags", () => {
  const r = Batch.rowTagsFromParse({ spoken: "Plain text.", has_tags: false, uses: [] }, vocab);
  assert.equal(r.keepAsTyped, false);
  assert.equal(r.tags.length, 0);
  assert.equal(r.cleanText, "Plain text.");
});

test("a directed line round trips: serialise, node-shaped parse, rowTagsFromParse, serialise again", () => {
  const original = "元気ですか。今日も良い日ですね。";
  const tags = [{ name: "happy", strength: 1.5 }, { name: "whisper", strength: 1 }];
  const once = Batch.serializeLineTags(original, tags, vocab);
  assert.ok(once.ok);
  const parsed = D.parseTagText(once.text, vocab);
  assert.ok(parsed.has_tags);
  const back = Batch.rowTagsFromParse(parsed, vocab);
  assert.equal(back.keepAsTyped, false);
  assert.equal(back.cleanText, original);
  const twice = Batch.serializeLineTags(back.cleanText, back.tags, vocab);
  assert.ok(twice.ok);
  assert.equal(twice.text, once.text);
});

test("reconcileMoods keeps moods where a line survived an edit and drops them when the speaker moved", () => {
  const oldLines = Batch.parseScriptLines("[aiden] One.\n[bob] Two.");
  const oldMoods = [[{ name: "happy", strength: 1 }], []];
  const same = Batch.parseScriptLines("[aiden] One edited.\n[bob] Two.");
  assert.deepEqual(Batch.reconcileMoods(oldLines, oldMoods, same)[0], [{ name: "happy", strength: 1 }]);
  const swapped = Batch.parseScriptLines("[bob] Two.\n[aiden] One.");
  const swappedMoods = Batch.reconcileMoods(oldLines, oldMoods, swapped);
  assert.deepEqual(swappedMoods[0], []);
  assert.deepEqual(swappedMoods[1], [{ name: "happy", strength: 1 }]);
  const renamed = Batch.parseScriptLines("[cara] One.\n[bob] Two.");
  assert.deepEqual(Batch.reconcileMoods(oldLines, oldMoods, renamed)[0], [], "aiden's mood must not follow to cara");
});

test("reconcileMoods lets an inserted line take the free slot and the old speaker keep its mood", () => {
  const oldLines = Batch.parseScriptLines("[aiden] One.");
  const oldMoods = [[{ name: "sad", strength: 2 }]];
  const inserted = Batch.parseScriptLines("[bob] New.\n[aiden] One.");
  const moods = Batch.reconcileMoods(oldLines, oldMoods, inserted);
  assert.deepEqual(moods[1], [{ name: "sad", strength: 2 }]);
  assert.deepEqual(moods[0], []);
});

test("lineHasTags sees tag-shaped brackets but not a literal less-than", () => {
  assert.equal(Batch.lineHasTags("a < b"), false, "a bare less-than stays safe text");
  assert.equal(Batch.lineHasTags("plain"), false);
  assert.equal(Batch.lineHasTags("a <em>b</em>"), true);
  assert.equal(Batch.lineHasTags("a </x>"), true);
});

test("batch's slider helpers match the model's ceilings", () => {
  assert.equal(Batch.sliderMax(D.maxStrength({ default: 3, ceiling: 4.5 })), 1.5);
  assert.equal(Batch.sliderMax(undefined), 3);
  assert.equal(Batch.capStrength(5, 1.5), 1.5);
  assert.equal(Batch.capStrength(0, 2), 0.25);
  const gs = Batch.moodGroups(vocab, ["emotion", "style", "mood", "delivery", "line"], (g) => g.toUpperCase());
  assert.deepEqual(gs.map((g) => g.group), ["emotion", "style", "mood", "delivery"]);
  assert.ok(!gs.some((g) => g.tags.some((t) => t.scope === "line")));
});
