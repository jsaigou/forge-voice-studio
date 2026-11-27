"use strict";

(function (root) {
  const MODES = [
    ["own", "Each voice keeps its own sample"],
    ["same", "Every voice says the same text"],
    ["prose", "Split a long text between the voices"],
  ];

  function build() {
    const panel = el("div", { class: "samples-panel" });
    panel.append(el("p", { class: "setup-hint", text: "Loading…" }));
    api("/api/samples/settings").then((d) => render(panel, d)).catch((e) => {
      panel.replaceChildren(el("p", { class: "setup-error", text: "Sample settings are unavailable: " + e.message }));
    });
    return panel;
  }

  function render(panel, d) {
    const s = d.settings;
    const radios = MODES.map(([value, label]) => {
      const input = el("input", { type: "radio", name: "sample-mode", id: "sample-mode-" + value, value });
      input.checked = s.mode === value;
      input.addEventListener("change", sync);
      return el("div", { class: "field-check" }, input, el("label", { for: input.id, text: label }));
    });

    const same = el("textarea", { id: "sample-same", rows: "4", maxlength: String(d.limits.text), placeholder: "The sentence or short passage every voice will say" });
    same.value = s.text || "";
    const prose = el("textarea", { id: "sample-prose", rows: "10", maxlength: String(d.limits.prose), placeholder: "Paste a story, an article or a script. It is cut at sentence ends and handed out to the voices in name order." });
    prose.value = s.prose || "";
    const chunk = el("input", { type: "number", id: "sample-chunk", min: String(d.limits.chunk_min), max: String(d.limits.chunk_max), step: "10" });
    chunk.value = String(s.chunk_chars);
    const language = el("select", { id: "sample-language" }, ...d.languages.map((n) => el("option", { value: n, text: n })));
    language.value = s.language;
    const onlyLanguage = el("input", { type: "checkbox", id: "sample-only-language" });
    onlyLanguage.checked = !!s.only_language;
    const preset = el("input", { type: "checkbox", id: "sample-preset" });
    preset.checked = !!s.include_preset;

    const sameBox = field("Text", same);
    const proseBox = el("div", {}, field("Long text", prose), field("About this many characters per voice", chunk));
    const shared = el("div", {},
      field("Language of the text", language),
      el("div", { class: "field-check" }, onlyLanguage, el("label", { for: onlyLanguage.id, text: "Only voices in this language" })),
      el("div", { class: "field-check" }, preset, el("label", { for: preset.id, text: "Include preset voices" })),
    );
    const note = el("p", { class: "setup-hint" });
    const result = el("div", { class: "samples-result", "aria-live": "polite" });
    const progress = el("div", { class: "samples-progress", role: "status" });
    const error = el("div", { class: "setup-error", hidden: "" });
    const previewBtn = el("button", { class: "btn btn-ghost", type: "button", id: "sample-preview", text: "Preview" });
    const applyBtn = el("button", { class: "btn btn-primary", type: "button", id: "sample-apply", text: "Apply" });

    panel.replaceChildren(
      el("p", { class: "setup-sub", text: "What voices say in their samples. A voice's own sample is never overwritten by these settings." }),
      el("fieldset", { class: "samples-modes" }, el("legend", { class: "sr-only", text: "Sample text" }), ...radios),
      sameBox, proseBox, shared, note, error,
      el("div", { class: "setup-actions" }, previewBtn, applyBtn),
      progress, result,
    );

    function mode() { return panel.querySelector("input[name=sample-mode]:checked")?.value || "own"; }

    function body() {
      return {
        mode: mode(), text: same.value, prose: prose.value, chunk_chars: Number(chunk.value) || 0,
        language: language.value, only_language: onlyLanguage.checked, include_preset: preset.checked,
      };
    }

    function sync() {
      const m = mode();
      sameBox.hidden = m !== "same";
      proseBox.hidden = m !== "prose";
      shared.hidden = m === "own";
      previewBtn.hidden = m === "own";
      note.textContent = m === "own"
        ? "Applying this brings each voice's own sample back."
        : "Saved voices get a new clip made by the speech server. Preset voices say their text each time you press ▶.";
      result.replaceChildren();
      error.hidden = true;
    }

    function fail(e) {
      error.textContent = e.message;
      error.hidden = false;
    }

    function count(n, word) { return `${n} ${word}${n === 1 ? "" : "s"}`; }

    function showPlan(plan, m) {
      const lines = [`${count(plan.saved, "saved voice")} and ${count(plan.preset, "preset voice")} will use this.`];
      if (plan.not_included) lines.push(`${count(plan.not_included, "voice")} left out.`);
      if (m === "prose") {
        const used = Math.min(plan.chunks, plan.voices.length);
        lines.push(`The text makes ${count(plan.chunks, "part")}.`);
        if (plan.chunks < plan.voices.length) lines.push("There are more voices than parts, so parts repeat.");
        else if (plan.chunks > used) lines.push(`${count(plan.chunks - used, "part")} not used.`);
      }
      result.replaceChildren(
        el("p", { text: lines.join(" ") }),
        el("ul", { class: "samples-list" }, ...plan.voices.map((v) =>
          el("li", {}, el("span", { class: "samples-name", text: v.name + (v.preset ? " (preset)" : "") }), el("span", { class: "samples-text", text: v.text })))),
      );
    }

    async function preview() {
      error.hidden = true;
      previewBtn.disabled = true;
      try {
        showPlan(await api("/api/samples/preview", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body()) }), mode());
      } catch (e) { fail(e); } finally { previewBtn.disabled = false; }
    }

    async function apply() {
      error.hidden = true;
      applyBtn.disabled = true;
      const request = { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body()) };
      try {
        if (mode() !== "own") {
          const plan = await api("/api/samples/preview", { ...request, method: "POST" });
          const ok = await confirmDialog({
            title: `Apply to ${count(plan.voices.length, "voice")}?`,
            message: `${count(plan.saved, "saved voice")} will get a new sample from the speech server. Their own samples are kept and come back if you choose “${MODES[0][1]}”.`,
            confirmLabel: "Apply",
          });
          if (!ok) return;
        }
        const d2 = await api("/api/samples/settings", request);
        if (mode() === "own") {
          result.replaceChildren();
          progress.textContent = "Each voice is using its own sample again.";
        } else {
          showPlan(d2.plan, mode());
        }
        await loadVoices();
        watch(true);
      } catch (e) { fail(e); } finally { applyBtn.disabled = false; }
    }

    let timer = null;
    let wasRunning = false;
    async function watch(fresh) {
      clearTimeout(timer);
      if (!panel.isConnected) return;
      let st;
      try { st = await api("/api/samples/status"); } catch (e) { progress.textContent = e.message; return; }
      if (st.total) {
        const failed = st.failed.map((f) => el("li", { text: `${f.name}: ${Readiness.explain(f.code, f.error)}` }));
        let text = st.running ? `Making samples: ${st.done} of ${st.total}…` : `${st.done} of ${st.total} samples are ready.`;
        if (!st.running && st.done < st.total) text += " Apply again to retry the rest.";
        progress.replaceChildren(el("p", { text }), failed.length ? el("ul", { class: "samples-failed" }, ...failed) : "");
      } else if (!fresh) {
        progress.replaceChildren();
      }
      if (st.running) { wasRunning = true; timer = setTimeout(watch, 1500); }
      else if (wasRunning) { wasRunning = false; await loadVoices(); }
    }

    previewBtn.addEventListener("click", preview);
    applyBtn.addEventListener("click", apply);
    sync();
    watch(false);
  }

  root.SamplesPanel = { build };
})(window);
