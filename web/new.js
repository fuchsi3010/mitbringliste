(() => {
  const LS_THEME = "mitbringliste.theme";

  let presets = [];
  let previous = [];
  let currentStep = 1;
  let selectedSource = ""; // "preset:<id>" | "prev:<slug>"

  const draft = {
    title: "",
    slug: "",
    subtitle: "",
    unlisted: false,
    guests: [],
    categories: [],
    basics: [], // [{ category, name, note, needed, enabled }]
  };

  let toastTimer = null;
  const $ = (id) => document.getElementById(id);

  const els = {
    themeToggle: $("theme-toggle"),
    prevCard: $("prev-card"),
    prevGrid: $("prev-grid"),
    presetGrid: $("preset-grid"),
    step1: $("step-1"),
    step2: $("step-2"),
    step3: $("step-3"),
    step1Next: $("step1-next"),
    step2Back: $("step2-back"),
    step2Next: $("step2-next"),
    step3Back: $("step3-back"),
    wizTitle: $("wiz-title"),
    wizSlug: $("wiz-slug"),
    wizSubtitle: $("wiz-subtitle"),
    wizNotice: $("wiz-notice"),
    copyPrevGuestsBtn: $("copy-prev-guests-btn"),
    wizGuestForm: $("wiz-guest-form"),
    wizGuestInput: $("wiz-guest-input"),
    wizGuestsList: $("wiz-guests-list"),
    wizCatCount: $("wiz-cat-count"),
    wizCatForm: $("wiz-cat-form"),
    wizCatInput: $("wiz-cat-input"),
    wizCatsList: $("wiz-cats-list"),
    wizBasicsCount: $("wiz-basics-count"),
    wizBasicsList: $("wiz-basics-list"),
    wizBasicAddForm: $("wiz-basic-add-form"),
    wizBasicName: $("wiz-basic-name"),
    wizBasicCat: $("wiz-basic-cat"),
    wizSubmit: $("wiz-submit"),
    toast: $("toast"),
  };

  function applyTheme(theme) {
    document.documentElement.setAttribute("data-theme", theme);
    els.themeToggle.title = theme === "dark" ? "Helles Design" : "Dunkles Design";
  }

  function initTheme() {
    const saved = localStorage.getItem(LS_THEME);
    applyTheme(saved === "dark" || saved === "light" ? saved : "light");
    els.themeToggle.addEventListener("click", () => {
      const next = document.documentElement.getAttribute("data-theme") === "dark" ? "light" : "dark";
      localStorage.setItem(LS_THEME, next);
      applyTheme(next);
    });
  }

  function showToast(msg, isError = false) {
    els.toast.textContent = msg;
    els.toast.classList.toggle("is-error", isError);
    els.toast.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => {
      els.toast.hidden = true;
    }, 3000);
  }

  async function api(url, opts = {}) {
    const res = await fetch(url, {
      headers: { "Content-Type": "application/json" },
      ...opts,
    });
    if (res.status === 401) {
      window.location.reload();
      throw new Error("Admin-Passwort erforderlich");
    }
    if (!res.ok) {
      let msg = "Fehler bei der Anfrage";
      try {
        const body = await res.json();
        if (body && body.error) msg = body.error;
      } catch (_) {}
      throw new Error(msg);
    }
    if (res.status === 204) return null;
    return res.json();
  }

  function goToStep(step) {
    if (step === 3 && !els.wizTitle.value.trim()) {
      showToast("Bitte gib zuerst einen Namen für die Party ein", true);
      goToStep(2);
      els.wizTitle.focus();
      return;
    }
    currentStep = step;
    els.step1.hidden = step !== 1;
    els.step2.hidden = step !== 2;
    els.step3.hidden = step !== 3;
    document.querySelectorAll(".step-pill").forEach((btn) => {
      btn.classList.toggle("is-active", Number(btn.dataset.step) === step);
    });
    if (step === 2 && !els.wizTitle.value.trim()) {
      els.wizTitle.focus();
    }
  }

  function applyPreset(preset) {
    selectedSource = `preset:${preset.id}`;
    draft.subtitle = preset.subtitle || "";
    draft.categories = [...(preset.categories || [])];
    draft.basics = (preset.basics || []).map((b) => ({
      category: b.category,
      name: b.name,
      note: b.note || "",
      needed: b.needed || 1,
      enabled: true,
    }));
    els.wizSubtitle.value = draft.subtitle;
    renderStep1Selection();
    renderStep2();
    renderStep3();
  }

  function applyPrevious(prev) {
    selectedSource = `prev:${prev.slug}`;
    draft.subtitle = prev.subtitle || "";
    draft.guests = [...(prev.guests || [])];
    draft.categories = [...(prev.categories || [])];
    draft.basics = (prev.basics || []).map((b) => ({
      category: b.category,
      name: b.name,
      note: b.note || "",
      needed: b.needed || 1,
      enabled: true,
    }));
    els.wizSubtitle.value = draft.subtitle;
    els.wizNotice.value = prev.notice || "";
    renderStep1Selection();
    renderStep2();
    renderStep3();
  }

  function renderStep1Selection() {
    document.querySelectorAll(".preset-card").forEach((card) => {
      card.classList.toggle("is-selected", card.dataset.source === selectedSource);
    });
  }

  function renderStep1() {
    if (previous.length > 0) {
      els.prevCard.hidden = false;
      els.prevGrid.textContent = "";
      for (const p of previous.slice(0, 4)) {
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "preset-card";
        btn.dataset.source = `prev:${p.slug}`;

        const t = document.createElement("span");
        t.className = "preset-title";
        t.textContent = `Wie „${p.title}“`;
        btn.appendChild(t);

        const m = document.createElement("span");
        m.className = "preset-meta";
        m.textContent = `${p.guests.length} Gäste · ${p.categories.length} Kategorien · ${p.basics.length} Basics`;
        btn.appendChild(m);

        btn.addEventListener("click", () => {
          applyPrevious(p);
          showToast(`Vorlage von „${p.title}“ übernommen`);
        });
        els.prevGrid.appendChild(btn);
      }
    } else {
      els.prevCard.hidden = true;
    }

    els.presetGrid.textContent = "";
    for (const preset of presets) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "preset-card";
      btn.dataset.source = `preset:${preset.id}`;

      const t = document.createElement("span");
      t.className = "preset-title";
      t.textContent = preset.label;
      btn.appendChild(t);

      const m = document.createElement("span");
      m.className = "preset-meta";
      m.textContent = preset.basics.length > 0
        ? `${preset.categories.slice(0, 3).join(", ")} · ${preset.basics.length} Basics`
        : `${preset.categories.join(", ")}`;
      btn.appendChild(m);

      btn.addEventListener("click", () => applyPreset(preset));
      els.presetGrid.appendChild(btn);
    }

    renderStep1Selection();
  }

  function renderStep2() {
    const latestWithGuests = previous.find((p) => p.guests && p.guests.length > 0);
    if (latestWithGuests) {
      els.copyPrevGuestsBtn.hidden = false;
      els.copyPrevGuestsBtn.textContent = `Gäste von „${latestWithGuests.title}“ übernehmen`;
    } else {
      els.copyPrevGuestsBtn.hidden = true;
    }

    els.wizGuestsList.textContent = "";
    if (draft.guests.length === 0) {
      const span = document.createElement("span");
      span.className = "card-meta";
      span.textContent = "Noch keine Gäste hinterlegt.";
      els.wizGuestsList.appendChild(span);
      return;
    }

    for (const guest of draft.guests) {
      const chip = document.createElement("span");
      chip.className = "claim-chip";
      const txt = document.createElement("span");
      txt.textContent = guest;
      chip.appendChild(txt);

      const rm = document.createElement("button");
      rm.type = "button";
      rm.className = "claim-remove";
      rm.textContent = "×";
      rm.setAttribute("aria-label", `${guest} entfernen`);
      rm.addEventListener("click", () => {
        draft.guests = draft.guests.filter((g) => g !== guest);
        renderStep2();
      });
      chip.appendChild(rm);
      els.wizGuestsList.appendChild(chip);
    }
  }

  function renderStep3() {
    els.wizCatCount.textContent = `${draft.categories.length} ${draft.categories.length === 1 ? "Kategorie" : "Kategorien"}`;
    els.wizCatsList.textContent = "";

    const prevCat = els.wizBasicCat.value;
    els.wizBasicCat.textContent = "";
    for (const cat of draft.categories) {
      const opt = document.createElement("option");
      opt.value = cat;
      opt.textContent = cat;
      els.wizBasicCat.appendChild(opt);

      const chip = document.createElement("span");
      chip.className = "claim-chip";
      const txt = document.createElement("span");
      txt.textContent = cat;
      chip.appendChild(txt);

      if (draft.categories.length > 1) {
        const rm = document.createElement("button");
        rm.type = "button";
        rm.className = "claim-remove";
        rm.textContent = "×";
        rm.setAttribute("aria-label", `Kategorie ${cat} entfernen`);
        rm.addEventListener("click", () => {
          draft.categories = draft.categories.filter((c) => c !== cat);
          renderStep3();
        });
        chip.appendChild(rm);
      }
      els.wizCatsList.appendChild(chip);
    }
    if (prevCat && draft.categories.includes(prevCat)) {
      els.wizBasicCat.value = prevCat;
    }

    const enabledCount = draft.basics.filter((b) => b.enabled).length;
    els.wizBasicsCount.textContent = `${enabledCount} ausgewählt`;
    els.wizBasicsList.textContent = "";

    if (draft.basics.length === 0) {
      const li = document.createElement("li");
      li.className = "card-meta";
      li.textContent = "Keine Start-Basics ausgewählt – du kannst sie später jederzeit direkt auf der Party-Seite hinzufügen.";
      els.wizBasicsList.appendChild(li);
      return;
    }

    draft.basics.forEach((b, idx) => {
      const li = document.createElement("li");
      li.className = "basic-check-row";

      const label = document.createElement("label");
      label.className = "basic-check-label";

      const cb = document.createElement("input");
      cb.type = "checkbox";
      cb.className = "checkbox-input";
      cb.checked = b.enabled;
      cb.addEventListener("change", () => {
        b.enabled = cb.checked;
        renderStep3();
      });
      label.appendChild(cb);

      const textWrap = document.createElement("div");
      const name = document.createElement("strong");
      name.textContent = b.name;
      textWrap.appendChild(name);

      const meta = document.createElement("span");
      meta.className = "card-meta";
      meta.textContent = ` · ${b.category}` + (b.note ? ` · ${b.note}` : "");
      textWrap.appendChild(meta);
      label.appendChild(textWrap);
      li.appendChild(label);

      const stepper = document.createElement("div");
      stepper.className = "qty-stepper";

      const minus = document.createElement("button");
      minus.type = "button";
      minus.className = "icon-btn";
      minus.textContent = "−";
      minus.disabled = b.needed <= 1;
      minus.addEventListener("click", () => {
        if (b.needed > 1) {
          b.needed--;
          renderStep3();
        }
      });
      stepper.appendChild(minus);

      const val = document.createElement("span");
      val.className = "qty-val";
      val.textContent = String(b.needed);
      stepper.appendChild(val);

      const plus = document.createElement("button");
      plus.type = "button";
      plus.className = "icon-btn";
      plus.textContent = "+";
      plus.addEventListener("click", () => {
        b.needed = Math.min(99, b.needed + 1);
        renderStep3();
      });
      stepper.appendChild(plus);

      const rm = document.createElement("button");
      rm.type = "button";
      rm.className = "icon-btn is-danger";
      rm.textContent = "×";
      rm.title = "Aus Startliste entfernen";
      rm.addEventListener("click", () => {
        draft.basics.splice(idx, 1);
        renderStep3();
      });
      stepper.appendChild(rm);

      li.appendChild(stepper);
      els.wizBasicsList.appendChild(li);
    });
  }

  async function loadTemplates() {
    try {
      const data = await api("/api/admin/templates");
      if (!data) return;
      presets = data.presets || [];
      previous = data.previous || [];
      renderStep1();

      // Preselect "Raclette-Party" by default, and keep latest guests ready to copy.
      if (presets.length > 0) {
        applyPreset(presets[0]);
      }
      if (previous.length > 0 && previous[0].guests && previous[0].guests.length > 0) {
        draft.guests = [...previous[0].guests];
        renderStep2();
      }
    } catch (err) {
      showToast(err.message, true);
    }
  }

  function initControls() {
    document.querySelectorAll(".step-pill").forEach((btn) => {
      btn.addEventListener("click", () => goToStep(Number(btn.dataset.step)));
    });
    els.step1Next.addEventListener("click", () => goToStep(2));
    els.step2Back.addEventListener("click", () => goToStep(1));
    els.step2Next.addEventListener("click", () => goToStep(3));
    els.step3Back.addEventListener("click", () => goToStep(2));

    els.copyPrevGuestsBtn.addEventListener("click", () => {
      const latest = previous.find((p) => p.guests && p.guests.length > 0);
      if (!latest) return;
      for (const g of latest.guests) {
        if (!draft.guests.some((x) => x.toLowerCase() === g.toLowerCase())) {
          draft.guests.push(g);
        }
      }
      renderStep2();
      showToast(`Gästeliste von „${latest.title}“ übernommen`);
    });

    els.wizGuestForm.addEventListener("submit", (e) => {
      e.preventDefault();
      const incoming = els.wizGuestInput.value.split(",").map((s) => s.trim()).filter(Boolean);
      for (const name of incoming) {
        if (!draft.guests.some((g) => g.toLowerCase() === name.toLowerCase())) {
          draft.guests.push(name);
        }
      }
      els.wizGuestInput.value = "";
      renderStep2();
    });

    els.wizCatForm.addEventListener("submit", (e) => {
      e.preventDefault();
      const cat = els.wizCatInput.value.trim();
      if (!cat) return;
      if (draft.categories.some((c) => c.toLowerCase() === cat.toLowerCase())) {
        showToast("Kategorie existiert bereits", true);
        return;
      }
      draft.categories.push(cat);
      els.wizCatInput.value = "";
      renderStep3();
    });

    els.wizBasicAddForm.addEventListener("submit", (e) => {
      e.preventDefault();
      const name = els.wizBasicName.value.trim();
      if (!name) return;
      draft.basics.push({
        category: els.wizBasicCat.value || draft.categories[0] || "Basics",
        name,
        note: "",
        needed: 1,
        enabled: true,
      });
      els.wizBasicName.value = "";
      renderStep3();
    });

    els.wizSubmit.addEventListener("click", async () => {
      const title = els.wizTitle.value.trim();
      if (!title) {
        showToast("Bitte gib einen Namen für die Party ein", true);
        goToStep(2);
        els.wizTitle.focus();
        return;
      }
      els.wizSubmit.disabled = true;
      try {
        const created = await api("/api/admin/parties", {
          method: "POST",
          body: JSON.stringify({
            title,
            slug: els.wizSlug.value.trim(),
            subtitle: els.wizSubtitle.value.trim(),
            notice: els.wizNotice.value.trim(),
            unlisted: true,
            guests: draft.guests,
            categories: draft.categories,
            basics: draft.basics
              .filter((b) => b.enabled)
              .map(({ category, name, note, needed }) => ({ category, name, note, needed })),
          }),
        });
        window.location.href = `/p/${encodeURIComponent(created.slug)}`;
      } catch (err) {
        showToast(err.message, true);
        els.wizSubmit.disabled = false;
      }
    });
  }

  initTheme();
  initControls();
  loadTemplates();
})();
