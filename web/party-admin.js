(() => {
  const pathMatch = window.location.pathname.match(/^\/p\/([^/]+)\/admin/);
  const SLUG = pathMatch ? decodeURIComponent(pathMatch[1]) : "";
  const ADMIN_BASE = `/api/admin/p/${encodeURIComponent(SLUG)}`;
  const PARTY_URL = `/p/${encodeURIComponent(SLUG)}`;
  const LS_THEME = "mitbringliste.theme";

  let party = {
    slug: SLUG,
    title: "",
    subtitle: "",
    notice: "",
    guests: [],
    categories: [],
    unlisted: false,
  };
  let toastTimer = null;

  const $ = (id) => document.getElementById(id);

  const els = {
    brandLink: $("brand-link"),
    footerPartyLink: $("footer-party-link"),
    themeToggle: $("theme-toggle"),
    logoutForm: $("logout-form"),
    noPwNotice: $("no-pw-notice"),
    backPartyTop: $("back-party-top"),
    backPartyBtn: $("back-party-btn"),
    copyLinkBtn: $("copy-link-btn"),
    pageHeading: $("page-heading"),
    partyUrlLabel: $("party-url-label"),
    eventForm: $("event-form"),
    cfgTitle: $("cfg-title"),
    cfgSubtitle: $("cfg-subtitle"),
    cfgNotice: $("cfg-notice"),
    guestCount: $("guest-count"),
    guestAddForm: $("guest-add-form"),
    guestAddInput: $("guest-add-input"),
    guestsList: $("guests-list"),
    catCount: $("cat-count"),
    catAddForm: $("cat-add-form"),
    catAddInput: $("cat-add-input"),
    catsList: $("cats-list"),
    deletePartyBtn: $("delete-party-btn"),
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
    const ct = res.headers.get("content-type") || "";
    return ct.includes("application/json") ? res.json() : null;
  }

  async function loadPartyAdmin() {
    try {
      const data = await api(`${ADMIN_BASE}/state`);
      if (!data) return;
      party = data.party;
      els.logoutForm.hidden = !data.has_admin_password;
      els.noPwNotice.hidden = Boolean(data.has_admin_password);
      renderAll();
    } catch (err) {
      showToast(err.message, true);
    }
  }

  async function saveParty(next, toastMsg) {
    try {
      const saved = await api(`${ADMIN_BASE}/settings`, {
        method: "PUT",
        body: JSON.stringify({
          title: next.title,
          subtitle: next.subtitle,
          notice: next.notice || "",
          guests: next.guests,
          categories: next.categories,
          unlisted: next.unlisted,
        }),
      });
      party = saved;
      renderAll();
      if (toastMsg) showToast(toastMsg);
    } catch (err) {
      showToast(err.message, true);
    }
  }

  function renderEvent() {
    document.title = `Einstellungen · ${party.title || SLUG}`;
    els.pageHeading.textContent = party.title || "Party-Einstellungen";
    els.partyUrlLabel.textContent = `${window.location.origin}${PARTY_URL}`;
    els.cfgTitle.value = party.title || "";
    els.cfgSubtitle.value = party.subtitle || "";
    els.cfgNotice.value = party.notice || "";
  }

  function renderGuests() {
    const guests = party.guests || [];
    els.guestCount.textContent = `${guests.length} ${guests.length === 1 ? "Person" : "Personen"}`;
    els.guestsList.textContent = "";

    if (guests.length === 0) {
      const empty = document.createElement("span");
      empty.className = "card-meta";
      empty.textContent = "Keine fixe Gästeliste – Gäste geben beim Öffnen ihren Namen frei ein.";
      els.guestsList.appendChild(empty);
      return;
    }

    for (const guest of guests) {
      const chip = document.createElement("span");
      chip.className = "claim-chip";

      const txt = document.createElement("span");
      txt.textContent = guest;
      chip.appendChild(txt);

      const rm = document.createElement("button");
      rm.type = "button";
      rm.className = "claim-remove";
      rm.title = `${guest} entfernen`;
      rm.setAttribute("aria-label", `${guest} entfernen`);
      rm.textContent = "×";
      rm.addEventListener("click", () => {
        const nextGuests = guests.filter((g) => g !== guest);
        saveParty({ ...party, guests: nextGuests }, `${guest} entfernt`);
      });
      chip.appendChild(rm);
      els.guestsList.appendChild(chip);
    }
  }

  function renderCategories() {
    const cats = party.categories || [];
    els.catCount.textContent = `${cats.length} ${cats.length === 1 ? "Kategorie" : "Kategorien"}`;
    els.catsList.textContent = "";

    cats.forEach((cat, idx) => {
      const li = document.createElement("li");
      li.className = "order-row";

      const name = document.createElement("span");
      name.textContent = cat;
      li.appendChild(name);

      const actions = document.createElement("div");
      actions.className = "order-actions";

      const up = document.createElement("button");
      up.type = "button";
      up.className = "icon-btn";
      up.textContent = "↑";
      up.title = "Nach oben";
      up.disabled = idx === 0;
      up.addEventListener("click", () => {
        if (idx === 0) return;
        const next = [...cats];
        [next[idx - 1], next[idx]] = [next[idx], next[idx - 1]];
        saveParty({ ...party, categories: next });
      });
      actions.appendChild(up);

      const down = document.createElement("button");
      down.type = "button";
      down.className = "icon-btn";
      down.textContent = "↓";
      down.title = "Nach unten";
      down.disabled = idx === cats.length - 1;
      down.addEventListener("click", () => {
        if (idx >= cats.length - 1) return;
        const next = [...cats];
        [next[idx], next[idx + 1]] = [next[idx + 1], next[idx]];
        saveParty({ ...party, categories: next });
      });
      actions.appendChild(down);

      const rm = document.createElement("button");
      rm.type = "button";
      rm.className = "icon-btn is-danger";
      rm.textContent = "×";
      rm.title = "Kategorie entfernen";
      rm.disabled = cats.length <= 1;
      rm.addEventListener("click", () => {
        if (cats.length <= 1) return;
        const next = cats.filter((_, i) => i !== idx);
        saveParty({ ...party, categories: next }, `Kategorie „${cat}“ entfernt`);
      });
      actions.appendChild(rm);

      li.appendChild(actions);
      els.catsList.appendChild(li);
    });
  }

  function renderAll() {
    renderEvent();
    renderGuests();
    renderCategories();
  }

  function initControls() {
    els.brandLink.href = PARTY_URL;
    els.footerPartyLink.href = PARTY_URL;
    els.backPartyTop.href = PARTY_URL;
    els.backPartyBtn.href = PARTY_URL;

    els.copyLinkBtn.addEventListener("click", async () => {
      const ok = await window.mbCopyText(`${window.location.origin}${PARTY_URL}`);
      showToast(ok ? "Party-Link kopiert" : "Link konnte nicht kopiert werden", !ok);
    });

    els.eventForm.addEventListener("submit", (e) => {
      e.preventDefault();
      const title = els.cfgTitle.value.trim();
      if (!title) return;
      saveParty({
        ...party,
        title,
        subtitle: els.cfgSubtitle.value.trim(),
        notice: els.cfgNotice.value.trim(),
        unlisted: true,
      }, "Einstellungen gespeichert");
    });

    els.guestAddForm.addEventListener("submit", (e) => {
      e.preventDefault();
      const raw = els.guestAddInput.value.trim();
      if (!raw) return;
      const incoming = raw.split(",").map((s) => s.trim()).filter(Boolean);
      const next = [...(party.guests || [])];
      for (const name of incoming) {
        if (!next.some((g) => g.toLowerCase() === name.toLowerCase())) {
          next.push(name);
        }
      }
      els.guestAddInput.value = "";
      saveParty({ ...party, guests: next }, "Gästeliste aktualisiert");
    });

    els.catAddForm.addEventListener("submit", (e) => {
      e.preventDefault();
      const name = els.catAddInput.value.trim();
      if (!name) return;
      const cats = [...(party.categories || [])];
      if (cats.some((c) => c.toLowerCase() === name.toLowerCase())) {
        showToast("Kategorie existiert bereits", true);
        return;
      }
      cats.push(name);
      els.catAddInput.value = "";
      saveParty({ ...party, categories: cats }, `Kategorie „${name}“ hinzugefügt`);
    });

    els.deletePartyBtn.addEventListener("click", async () => {
      const ok = await window.mbConfirm({
        title: "Party löschen?",
        message: `„${party.title}“ inkl. aller Einträge und Zuordnungen unwiderruflich löschen?`,
        confirmLabel: "Party löschen",
      });
      if (!ok) return;
      try {
        await api(ADMIN_BASE, { method: "DELETE" });
        window.location.href = "/admin";
      } catch (err) {
        showToast(err.message, true);
      }
    });
  }

  initTheme();
  initControls();
  loadPartyAdmin();
})();
