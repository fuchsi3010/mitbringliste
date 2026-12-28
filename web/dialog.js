// Shared in-app confirmation modal & clipboard helper (replaces native browser dialogs).
window.mbConfirm = function mbConfirm({
  eyebrow = "Bestätigen",
  title = "Bist du sicher?",
  message = "",
  confirmLabel = "Bestätigen",
  cancelLabel = "Abbrechen",
  danger = true,
} = {}) {
  return new Promise((resolve) => {
    const backdrop = document.createElement("div");
    backdrop.className = "modal-backdrop is-top";
    backdrop.setAttribute("role", "alertdialog");
    backdrop.setAttribute("aria-modal", "true");

    const card = document.createElement("div");
    card.className = "modal-card is-narrow";

    const head = document.createElement("div");
    head.className = "modal-head";

    const titles = document.createElement("div");
    const eye = document.createElement("span");
    eye.className = "eyebrow";
    eye.textContent = eyebrow;
    titles.appendChild(eye);

    const h2 = document.createElement("h2");
    h2.className = "modal-title";
    h2.textContent = title;
    titles.appendChild(h2);
    head.appendChild(titles);

    const closeBtn = document.createElement("button");
    closeBtn.type = "button";
    closeBtn.className = "icon-btn";
    closeBtn.setAttribute("aria-label", "Schließen");
    closeBtn.textContent = "×";
    head.appendChild(closeBtn);
    card.appendChild(head);

    if (message) {
      const p = document.createElement("p");
      p.className = "modal-desc";
      p.textContent = message;
      card.appendChild(p);
    }

    const actions = document.createElement("div");
    actions.className = "form-actions";

    const cancelBtn = document.createElement("button");
    cancelBtn.type = "button";
    cancelBtn.className = "btn btn-ghost";
    cancelBtn.textContent = cancelLabel;

    const okBtn = document.createElement("button");
    okBtn.type = "button";
    okBtn.className = danger ? "btn btn-danger-solid" : "btn btn-primary";
    okBtn.textContent = confirmLabel;

    actions.appendChild(cancelBtn);
    actions.appendChild(okBtn);
    card.appendChild(actions);
    backdrop.appendChild(card);

    function finish(result) {
      document.removeEventListener("keydown", onKey, true);
      backdrop.remove();
      resolve(result);
    }

    function onKey(e) {
      if (e.key === "Escape") {
        e.stopPropagation();
        finish(false);
      }
    }

    closeBtn.addEventListener("click", () => finish(false));
    cancelBtn.addEventListener("click", () => finish(false));
    okBtn.addEventListener("click", () => finish(true));
    backdrop.addEventListener("click", (e) => {
      if (e.target === backdrop) finish(false);
    });
    document.addEventListener("keydown", onKey, true);

    document.body.appendChild(backdrop);
    cancelBtn.focus();
  });
};

window.mbCopyText = async function mbCopyText(text) {
  if (navigator.clipboard && navigator.clipboard.writeText) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch (_) {}
  }
  const ta = document.createElement("textarea");
  ta.value = text;
  ta.className = "sr-copy-area";
  document.body.appendChild(ta);
  ta.select();
  let ok = false;
  try {
    ok = document.execCommand("copy");
  } catch (_) {}
  ta.remove();
  return ok;
};
