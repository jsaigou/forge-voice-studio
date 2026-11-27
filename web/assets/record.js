"use strict";

const RECORD_SCRIPT = [
  { dir: "Energetic and upbeat — like greeting an old friend.", text: "Hey there! Welcome back to the show." },
  { dir: "Clear and precise — narrating something important.", text: "Today we are covering a topic that matters to everyone." },
  { dir: "Serious and measured — delivering a key point.", text: "This is where things get really interesting." },
];

(function () {
  document.addEventListener("click", (e) => {
    const btn = e.target.closest("#record-clone-btn");
    if (btn) openRecorder();
  });

  function openRecorder() {
    const host = document.getElementById("modal-host") || document.body;
    host.innerHTML = "";
    const close = () => { host.innerHTML = ""; };
    const overlay = document.createElement("div");
    overlay.className = "modal-backdrop";
    overlay.addEventListener("click", (e) => { if (e.target === overlay) close(); });
    host.append(overlay);

    const modal = document.createElement("div");
    modal.className = "modal record-modal";
    overlay.append(modal);

    const intro = document.createElement("div");
    intro.innerHTML = `
      <h3>Record a voice</h3>
      <div class="sub">Read 3 short lines. Each has a delivery direction (not sent to the model). You can re-record any line.</div>
    `;
    modal.append(intro);

    const form = document.createElement("div");
    form.className = "record-form";
    modal.append(form);

    // built with the shared el()/field() helpers so the labels are
    // associated (for/id) like the rest of the app's forms.
    const idRow = el("div", { class: "field-row" },
      field("Voice ID", el("input", { type: "text", id: "rec-id", placeholder: "cohost", pattern: "[a-z0-9_-]+" })),
      field("Display name", el("input", { type: "text", id: "rec-name", placeholder: "Co-host" })),
    );
    form.append(idRow);

    // Record parity with upload-clone: the same canonical
    // language dropdown (was hardcoded "English") and the same conditional
    // Engine choice as the Clone tab, hidden when the node offers none.
    form.append(field("Language", languageSelect("rec-language")));
    form.append(engineField("base", "rec-engine"));

    const lines = RECORD_SCRIPT.map((line, i) => {
      const row = document.createElement("div");
      row.className = "record-line";
      row.innerHTML = `
        <div class="record-dir">${line.dir}</div>
        <div class="record-text">${line.text}</div>
        <div class="record-controls">
          <button class="btn btn-ghost btn-sm rec-start" data-idx="${i}">Start</button>
          <span class="rec-duration mono"></span>
          <button class="btn btn-ghost btn-sm rec-redo" hidden>Redo</button>
        </div>
      `;
      form.append(row);
      return { row, line, wav: null, confirmed: false };
    });

    const durPill = document.createElement("div");
    durPill.className = "record-duration-pill mono muted";
    durPill.textContent = "0.0s / 30s";
    form.append(durPill);

    const actions = document.createElement("div");
    actions.className = "modal-actions";
    const cancelBtn = document.createElement("button");
    cancelBtn.className = "btn btn-ghost";
    cancelBtn.textContent = "Cancel";
    cancelBtn.onclick = close;
    const saveBtn = document.createElement("button");
    saveBtn.className = "btn btn-primary";
    saveBtn.textContent = "Save voice";
    saveBtn.disabled = true;
    actions.append(cancelBtn, saveBtn);
    modal.append(actions);
    openDialog(modal, { onClose: close });

    let audioCtx = null;
    function getCtx() {
      if (!audioCtx) audioCtx = new (window.AudioContext || window.webkitAudioContext)();
      if (audioCtx.state === "suspended") audioCtx.resume();
      return audioCtx;
    }

    async function recordLine(idx) {
      const entry = lines[idx];
      const startBtn = entry.row.querySelector(".rec-start");
      startBtn.disabled = true;
      startBtn.textContent = "Stop";

      try {
        const stream = await navigator.mediaDevices.getUserMedia({
          audio: { echoCancellation: false, noiseSuppression: false, autoGainControl: false },
        });
        const recorder = new MediaRecorder(stream);
        const chunks = [];
        recorder.ondataavailable = (e) => { if (e.data.size) chunks.push(e.data); };
        recorder.onstop = async () => {
          stream.getTracks().forEach(t => t.stop());
          const blob = new Blob(chunks, { type: recorder.mimeType });
          const buf = await blob.arrayBuffer();
          const ctx = getCtx();
          const decoded = await ctx.decodeAudioData(buf);
          const wav = encodeWav(decoded);
          entry.wav = wav;
          entry.confirmed = true;
          entry.row.querySelector(".rec-redo").hidden = false;
          startBtn.hidden = true;
          startBtn.disabled = false;
          startBtn.textContent = "Start";
          const dur = decoded.duration;
          entry.row.querySelector(".rec-duration").textContent = dur.toFixed(1) + "s";
          updateDuration();
          checkAllConfirmed();
        };

        recorder.start();
        const autoStop = setTimeout(() => { if (recorder.state === "recording") recorder.stop(); }, 10000);
        startBtn.onclick = () => { clearTimeout(autoStop); if (recorder.state === "recording") recorder.stop(); };
      } catch (err) {
        startBtn.disabled = false;
        startBtn.textContent = "Start";
        banner("error", "Microphone access failed: " + err.message);
      }
    }

    function encodeWav(audioBuffer) {
      const numCh = audioBuffer.numberOfChannels;
      const sr = audioBuffer.sampleRate;
      const len = audioBuffer.length * numCh * 2;
      const buf = new ArrayBuffer(44 + len);
      const view = new DataView(buf);
      const writeStr = (off, s) => { for (let i = 0; i < s.length; i++) view.setUint8(off + i, s.charCodeAt(i)); };
      writeStr(0, "RIFF"); view.setUint32(4, 36 + len, true); writeStr(8, "WAVE"); writeStr(12, "fmt ");
      view.setUint32(16, 16, true); view.setUint16(20, 1, true); view.setUint16(22, numCh, true);
      view.setUint32(24, sr, true); view.setUint32(28, sr * numCh * 2, true);
      view.setUint16(32, numCh * 2, true); view.setUint16(34, 16, true);
      writeStr(36, "data"); view.setUint32(40, len, true);
      const chs = [];
      for (let c = 0; c < numCh; c++) chs.push(audioBuffer.getChannelData(c));
      let off = 44;
      for (let i = 0; i < audioBuffer.length; i++) {
        for (let c = 0; c < numCh; c++) {
          const s = Math.max(-1, Math.min(1, chs[c][i]));
          view.setInt16(off, s < 0 ? s * 0x8000 : s * 0x7FFF, true);
          off += 2;
        }
      }
      return new Blob([buf], { type: "audio/wav" });
    }

    function updateDuration() {
      let total = 0;
      for (const l of lines) {
        if (!l.wav) return;
      }
      Promise.all(lines.map(l => l.wav.arrayBuffer().then(b => getCtx().decodeAudioData(b)))).then(decs => {
        total = decs.reduce((a, d) => a + d.duration, 0);
        durPill.textContent = total.toFixed(1) + "s / 30s";
        durPill.className = "record-duration-pill mono " + (total > 30 ? "banner-err" : "muted");
        if (total > 30) {
          saveBtn.disabled = true;
          saveBtn.textContent = "Too long — re-record";
          const longest = decs.indexOf(Math.max(...decs.map(d => d.duration)));
          durPill.textContent += ` (longest: line ${longest + 1})`;
        } else {
          saveBtn.disabled = false;
          saveBtn.textContent = "Save voice";
        }
      });
    }

    function checkAllConfirmed() {
      saveBtn.disabled = !lines.every(l => l.confirmed);
    }

    lines.forEach((entry, i) => {
      entry.row.querySelector(".rec-start").addEventListener("click", () => recordLine(i));
      entry.row.querySelector(".rec-redo").addEventListener("click", () => {
        entry.wav = null; entry.confirmed = false;
        entry.row.querySelector(".rec-start").hidden = false;
        entry.row.querySelector(".rec-start").disabled = false;
        entry.row.querySelector(".rec-redo").hidden = true;
        entry.row.querySelector(".rec-duration").textContent = "";
        checkAllConfirmed(); updateDuration();
      });
    });

    saveBtn.addEventListener("click", async () => {
      const id = document.getElementById("rec-id").value.trim().toLowerCase();
      const name = document.getElementById("rec-name").value.trim();
      if (!id || !name) { banner("error", "ID and name are required."); return; }
      saveBtn.disabled = true; saveBtn.textContent = "Saving…";
      const wavs = lines.map(l => l.wav);
      const refText = lines.map(l => l.line.text).join(" ");
      const merged = await mergeWavs(wavs);
      const fd = new FormData();
      fd.append("id", id); fd.append("name", name);
      // Parity with the Clone tab: language from the dropdown (canonical full
      // name), engine only when the node offers a choice and one was picked.
      const langSel = document.getElementById("rec-language");
      fd.append("language", (langSel && langSel.value) || "English");
      fd.append("ref_text", refText); fd.append("x_vector_only", "false");
      const recEngine = document.getElementById("rec-engine");
      const engine = (recEngine && recEngine.value) || "";
      if (engine) fd.append("engine", engine);
      fd.append("audio", merged, id + ".wav");
      try {
        const d = await api("/api/voices", { method: "POST", body: fd });
        close();
        await afterCreate(name, d);
      } catch (err) {
        saveBtn.disabled = false; saveBtn.textContent = "Save voice";
        banner("error", "Save failed: " + err.message);
      }
    });

    async function mergeWavs(blobs) {
      const ctx = getCtx();
      const bufs = await Promise.all(blobs.map(b => b.arrayBuffer().then(ab => ctx.decodeAudioData(ab))));
      const totalLen = bufs.reduce((a, b) => a + b.length, 0);
      const sr = bufs[0].sampleRate;
      const merged = ctx.createBuffer(1, totalLen, sr);
      let off = 0;
      for (const b of bufs) { merged.getChannelData(0).set(b.getChannelData(0), off); off += b.length; }
      return encodeWav(merged);
    }
  }
})();
