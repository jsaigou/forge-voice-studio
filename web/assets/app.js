"use strict";

const $ = (sel, root = document) => root.querySelector(sel);
const el = (tag, attrs = {}, ...kids) => {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "class") n.className = v;
    else if (k === "html") n.innerHTML = v;
    else if (k === "text") n.textContent = v;
    // The page's CSP (style-src with no 'unsafe-inline', deliberately kept
    // strict) blocks setAttribute("style", ...) same as an HTML style=""
    // attribute - it's silently dropped, not an error, so this was invisible
    // until checked. .style.cssText isn't gated the same way (it's a DOM
    // property write, not an attribute), so route style through it instead.
    else if (k === "style") n.style.cssText = v;
    else if (k.startsWith("on") && typeof v === "function") n.addEventListener(k.slice(2), v);
    else if (v !== null && v !== undefined) n.setAttribute(k, v);
  }
  for (const kid of kids) {
    if (kid == null) continue;
    n.append(kid.nodeType ? kid : document.createTextNode(kid));
  }
  return n;
};

const VOICE_TYPE_LABEL = { custom: "built-in", design: "design", clone: "clone" };

/* Label rule: every JS-built input gets an associated
   label, mirroring the static HTML's for="gen-voice" pattern (index.html).
   field() wraps label + control in a .field div and ties them with for/id —
   keeping any id the caller's handlers already address, minting one
   otherwise. cls swaps the wrapper class (e.g. "setup-field"). */
let fieldSeq = 0;
function field(labelText, input, cls = "field") {
  if (!input.id) input.id = "vs-field-" + ++fieldSeq;
  return el("div", { class: cls },
    el("label", { for: input.id, text: labelText }),
    input,
  );
}

/* Canonical full language names for the `language` wire field.
   The speech API's rule is to "always send the
   full language name — English, Spanish, French, Hindi, Italian, Japanese,
   Portuguese, Chinese; full names work for both tiers" (ISO codes are
   rejected by the premium tier) — and the Kokoro locales the speech server
   accepts (en, es, fr, hi, it, ja, pt, zh). The backend defaults to English
   (internal/voice DefaultLanguage), so English is the pre-selected default;
   the wire format is unchanged — the plain full name string. */
const LANGUAGES = ["Chinese", "English", "French", "Hindi", "Italian", "Japanese", "Portuguese", "Spanish"];
function languageSelect(id) {
  const sel = el("select", { id },
    ...LANGUAGES.map((n) => el("option", { value: n, text: n })),
  );
  sel.value = "English";
  return sel;
}

// Kokoro voice-ID prefixes: <locale><gender>. First letter = locale/region,
// second = gender. Used for built-in fast-tier voices (af_heart, bm_*, jf_*, …).
const KOKORO_LOCALE = {
  a: "American English", b: "British English", e: "Spanish", f: "French",
  h: "Hindi", i: "Italian", j: "Japanese", p: "Portuguese", z: "Chinese (Mandarin)",
};
const KOKORO_GENDER = { f: "Female", m: "Male" };
function kokoroPrefixMeaning(id) {
  const L = KOKORO_LOCALE[id[0]] || "Unknown locale";
  const G = KOKORO_GENDER[id[1]] || "";
  return G ? `${L} · ${G}` : L;
}

const state = {
  voices: [],
  nodes: [],
  defaultNode: "",
  sort: "name",
  query: "",
  tierFilter: "all",
  favorites: new Set(JSON.parse(localStorage.getItem("vs-favorites") || "[]")),
  hidden: new Set(JSON.parse(localStorage.getItem("vs-hidden") || "[]")),
  jobs: new Map(),
  polling: new Set(),
  activeAudio: null,
  activeVoiceId: null,
};

function isKokoroVoice(v) { return v.tier === "fast" || /^([a-z])[mf]_/.test(v.id); }
function kokoroGender(id) { const g = id[1]; return g === "f" ? "F" : g === "m" ? "M" : null; }
function kokoroAccent(id) { return KOKORO_LOCALE[id[0]] || null; }
const KOKORO_LOCALE_ISO = { a: "en", b: "en", e: "es", f: "fr", h: "hi", i: "it", j: "ja", p: "pt", z: "zh" };
const LANG_ISO = {
  "english": "en", "american english": "en", "british english": "en",
  "spanish": "es", "french": "fr", "hindi": "hi", "italian": "it",
  "japanese": "ja", "portuguese": "pt", "chinese": "zh", "chinese (mandarin)": "zh",
  "german": "de", "korean": "ko", "russian": "ru", "dutch": "nl",
  "polish": "pl", "turkish": "tr", "arabic": "ar", "vietnamese": "vi",
  "thai": "th", "indonesian": "id", "swedish": "sv", "norwegian": "no",
  "danish": "da", "finnish": "fi", "greek": "el", "hebrew": "he",
  "czech": "cs", "romanian": "ro", "hungarian": "hu", "ukrainian": "uk",
};
function langISO(v) {
  if (isKokoroVoice(v)) return KOKORO_LOCALE_ISO[v.id[0]] || "en";
  const key = (v.language || "").trim().toLowerCase();
  if (LANG_ISO[key]) return LANG_ISO[key];
  const guess = (v.language || "").replace(/[^a-z]/gi, "").slice(0, 2).toUpperCase();
  return guess || "—";
}
function kokoroTypeClass(v) {
  if (v.tier === "fast") return "type-fast";
  return v.type === "clone" ? "type-clone" : v.type === "design" ? "type-design" : "type-fast";
}
function logoFor(v) { return isKokoroVoice(v) ? "logos/kokoro.png" : "logos/qwen-light.svg"; }
function displayName(v) {
  if (v.name && v.name !== v.id) return v.name;
  const suffix = v.id.split("_").slice(1).join(" ");
  if (suffix) return suffix.replace(/\b\w/g, (c) => c.toUpperCase());
  return v.id;
}
function previewsOf(v) { return v.previews || []; }
function isEnglish(language) { return ["en", "english"].includes(String(language).toLowerCase()); }
const FLAG = { en: "🇬🇧", es: "🇪🇸", fr: "🇫🇷", hi: "🇮🇳", it: "🇮🇹", ja: "🇯🇵", pt: "🇧🇷", zh: "🇨🇳" };
function flagForLang(code) { return FLAG[code] || "🌐"; }
async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text);
    return;
  } catch (_) {}
  const ta = document.createElement("textarea");
  ta.value = text;
  ta.style.position = "absolute";
  ta.style.left = "-9999px";
  document.body.appendChild(ta);
  ta.select();
  try { document.execCommand("copy"); } catch (_) {}
  document.body.removeChild(ta);
}
function toggleStar(id) {
  if (state.favorites.has(id)) state.favorites.delete(id);
  else state.favorites.add(id);
  localStorage.setItem("vs-favorites", JSON.stringify([...state.favorites]));
  renderVoices();
  renderVoiceSelect();
}
function toggleHidden(id) {
  if (state.hidden.has(id)) state.hidden.delete(id);
  else state.hidden.add(id);
  localStorage.setItem("vs-hidden", JSON.stringify([...state.hidden]));
  renderVoices();
  renderVoiceSelect();
}
// Easter egg: switching from dark to light flashes "MY EYES !!!" for a moment (styles.css .me-eyes).
function flashMeEyes() {
  if (document.querySelector(".me-eyes")) return;
  const el = document.createElement("div");
  el.className = "me-eyes";
  el.setAttribute("aria-hidden", "true");
  const span = document.createElement("span");
  span.textContent = "MY EYES !!!";
  el.appendChild(span);
  document.body.appendChild(el);
  // 100 ms at full white, a 100 ms fade, gone at 200 ms. Timers, not a CSS animation: an animation can sit "pending"
  // in a slow or unfocused tab and would leave the overlay up past the 200 ms limit.
  setTimeout(() => el.classList.add("out"), 100);
  setTimeout(() => el.remove(), 200);
}
function applyTheme(t, persist = true) {
  document.documentElement.dataset.theme = t;
  if (persist) localStorage.setItem("vs-theme", t);
  // Keep the browser chrome (address bar / task switcher) in step with a
  // MANUAL theme toggle: both media-scoped <meta name="theme-color"> tags
  // (4-D put them in <head>) carry the active theme's color, so whichever
  // media query the OS resolves, the chrome matches the app. Values mirror
  // the static dark/light metas exactly.
  const color = t === "light" ? "#f3effc" : "#0a0514";
  document.querySelectorAll('meta[name="theme-color"]').forEach((m) => m.setAttribute("content", color));
}
function sortVoices(list) {
  const arr = list.slice();
  const fav = (v) => (state.favorites.has(v.id) ? 0 : 1);
  const key = state.sort;
  arr.sort((a, b) => {
    // "Pin to top" only pins for the sort mode that's actually about starred
    // status. Applying it unconditionally to every mode used to fragment
    // Type/Language grouping (one starred fast-tier voice would jump ahead
    // of the whole premium block) and made "Sort: Starred" indistinguishable
    // from "Sort: Name", since the pin already ran regardless of key.
    if (key === "starred" && fav(a) !== fav(b)) return fav(a) - fav(b);
    if (key === "type") return kokoroTypeClass(a).localeCompare(kokoroTypeClass(b)) || displayName(a).localeCompare(displayName(b));
    if (key === "language") return (a.language || "").localeCompare(b.language || "") || displayName(a).localeCompare(displayName(b));
    return displayName(a).localeCompare(displayName(b));
  });
  return arr;
}

function apiError(body, fallback) {
  const e = new Error(window.Readiness.explain(body?.error?.code, body?.error?.message || fallback));
  e.code = body?.error?.code || "";
  return e;
}

async function api(path, opts = {}) {
  const r = await fetch(path, opts);
  if (r.status === 204) return null;
  const ct = r.headers.get("content-type") || "";
  if (ct.includes("application/json")) {
    const body = await r.json();
    if (!r.ok) throw apiError(body, r.statusText);
    return body;
  }
  if (!r.ok) throw new Error(r.statusText);
  return r;
}

function banner(kind, text) {
  const host = $("#banner-host");
  host.innerHTML = "";
  if (!text) return null;
  const cls = { error: "err", ok: "ok" }[kind] || "warn";
  const node = el("div", { class: `banner banner-${cls}`, text });
  host.append(node);
  return node;
}

/* ── Shared dialog system: focus trapping, Escape, and focus return ── */
const DIALOG_FOCUSABLE = "a[href],button:not([disabled]),input:not([disabled]),select:not([disabled]),textarea:not([disabled]),[tabindex]:not([tabindex='-1'])";
const openDialogs = [];
let dialogSeq = 0;

function isTopmostDialog(node) {
  return openDialogs.length > 0 && openDialogs[openDialogs.length - 1] === node;
}

function dialogHeading(node) {
  for (const h of node.querySelectorAll("h1,h2,h3,h4")) {
    if (!h.closest("[hidden]")) return h;
  }
  return null;
}

function openDialog(node, opts = {}) {
  const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  node.setAttribute("role", "dialog");
  node.setAttribute("aria-modal", "true");
  node.tabIndex = -1;

  let closed = false;
  const handle = { node };

  function relabel() {
    const h = dialogHeading(node);
    if (h) {
      if (!h.id) h.id = "dlg-title-" + ++dialogSeq;
      node.setAttribute("aria-labelledby", h.id);
      node.removeAttribute("aria-label");
    } else if (opts.label) {
      node.setAttribute("aria-label", opts.label);
      node.removeAttribute("aria-labelledby");
    }
  }

  function release() {
    if (closed) return;
    closed = true;
    const i = openDialogs.indexOf(node);
    if (i >= 0) openDialogs.splice(i, 1);
    document.removeEventListener("keydown", onKey, true);
    watcher.disconnect();
    if (opener && opener.isConnected && !node.contains(opener)) opener.focus();
  }

  function onKey(e) {
    if (!isTopmostDialog(node)) return;
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      if (opts.onClose) opts.onClose();
      return;
    }
    if (e.key !== "Tab") return;
    // Filter out [hidden] content (inactive modal tabs, pending Redo buttons) so
    // first/last match the real tab order, which skips hidden elements.
    const items = [...node.querySelectorAll(DIALOG_FOCUSABLE)].filter((n) => !n.closest("[hidden]"));
    const active = document.activeElement;
    const inside = active instanceof Node && node.contains(active);
    if (items.length === 0) {
      e.preventDefault();
      node.focus();
      return;
    }
    const first = items[0];
    const last = items[items.length - 1];
    if (e.shiftKey ? active === first || active === node || !inside : active === last || active === node || !inside) {
      e.preventDefault();
      (e.shiftKey ? last : first).focus();
    }
  }

  const watcher = new MutationObserver(() => {
    if (!node.isConnected) release();
  });
  watcher.observe(document.body, { childList: true, subtree: true });

  relabel();
  openDialogs.push(node);
  document.addEventListener("keydown", onKey, true);
  (opts.focus || node).focus();

  handle.relabel = relabel;
  handle.close = () => {
    if (opts.onClose) { opts.onClose(); return; }
    release();
  };
  return handle;
}

function confirmDialog(opts) {
  return new Promise((resolve) => {
    let settled = false;
    const finish = (ok) => {
      if (settled) return;
      settled = true;
      backdrop.remove();
      resolve(ok);
    };
    const backdrop = el("div", {
      class: "modal-backdrop confirm-backdrop",
      onclick: (e) => { if (e.target === e.currentTarget) finish(false); },
    },
      el("div", { class: "modal confirm-modal" },
        el("h3", { text: opts.title }),
        opts.message ? el("div", { class: "sub", text: opts.message }) : null,
        el("div", { class: "modal-actions" },
          el("button", { class: "btn btn-ghost", type: "button", text: opts.cancelLabel || "Cancel", onclick: () => finish(false) }),
          el("button", { class: "btn btn-coral", type: "button", text: opts.confirmLabel || "OK", onclick: () => finish(true) }),
        ),
      ),
    );
    document.body.append(backdrop);
    openDialog($(".modal", backdrop), { label: opts.title, onClose: () => finish(false) });
  });
}

async function init() {
  if ("serviceWorker" in navigator) {
    navigator.serviceWorker.register("/sw.js").catch(() => {});
  }
  const savedTheme = localStorage.getItem("vs-theme");
  if (savedTheme === "light" || savedTheme === "dark") applyTheme(savedTheme);
  else applyTheme(matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark", false);
  if (state.favorites.size) {
    // Setting .value directly doesn't fire "change", so state.sort must be
    // set alongside it - otherwise the dropdown shows "Starred" on load
    // while voices still render in state.sort's default ("name") order,
    // a real (if subtle) mismatch between what's displayed and what's true.
    $("#voice-sort").value = "starred";
    state.sort = "starred";
  }
  wire();
  loadHealth();
  await Readiness.refresh();
  await loadVoices();
  loadProjects();
  initStripes();
  setInterval(() => { loadHealth(); Readiness.refresh(); }, 15000);
}

function initStripes() {
  const layers = Array.from(document.querySelectorAll(".stripe-layer"));
  if (!layers.length) return;
  const speeds = [0.12, 0.28, 0.5];
  const update = () => {
    const y = window.scrollY || window.pageYOffset || 0;
    layers.forEach((l, i) => { l.style.transform = `translate3d(0, ${y * (speeds[i] || 0.3)}px, 0)`; });
  };
  window.addEventListener("scroll", update, { passive: true });
  update();
}

function wire() {
  $("#describe-btn").addEventListener("click", () => openCreateModal("design"));
  $("#clone-btn").addEventListener("click", () => openCreateModal("clone"));
  $("#generate-btn").addEventListener("click", onGenerate);
  $("#gen-voice").addEventListener("change", onVoiceChange);
  $("#gen-speed").addEventListener("input", syncSpeedOutput);
  $("#gen-speed-reset").addEventListener("click", () => { $("#gen-speed").value = "1"; syncSpeedOutput(); });
  syncSpeedOutput();
  $("#voice-preview-btn").addEventListener("click", onPreviewVoice);
  $("#voice-sort").addEventListener("change", (e) => { state.sort = e.target.value; renderVoices(); });
  $("#voice-search").addEventListener("input", (e) => { state.query = e.target.value; renderVoices(); });
  document.querySelectorAll("#tier-chips .chip").forEach(chip => {
    chip.addEventListener("click", () => {
      document.querySelectorAll("#tier-chips .chip").forEach(c => c.classList.remove("active"));
      chip.classList.add("active");
      state.tierFilter = chip.dataset.tier;
      renderVoices();
    });
  });
  $("#theme-btn").addEventListener("click", () => {
    const next = document.documentElement.dataset.theme === "light" ? "dark" : "light";
    if (next === "light") flashMeEyes();
    applyTheme(next);
  });
  $("#gen-text").addEventListener("keydown", (e) => {
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) onGenerate();
  });
}

async function loadHealth() {
  try {
    const d = await api("/api/health");
    state.nodes = d.nodes || [];
    state.defaultNode = d.default_node;
    renderNodeSelect();
  } catch (e) {
    banner("error", "Can't reach the studio server — " + e.message);
  }
}

function renderNodeSelect() {
  const sel = $("#gen-node");
  const cur = sel.value;
  sel.innerHTML = "";
  sel.append(el("option", { value: "auto", text: "Auto (best available)" }));
  const usable = state.nodes.length ? state.nodes : [{ name: state.defaultNode }];
  for (const n of usable) {
    sel.append(el("option", { value: n.name, text: n.name }));
  }
  if ([...sel.options].some(o => o.value === cur)) sel.value = cur;
  else sel.value = "auto";
}

async function loadVoices() {
  try {
    const d = await api("/api/voices");
    state.voices = d.voices || [];
    renderVoices();
    renderVoiceSelect();
  } catch (e) {
    banner("error", "Couldn't load voices — " + e.message);
  }
}

function matchesTier(v, filter) {
  if (filter === "starred") return state.favorites.has(v.id);
  if (filter !== "all") return v.tier === filter;
  return true;
}

function filterVoices(list) {
  const q = state.query.trim().toLowerCase();
  return list.filter(v => {
    if (!matchesTier(v, state.tierFilter)) return false;
    if (q && !displayName(v).toLowerCase().includes(q) && !v.id.toLowerCase().includes(q)) return false;
    return true;
  });
}

function updateVoiceCount(shown, total) {
  const el2 = $("#voice-count");
  if (!el2) return;
  el2.textContent = (shown === total) ? `${total} voices` : `${shown} of ${total} voices`;
}

function renderVoices() {
  const grid = $("#voice-grid");
  grid.innerHTML = "";
  const notHidden = state.voices.filter(v => !state.hidden.has(v.id));
  updateVoiceCount(0, notHidden.length);
  if (state.voices.length === 0) {
    grid.append(el("div", { class: "empty", text: Readiness.emptyVoicesText() }));
    return;
  }
  const filtered = filterVoices(notHidden);
  const visible = sortVoices(filtered);
  updateVoiceCount(visible.length, notHidden.length);
  if (visible.length === 0) {
    let msg = "All voices are hidden. Open Setup to show them again.";
    if (state.tierFilter === "starred" && !state.query.trim()) {
      msg = "No starred voices yet — click the star on a card to pin it here.";
    } else if (state.query.trim() || state.tierFilter !== "all") {
      msg = "No voices match your search or filter.";
    }
    grid.append(el("div", { class: "empty", text: msg }));
    return;
  }
  for (const v of visible) {
    const fast = isKokoroVoice(v);
    const starred = state.favorites.has(v.id);
    const card = el("div", { class: `voice-card ${kokoroTypeClass(v)}` + (starred ? " starred" : ""), "data-voice": v.id });

    const logo = el("img", { class: "model-logo", src: logoFor(v), alt: fast ? "Fast voice" : "Premium voice" });

    const copy = el("button", { class: "btn-icon copy", type: "button", title: "Copy voice ID", "aria-label": "Copy ID", text: "⧉" });
    copy.addEventListener("click", (e) => { e.stopPropagation(); copyText(v.id); });

    const meta = el("div", { class: "card-meta" });
    const g = fast ? kokoroGender(v.id) : null;
    if (g) meta.append(el("span", { class: "badge b-gender", title: g === "F" ? "Female" : "Male", text: g }));
    meta.append(el("span", { class: "badge b-lang", title: v.language || "—", text: langISO(v) }));
    if (v.engine) meta.append(el("span", { class: "badge b-engine", title: "Rendered by the speech engine " + v.engine, text: v.engine }));
    if (v.deploy_state) {
      const why = v.deploy_code ? Readiness.explain(v.deploy_code) : "The speech server does not have this voice.";
      meta.append(el("span", { class: "badge b-unsent", title: why, text: v.deploy_state === "stale" ? "update not sent" : "not on server" }));
    }

    const info = el("div", { class: "card-info" },
      el("div", { class: "display-name", text: displayName(v) }),
      el("div", { class: "voice-id-row" },
        el("div", { class: "voice-id mono", text: v.id, title: kokoroPrefixMeaning(v.id) }),
        copy,
        meta,
      ),
    );

    const actions = el("div", { class: "card-actions" });

    if (!fast) {
      const kebab = el("button", { class: "btn-icon kebab", type: "button", title: "More actions", "aria-label": "Voice actions" }, "⋯");
      kebab.addEventListener("click", (e) => {
        e.stopPropagation();
        const r = kebab.getBoundingClientRect();
        window.openVoiceActionMenu?.(r.right, r.bottom + 4, v.id, displayName(v));
      });
      actions.append(kebab);
    }

    if (v.type === "clone") {
      const hasNote = !!(v.rights_note && v.rights_note.trim());
      const rights = el("button", {
        class: "btn-icon rights-flag" + (hasNote ? " on" : ""),
        type: "button",
        title: hasNote ? "Rights follow-up: " + v.rights_note : "No rights follow-up noted — click to add one",
        "aria-label": "Rights note",
        text: "⚑",
      });
      rights.addEventListener("click", (e) => { e.stopPropagation(); openRightsNoteModal(v); });
      actions.append(rights);
      const styled = !!v.style;
      const styleBtn = el("button", {
        class: "btn-icon style-flag" + (styled ? " on" : ""),
        type: "button",
        title: styled ? "Style settings (customised): age, pace, baseline mood" : "Style settings: age, pace, baseline mood",
        "aria-label": "Style settings",
        text: "✦",
      });
      styleBtn.addEventListener("click", (e) => { e.stopPropagation(); window.openStyleModal?.(v); });
      actions.append(styleBtn);
    }

    const star = el("button", {
      class: "btn-icon star" + (starred ? " on" : ""),
      type: "button",
      title: "Pin to top",
      "aria-label": "Star",
      "aria-pressed": starred ? "true" : "false",
      text: starred ? "★" : "☆",
    });
    star.addEventListener("click", (e) => { e.stopPropagation(); toggleStar(v.id); });
    actions.append(star);

    const [mainLine, englishLine] = previewsOf(v);
    const hasNative = fast && !!englishLine;
    if (hasNative) {
      const play2 = el("button", { class: "btn-icon play2 has-flag", type: "button", title: "Play in English", "aria-label": "Play sample in English" },
        el("span", { class: "flag", text: flagForLang("en") }),
        el("span", { class: "play-icon", text: "▶" }),
      );
      play2.addEventListener("click", (e) => { e.stopPropagation(); playPreview(v, englishLine); });
      actions.append(play2);
    }
    const play = el("button", { class: "btn-icon play", type: "button", title: "Play", "aria-label": "Play sample" },
      el("span", { class: "play-icon", text: "▶" }),
    );
    if (hasNative) {
      play.classList.add("has-flag");
      play.prepend(el("span", { class: "flag", text: flagForLang(mainLine.language) }));
    }
    play.addEventListener("click", (e) => { e.stopPropagation(); playSample(v); });
    actions.append(play);

    if (v.deploy_state) {
      const send = el("button", { class: "btn btn-ghost btn-sm send-voice", type: "button", text: "Send to server" });
      send.addEventListener("click", (e) => { e.stopPropagation(); sendToServer(v, send); });
      send.addEventListener("keydown", (e) => e.stopPropagation());
      actions.prepend(send);
    }

    card.append(logo, info, actions);
    const chosen = $("#gen-voice").value === v.id;
    card.setAttribute("role", "option");
    card.setAttribute("aria-selected", chosen ? "true" : "false");
    card.tabIndex = 0;
    if (chosen) card.classList.add("selected");
    card.addEventListener("click", () => selectVoice(v.id));
    card.addEventListener("keydown", (e) => {
      if ((e.key === "Enter" || e.key === " ") && e.target === card) { e.preventDefault(); selectVoice(v.id); }
    });
    grid.append(card);
  }
}

// The Voices list is the voice picker for Generate. #gen-voice is a hidden state holder (direction.js and style.js
// read its value and listen for its change event); clicking a card sets it and fires that event.
function renderVoiceSelect() {
  const sel = $("#gen-voice");
  const cur = sel.value;
  sel.innerHTML = "";
  const list = state.voices.filter(v => !state.hidden.has(v.id));
  for (const v of list) {
    sel.append(el("option", { value: v.id, text: v.name + (v.builtin ? " (built-in)" : "") }));
  }
  const def = list.find(v => v.id === "af_heart") || list[0];
  if ([...sel.options].some(o => o.value === cur)) sel.value = cur;
  else if (def) sel.value = def.id;
  onVoiceChange();
}

function selectVoice(id) {
  const sel = $("#gen-voice");
  if (sel.value === id || ![...sel.options].some(o => o.value === id)) return;
  sel.value = id;
  sel.dispatchEvent(new Event("change"));
}

function syncSelectedVoice(v) {
  $("#sv-name").textContent = v ? displayName(v) : "Choose a voice";
  const tier = v ? (v.tier === "fast" ? "Fast" : v.tier === "premium" ? "Premium" : (v.tier || "")) : "";
  $("#sv-meta").textContent = v ? [v.id, tier].filter(Boolean).join(" · ") : "";
  document.querySelectorAll("#voice-grid .voice-card").forEach(c => {
    const on = !!v && c.dataset.voice === v.id;
    c.classList.toggle("selected", on);
    c.setAttribute("aria-selected", on ? "true" : "false");
  });
}

function onVoiceChange() {
  const v = state.voices.find(x => x.id === $("#gen-voice").value);
  $("#voice-preview-btn").disabled = !v;
  $("#speed-row").hidden = !(v && v.tier === "fast");
  syncSelectedVoice(v);
  Readiness.syncGenerate();
}

function genSpeed() {
  return Number($("#gen-speed").value);
}

function syncSpeedOutput() {
  const out = $("#gen-speed-out");
  out.textContent = genSpeed().toFixed(2) + "×";
  $("#gen-speed").setAttribute("aria-valuetext", out.textContent);
}

async function onPreviewVoice() {
  const id = $("#gen-voice").value;
  const v = state.voices.find(x => x.id === id);
  if (!v) return;
  if (state.activeVoiceId === id && state.activeAudio) {
    if (state.activeAudio.paused) {
      state.activeAudio.play().catch(() => {});
      updatePreviewIcons(id, true);
    } else {
      state.activeAudio.pause();
      updatePreviewIcons(id, false);
    }
    return;
  }
  await playSample(v, true);
}

async function playSample(v, inline = false) {
  stopAudio();
  if (v.builtin) {
    await playPreview(v);
    return;
  }
  const url = `/api/voices/${v.id}/sample`;
  let r = await fetch(url).catch(() => null);
  if (r && r.status === 404) {
    const job = await api(`/api/voices/${v.id}/sample`, {
      method: "POST", headers: { "Content-Type": "application/json" }, body: "{}",
    }).catch(() => null);
    if (job) {
      banner("warn", `Generating sample for ${v.name}…`);
      const done = await pollJob(job.job_id, true);
      await loadVoices();
      if (done && done.state === "failed") {
        banner("error", `The sample for ${v.name} could not be made: ${Readiness.explain(done.error_code, done.error)}`);
        return;
      }
      r = await fetch(url).catch(() => null);
    }
  }
  if (!r || !r.ok) { banner("error", "No sample available yet."); return; }
  banner("");
  const blob = await r.blob();
  const audio = new Audio(URL.createObjectURL(blob));
  state.activeAudio = audio;
  state.activeVoiceId = v.id;
  audio.addEventListener("ended", () => {
    state.activeAudio = null;
    state.activeVoiceId = null;
    updatePreviewIcons(null, false);
  });
  audio.play().catch(() => {});
  updatePreviewIcons(v.id, true);
}

async function playPreview(v, opts = {}) {
  stopAudio();
  banner("");
  let text = opts.text, language = opts.language;
  if (text === undefined) {
    const line = previewsOf(v)[0];
    if (line) { text = line.text; language = line.language; }
  }
  const body = { tier: v.tier };
  if (text) body.text = text;
  if (language) body.language = language;
  try {
    const r = await fetch(`/api/voices/${v.id}/preview`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
    if (!r.ok) {
      const body = await r.json().catch(() => null);
      banner("error", `Preview unavailable for ${v.name}: ${apiError(body, r.statusText).message}`);
      return;
    }
    const blob = await r.blob();
    const audio = new Audio(URL.createObjectURL(blob));
    state.activeAudio = audio;
    state.activeVoiceId = v.id;
    audio.addEventListener("ended", () => {
      state.activeAudio = null;
      state.activeVoiceId = null;
      updatePreviewIcons(null, false);
    });
    audio.play().catch(() => {});
    updatePreviewIcons(v.id, true);
  } catch (e) {
    banner("error", e.message || "Preview failed.");
  }
}

function stopAudio() {
  if (state.activeAudio) {
    state.activeAudio.pause();
    state.activeAudio = null;
  }
  state.activeVoiceId = null;
  updatePreviewIcons(null, false);
}

function updatePreviewIcons(voiceId, playing) {
  const btn = $("#voice-preview-btn");
  if (btn) {
    if (voiceId && playing) {
      btn.textContent = "⏸";
      btn.title = "Pause preview";
      btn.setAttribute("aria-label", "Pause preview");
    } else {
      btn.textContent = "▶";
      btn.title = "Preview voice";
      btn.setAttribute("aria-label", "Preview voice");
    }
  }
  document.querySelectorAll(".voice-card .btn-icon.play").forEach((b) => {
    const vid = b.closest(".voice-card") ? b.closest(".voice-card").dataset.voice : null;
    const active = vid === voiceId && playing;
    const label = active ? "⏸" : "▶";
    const icon = b.querySelector(".play-icon");
    if (icon) icon.textContent = label;
    else b.textContent = label;
    b.title = active ? "Pause sample" : "Play sample";
    // the accessible name follows the action — a bare
    // ▶/⏸ glyph is not a name, and the label must swap with the state.
    b.setAttribute("aria-label", active ? "Pause sample" : "Play sample");
  });
}

async function onGenerate() {
  const text = window.DirectionUI ? window.DirectionUI.textForSend() : $("#gen-text").value.trim();
  if (!text) { banner("error", "Text is required."); return; }
  const btn = $("#generate-btn");
  btn.disabled = true;
  try {
    const voiceId = $("#gen-voice").value;
    const voice = state.voices.find(x => x.id === voiceId);
    const d = await api("/api/generate", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        input: text,
        voice: voiceId,
        response_format: $("#gen-format").value,
        tier: voice ? voice.tier : undefined,
        speed: voice && voice.tier === "fast" && genSpeed() !== 1 ? genSpeed() : undefined,
        node: $("#gen-node").value,
      }),
    });
    banner("");
    pollJob(d.job_id);
  } catch (e) {
    banner("error", e.message);
  } finally {
    Readiness.syncGenerate();
  }
}

// Deleting generated audio cannot be undone, so the first click arms the button ("Delete?") and a second click within 4 s does it.
// The server refuses audio that a project still uses (409 in_use); its message names the project and is shown as is.
function jobDeleteButton(id, jobEl) {
  const btn = el("button", { class: "btn-icon icon-delete job-delete", type: "button", title: "Delete this audio", "aria-label": "Delete this audio" }, "✕");
  let armed = null;
  const disarm = () => { clearTimeout(armed); armed = null; btn.textContent = "✕"; btn.classList.remove("armed"); btn.setAttribute("aria-label", "Delete this audio"); };
  btn.addEventListener("click", async () => {
    if (!armed) {
      btn.textContent = "Delete?"; btn.classList.add("armed"); btn.setAttribute("aria-label", "Confirm: delete this audio");
      armed = setTimeout(disarm, 4000);
      return;
    }
    disarm();
    btn.disabled = true;
    try {
      await api(`/api/jobs/${id}`, { method: "DELETE" });
      jobEl.remove();
    } catch (e) {
      btn.disabled = false;
      banner("error", e.message);
    }
  });
  return btn;
}

async function pollJob(id, silent = false) {
  if (state.polling.has(id)) return null;
  state.polling.add(id);
  const strip = $("#job-strip");
  const jobEl = el("div", { class: "job", "aria-live": "polite" },
    el("span", { class: "state", text: "queued" }),
    el("span", { class: "meta", text: "…" }),
  );
  if (!silent) strip.prepend(jobEl);

  let lastKey = "";
  const update = (j) => {
    const key = `${j.state}|${j.voice || ""}|${j.format || ""}|${j.error || ""}`;
    if (key === lastKey) return;
    lastKey = key;
    jobEl.className = `job ${j.state}`;
    $(".state", jobEl).textContent = labelFor(j.state);
    const meta = $(".meta", jobEl);
    if (j.state === "complete") {
      meta.innerHTML = "";
      meta.append(
        el("strong", { text: j.voice || "voice" }),
        document.createTextNode("  " + (j.format || "").toUpperCase() + "  ready"),
      );
      jobEl.append(
        el("div", { class: "job-actions" },
          el("a", { class: "btn btn-ghost btn-sm", href: `/api/jobs/${id}/audio`, download: `voice-studio.${j.format || "wav"}`, text: "Download" }),
          el("button", { class: "btn btn-ghost btn-sm", type: "button", text: "Reuse text", title: "Load this job's text back into Generate", onclick: () => reuseJobText(id) }),
          el("button", { class: "btn btn-ghost btn-sm", type: "button", text: "Open in timeline", onclick: () => openFromJob(id, j) }),
          jobDeleteButton(id, jobEl),
        ),
        el("audio", { controls: "", src: `/api/jobs/${id}/audio` }),
      );
    } else if (j.state === "failed") {
      meta.textContent = Readiness.explain(j.error_code, j.error || "failed");
      meta.title = j.error || "";
    } else {
      meta.innerHTML = "";
      meta.append(el("strong", { text: j.voice || "voice" }), document.createTextNode("  " + (labelFor(j.state).toLowerCase())));
      const prog = el("div", { class: "progress" }, el("div", { class: "bar" }));
      meta.append(prog);
    }
  };

  if (!silent && "EventSource" in window) {
    let resolved = false;
    const es = new EventSource("/api/jobs/events");
    const timeout = setTimeout(() => { if (!resolved) { es.close(); pollLoop(); } }, 3000);
    es.onmessage = (ev) => {
      try {
        const j = JSON.parse(ev.data);
        if (j.ID === id || j.id === id) {
          resolved = true;
          clearTimeout(timeout);
          update(j);
          if (j.state === "complete" || j.state === "failed") { es.close(); state.polling.delete(id); }
        }
      } catch (_) {}
    };
    es.onerror = () => { if (!resolved) { clearTimeout(timeout); es.close(); pollLoop(); } };
    return null;
  }
  return pollLoop();

  async function pollLoop() {
    let done = null;
    for (;;) {
      try {
        const j = await api(`/api/jobs/${id}`);
        update(j);
        if (j.state === "complete" || j.state === "failed") { done = j; break; }
      } catch (_) { break; }
      await new Promise(res => setTimeout(res, 1200));
    }
    state.polling.delete(id);
    return done;
  }
}

function labelFor(state) {
  return ({ queued: "Queued", running: "Generating…", complete: "Ready", failed: "Failed" })[state] || state;
}

// The reuse call site: GET /api/jobs/{id}
// truncates Input for display, so the full text comes from the list endpoint,
// which serialises the stored job unchanged.
async function reuseJobText(id) {
  try {
    const d = await api("/api/jobs?limit=200");
    const job = (d.jobs || []).find((x) => x.id === id);
    if (!job || !job.input) throw new Error("Could not find this job's stored text.");
    const ta = $("#gen-text");
    ta.value = job.input;
    ta.focus();
    ta.dispatchEvent(new Event("input", { bubbles: true }));
    if (!job.input.includes("<")) return;
    banner("warn", "That job's text carries style tags: they will be sent as typed. To direct it with rows instead, switch Advanced: tag text on and off — that converts the tags into rows.");
  } catch (e) {
    banner("error", e.message);
  }
}

/* ── Create modal ── */
function openCreateModal(mode) {
  const host = $("#modal-host");
  host.innerHTML = "";
  const close = () => { host.innerHTML = ""; };
  host.append(el("div", { class: "modal-backdrop", onclick: (e) => { if (e.target === e.currentTarget) close(); } },
    el("div", { class: "modal" },
      el("div", { class: "tabs" },
        el("button", { class: "tab" + (mode === "design" ? " active" : ""), text: "Describe", onclick: () => switchTab("design") }),
        el("button", { class: "tab" + (mode === "clone" ? " active" : ""), text: "Clone from audio", onclick: () => switchTab("clone") }),
      ),
      designForm(),
      cloneForm(),
      el("div", { class: "modal-actions" },
        el("button", { class: "btn btn-ghost", type: "button", text: "Cancel", onclick: close }),
        el("button", { class: "btn btn-primary", type: "button", id: "save-voice", text: "Save voice" }),
      ),
    ),
  ));
  const dlg = openDialog($(".modal", host), { onClose: close });
  switchTab(mode);

  function switchTab(m) {
    $("#tab-design").hidden = m !== "design";
    $("#tab-clone").hidden = m !== "clone";
    [...host.querySelectorAll(".tab")].forEach((t, i) => {
      t.classList.toggle("active", (i === 0) === (m === "design"));
    });
    $("#save-voice").onclick = () => (m === "design" ? submitDesign(close) : submitClone(close));
    dlg.relabel();
  }
}

/* ── Rights-note modal (clone voices only) ── */
function openRightsNoteModal(v) {
  const host = $("#modal-host");
  host.innerHTML = "";
  const close = () => { host.innerHTML = ""; };
  const input = el("textarea", {
    id: "rights-note-text",
    style: "min-height:70px",
    placeholder: "e.g. need signed release from Sam before production use",
    maxlength: "280",
    text: v.rights_note || "",
  });
  host.append(el("div", { class: "modal-backdrop", onclick: (e) => { if (e.target === e.currentTarget) close(); } },
    el("div", { class: "modal" },
      el("h3", { text: "Rights follow-up — " + v.name }),
      el("div", { class: "sub", text: "Local reminder only — never sent to the inference server, never shown to anyone but you." }),
      field("Note", input),
      el("div", { class: "modal-actions" },
        el("button", { class: "btn btn-ghost", type: "button", text: "Cancel", onclick: close }),
        el("button", { class: "btn btn-coral", type: "button", text: "Clear", onclick: () => saveRightsNote(v.id, "", close) }),
        el("button", { class: "btn btn-primary", type: "button", text: "Save", onclick: () => saveRightsNote(v.id, input.value.trim(), close) }),
      ),
    ),
  ));
  openDialog($(".modal", host), { onClose: close, focus: input });
}

async function saveRightsNote(id, note, close) {
  if (note.length > 280) { banner("error", "Note exceeds max length."); return; }
  try {
    await api(`/api/voices/${encodeURIComponent(id)}/rights-note`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ note }),
    });
    close();
    banner("warn", note ? "Rights follow-up noted." : "Rights follow-up cleared.");
    await loadVoices();
  } catch (e) {
    banner("error", e.message);
  }
}

// The Engine choice for a new voice. The node says which engines it has (GET /api/engines); if it offers no choice, or none of this kind, the control
// stays hidden and the voice uses the node's default for its kind. The engine is fixed when the voice is created.
function engineField(mode, selectId) {
  const wrap = el("div", { class: "field", style: "display:none" });
  api("/api/engines").then((d) => {
    const list = ((d && d.engines) || []).filter((e) => e.mode === mode);
    if (!d || !d.available || list.length === 0) return;
    const sel = el("select", { id: selectId },
      el("option", { value: "", text: "Default for this kind" }),
      ...list.map((e) => el("option", { value: e.name, text: (e.label && e.label !== e.name ? e.label + " — " : "") + e.name + " (" + (e.state || "idle") + ")" })),
    );
    // help text is linked via aria-describedby, and the
    // Engine label is associated with its select.
    const help = el("div", {
      class: "sub", id: selectId + "-help",
      text: "The engine that renders this voice, now and when it is used later. It cannot be changed afterwards; to use another engine, make a second voice with its own name.",
    });
    sel.setAttribute("aria-describedby", selectId + "-help");
    wrap.append(field("Engine", sel), help);
    wrap.style.display = "";
  }).catch(() => {});
  return wrap;
}

function designForm() {
  return el("div", { id: "tab-design" },
    el("h3", { text: "Describe a voice" }),
    el("div", { class: "sub", text: "Free-text description — the model designs a voice from it." }),
    el("div", { class: "field-row" },
      field("Voice ID", el("input", { type: "text", id: "d-id", placeholder: "narrator_low", pattern: "[a-z0-9_-]+" })),
      field("Display name", el("input", { type: "text", id: "d-name", placeholder: "Narrator (low)" })),
    ),
    field("Description", el("textarea", { id: "d-instruct", placeholder: "A calm, low-register male voice, slow pace, slightly gravelly.", style: "min-height:70px" })),
    field("Language", languageSelect("d-language")),
    engineField("voicedesign", "d-engine"),
  );
}

function cloneForm() {
  const drop = el("label", { class: "file-drop", for: "c-file", text: "Choose a reference clip (wav/mp3/flac/m4a/ogg, 1–30s, mono)" },
    el("input", { type: "file", id: "c-file", accept: ".wav,.mp3,.flac,.m4a,.ogg", style: "display:none" }),
  );
  drop.querySelector("input").addEventListener("change", () => {
    const f = drop.querySelector("input").files[0];
    if (f) { drop.classList.add("has-file"); drop.firstChild.textContent = f.name + "  "; }
  });
  // x-vector-only mode is an explicit control instead of the hidden
  // "leave the transcript blank" convention. Checked → send
  // x_vector_only=true and disable/clear the transcript; unchecked → the
  // previous behavior exactly (blank transcript still means x-vector-only).
  const xOnly = el("input", { type: "checkbox", id: "c-xonly" });
  xOnly.addEventListener("change", () => {
    const ta = $("#c-reftext");
    ta.disabled = xOnly.checked;
    if (xOnly.checked) ta.value = "";
  });
  const rightsHelp = el("div", {
    class: "sub", id: "c-rights-help",
    text: "Only shown on this voice's card as a follow-up flag — never sent to the inference server.",
  });
  const rightsInput = el("input", {
    type: "text", id: "c-rights",
    placeholder: "e.g. need signed release from Sam — leave blank if this is your own voice",
    maxlength: "280",
    "aria-describedby": "c-rights-help",
  });
  const rightsField = field("Rights note (optional)", rightsInput);
  rightsField.append(rightsHelp);
  return el("div", { id: "tab-clone" },
    el("h3", { text: "Clone from audio" }),
    el("div", { class: "sub", text: "Upload a clean 1–30s reference clip, single speaker." }),
    el("div", { class: "field-row" },
      field("Voice ID", el("input", { type: "text", id: "c-id", placeholder: "cohost" })),
      field("Display name", el("input", { type: "text", id: "c-name", placeholder: "Co-host (cloned)" })),
    ),
    el("div", { class: "field" }, drop),
    el("div", { class: "field field-check" },
      xOnly,
      el("label", { for: "c-xonly", text: "Clone timbre only — no transcript" }),
    ),
    field("Transcript (optional)", el("textarea", { id: "c-reftext", placeholder: "Exact transcript of the reference clip…", style: "min-height:60px" })),
    field("Language", languageSelect("c-language")),
    engineField("base", "c-engine"),
    rightsField,
  );
}

async function afterCreate(name, d) {
  const failed = Readiness.deployFailures(d.deploy);
  await loadVoices();
  if (failed.length) {
    banner("error", `Saved “${name}” in Voice Studio, but it could not be sent to the speech server. ${failed.join(" ")} Use “Send to server” on the voice to try again.`);
    return;
  }
  if (!Object.keys(d.deploy || {}).length) {
    banner("warn", `Saved “${name}” in Voice Studio. No speech server is set, so it cannot speak yet.`);
    return;
  }
  await trackSample(name, d.sample_job_id);
}

async function trackSample(name, jobId) {
  if (!jobId) { banner("ok", `Saved “${name}”.`); return; }
  const progress = banner("warn", `Saved “${name}”. Making its sample…`);
  const job = await pollJob(jobId, true);
  await loadVoices();
  const stillShown = progress && progress.isConnected;
  if (job && job.state === "failed") {
    banner("error", `“${name}” was saved, but its sample could not be made: ${Readiness.explain(job.error_code, job.error)}`);
  } else if (stillShown) {
    if (job) banner("ok", `“${name}” is ready.`);
    else banner("warn", `“${name}” was saved. The state of its sample is unknown.`);
  }
}

async function removeVoice(id) {
  const d = await api(`/api/voices/${id}`, { method: "DELETE" });
  await loadVoices();
  const failed = Readiness.deployFailures(d.deploy);
  if (failed.length) banner("error", `Deleted here, but the speech server still has this voice, and a sync would bring it back. ${failed.join(" ")}`);
  else banner("ok", "Voice deleted.");
}

async function sendToServer(v, button) {
  button.disabled = true;
  try {
    const d = await api(`/api/voices/${v.id}/deploy`, { method: "POST" });
    const failed = Readiness.deployFailures(d.deploy);
    await loadVoices();
    if (failed.length) banner("error", `“${v.name}” could not be sent. ${failed.join(" ")}`);
    else if (d.sample_job_id) await trackSample(v.name, d.sample_job_id);
    else banner("ok", `“${v.name}” is on the speech server.`);
  } catch (e) {
    banner("error", e.message);
  } finally {
    button.disabled = false;
  }
}

async function submitDesign(close) {
  const id = $("#d-id").value.trim().toLowerCase();
  const name = $("#d-name").value.trim();
  const instruct = $("#d-instruct").value.trim();
  const language = $("#d-language").value.trim() || "English";
  if (!id || !name || !instruct) { banner("error", "ID, name, and description are required."); return; }
  const btn = $("#save-voice");
  btn.disabled = true;
  try {
    const d = await api("/api/voices", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ id, name, instruct, language, engine: ($("#d-engine") || {}).value || "" }),
    });
    close();
    await afterCreate(name, d);
  } catch (e) {
    banner("error", e.message);
  } finally {
    btn.disabled = false;
  }
}

async function submitClone(close) {
  const id = $("#c-id").value.trim().toLowerCase();
  const name = $("#c-name").value.trim();
  const language = $("#c-language").value.trim() || "English";
  const xOnly = $("#c-xonly").checked;
  const refText = xOnly ? "" : $("#c-reftext").value.trim();
  const rightsNote = $("#c-rights").value.trim();
  const fileInput = $("#c-file");
  const file = fileInput && fileInput.files[0];
  if (!id || !name || !file) { banner("error", "ID, name, and reference clip are required."); return; }
  const fd = new FormData();
  fd.append("id", id);
  fd.append("name", name);
  fd.append("language", language);
  fd.append("ref_text", refText);
  // Checked → always x-vector-only; unchecked → the historical wire behavior
  // (a blank transcript still selects x-vector-only on the backend).
  fd.append("x_vector_only", xOnly ? "true" : refText ? "false" : "true");
  fd.append("rights_note", rightsNote);
  const cEngine = ($("#c-engine") || {}).value || "";
  if (cEngine) fd.append("engine", cEngine);
  fd.append("audio", file);
  const btn = $("#save-voice");
  btn.disabled = true;
  try {
    const d = await api("/api/voices", { method: "POST", body: fd });
    close();
    await afterCreate(name, d);
  } catch (e) {
    banner("error", e.message);
  } finally {
    btn.disabled = false;
  }
}

document.addEventListener("DOMContentLoaded", init);
