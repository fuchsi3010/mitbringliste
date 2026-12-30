(() => {
  const pathMatch = window.location.pathname.match(/^\/p\/([^/]+)/);
  const SLUG = pathMatch ? decodeURIComponent(pathMatch[1]) : "";
  const API_BASE = `/api/p/${encodeURIComponent(SLUG)}`;
  const COOKIE_PERSON = `mb_person_${SLUG}`;
  const COOKIE_LAST_PERSON = "mb_person";
  const LS_THEME = "mitbringliste.theme";
  const CUSTOM_FOR_VALUE = "__custom__";

  let state = {
    slug: SLUG,
    title: "Mitbringliste",
    subtitle: "",
    notice: "",
    guests: [],
    categories: [],
    items: [],
  };
  let currentPerson = "";
  let initialLoadDone = false;
  let activeTab = "list"; // "list" | "mine" | "guests"
  let detailItemID = null;
  let toastTimer = null;

  const $ = (id) => document.getElementById(id);

  const els = {
    brandLink: $("brand-link"),
    eventTitle: $("event-title"),
    eventSubtitle: $("event-subtitle"),
    partyNotice: $("party-notice"),
    partyNoticeBody: $("party-notice-body"),
    liveDot: $("live-dot"),
    shareBtn: $("share-btn"),
    partyAdminLink: $("party-admin-link"),
    footerAdminLink: $("footer-admin-link"),
    themeToggle: $("theme-toggle"),
    switchPersonHeader: $("switch-person-header"),
    openAddBtn: $("open-add-btn"),
    guestsCount: $("guests-count"),
    viewList: $("view-list"),
    viewGuests: $("view-guests"),
    addModal: $("add-modal"),
    addModalTitle: $("add-modal-title"),
    addModalClose: $("add-modal-close"),
    addCancel: $("add-cancel"),
    addForm: $("add-form"),
    itemName: $("item-name"),
    itemCategory: $("item-category"),
    itemCategoryBtns: $("item-category-btns"),
    detailCatBtns: $("detail-cat-btns"),
    fieldFor: $("field-for"),
    itemFor: $("item-for"),
    fieldForCustom: $("field-for-custom"),
    itemForCustom: $("item-for-custom"),
    itemNeeded: $("item-needed"),
    fieldNeeded: $("field-needed"),
    itemBringCheck: $("item-bring-check"),
    itemBringHint: $("item-bring-hint"),
    addSubmit: $("add-submit"),
    personModal: $("person-modal"),
    personModalClose: $("person-modal-close"),
    modalGuestGrid: $("modal-guest-grid"),
    modalCustomForm: $("modal-custom-form"),
    modalCustomLabel: $("modal-custom-label"),
    modalCustomInput: $("modal-custom-input"),
    detailModal: $("detail-modal"),
    detailModalClose: $("detail-modal-close"),
    detailCategory: $("detail-category"),
    detailTitle: $("detail-modal-title"),
    detailMeta: $("detail-meta"),
    detailNoteForm: $("detail-note-form"),
    detailNoteInput: $("detail-note-input"),
    detailClaimSelf: $("detail-claim-self"),
    detailClaimNote: $("detail-claim-note"),
    detailClaimsList: $("detail-claims-list"),
    detailGuestGrid: $("detail-guest-grid"),
    detailProxyForm: $("detail-proxy-form"),
    detailProxyInput: $("detail-proxy-input"),
    detailNeededSection: $("detail-needed-section"),
    detailNeededMinus: $("detail-needed-minus"),
    detailNeededVal: $("detail-needed-val"),
    detailNeededPlus: $("detail-needed-plus"),
    detailDeleteBtn: $("detail-delete-btn"),
    toast: $("toast"),
  };

  // --- Cookies ---
  function getCookie(name) {
    const prefix = name + "=";
    for (const part of document.cookie.split(";")) {
      const trimmed = part.trim();
      if (trimmed.startsWith(prefix)) {
        try {
          return decodeURIComponent(trimmed.slice(prefix.length));
        } catch (_) {
          return "";
        }
      }
    }
    return "";
  }

  function setCookie(name, value, days) {
    const maxAge = days * 24 * 60 * 60;
    const secure = window.location.protocol === "https:" ? "; Secure" : "";
    document.cookie = `${name}=${encodeURIComponent(value)}; Max-Age=${maxAge}; Path=/; SameSite=Lax${secure}`;
  }

  currentPerson = getCookie(COOKIE_PERSON).trim();

  // --- Theme ---
  function applyTheme(theme) {
    document.documentElement.setAttribute("data-theme", theme);
    els.themeToggle.title = theme === "dark" ? "Helles Design" : "Dunkles Design";
  }

  function initTheme() {
    const saved = localStorage.getItem(LS_THEME);
    const initial = saved === "dark" || saved === "light" ? saved : "light";
    applyTheme(initial);
    els.themeToggle.addEventListener("click", () => {
      const next = document.documentElement.getAttribute("data-theme") === "dark" ? "light" : "dark";
      localStorage.setItem(LS_THEME, next);
      applyTheme(next);
    });
  }

  // --- Toast ---
  function showToast(msg, isError = false) {
    els.toast.textContent = msg;
    els.toast.classList.toggle("is-error", isError);
    els.toast.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => {
      els.toast.hidden = true;
    }, 3000);
  }

  function samePerson(a, b) {
    return a.trim().toLowerCase() === b.trim().toLowerCase() && a.trim() !== "";
  }

  function setPerson(name) {
    const clean = name.trim();
    if (!clean) return;
    currentPerson = clean;
    setCookie(COOKIE_PERSON, clean, 90);
    setCookie(COOKIE_LAST_PERSON, clean, 90);
    closePersonModal();
    renderWho();
    renderForSelect(true);
    renderViews();
    showToast(`Aktiv als ${clean}`);
  }

  // --- Modals ---
  function openAddModal(preselectPerson = "") {
    els.itemBringCheck.checked = true;
    renderForSelect(true);
    if (preselectPerson) {
      const optExists = Array.from(els.itemFor.options).some((o) => o.value === preselectPerson);
      if (optExists) {
        els.itemFor.value = preselectPerson;
      } else {
        els.itemFor.value = CUSTOM_FOR_VALUE;
        els.itemForCustom.value = preselectPerson;
      }
    }
    syncAddBringState();
    els.addModal.hidden = false;
    els.itemName.focus();
  }

  function closeAddModal() {
    els.addModal.hidden = true;
  }

  function openPersonModal(allowClose) {
    renderPersonModal();
    els.personModalClose.hidden = !allowClose;
    els.personModal.hidden = false;
    if ((state.guests || []).length === 0) {
      els.modalCustomInput.focus();
    }
  }

  function closePersonModal() {
    els.personModal.hidden = true;
  }

  function openDetailModal(itemID) {
    detailItemID = itemID;
    els.detailProxyInput.value = "";
    els.detailClaimNote.value = "";
    renderDetailModal();
    els.detailModal.hidden = false;
  }

  function closeDetailModal() {
    detailItemID = null;
    els.detailModal.hidden = true;
  }

  function requirePerson() {
    if (currentPerson) return true;
    openPersonModal(false);
    return false;
  }

  // --- API ---
  async function api(url, opts = {}) {
    const res = await fetch(url, {
      headers: { "Content-Type": "application/json" },
      ...opts,
    });
    if (res.status === 401) {
      window.location.reload();
      throw new Error("Zugangscode erforderlich");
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

  async function refreshState() {
    try {
      const data = await api(`${API_BASE}/state`);
      if (!data) return;
      state = data;
      renderAll();
      if (!initialLoadDone) {
        initialLoadDone = true;
        if (!currentPerson) {
          openPersonModal(false);
        }
      }
    } catch (err) {
      showToast(err.message, true);
    }
  }

  // --- Live SSE ---
  function connectSSE() {
    const es = new EventSource(`${API_BASE}/events`);
    es.addEventListener("ping", () => {
      els.liveDot.classList.remove("is-offline");
      els.liveDot.title = "Live verbunden";
    });
    es.addEventListener("update", () => {
      refreshState();
    });
    es.onerror = () => {
      els.liveDot.classList.add("is-offline");
      els.liveDot.title = "Verbindung unterbrochen …";
    };
  }

  // --- Helpers ---
  function claimedQty(item) {
    return (item.claims || []).reduce((sum, c) => sum + (c.qty || 1), 0);
  }

  function peopleWithClaims() {
    const set = new Set();
    for (const item of state.items) {
      for (const c of item.claims || []) {
        set.add(c.person.trim().toLowerCase());
      }
    }
    return set;
  }

  function allPeopleOrdered() {
    const out = [];
    const seen = new Set();
    for (const g of state.guests || []) {
      const key = g.toLowerCase();
      if (!seen.has(key)) {
        seen.add(key);
        out.push(g);
      }
    }
    for (const item of state.items) {
      for (const c of item.claims || []) {
        const key = c.person.trim().toLowerCase();
        if (key && !seen.has(key)) {
          seen.add(key);
          out.push(c.person.trim());
        }
      }
    }
    return out;
  }

  // --- Rendering ---
  function renderHeader() {
    document.title = state.title || "Mitbringliste";
    els.eventTitle.textContent = state.title || "Mitbringliste";
    els.eventSubtitle.textContent = state.subtitle || "";
    els.eventSubtitle.hidden = !state.subtitle;

    const notice = (state.notice || "").trim();
    els.partyNotice.hidden = !notice;
    els.partyNoticeBody.textContent = notice;

    renderAddCategories();
  }

  // ponytail: keyword → monochrome stroke icon (Lucide-style, 24px grid, matches the topbar icons);
  // unknown categories get the box. Static markup only, never user input.
  const ICON_BOX =
    '<path d="M21 8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16Z"/><path d="M3.3 7 12 12l8.7-5"/><path d="M12 22V12"/>';
  const CAT_ICONS = [
    [/essen|speise|raclette|fondue|haupt/i,
      '<path d="M3 2v7c0 1.1.9 2 2 2h4a2 2 0 0 0 2-2V2"/><path d="M7 2v20"/><path d="M21 15V2a5 5 0 0 0-5 5v6c0 1.1.9 2 2 2h3Zm0 0v7"/>'],
    [/getränk|trink|drink/i,
      '<path d="M8 22h8"/><path d="M7 10h10"/><path d="M12 15v7"/><path d="M12 15a5 5 0 0 0 5-5c0-2-.5-4-2-8H9c-1.5 4-2 6-2 8a5 5 0 0 0 5 5Z"/>'],
    [/nachtisch|dessert|süß/i,
      '<path d="M20 21v-8a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v8"/><path d="M4 16s.5-1 2-1 2.5 2 4 2 2.5-2 4-2 2.5 2 4 2 2-1 2-1"/><path d="M2 21h20"/><path d="M7 8v3"/><path d="M12 8v3"/><path d="M17 8v3"/>'],
    [/beilage|sauce|salat/i,
      '<path d="M12 21a9 9 0 0 0 9-9H3a9 9 0 0 0 9 9Z"/><path d="M7 21h10"/><path d="M12 12c0-3 2-5 5-6-1 3-3 5-5 6Z"/>'],
    [/gerät|basic|geschirr/i,
      '<path d="M12 22v-5"/><path d="M9 8V2"/><path d="M15 8V2"/><path d="M18 8v5a4 4 0 0 1-4 4h-4a4 4 0 0 1-4-4V8Z"/>'],
    [/spiel/i,
      '<rect width="18" height="18" x="3" y="3" rx="2"/><path d="M16 8h.01"/><path d="M8 8h.01"/><path d="M8 16h.01"/><path d="M16 16h.01"/><path d="M12 12h.01"/>'],
  ];
  function catIconEl(cat) {
    const hit = CAT_ICONS.find(([re]) => re.test(cat));
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    svg.classList.add("cat-icon");
    svg.innerHTML = hit ? hit[1] : ICON_BOX;
    return svg;
  }

  // Most-used categories first; ties keep the party's configured order (stable sort).
  function categoriesByUse() {
    const counts = new Map();
    for (const it of state.items) counts.set(it.category, (counts.get(it.category) || 0) + 1);
    return [...state.categories].sort((a, b) => (counts.get(b) || 0) - (counts.get(a) || 0));
  }

  function renderCatButtons(container, selected, onPick) {
    container.textContent = "";
    for (const cat of categoriesByUse()) {
      const b = document.createElement("button");
      b.type = "button";
      b.className = "cat-btn";
      b.setAttribute("aria-pressed", String(cat === selected));
      b.append(catIconEl(cat), cat);
      b.addEventListener("click", () => onPick(cat));
      container.appendChild(b);
    }
  }

  function renderAddCategories() {
    if (!state.categories.includes(els.itemCategory.value)) {
      els.itemCategory.value = categoriesByUse()[0] || "";
    }
    renderCatButtons(els.itemCategoryBtns, els.itemCategory.value, (cat) => {
      els.itemCategory.value = cat;
      renderAddCategories();
    });
  }

  async function changeItemCategory(itemID, cat) {
    const item = state.items.find((i) => i.id === itemID);
    if (!item || item.category === cat) return;
    try {
      // PATCH with a name updates name/category/note/needed together, so send the current values.
      await api(`${API_BASE}/items/${item.id}`, {
        method: "PATCH",
        body: JSON.stringify({ name: item.name, category: cat, note: item.note || "", needed: item.needed }),
      });
      await refreshState();
    } catch (err) {
      showToast(err.message, true);
    }
  }

  function renderStats() {
    const people = allPeopleOrdered();
    els.guestsCount.textContent = String(people.length);
  }

  function renderWho() {
    els.switchPersonHeader.textContent = currentPerson ? `${currentPerson} ▾` : "Wer bist du?";
  }

  function renderPersonModal() {
    const guests = state.guests || [];
    const activePeople = peopleWithClaims();

    if (guests.length === 0) {
      els.modalGuestGrid.hidden = true;
      els.modalCustomLabel.textContent = "Dein Name";
      els.modalCustomInput.value = currentPerson;
      return;
    }

    els.modalGuestGrid.hidden = false;
    els.modalCustomLabel.textContent = "Nicht in der Liste? Eigenen Namen eingeben";
    els.modalGuestGrid.textContent = "";

    for (const guest of guests) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "modal-guest-btn";
      if (samePerson(guest, currentPerson)) btn.classList.add("is-selected");
      if (activePeople.has(guest.toLowerCase())) btn.classList.add("has-items");

      const dot = document.createElement("span");
      dot.className = "chip-dot";
      dot.setAttribute("aria-hidden", "true");
      btn.appendChild(dot);

      const txt = document.createElement("span");
      txt.textContent = guest;
      btn.appendChild(txt);

      btn.addEventListener("click", () => setPerson(guest));
      els.modalGuestGrid.appendChild(btn);
    }

    const isKnown = guests.some((g) => samePerson(g, currentPerson));
    els.modalCustomInput.value = isKnown ? "" : currentPerson;
  }

  function renderDetailModal() {
    if (detailItemID === null) return;
    const item = state.items.find((i) => i.id === detailItemID);
    if (!item) {
      closeDetailModal();
      return;
    }

    els.detailCategory.textContent = item.category;
    renderCatButtons(els.detailCatBtns, item.category, (cat) => changeItemCategory(item.id, cat));
    els.detailTitle.textContent = item.name;

    els.detailMeta.textContent = "";
    const totalClaimed = claimedQty(item);
    if (item.is_basic) {
      const tag = document.createElement("span");
      const remaining = item.needed - totalClaimed;
      if (remaining > 0) {
        tag.className = "tag tag-warn";
        tag.textContent = item.needed > 1 ? `noch ${remaining} von ${item.needed} offen` : "noch offen";
      } else {
        tag.className = "tag tag-ok";
        tag.textContent = item.needed > 1 ? `erledigt (${totalClaimed}/${item.needed})` : "erledigt";
      }
      els.detailMeta.appendChild(tag);
    }
    els.detailMeta.hidden = els.detailMeta.childNodes.length === 0;

    if (document.activeElement !== els.detailNoteInput) {
      els.detailNoteInput.value = item.note || "";
    }

    const iHaveClaimed = (item.claims || []).some((c) => samePerson(c.person, currentPerson));
    els.detailClaimSelf.textContent = iHaveClaimed ? "+1 (ich)" : "Ich bring's mit";

    // Claims list with remove buttons (only in detail view!)
    els.detailClaimsList.textContent = "";
    if (!item.claims || item.claims.length === 0) {
      const li = document.createElement("li");
      li.className = "item-note";
      li.textContent = "Noch niemand eingetragen.";
      els.detailClaimsList.appendChild(li);
    } else {
      for (const claim of item.claims) {
        const li = document.createElement("li");
        li.className = "order-row";

        const whoWrap = document.createElement("div");
        const mine = samePerson(claim.person, currentPerson);
        const who = document.createElement(mine ? "strong" : "span");
        who.textContent = claim.qty > 1 ? `${claim.person} (${claim.qty}×)` : claim.person;
        whoWrap.appendChild(who);
        if (claim.note) {
          const cn = document.createElement("span");
          cn.className = "claim-note-sub";
          cn.textContent = claim.note;
          whoWrap.appendChild(cn);
        }
        li.appendChild(whoWrap);

        const rm = document.createElement("button");
        rm.type = "button";
        rm.className = "btn btn-ghost btn-sm";
        rm.textContent = "Entfernen";
        rm.addEventListener("click", async () => {
          if (!mine) {
            const ok = await window.mbConfirm({
              title: "Zuordnung entfernen?",
              message: `Eintrag von ${claim.person} bei „${item.name}“ wirklich entfernen?`,
              confirmLabel: "Entfernen",
            });
            if (!ok) return;
          }
          try {
            await api(`${API_BASE}/claims/${claim.id}`, { method: "DELETE" });
            showToast(`Zuordnung von ${claim.person} entfernt`);
            await refreshState();
          } catch (err) {
            showToast(err.message, true);
          }
        });
        li.appendChild(rm);
        els.detailClaimsList.appendChild(li);
      }
    }

    // Assign to another guest
    const guests = state.guests || [];
    if (guests.length === 0) {
      els.detailGuestGrid.hidden = true;
    } else {
      els.detailGuestGrid.hidden = false;
      els.detailGuestGrid.textContent = "";
      const activePeople = peopleWithClaims();
      for (const guest of guests) {
        if (samePerson(guest, currentPerson)) continue;
        const btn = document.createElement("button");
        btn.type = "button";
        btn.className = "modal-guest-btn";
        if (activePeople.has(guest.toLowerCase())) btn.classList.add("has-items");

        const dot = document.createElement("span");
        dot.className = "chip-dot";
        dot.setAttribute("aria-hidden", "true");
        btn.appendChild(dot);

        const txt = document.createElement("span");
        txt.textContent = guest;
        btn.appendChild(txt);

        btn.addEventListener("click", () => {
          const note = els.detailClaimNote.value.trim();
          els.detailClaimNote.value = "";
          claimItemFor(item, guest, note);
        });
        els.detailGuestGrid.appendChild(btn);
      }
      if (els.detailGuestGrid.childNodes.length === 0) {
        els.detailGuestGrid.hidden = true;
      }
    }

    // Needed counter for basics
    els.detailNeededSection.hidden = !item.is_basic;
    if (item.is_basic) {
      els.detailNeededVal.textContent = String(item.needed);
      els.detailNeededMinus.disabled = item.needed <= 1;
    }
  }

  async function claimItemFor(item, personName, note = "") {
    const clean = personName.trim();
    if (!clean) return;
    try {
      await api(`${API_BASE}/items/${item.id}/claims`, {
        method: "POST",
        body: JSON.stringify({ person: clean, qty: 1, note: note.trim() }),
      });
      showToast(`${item.name} für ${clean} eingetragen`);
      await refreshState();
    } catch (err) {
      showToast(err.message, true);
    }
  }

  function renderForSelect(resetToCurrent = false) {
    const prev = resetToCurrent ? "" : els.itemFor.value;
    els.itemFor.textContent = "";

    const options = [];
    if (currentPerson) {
      options.push({ value: currentPerson, label: `${currentPerson} (ich)` });
    }
    for (const g of state.guests || []) {
      if (!samePerson(g, currentPerson)) {
        options.push({ value: g, label: g });
      }
    }
    options.push({ value: CUSTOM_FOR_VALUE, label: "+ Andere Person …" });

    for (const o of options) {
      const opt = document.createElement("option");
      opt.value = o.value;
      opt.textContent = o.label;
      els.itemFor.appendChild(opt);
    }

    if (prev && options.some((o) => o.value === prev)) {
      els.itemFor.value = prev;
    } else if (currentPerson) {
      els.itemFor.value = currentPerson;
    } else if (options.length > 0) {
      els.itemFor.value = options[0].value;
    }

    syncForCustomVisibility();
  }

  function syncForCustomVisibility() {
    const isBringing = els.itemBringCheck.checked;
    const showCustom = isBringing && els.itemFor.value === CUSTOM_FOR_VALUE;
    els.fieldForCustom.hidden = !showCustom;
  }

  function syncAddBringState() {
    const isBringing = els.itemBringCheck.checked;
    els.fieldFor.hidden = !isBringing;
    els.fieldNeeded.hidden = isBringing;
    syncForCustomVisibility();
    els.itemBringHint.textContent = isBringing
      ? "Abwählen, um es als offenen Bedarf anzulegen"
      : "Wird als offener Bedarf angelegt (noch niemand zugeordnet)";
    els.addSubmit.textContent = isBringing ? "Hinzufügen" : "Als Bedarf anlegen";
  }

  function isItemOpen(item) {
    return item.is_basic && claimedQty(item) < item.needed;
  }

  function renderListView() {
    els.viewList.textContent = "";

    const catRank = new Map(categoriesByUse().map((c, i) => [c, i]));
    const openItems = state.items
      .filter((it) => isItemOpen(it))
      .sort((a, b) => (catRank.get(a.category) ?? 999) - (catRank.get(b.category) ?? 999));
    const coveredItems = state.items.filter((it) => !isItemOpen(it));

    // "Mine" tab shows only items claimed by currentPerson.
    if (activeTab === "mine") {
      if (!currentPerson) {
        const empty = document.createElement("div");
        empty.className = "card empty-state";
        empty.textContent = "Wähle zuerst deinen Namen, um deine Sachen zu sehen.";
        els.viewList.appendChild(empty);
        return;
      }
      const mine = state.items.filter((it) =>
        (it.claims || []).some((c) => samePerson(c.person, currentPerson))
      );
      if (mine.length === 0) {
        const empty = document.createElement("div");
        empty.className = "card empty-state";
        empty.textContent = `${currentPerson} hat noch nichts eingetragen.`;
        els.viewList.appendChild(empty);
        return;
      }
      renderCoveredList(mine);
      return;
    }

    // 1) Clean "Fehlt noch" card at the top.
    if (openItems.length > 0) {
      const card = document.createElement("article");
      card.className = "card card-needs";

      const head = document.createElement("div");
      head.className = "card-head";
      const h2 = document.createElement("h2");
      h2.className = "card-title";
      h2.textContent = "Fehlt noch";
      head.appendChild(h2);

      const meta = document.createElement("span");
      meta.className = "card-meta";
      meta.textContent = `${openItems.length} offen`;
      head.appendChild(meta);
      card.appendChild(head);

      const ul = document.createElement("ul");
      ul.className = "item-list";
      for (const item of openItems) {
        ul.appendChild(renderOpenRow(item));
      }
      card.appendChild(ul);
      els.viewList.appendChild(card);
    } else if (state.items.some((i) => i.is_basic)) {
      const done = document.createElement("div");
      done.className = "all-covered-bar";
      done.textContent = "✓ Alle Basics sind abgedeckt";
      els.viewList.appendChild(done);
    }

    // 2) Single quiet, flat "Wird schon mitgebracht" card below.
    if (coveredItems.length > 0) {
      const div = document.createElement("div");
      div.className = "section-divider";
      const lbl = document.createElement("span");
      lbl.textContent = "Wird schon mitgebracht";
      div.appendChild(lbl);
      const cnt = document.createElement("span");
      cnt.textContent = `${coveredItems.length}`;
      div.appendChild(cnt);
      els.viewList.appendChild(div);

      renderCoveredList(coveredItems);
    } else if (openItems.length === 0) {
      const empty = document.createElement("div");
      empty.className = "card empty-state";
      empty.textContent = "Noch keine Einträge vorhanden – klicke oben auf „+ Eintragen“.";
      els.viewList.appendChild(empty);
    }
  }

  function renderCoveredList(list) {
    const groups = new Map();
    for (const cat of categoriesByUse()) {
      groups.set(cat, []);
    }
    for (const item of list) {
      if (!groups.has(item.category)) {
        groups.set(item.category, []);
      }
      groups.get(item.category).push(item);
    }

    const card = document.createElement("article");
    card.className = "card card-covered";

    for (const [cat, items] of groups.entries()) {
      if (items.length === 0) continue;

      const sub = document.createElement("div");
      sub.className = "cat-subhead";
      sub.append(catIconEl(cat), cat);
      card.appendChild(sub);

      const ul = document.createElement("ul");
      ul.className = "item-list";
      for (const item of items) {
        ul.appendChild(renderCoveredRow(item));
      }
      card.appendChild(ul);
    }

    els.viewList.appendChild(card);
  }

  function renderOpenRow(item) {
    const li = document.createElement("li");
    li.className = "item-row";

    const mainBtn = document.createElement("button");
    mainBtn.type = "button";
    mainBtn.className = "item-main-btn";
    mainBtn.title = "Details öffnen";
    mainBtn.addEventListener("click", () => openDetailModal(item.id));

    const top = document.createElement("div");
    top.className = "item-topline";

    const nameEl = document.createElement("span");
    nameEl.className = "item-name";
    nameEl.textContent = item.name;
    top.appendChild(nameEl);

    const totalClaimed = claimedQty(item);
    if (item.needed > 1) {
      const qty = document.createElement("span");
      qty.className = "qty-pill";
      qty.textContent = `${totalClaimed}/${item.needed}`;
      top.appendChild(qty);
    }

    mainBtn.appendChild(top);

    const sub = document.createElement("div");
    sub.className = "item-subline";
    const parts = [item.category];
    if (item.note) {
      const firstLine = item.note.split("\n")[0].trim();
      parts.push(firstLine.length > 90 ? firstLine.slice(0, 87) + " …" : firstLine);
    }
    if (item.claims && item.claims.length > 0) {
      const who = item.claims.map((c) => {
        const base = c.qty > 1 ? `${c.person} (${c.qty}×)` : c.person;
        return c.note ? `${base}: ${c.note}` : base;
      }).join(", ");
      parts.push(`schon dabei: ${who}`);
    }
    sub.textContent = parts.join(" · ");
    mainBtn.appendChild(sub);

    li.appendChild(mainBtn);

    const actions = document.createElement("div");
    actions.className = "item-actions";

    const iHaveClaimed = (item.claims || []).some((c) => samePerson(c.person, currentPerson));
    const claimBtn = document.createElement("button");
    claimBtn.type = "button";
    claimBtn.className = "btn btn-claim";
    claimBtn.textContent = iHaveClaimed ? "+1" : "Ich bring's mit";
    claimBtn.addEventListener("click", async () => {
      if (!requirePerson()) return;
      await claimItemFor(item, currentPerson);
    });
    actions.appendChild(claimBtn);

    const chev = document.createElement("button");
    chev.type = "button";
    chev.className = "icon-btn";
    chev.textContent = "›";
    chev.title = "Details öffnen";
    chev.setAttribute("aria-label", `Details zu ${item.name} öffnen`);
    chev.addEventListener("click", () => openDetailModal(item.id));
    actions.appendChild(chev);

    li.appendChild(actions);
    return li;
  }

  function renderCoveredRow(item) {
    const li = document.createElement("li");
    li.className = "item-row is-covered";

    const mainBtn = document.createElement("button");
    mainBtn.type = "button";
    mainBtn.className = "item-main-btn";
    mainBtn.title = "Details öffnen";
    mainBtn.addEventListener("click", () => openDetailModal(item.id));

    const top = document.createElement("div");
    top.className = "item-topline";

    const chk = document.createElement("span");
    chk.className = "item-check";
    chk.setAttribute("aria-hidden", "true");
    chk.textContent = "✓";
    top.appendChild(chk);

    const nameEl = document.createElement("span");
    nameEl.className = "item-name";
    const totalClaimed = claimedQty(item);
    nameEl.textContent = totalClaimed > 1 ? `${item.name} (${totalClaimed}×)` : item.name;
    top.appendChild(nameEl);

    if (item.note) {
      const firstLine = item.note.split("\n")[0].trim();
      const noteEl = document.createElement("span");
      noteEl.className = "item-note";
      noteEl.textContent = `· ${firstLine.length > 55 ? firstLine.slice(0, 52) + " …" : firstLine}`;
      top.appendChild(noteEl);
    }

    mainBtn.appendChild(top);

    const claimNotes = (item.claims || []).filter((c) => c.note);
    if (claimNotes.length > 0) {
      const sub = document.createElement("div");
      sub.className = "item-subline";
      sub.textContent = claimNotes.map((c) => `${c.person}: ${c.note}`).join(" · ");
      mainBtn.appendChild(sub);
    }

    li.appendChild(mainBtn);

    const actions = document.createElement("div");
    actions.className = "item-actions";

    if (item.claims && item.claims.length > 0) {
      const people = document.createElement("span");
      people.className = "covered-people";
      item.claims.forEach((c, idx) => {
        if (idx > 0) people.appendChild(document.createTextNode(", "));
        const sp = document.createElement("span");
        if (samePerson(c.person, currentPerson)) sp.className = "is-me";
        sp.textContent = c.qty > 1 ? `${c.person} ×${c.qty}` : c.person;
        people.appendChild(sp);
      });
      actions.appendChild(people);
    }

    const chev = document.createElement("button");
    chev.type = "button";
    chev.className = "icon-btn";
    chev.textContent = "›";
    chev.title = "Details öffnen";
    chev.setAttribute("aria-label", `Details zu ${item.name} öffnen`);
    chev.addEventListener("click", () => openDetailModal(item.id));
    actions.appendChild(chev);

    li.appendChild(actions);
    return li;
  }

  function renderGuestsView() {
    els.viewGuests.textContent = "";
    const people = allPeopleOrdered();

    if (people.length === 0) {
      const empty = document.createElement("div");
      empty.className = "card empty-state";
      empty.textContent = "Noch keine Gäste hinterlegt. Du kannst sie unter Einstellungen (/admin) festlegen.";
      els.viewGuests.appendChild(empty);
      return;
    }

    const card = document.createElement("article");
    card.className = "card";

    const head = document.createElement("div");
    head.className = "card-head";
    const h2 = document.createElement("h2");
    h2.className = "card-title";
    h2.textContent = "Wer bringt was mit?";
    head.appendChild(h2);

    const activeSet = peopleWithClaims();
    const contributed = people.filter((p) => activeSet.has(p.toLowerCase())).length;
    const headRight = document.createElement("div");
    headRight.className = "card-head-right";

    const meta = document.createElement("span");
    meta.className = "card-meta";
    meta.textContent = `${contributed} von ${people.length} eingetragen`;
    headRight.appendChild(meta);

    const manageLink = document.createElement("a");
    manageLink.className = "card-head-link";
    manageLink.href = `/p/${encodeURIComponent(SLUG)}/admin#guests`;
    manageLink.textContent = "Verwalten";
    headRight.appendChild(manageLink);

    head.appendChild(headRight);
    card.appendChild(head);

    const list = document.createElement("div");
    for (const person of people) {
      const myEntries = [];
      for (const item of state.items) {
        for (const c of item.claims || []) {
          if (samePerson(c.person, person)) {
            myEntries.push({ item, claim: c });
          }
        }
      }

      const row = document.createElement("div");
      row.className = "guest-row" + (myEntries.length > 0 ? " has-items" : "");

      const main = document.createElement("div");
      main.className = "guest-row-main";

      const rh = document.createElement("div");
      rh.className = "guest-row-head";

      const dot = document.createElement("span");
      dot.className = "chip-dot";
      dot.setAttribute("aria-hidden", "true");
      rh.appendChild(dot);

      const nameEl = document.createElement("span");
      nameEl.className = "item-name";
      nameEl.textContent = samePerson(person, currentPerson) ? `${person} (ich)` : person;
      rh.appendChild(nameEl);

      main.appendChild(rh);

      if (myEntries.length > 0) {
        const chips = document.createElement("div");
        chips.className = "claims-row";
        for (const entry of myEntries) {
          const chip = document.createElement("button");
          chip.type = "button";
          chip.className = "claim-chip claim-chip-btn";
          chip.textContent = entry.claim.qty > 1
            ? `${entry.item.name} (${entry.claim.qty}×)`
            : entry.item.name;
          chip.addEventListener("click", () => openDetailModal(entry.item.id));
          chips.appendChild(chip);
        }
        main.appendChild(chips);
      } else {
        const none = document.createElement("span");
        none.className = "item-note";
        none.textContent = "Noch nichts eingetragen";
        main.appendChild(none);
      }

      row.appendChild(main);

      const addForBtn = document.createElement("button");
      addForBtn.type = "button";
      addForBtn.className = "btn btn-secondary btn-sm";
      addForBtn.textContent = `+ Für ${person}`;
      addForBtn.addEventListener("click", () => openAddModal(person));
      row.appendChild(addForBtn);

      list.appendChild(row);
    }

    card.appendChild(list);
    els.viewGuests.appendChild(card);
  }

  function renderViews() {
    els.viewList.hidden = activeTab === "guests";
    els.viewGuests.hidden = activeTab !== "guests";
    renderListView();
    renderGuestsView();
  }

  function renderAll() {
    renderHeader();
    renderStats();
    renderWho();
    renderForSelect(false);
    renderViews();
    if (!els.personModal.hidden) renderPersonModal();
    if (!els.detailModal.hidden) renderDetailModal();
  }

  // --- Controls ---
  function initControls() {
    els.brandLink.href = `/p/${encodeURIComponent(SLUG)}`;
    els.partyAdminLink.href = `/p/${encodeURIComponent(SLUG)}/admin`;
    els.footerAdminLink.href = `/p/${encodeURIComponent(SLUG)}/admin`;
    els.shareBtn.addEventListener("click", async () => {
      const ok = await window.mbCopyText(window.location.href);
      showToast(ok ? "Party-Link kopiert" : "Link konnte nicht kopiert werden", !ok);
    });

    els.openAddBtn.addEventListener("click", () => openAddModal(""));
    els.addModalClose.addEventListener("click", closeAddModal);
    els.addCancel.addEventListener("click", closeAddModal);
    els.addModal.addEventListener("click", (e) => {
      if (e.target === els.addModal) closeAddModal();
    });

    els.switchPersonHeader.addEventListener("click", () => openPersonModal(Boolean(currentPerson)));
    els.personModalClose.addEventListener("click", closePersonModal);
    els.personModal.addEventListener("click", (e) => {
      if (e.target === els.personModal && currentPerson) closePersonModal();
    });

    els.modalCustomForm.addEventListener("submit", (e) => {
      e.preventDefault();
      const val = els.modalCustomInput.value.trim();
      if (!val) {
        els.modalCustomInput.focus();
        return;
      }
      setPerson(val);
    });

    els.detailModalClose.addEventListener("click", closeDetailModal);
    els.detailModal.addEventListener("click", (e) => {
      if (e.target === els.detailModal) closeDetailModal();
    });

    els.detailNoteForm.addEventListener("submit", async (e) => {
      e.preventDefault();
      const item = state.items.find((i) => i.id === detailItemID);
      if (!item) return;
      try {
        await api(`${API_BASE}/items/${item.id}`, {
          method: "PATCH",
          body: JSON.stringify({ note: els.detailNoteInput.value.trim() }),
        });
        showToast("Kommentar gespeichert");
        await refreshState();
      } catch (err) {
        showToast(err.message, true);
      }
    });

    els.detailClaimSelf.addEventListener("click", async () => {
      if (!requirePerson()) return;
      const item = state.items.find((i) => i.id === detailItemID);
      if (!item) return;
      const note = els.detailClaimNote.value.trim();
      els.detailClaimNote.value = "";
      await claimItemFor(item, currentPerson, note);
    });

    els.detailProxyForm.addEventListener("submit", async (e) => {
      e.preventDefault();
      const val = els.detailProxyInput.value.trim();
      if (!val) {
        els.detailProxyInput.focus();
        return;
      }
      const item = state.items.find((i) => i.id === detailItemID);
      if (!item) return;
      const note = els.detailClaimNote.value.trim();
      els.detailProxyInput.value = "";
      els.detailClaimNote.value = "";
      await claimItemFor(item, val, note);
    });

    els.detailNeededMinus.addEventListener("click", async () => {
      const item = state.items.find((i) => i.id === detailItemID);
      if (!item || item.needed <= 1) return;
      try {
        await api(`${API_BASE}/items/${item.id}`, {
          method: "PATCH",
          body: JSON.stringify({ needed: item.needed - 1 }),
        });
        await refreshState();
      } catch (err) {
        showToast(err.message, true);
      }
    });

    els.detailNeededPlus.addEventListener("click", async () => {
      const item = state.items.find((i) => i.id === detailItemID);
      if (!item) return;
      try {
        await api(`${API_BASE}/items/${item.id}`, {
          method: "PATCH",
          body: JSON.stringify({ needed: Math.min(99, item.needed + 1) }),
        });
        await refreshState();
      } catch (err) {
        showToast(err.message, true);
      }
    });

    els.detailDeleteBtn.addEventListener("click", async () => {
      const item = state.items.find((i) => i.id === detailItemID);
      if (!item) return;
      const ok = await window.mbConfirm({
        title: "Eintrag löschen?",
        message: `„${item.name}“ wirklich komplett aus der Liste entfernen?`,
        confirmLabel: "Löschen",
      });
      if (!ok) return;
      try {
        await api(`${API_BASE}/items/${item.id}`, { method: "DELETE" });
        closeDetailModal();
        showToast(`„${item.name}“ gelöscht`);
        await refreshState();
      } catch (err) {
        showToast(err.message, true);
      }
    });

    document.addEventListener("keydown", (e) => {
      if (e.key === "Escape") {
        if (!els.addModal.hidden) closeAddModal();
        else if (!els.detailModal.hidden) closeDetailModal();
        else if (!els.personModal.hidden && currentPerson) closePersonModal();
      }
    });

    els.itemFor.addEventListener("change", () => {
      syncForCustomVisibility();
      if (els.itemFor.value === CUSTOM_FOR_VALUE) {
        els.itemForCustom.focus();
      }
    });

    els.itemBringCheck.addEventListener("change", syncAddBringState);

    els.addForm.addEventListener("submit", async (e) => {
      e.preventDefault();
      const name = els.itemName.value.trim();
      if (!name) return;

      const isBasic = !els.itemBringCheck.checked;
      let person = "";
      if (!isBasic) {
        if (els.itemFor.value === CUSTOM_FOR_VALUE) {
          person = els.itemForCustom.value.trim();
          if (!person) {
            showToast("Bitte gib einen Namen ein", true);
            els.itemForCustom.focus();
            return;
          }
        } else {
          person = els.itemFor.value.trim() || currentPerson;
        }
        if (!person) {
          closeAddModal();
          openPersonModal(false);
          return;
        }
      }

      const payload = {
        category: els.itemCategory.value,
        name,
        note: "",
        needed: isBasic ? Math.max(1, parseInt(els.itemNeeded.value, 10) || 1) : 1,
        is_basic: isBasic,
        person: isBasic ? "" : person,
        qty: 1,
      };

      try {
        await api(`${API_BASE}/items`, {
          method: "POST",
          body: JSON.stringify(payload),
        });
        els.itemName.value = "";
        els.itemNeeded.value = "1";
        els.itemForCustom.value = "";
        closeAddModal();
        showToast(isBasic ? `Bedarf „${name}“ angelegt` : `„${name}“ für ${person} eingetragen`);
        await refreshState();
      } catch (err) {
        showToast(err.message, true);
      }
    });

    document.querySelectorAll(".tab-btn").forEach((btn) => {
      btn.addEventListener("click", () => {
        activeTab = btn.dataset.tab || "list";
        document.querySelectorAll(".tab-btn").forEach((b) => {
          const active = b === btn;
          b.classList.toggle("is-active", active);
          b.setAttribute("aria-selected", String(active));
        });
        renderViews();
      });
    });
  }

  initTheme();
  initControls();
  refreshState();
  connectSSE();
})();
