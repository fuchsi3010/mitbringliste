(() => {
  const LS_THEME = "mitbringliste.theme";

  let parties = [];
  let backups = [];
  let opsMeta = {
    backupInterval: "",
    backupRetention: 0,
    sseClients: 0,
    uptimeSeconds: 0,
  };
  let toastTimer = null;

  const $ = (id) => document.getElementById(id);

  const els = {
    themeToggle: $("theme-toggle"),
    logoutForm: $("logout-form"),
    noPwNotice: $("no-pw-notice"),
    partiesCount: $("parties-count"),
    partiesList: $("parties-list"),
    backupsCount: $("backups-count"),
    opsBadges: $("ops-badges"),
    backupNowBtn: $("backup-now-btn"),
    backupsList: $("backups-list"),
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
    }, 3500);
  }

  function formatBytes(bytes) {
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
    return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
  }

  function formatUptime(sec) {
    if (sec < 60) return `${sec}s`;
    if (sec < 3600) return `${Math.floor(sec / 60)}m`;
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    return `${h}h ${m}m`;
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

  async function loadOverview() {
    try {
      const data = await api("/api/admin/overview");
      if (!data) return;
      parties = data.parties || [];
      backups = data.backups || [];
      opsMeta = {
        backupInterval: data.backup_interval || "–",
        backupRetention: data.backup_retention || 0,
        sseClients: data.sse_clients || 0,
        uptimeSeconds: data.uptime_seconds || 0,
      };
      els.logoutForm.hidden = !data.has_admin_password;
      els.noPwNotice.hidden = Boolean(data.has_admin_password);
      renderParties();
      renderBackups();
    } catch (err) {
      showToast(err.message, true);
    }
  }

  function renderParties() {
    els.partiesCount.textContent = `${parties.length} ${parties.length === 1 ? "Party" : "Partys"}`;
    els.partiesList.textContent = "";

    if (parties.length === 0) {
      const li = document.createElement("li");
      li.className = "card-meta";
      li.textContent = "Noch keine Partys angelegt.";
      els.partiesList.appendChild(li);
      return;
    }

    for (const p of parties) {
      const li = document.createElement("li");
      li.className = "order-row";

      const info = document.createElement("div");
      const title = document.createElement("strong");
      title.textContent = p.title;
      info.appendChild(title);

      const meta = document.createElement("span");
      meta.className = "card-meta";
      meta.textContent = ` · /p/${p.slug}` +
        (p.unlisted ? " · Per Link" : "") +
        ` · ${p.claims_count} Einträge`;
      info.appendChild(meta);
      li.appendChild(info);

      const actions = document.createElement("div");
      actions.className = "order-actions";

      const open = document.createElement("a");
      open.className = "btn btn-ghost btn-sm";
      open.href = `/p/${encodeURIComponent(p.slug)}`;
      open.textContent = "Öffnen";
      actions.appendChild(open);

      const cfg = document.createElement("a");
      cfg.className = "btn btn-secondary btn-sm";
      cfg.href = `/p/${encodeURIComponent(p.slug)}/admin`;
      cfg.textContent = "Verwalten";
      actions.appendChild(cfg);

      li.appendChild(actions);
      els.partiesList.appendChild(li);
    }
  }

  function renderBackups() {
    els.backupsCount.textContent = `${backups.length} ${backups.length === 1 ? "Backup" : "Backups"}`;

    els.opsBadges.textContent = "";
    const pills = [
      `Uptime: ${formatUptime(opsMeta.uptimeSeconds)}`,
      `Live-Clients: ${opsMeta.sseClients}`,
      `Auto-Backup: ${opsMeta.backupInterval} (max. ${opsMeta.backupRetention})`,
    ];
    for (const label of pills) {
      const span = document.createElement("span");
      span.className = "ops-pill";
      span.textContent = label;
      els.opsBadges.appendChild(span);
    }

    els.backupsList.textContent = "";
    if (backups.length === 0) {
      const li = document.createElement("li");
      li.className = "card-meta";
      li.textContent = "Noch keine Backups vorhanden.";
      els.backupsList.appendChild(li);
      return;
    }

    for (const b of backups) {
      const li = document.createElement("li");
      li.className = "order-row";

      const info = document.createElement("div");
      const name = document.createElement("strong");
      name.textContent = b.name;
      info.appendChild(name);

      const meta = document.createElement("span");
      meta.className = "card-meta";
      const when = new Date(b.created_at).toLocaleString("de-DE", {
        dateStyle: "short",
        timeStyle: "medium",
      });
      meta.textContent = ` · ${formatBytes(b.size_bytes)} · ${when}`;
      info.appendChild(meta);
      li.appendChild(info);

      const actions = document.createElement("div");
      actions.className = "order-actions";

      const dl = document.createElement("a");
      dl.className = "btn btn-ghost btn-sm";
      dl.href = `/api/admin/backups/${encodeURIComponent(b.name)}`;
      dl.textContent = "Download";
      actions.appendChild(dl);

      const restore = document.createElement("button");
      restore.type = "button";
      restore.className = "btn btn-secondary btn-sm";
      restore.textContent = "Wiederherstellen";
      restore.addEventListener("click", async () => {
        const ok = await window.mbConfirm({
          eyebrow: "Backup",
          title: "Backup wiederherstellen?",
          message: `Datenbank aus „${b.name}“ wiederherstellen? Vorher wird automatisch ein Sicherheits-Backup angelegt.`,
          confirmLabel: "Wiederherstellen",
          danger: false,
        });
        if (!ok) return;
        try {
          const res = await api(`/api/admin/backups/${encodeURIComponent(b.name)}/restore`, {
            method: "POST",
          });
          showToast(`Wiederhergestellt (Sicherheits-Backup: ${res.safety_backup})`);
          await loadOverview();
        } catch (err) {
          showToast(err.message, true);
        }
      });
      actions.appendChild(restore);

      li.appendChild(actions);
      els.backupsList.appendChild(li);
    }
  }

  function initControls() {
    els.backupNowBtn.addEventListener("click", async () => {
      els.backupNowBtn.disabled = true;
      try {
        const info = await api("/api/admin/backups", { method: "POST" });
        showToast(`Backup erstellt: ${info.name}`);
        await loadOverview();
      } catch (err) {
        showToast(err.message, true);
      } finally {
        els.backupNowBtn.disabled = false;
      }
    });
  }

  initTheme();
  initControls();
  loadOverview();
})();
