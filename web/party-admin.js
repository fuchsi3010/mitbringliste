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
  let items = [];
  let removingPerson = "";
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
    removeModal: $("remove-guest-modal"),
    removeTitle: $("remove-guest-title"),
    removeDesc: $("remove-guest-desc"),
    removeBulkRow: $("remove-guest-bulk-row"),
    removeBulk: $("remove-guest-bulk"),
    removeClaimsList: $("remove-guest-claims"),
    removeClose: $("remove-guest-close"),
    removeCancel: $("remove-guest-cancel"),
    removeConfirm: $("remove-guest-confirm"),
    toast: $("toast"),
  };

  function samePerson(a, b) {
    return a.trim().toLowerCase() === b.trim().toLowerCase() && a.trim() !== "";
  }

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
      items = data.items || [];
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

  function claimsForPerson(person) {
    const out = [];
    for (const item of items) {
      for (const claim of item.claims || []) {
        if (samePerson(claim.person, person)) {
          out.push({ item, claim });
        }
      }
    }
    return out;
  }

  function allPeopleForAdmin() {
    const out = [];
    const seen = new Set();
    for (const g of party.guests || []) {
      const key = g.trim().toLowerCase();
      if (key && !seen.has(key)) {
        seen.add(key);
        out.push({ name: g, onGuestList: true });
      }
    }
    for (const item of items) {
      for (const c of item.claims || []) {
        const name = (c.person || "").trim();
        const key = name.toLowerCase();
        if (key && !seen.has(key)) {
          seen.add(key);
          out.push({ name, onGuestList: false });
        }
      }
    }
    return out;
  }

  function populateTargetSelect(selectEl, otherPeople) {
    selectEl.textContent = "";
    const unassignOpt = document.createElement("option");
    unassignOpt.value = "";
    unassignOpt.textContent = "Nicht zugeteilt";
    selectEl.appendChild(unassignOpt);

    for (const p of otherPeople) {
      const opt = document.createElement("option");
      opt.value = p.name;
      opt.textContent = p.name;
      selectEl.appendChild(opt);
    }
  }

  function closeRemoveModal() {
    removingPerson = "";
    els.removeModal.hidden = true;
  }

  async function executeRemoveGuest(person, reassignments = []) {
    try {
      const data = await api(`${ADMIN_BASE}/guests/remove`, {
        method: "POST",
        body: JSON.stringify({
          person,
          default_target: "",
          reassignments,
        }),
      });
      if (data && data.party) party = data.party;
      if (data && Array.isArray(data.items)) items = data.items;
      closeRemoveModal();
      renderAll();

      const parts = [];
      if (data && data.reassigned > 0) {
        parts.push(`${data.reassigned} neu zugewiesen`);
      }
      if (data && data.unassigned > 0) {
        parts.push(`${data.unassigned} offen`);
      }
      showToast(parts.length > 0 ? `${person} entfernt (${parts.join(", ")})` : `${person} entfernt`);
    } catch (err) {
      showToast(err.message, true);
    }
  }

  async function startRemoveGuest(person) {
    const entries = claimsForPerson(person);
    if (entries.length === 0) {
      const ok = await window.mbConfirm({
        title: `${person} entfernen?`,
        message: `„${person}“ aus der Gästeliste entfernen?`,
        confirmLabel: "Entfernen",
      });
      if (!ok) return;
      await executeRemoveGuest(person, []);
      return;
    }

    removingPerson = person;
    const otherPeople = allPeopleForAdmin().filter((p) => !samePerson(p.name, person));

    els.removeTitle.textContent = `${person} entfernen`;
    els.removeDesc.textContent = entries.length === 1
      ? `${person} hat noch 1 zugewiesenen Eintrag. Wähle aus, wer ihn übernimmt – oder „Nicht zugeteilt“, damit er wieder unter „Fehlt noch“ erscheint.`
      : `${person} hat noch ${entries.length} zugewiesene Einträge. Wähle aus, wer sie übernimmt – oder „Nicht zugeteilt“, damit sie wieder unter „Fehlt noch“ erscheinen.`;

    els.removeBulkRow.hidden = entries.length < 2;
    populateTargetSelect(els.removeBulk, otherPeople);
    els.removeBulk.value = "";

    els.removeClaimsList.textContent = "";
    for (const { item, claim } of entries) {
      const li = document.createElement("li");
      li.className = "reassign-row";

      const info = document.createElement("div");
      info.className = "guest-admin-info";

      const title = document.createElement("span");
      title.className = "guest-admin-name";
      title.textContent = claim.qty > 1 ? `${item.name} (${claim.qty}×)` : item.name;
      info.appendChild(title);

      const subParts = [item.category];
      if (claim.note) subParts.push(claim.note);
      const sub = document.createElement("span");
      sub.className = "guest-admin-sub";
      sub.textContent = subParts.join(" · ");
      info.appendChild(sub);

      li.appendChild(info);

      const sel = document.createElement("select");
      sel.className = "input reassign-select";
      sel.dataset.claimId = String(claim.id);
      sel.setAttribute("aria-label", `Neuer Teilnehmer für ${item.name}`);
      populateTargetSelect(sel, otherPeople);
      sel.value = "";
      li.appendChild(sel);

      els.removeClaimsList.appendChild(li);
    }

    els.removeModal.hidden = false;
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
    const people = allPeopleForAdmin();
    els.guestCount.textContent = `${people.length} ${people.length === 1 ? "Person" : "Personen"}`;
    els.guestsList.textContent = "";

    if (people.length === 0) {
      const li = document.createElement("li");
      li.className = "card-meta";
      li.textContent = "Keine fixe Gästeliste – Gäste geben beim Öffnen ihren Namen frei ein.";
      els.guestsList.appendChild(li);
      return;
    }

    for (const p of people) {
      const entries = claimsForPerson(p.name);
      const li = document.createElement("li");
      li.className = "order-row";

      const info = document.createElement("div");
      info.className = "guest-admin-info";

      const nameEl = document.createElement("span");
      nameEl.className = "guest-admin-name";
      nameEl.textContent = p.onGuestList ? p.name : `${p.name} (eigener Eintrag)`;
      info.appendChild(nameEl);

      const sub = document.createElement("span");
      sub.className = "guest-admin-sub";
      if (entries.length === 0) {
        sub.textContent = "Noch nichts zugewiesen";
      } else {
        const names = entries.map((e) => (e.claim.qty > 1 ? `${e.item.name} (${e.claim.qty}×)` : e.item.name));
        sub.textContent = `Zugewiesen: ${names.join(", ")}`;
      }
      info.appendChild(sub);

      li.appendChild(info);

      const rm = document.createElement("button");
      rm.type = "button";
      rm.className = "btn btn-ghost btn-sm";
      rm.title = `${p.name} entfernen`;
      rm.textContent = "Entfernen";
      rm.addEventListener("click", () => startRemoveGuest(p.name));
      li.appendChild(rm);

      els.guestsList.appendChild(li);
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

    els.removeBulk.addEventListener("change", () => {
      const val = els.removeBulk.value;
      for (const sel of els.removeClaimsList.querySelectorAll("select.reassign-select")) {
        sel.value = val;
      }
    });

    els.removeClose.addEventListener("click", closeRemoveModal);
    els.removeCancel.addEventListener("click", closeRemoveModal);
    els.removeModal.addEventListener("click", (e) => {
      if (e.target === els.removeModal) closeRemoveModal();
    });
    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape" && !els.removeModal.hidden) {
        closeRemoveModal();
      }
    });

    els.removeConfirm.addEventListener("click", async () => {
      if (!removingPerson) return;
      const reassignments = [];
      for (const sel of els.removeClaimsList.querySelectorAll("select.reassign-select")) {
        const claimID = Number(sel.dataset.claimId);
        if (Number.isFinite(claimID) && claimID > 0) {
          reassignments.push({ claim_id: claimID, target: sel.value });
        }
      }
      els.removeConfirm.disabled = true;
      try {
        await executeRemoveGuest(removingPerson, reassignments);
      } finally {
        els.removeConfirm.disabled = false;
      }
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
