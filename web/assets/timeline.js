"use strict";

const tl = {
  project: null,
  clips: [],
  totalMs: 0,
  currentMs: 0,
  playing: false,
  currentClipIdx: -1,
  currentWordIdx: -1,
  peaks: null,
  columnWord: null,
  wordSpans: [],
  wordEls: [],
  rafId: null,
  audioCtx: null,
  canvasCtx: null,
  colors: {},
  snap: false,
  selectedClipIdx: -1,
};

function getAudioContext() {
  if (!tl.audioCtx) {
    tl.audioCtx = new (window.AudioContext || window.webkitAudioContext)();
  }
  if (tl.audioCtx.state === "suspended") tl.audioCtx.resume();
  return tl.audioCtx;
}

async function openTimeline(projectId) {
  try {
    const p = await api(`/api/projects/${projectId}`);
    tl.project = p;
    $("#timeline-title").textContent = p.name;
    $("#lobby").hidden = true;
    $("#timeline-surface").hidden = false;

    getAudioContext();

    tl.clips = [];
    for (const clip of p.clips) {
      if (!clip.source_job_id) continue;
      try {
        const rc = await loadClipData(clip);
        tl.clips.push(rc);
      } catch (_) {}
    }

    tl.totalMs = p.duration_ms || 0;
    tl.currentMs = 0;
    tl.currentClipIdx = -1;
    tl.currentWordIdx = -1;
    tl.playing = false;

    renderAll();
    window.scrollTo(0, 0);
  } catch (e) {
    banner("error", "Couldn't open project — " + e.message);
  }
}

function closeTimeline() {
  try {
    pausePlayback();
  } catch (_) {}
  for (const rc of tl.clips) {
    try {
      if (rc.audioEl) {
        rc.audioEl.pause();
        rc.audioEl.src = "";
      }
    } catch (_) {}
  }
  if (tl.rafId) {
    cancelAnimationFrame(tl.rafId);
    tl.rafId = null;
  }
  tl.project = null;
  tl.clips = [];
  tl.playing = false;
  $("#timeline-surface").hidden = true;
  $("#lobby").hidden = false;
  loadProjects();
}

async function loadClipData(clip) {
  const rc = {
    clip,
    audioBuffer: null,
    audioEl: null,
    words: [],
    trimInMs: clip.trim_in_ms || 0,
    trimOutMs: clip.trim_out_ms || 0,
    sourceDurationMs: clip.source_duration_ms || 0,
    positionMs: clip.position_ms || 0,
    delayAfterMs: clip.delay_after_ms || 0,
    effectiveDurationMs: 0,
  };
  rc.effectiveDurationMs = clipEffectiveDur(rc);

  rc.audioEl = new Audio(`/api/jobs/${clip.source_job_id}/audio`);
  rc.audioEl.preload = "auto";

  try {
    const resp = await fetch(`/api/jobs/${clip.source_job_id}/audio`);
    if (resp.ok) {
      const buf = await resp.arrayBuffer();
      rc.audioBuffer = await getAudioContext().decodeAudioData(buf);
    }
  } catch (e) {
    console.warn("decode audio for clip", clip.id, e);
  }

  if (clip.alignment && clip.alignment.length > 0) {
    const trimEnd = rc.trimOutMs > 0 ? rc.trimOutMs : rc.sourceDurationMs;
    for (const w of clip.alignment) {
      if (w.end_ms <= rc.trimInMs || w.start_ms >= trimEnd) continue;
      const s = Math.max(0, w.start_ms - rc.trimInMs);
      const e2 = Math.min(rc.effectiveDurationMs, w.end_ms - rc.trimInMs);
      if (e2 > s) {
        rc.words.push({ word: w.word, startMs: s, endMs: e2 });
      }
    }
  }

  return rc;
}

function clipEffectiveDur(rc) {
  let dur = rc.sourceDurationMs;
  if (rc.trimOutMs > 0 && rc.trimOutMs < dur) dur = rc.trimOutMs;
  dur -= rc.trimInMs;
  if (dur < 0) dur = 0;
  return dur;
}

async function loadProjects() {
  try {
    const d = await api("/api/projects");
    renderProjects(d.projects || []);
  } catch (e) {
    console.warn("load projects", e);
  }
}

function renderProjects(projects) {
  const list = $("#projects-list");
  if (!list) return;
  list.innerHTML = "";
  if (projects.length === 0) {
    list.append(el("div", { class: "empty", text: "No projects yet. Generate speech to add clips to the timeline." }));
    return;
  }
  for (const p of projects) {
    const card = el("div", { class: "project-card", onclick: () => openTimeline(p.id) });
    const del = el("button", { class: "btn-icon icon-delete pc-delete", type: "button", title: "Delete project", "aria-label": "Delete project" }, "✕");
    del.addEventListener("click", (e) => { e.stopPropagation(); deleteProject(p.id, p.name); });
    card.append(
      el("div", { class: "pc-name", text: p.name }),
      el("div", { class: "pc-meta" },
        el("span", { text: formatTime(p.duration_ms) }),
        el("span", { text: p.clip_count + (p.clip_count === 1 ? " clip" : " clips") }),
      ),
      del,
    );
    list.append(card);
  }
}

async function deleteProject(id, name) {
  const ok = await confirmDialog({
    title: `Delete project "${name}"?`,
    message: "This can't be undone.",
    confirmLabel: "Delete",
  });
  if (!ok) return;
  try {
    await api(`/api/projects/${id}`, { method: "DELETE" });
    await loadProjects();
  } catch (e) {
    banner("error", "Couldn't delete project — " + e.message);
  }
}

async function openFromJob(jobId, jobData) {
  try {
    const name = (jobData.input || "Untitled").slice(0, 48);
    const proj = await api("/api/projects", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name }),
    });
    await api(`/api/projects/${proj.id}/clips`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ job_id: jobId }),
    });
    await openTimeline(proj.id);
  } catch (e) {
    banner("error", "Couldn't open timeline — " + e.message);
  }
}

function renderAll() {
  loadColors();
  computePeaks();
  renderWaveform();
  renderAlignedText();
  renderClipsTrack();
  updateTransport();
}

function loadColors() {
  const cs = getComputedStyle(document.documentElement);
  tl.colors = {
    wave: cs.getPropertyValue("--wave").trim() || "#7BAE8E",
    amber: cs.getPropertyValue("--amber").trim() || "#E8A547",
    border: cs.getPropertyValue("--border-soft").trim() || "#2F2A26",
  };
}

function computePeaks() {
  const canvas = $("#waveform-canvas");
  const w = canvas.clientWidth;
  const h = canvas.clientHeight;
  const dpr = window.devicePixelRatio || 1;
  canvas.width = Math.max(1, Math.floor(w * dpr));
  canvas.height = Math.max(1, Math.floor(h * dpr));
  tl.canvasCtx = canvas.getContext("2d");
  tl.canvasCtx.scale(dpr, dpr);

  tl.peaks = new Float32Array(w);
  tl.columnWord = new Int32Array(w).fill(-1);
  tl.wordSpans = [];
  tl.canvasWidth = w;
  tl.canvasHeight = h;

  if (tl.totalMs <= 0 || tl.clips.length === 0) return;

  for (let ci = 0; ci < tl.clips.length; ci++) {
    const rc = tl.clips[ci];
    if (!rc.audioBuffer) continue;

    const channel = rc.audioBuffer.getChannelData(0);
    const sr = rc.audioBuffer.sampleRate;
    const startSample = Math.floor(rc.trimInMs / 1000 * sr);
    const endSample = rc.trimOutMs > 0
      ? Math.min(Math.floor(rc.trimOutMs / 1000 * sr), channel.length)
      : channel.length;
    const effDur = rc.effectiveDurationMs;

    const xStart = Math.floor(rc.positionMs / tl.totalMs * w);
    const xEnd = Math.floor((rc.positionMs + effDur) / tl.totalMs * w);
    const segWidth = Math.max(1, xEnd - xStart);

    for (let s = startSample; s < endSample; s++) {
      const progress = (s - startSample) / (endSample - startSample);
      const x = xStart + Math.floor(progress * segWidth);
      if (x >= 0 && x < w) {
        const v = Math.abs(channel[s]);
        if (v > tl.peaks[x]) tl.peaks[x] = v;
      }
    }

    for (let wi = 0; wi < rc.words.length; wi++) {
      const word = rc.words[wi];
      const tlStart = rc.positionMs + word.startMs;
      const tlEnd = rc.positionMs + word.endMs;
      const wxStart = Math.floor(tlStart / tl.totalMs * w);
      const wxEnd = Math.max(wxStart + 1, Math.floor(tlEnd / tl.totalMs * w));
      const idx = tl.wordSpans.length;
      for (let x = Math.max(0, wxStart); x < Math.min(w, wxEnd); x++) {
        tl.columnWord[x] = idx;
      }
      tl.wordSpans.push({
        clipIdx: ci, wordIdx: wi, word: word.word,
        xStart: wxStart, xEnd: wxEnd,
        timelineStartMs: tlStart, timelineEndMs: tlEnd,
      });
    }
  }
}

function renderWaveform() {
  drawWaveform();
}

function drawWaveform() {
  const ctx = tl.canvasCtx;
  if (!ctx) return;
  const w = tl.canvasWidth;
  const h = tl.canvasHeight;
  if (!w || !h) return;

  ctx.clearRect(0, 0, w, h);
  const midY = h / 2;
  const maxBarH = h * 0.4;

  if (!tl.peaks || tl.totalMs <= 0) {
    ctx.fillStyle = tl.colors.border || "#2F2A26";
    ctx.fillRect(0, midY - 0.5, w, 1);
    return;
  }

  for (let x = 0; x < w; x++) {
    const wordIdx = tl.columnWord[x];
    const isCurrent = wordIdx === tl.currentWordIdx && wordIdx >= 0;
    ctx.fillStyle = isCurrent ? tl.colors.amber : tl.colors.wave;
    const barH = Math.max(0.5, tl.peaks[x] * maxBarH);
    ctx.fillRect(x, midY - barH, 1, barH * 2);
  }
}

function renderAlignedText() {
  const container = $("#aligned-text");
  container.innerHTML = "";
  tl.wordEls = [];

  if (tl.wordSpans.length === 0) {
    let text = "";
    for (const rc of tl.clips) {
      text += (text ? " " : "") + (rc.clip.text || "");
    }
    container.textContent = text || "(no text)";
    return;
  }

  for (let i = 0; i < tl.wordSpans.length; i++) {
    const ws = tl.wordSpans[i];
    const span = el("span", {
      class: "word",
      text: ws.word,
      onclick: () => seekTo(ws.timelineStartMs),
    });
    container.append(span);
    container.append(document.createTextNode(" "));
    tl.wordEls.push(span);
  }
}

function renderClipsTrack() {
  const track = $("#clips-track");
  track.innerHTML = "";

  if (tl.clips.length === 0) {
    track.append(el("div", { class: "timeline-empty", text: "No clips yet." }));
    return;
  }

  for (let i = 0; i < tl.clips.length; i++) {
    const rc = tl.clips[i];
    const widthPct = tl.totalMs > 0 ? (rc.effectiveDurationMs / tl.totalMs * 100) : 100 / tl.clips.length;
    // a real <button> (was a clickable div), so clips are Tab-reachable
    // and Enter/Space selects one natively. draggable stays for the mouse
    // drag-reorder path; [ / ] and Alt+arrows are the keyboard equivalents.
    const block = el("button", {
      class: "clip-block" + (i === tl.selectedClipIdx ? " selected" : ""),
      type: "button",
      style: `width:${widthPct}%`,
      draggable: "true",
      "aria-label": `Clip ${i + 1} of ${tl.clips.length} — ${rc.clip.voice}`,
      onclick: () => selectClip(i),
    },
      el("span", { class: "clip-voice", text: rc.clip.voice }),
    );

    if (i === tl.selectedClipIdx) {
      block.append(
        el("div", { class: "trim-handle left", title: "Drag to trim start" }),
        el("div", { class: "trim-handle right", title: "Drag to trim end" }),
      );
    }

    block.addEventListener("dragstart", (e) => {
      e.dataTransfer.setData("text/plain", String(i));
      block.classList.add("dragging");
    });
    block.addEventListener("dragend", () => block.classList.remove("dragging"));
    block.addEventListener("dragover", (e) => { e.preventDefault(); block.classList.add("drag-over"); });
    block.addEventListener("dragleave", () => block.classList.remove("drag-over"));
    block.addEventListener("drop", (e) => {
      e.preventDefault();
      block.classList.remove("drag-over");
      const fromIdx = parseInt(e.dataTransfer.getData("text/plain"), 10);
      if (isNaN(fromIdx) || fromIdx === i) return;
      reorderClips(fromIdx, i);
    });

    track.append(block);

    if (rc.delayAfterMs > 0 && tl.totalMs > 0) {
      const gapPct = rc.delayAfterMs / tl.totalMs * 100;
      track.append(el("div", { class: "clip-gap", style: `width:${gapPct}%`, text: "·" }));
    }
  }

  attachTrimHandlers();
}

async function reorderClips(fromIdx, toIdx) {
  const clips = tl.clips.map(rc => apiClipData(rc));
  const [moved] = clips.splice(fromIdx, 1);
  clips.splice(toIdx, 0, moved);
  recomputePositions(clips);
  await saveClips(clips);
  // Keep the moved clip selected (drag or Alt+arrow) so repeated moves and
  // [ / ] trims keep acting on the clip the user is working with.
  await reloadTimeline(moved.id);
}

function attachTrimHandlers() {
  const track = $("#clips-track");
  const handles = track.querySelectorAll(".trim-handle");
  for (const handle of handles) {
    const isLeft = handle.classList.contains("left");
    const block = handle.closest(".clip-block");
    const clipIdx = tl.selectedClipIdx;
    if (clipIdx < 0) continue;
    const rc = tl.clips[clipIdx];
    if (!rc) continue;

    let startX = 0;
    let startTrimIn = rc.trimInMs;
    let startTrimOut = rc.trimOutMs;
    let startPos = rc.positionMs;
    let dragging = false;

    handle.addEventListener("mousedown", (e) => {
      e.preventDefault();
      e.stopPropagation();
      dragging = true;
      startX = e.clientX;
      startTrimIn = rc.trimInMs;
      startTrimOut = rc.trimOutMs;
      startPos = rc.positionMs;
      document.addEventListener("mousemove", onMove);
      document.addEventListener("mouseup", onUp);
    });

    function onMove(e) {
      if (!dragging) return;
      const trackWidth = track.clientWidth;
      const msPerPx = tl.totalMs / trackWidth;
      const delta = (e.clientX - startX) * msPerPx;

      if (isLeft) {
        let newTrimIn = startTrimIn + delta;
        const trimEnd = startTrimOut > 0 ? startTrimOut : rc.sourceDurationMs;
        if (newTrimIn < 0) newTrimIn = 0;
        if (newTrimIn > trimEnd - 100) newTrimIn = trimEnd - 100;
        rc.trimInMs = newTrimIn;
        rc.clip.trim_in_ms = newTrimIn;
        rc.positionMs = startPos + (newTrimIn - startTrimIn);
        rc.clip.position_ms = rc.positionMs;
      } else {
        let newTrimOut = startTrimOut > 0 ? startTrimOut - delta : rc.sourceDurationMs - delta;
        if (newTrimOut < rc.trimInMs + 100) newTrimOut = rc.trimInMs + 100;
        if (newTrimOut > rc.sourceDurationMs) newTrimOut = rc.sourceDurationMs;
        rc.trimOutMs = newTrimOut;
        rc.clip.trim_out_ms = newTrimOut;
      }
      rc.effectiveDurationMs = clipEffectiveDur(rc);
      renderClipsTrack();
      renderWaveform();
      updateTransport();
    }

    function onUp() {
      dragging = false;
      document.removeEventListener("mousemove", onMove);
      document.removeEventListener("mouseup", onUp);
      const newClips = tl.clips.map(r => apiClipData(r));
      recomputePositions(newClips);
      saveClips(newClips).then(() => reloadTimeline());
    }
  }
}

function updateTransport() {
  updatePlayhead();
  updatePositionDisplay();
  updatePlayButton();
}

function updatePlayhead() {
  const ph = $("#playhead");
  if (tl.totalMs > 0 && tl.currentMs > 0) {
    ph.hidden = false;
    ph.style.left = (tl.currentMs / tl.totalMs * 100) + "%";
  } else {
    ph.hidden = true;
  }
}

function updatePositionDisplay() {
  $("#playhead-pos").textContent = formatTime(tl.currentMs) + " / " + formatTime(tl.totalMs);
}

function updatePlayButton() {
  const btn = $("#play-btn");
  btn.textContent = tl.playing ? "⏸" : "▶";
  // swap the accessible name with the state — the
  // bare ▶/⏸ glyph is not a name.
  btn.setAttribute("aria-label", tl.playing ? "Pause" : "Play");
}

function togglePlay() {
  if (tl.playing) {
    pausePlayback();
  } else {
    startPlayback();
  }
}

function startPlayback() {
  if (tl.clips.length === 0) return;
  getAudioContext();

  if (tl.currentClipIdx < 0 || tl.currentClipIdx >= tl.clips.length) {
    tl.currentClipIdx = findClipAt(tl.currentMs);
    if (tl.currentClipIdx < 0) tl.currentClipIdx = 0;
  }

  const rc = tl.clips[tl.currentClipIdx];
  if (!rc || !rc.audioEl) return;

  const offsetMs = Math.max(0, tl.currentMs - rc.positionMs) + rc.trimInMs;
  rc.audioEl.currentTime = offsetMs / 1000;
  rc.audioEl.play().catch(() => {});

  tl.playing = true;
  updatePlayButton();
  syncLoop();
}

function pausePlayback() {
  tl.playing = false;
  if (tl.currentClipIdx >= 0 && tl.currentClipIdx < tl.clips.length) {
    const rc = tl.clips[tl.currentClipIdx];
    if (rc.audioEl) rc.audioEl.pause();
  }
  if (tl.rafId) {
    cancelAnimationFrame(tl.rafId);
    tl.rafId = null;
  }
  updatePlayButton();
}

function seekTo(ms) {
  if (ms < 0) ms = 0;
  if (ms > tl.totalMs) ms = tl.totalMs;

  for (const rc of tl.clips) {
    if (rc.audioEl) rc.audioEl.pause();
  }

  const clipIdx = findClipAt(ms);
  tl.currentClipIdx = clipIdx;

  if (clipIdx >= 0 && tl.playing) {
    const rc = tl.clips[clipIdx];
    const offsetMs = (ms - rc.positionMs) + rc.trimInMs;
    rc.audioEl.currentTime = Math.max(0, offsetMs / 1000);
    rc.audioEl.play().catch(() => {});
  }

  tl.currentMs = ms;
  updatePlayhead();
  updatePositionDisplay();
  updateCurrentWord();
  drawWaveform();
  renderClipsTrack();
}

function findClipAt(ms) {
  for (let i = 0; i < tl.clips.length; i++) {
    const rc = tl.clips[i];
    const clipEnd = rc.positionMs + rc.effectiveDurationMs + rc.delayAfterMs;
    if (ms >= rc.positionMs && ms < clipEnd) return i;
  }
  return -1;
}

function findWordAt(ms) {
  for (let i = 0; i < tl.wordSpans.length; i++) {
    const ws = tl.wordSpans[i];
    if (ms >= ws.timelineStartMs && ms < ws.timelineEndMs) return i;
  }
  return -1;
}

function syncLoop() {
  if (!tl.playing) return;

  if (tl.currentClipIdx >= 0 && tl.currentClipIdx < tl.clips.length) {
    const rc = tl.clips[tl.currentClipIdx];
    if (rc && rc.audioEl) {
      const audioMs = rc.audioEl.currentTime * 1000;
      const trimOutMs = rc.trimOutMs > 0 ? rc.trimOutMs : rc.sourceDurationMs;

      if (audioMs >= trimOutMs || rc.audioEl.ended) {
        rc.audioEl.pause();
        tl.currentClipIdx++;
        if (tl.currentClipIdx < tl.clips.length) {
          const next = tl.clips[tl.currentClipIdx];
          next.audioEl.currentTime = next.trimInMs / 1000;
          tl.currentMs = next.positionMs;
          next.audioEl.play().catch(() => {});
          renderClipsTrack();
        } else {
          tl.playing = false;
          tl.currentMs = 0;
          tl.currentClipIdx = -1;
          updatePlayButton();
          renderClipsTrack();
        }
      } else {
        tl.currentMs = rc.positionMs + Math.max(0, audioMs - rc.trimInMs);
      }
    }
  }

  updatePlayhead();
  updatePositionDisplay();
  updateCurrentWord();
  drawWaveform();

  tl.rafId = requestAnimationFrame(syncLoop);
}

function updateCurrentWord() {
  const newIdx = findWordAt(tl.currentMs);
  if (newIdx === tl.currentWordIdx) return;

  if (tl.currentWordIdx >= 0 && tl.wordEls[tl.currentWordIdx]) {
    tl.wordEls[tl.currentWordIdx].classList.remove("current");
  }
  tl.currentWordIdx = newIdx;
  if (newIdx >= 0 && tl.wordEls[newIdx]) {
    tl.wordEls[newIdx].classList.add("current");
    if (!matchMedia("(prefers-reduced-motion: reduce)").matches) {
      tl.wordEls[newIdx].scrollIntoView({ block: "nearest", behavior: "smooth" });
    }
  }
}

function formatTime(ms) {
  if (!ms || ms < 0) ms = 0;
  const totalSec = ms / 1000;
  const m = Math.floor(totalSec / 60);
  const s = Math.floor(totalSec % 60);
  const tenths = Math.floor((totalSec * 10) % 10);
  return `${m}:${String(s).padStart(2, "0")}.${tenths}`;
}

/* ── Clip operations (non-destructive) ── */

function apiClipData(rc) {
  return {
    id: rc.clip.id,
    source_job_id: rc.clip.source_job_id,
    voice: rc.clip.voice,
    text: rc.clip.text,
    format: rc.clip.format,
    source_duration_ms: rc.clip.source_duration_ms,
    position_ms: rc.clip.position_ms,
    trim_in_ms: rc.clip.trim_in_ms,
    trim_out_ms: rc.clip.trim_out_ms,
    delay_after_ms: rc.clip.delay_after_ms,
    volume: rc.clip.volume,
    alignment: rc.clip.alignment || [],
  };
}

function clipEffDur(c) {
  let d = c.source_duration_ms || 0;
  if (c.trim_out_ms > 0 && c.trim_out_ms < d) d = c.trim_out_ms;
  d -= c.trim_in_ms || 0;
  if (d < 0) d = 0;
  return d;
}

function recomputePositions(clips) {
  let pos = 0;
  for (const c of clips) {
    c.position_ms = pos;
    pos += clipEffDur(c) + (c.delay_after_ms || 0);
  }
  return clips;
}

async function saveClips(clips) {
  await api(`/api/projects/${tl.project.id}`, {
    method: "PATCH",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ clips }),
  });
}

async function reloadTimeline(selectId) {
  pausePlayback();
  const projectId = tl.project.id;
  for (const rc of tl.clips) {
    if (rc.audioEl) { rc.audioEl.pause(); rc.audioEl.src = ""; }
  }
  const p = await api(`/api/projects/${projectId}`);
  tl.project = p;
  tl.clips = [];
  for (const clip of p.clips) {
    tl.clips.push(await loadClipData(clip));
  }
  tl.totalMs = p.duration_ms || 0;
  tl.currentMs = 0;
  tl.currentClipIdx = -1;
  tl.currentWordIdx = -1;
  // selectId (a clip id) restores the selection across the reload — used by
  // the keyboard trim/reorder ops so they stay on the same clip.
  tl.selectedClipIdx = selectId ? Math.max(-1, tl.clips.findIndex((r) => r.clip.id === selectId)) : -1;
  tl.playing = false;
  renderAll();
}

function snapToWordBoundary(rc, sourceMs) {
  if (!rc.clip.alignment || rc.clip.alignment.length === 0) return sourceMs;
  let best = sourceMs;
  let bestDist = Infinity;
  for (const w of rc.clip.alignment) {
    const dStart = Math.abs(w.start_ms - sourceMs);
    if (dStart < bestDist) { bestDist = dStart; best = w.start_ms; }
    const dEnd = Math.abs(w.end_ms - sourceMs);
    if (dEnd < bestDist) { bestDist = dEnd; best = w.end_ms; }
  }
  return best;
}

async function cutAtPlayhead() {
  if (tl.clips.length === 0) return;
  const clipIdx = findClipAt(tl.currentMs);
  if (clipIdx < 0) return;
  const rc = tl.clips[clipIdx];

  const cutOffsetMs = tl.currentMs - rc.positionMs;
  let cutSourceMs = cutOffsetMs + rc.trimInMs;
  if (tl.snap) cutSourceMs = snapToWordBoundary(rc, cutSourceMs);

  const trimEnd = rc.trimOutMs > 0 ? rc.trimOutMs : rc.sourceDurationMs;
  if (cutSourceMs <= rc.trimInMs + 50 || cutSourceMs >= trimEnd - 50) return;

  const align = rc.clip.alignment || [];
  const alignA = align.filter(w => w.end_ms <= cutSourceMs);
  const alignB = align.filter(w => w.start_ms >= cutSourceMs);

  const clipA = apiClipData(rc);
  clipA.trim_out_ms = cutSourceMs;
  clipA.alignment = alignA;

  const clipB = apiClipData(rc);
  clipB.id = "";
  clipB.trim_in_ms = cutSourceMs;
  clipB.position_ms = rc.positionMs + (cutSourceMs - rc.trimInMs);
  clipB.alignment = alignB;

  const newClips = [];
  for (let i = 0; i < tl.clips.length; i++) {
    if (i === clipIdx) {
      newClips.push(clipA, clipB);
    } else {
      newClips.push(apiClipData(tl.clips[i]));
    }
  }
  recomputePositions(newClips);
  await saveClips(newClips);
  await reloadTimeline();
}

async function addGap() {
  const clipIdx = tl.selectedClipIdx >= 0 ? tl.selectedClipIdx : findClipAt(tl.currentMs);
  if (clipIdx < 0) return;
  const newClips = tl.clips.map((rc, i) => {
    const c = apiClipData(rc);
    if (i === clipIdx) c.delay_after_ms = (rc.clip.delay_after_ms || 0) + 500;
    return c;
  });
  await saveClips(newClips);
  await reloadTimeline();
}

async function deleteClip() {
  const clipIdx = tl.selectedClipIdx >= 0 ? tl.selectedClipIdx : findClipAt(tl.currentMs);
  if (clipIdx < 0) return;
  const newClips = tl.clips.filter((_, i) => i !== clipIdx).map(rc => apiClipData(rc));
  recomputePositions(newClips);
  await saveClips(newClips);
  await reloadTimeline();
}

function selectClip(idx) {
  // If the selection came from the clip button itself (Enter/Space or click),
  // the re-render below destroys that button and dumps focus on <body> —
  // keep it on the (now selected) clip so [ / ] and Alt+arrow keep working
  // without the user having to find the clip again.
  const fromClipBtn = document.activeElement instanceof Element && !!document.activeElement.closest(".clip-block");
  tl.selectedClipIdx = idx;
  renderClipsTrack();
  if (fromClipBtn) focusSelectedClip();
}

/* Keyboard affordances for the selected clip: [ trims 100ms off the
   clip's start, ] off its end (Shift reverses — extends back); Alt+←/→
   moves it one slot. Clamps mirror the drag handles: always ≥100ms of audio
   left, inside the source bounds. */
async function nudgeTrim(deltaIn, deltaOut) {
  const idx = tl.selectedClipIdx;
  const rc = idx >= 0 ? tl.clips[idx] : null;
  if (!rc) return;
  const end = rc.trimOutMs > 0 ? rc.trimOutMs : rc.sourceDurationMs;
  const inMs = deltaIn
    ? Math.min(Math.max(0, rc.trimInMs + deltaIn), Math.max(0, end - 100))
    : rc.trimInMs;
  const outMs = deltaOut
    ? Math.min(rc.sourceDurationMs, Math.max(rc.trimInMs + 100, (rc.trimOutMs > 0 ? rc.trimOutMs : rc.sourceDurationMs) + deltaOut))
    : rc.trimOutMs;
  if (inMs === rc.trimInMs && outMs === rc.trimOutMs) return;
  const clipId = rc.clip.id;
  const newClips = tl.clips.map((r) => {
    const c = apiClipData(r);
    if (r === rc) { c.trim_in_ms = inMs; c.trim_out_ms = outMs; }
    return c;
  });
  recomputePositions(newClips);
  await saveClips(newClips);
  await reloadTimeline(clipId);
}

async function moveSelectedClip(dir) {
  const from = tl.selectedClipIdx;
  const to = from + dir;
  if (from < 0 || from >= tl.clips.length || to < 0 || to >= tl.clips.length) return;
  await reorderClips(from, to);
}

function focusSelectedClip() {
  const btn = $("#clips-track .clip-block.selected");
  if (btn instanceof HTMLElement) btn.focus({ preventScroll: true });
}

/* ── Render / Export ── */

async function renderProject() {
  if (!tl.project || tl.clips.length === 0) return;
  const btn = $("#render-btn");
  btn.disabled = true;
  btn.textContent = "Rendering…";
  banner("warn", "Rendering…");
  try {
    const resp = await api(`/api/projects/${tl.project.id}/render`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ format: "wav" }),
    });
    const result = await pollRender(resp.job_id);
    if (result.state === "complete") {
      const dur = formatTime(tl.totalMs);
      const note = banner("warn", `Rendered ${dur}. Source clips preserved for further editing.`);
      const a = el("a", {
        class: "btn btn-ghost btn-sm",
        href: `/api/render/${resp.job_id}/audio`,
        download: `${tl.project.name.replace(/\s+/g, "_")}.wav`,
        text: "Download",
      });
      note?.append(document.createTextNode("  "), a);
    } else {
      banner("error", result.error || "Render failed.");
    }
  } catch (e) {
    banner("error", e.message);
  } finally {
    btn.disabled = false;
    btn.textContent = "Render";
  }
}

async function pollRender(jobId) {
  for (;;) {
    try {
      const j = await api(`/api/render/${jobId}`);
      if (j.state === "complete" || j.state === "failed") return j;
    } catch (e) {
      return { state: "failed", error: e.message };
    }
    await new Promise(res => setTimeout(res, 800));
  }
}

document.addEventListener("DOMContentLoaded", () => {
  const back = document.getElementById("back-to-lobby");
  if (back) back.addEventListener("click", closeTimeline);
  const play = document.getElementById("play-btn");
  if (play) play.addEventListener("click", togglePlay);
  const cutBtn = document.getElementById("cut-btn");
  if (cutBtn) cutBtn.addEventListener("click", cutAtPlayhead);
  const gapBtn = document.getElementById("gap-btn");
  if (gapBtn) gapBtn.addEventListener("click", addGap);
  const delBtn = document.getElementById("delete-btn");
  if (delBtn) delBtn.addEventListener("click", deleteClip);
  const snapBtn = document.getElementById("snap-btn");
  if (snapBtn) snapBtn.addEventListener("click", () => {
    tl.snap = !tl.snap;
    snapBtn.classList.toggle("active", tl.snap);
  });
  const renderBtn = document.getElementById("render-btn");
  if (renderBtn) renderBtn.addEventListener("click", renderProject);

  const canvas = document.getElementById("waveform-canvas");
  if (canvas) {
    canvas.addEventListener("click", (e) => {
      if (tl.totalMs <= 0) return;
      const rect = canvas.getBoundingClientRect();
      const x = e.clientX - rect.left;
      const ms = (x / rect.width) * tl.totalMs;
      seekTo(ms);
    });
  }

  let resizeTimer = null;
  window.addEventListener("resize", () => {
    if (!tl.project) return;
    clearTimeout(resizeTimer);
    resizeTimer = setTimeout(() => {
      computePeaks();
      drawWaveform();
    }, 200);
  });

  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && tl.project) {
      closeTimeline();
      return;
    }
    if (!tl.project) return;
    // the old guard covered INPUT/TEXTAREA only, so
    // Delete with a focused BUTTON deleted a clip. No timeline shortcut may
    // fire from a control the user is operating — input, textarea, select,
    // button, link, contenteditable. The clip blocks themselves are the one
    // exception: they are this surface's own controls and [ ] / Alt+arrow
    // are their keyboard affordances (Delete still never fires from them).
    const t = e.target instanceof Element ? e.target : null;
    const onClip = !!(t && t.closest(".clip-block"));
    const interactive = !!(t && (t.closest("input,textarea,select,button,a[href]") || t.isContentEditable));
    if (interactive && !onClip) return;
    if (e.key === "[" || e.key === "]") {
      e.preventDefault();
      const step = e.shiftKey ? -100 : 100;
      const p = e.key === "[" ? nudgeTrim(step, 0) : nudgeTrim(0, -step);
      if (onClip) p.then(focusSelectedClip);
      return;
    }
    if (e.altKey && (e.code === "ArrowLeft" || e.code === "ArrowRight")) {
      // Claim Alt+arrows while the timeline is open (otherwise the browser
      // treats them as history navigation).
      e.preventDefault();
      const p = moveSelectedClip(e.code === "ArrowLeft" ? -1 : 1);
      if (onClip) p.then(focusSelectedClip);
      return;
    }
    if (interactive) return;
    if (e.code === "Space") {
      e.preventDefault();
      togglePlay();
    } else if (e.code === "ArrowLeft") {
      e.preventDefault();
      seekTo(tl.currentMs - 2000);
    } else if (e.code === "ArrowRight") {
      e.preventDefault();
      seekTo(tl.currentMs + 2000);
    } else if (e.key === "c" || e.key === "C") {
      e.preventDefault();
      cutAtPlayhead();
    } else if (e.key === "g" || e.key === "G") {
      e.preventDefault();
      addGap();
    } else if (e.key === "Delete" || e.key === "Backspace") {
      e.preventDefault();
      deleteClip();
    }
  });
});
