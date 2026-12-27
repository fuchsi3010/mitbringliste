#!/usr/bin/env bash
set -euo pipefail

# Idempotent installer/updater for a Debian/Ubuntu Proxmox LXC container.
# Run as root from a directory containing the built `mitbringliste` binary and `deploy/` files.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BIN_SRC="${1:-${SCRIPT_DIR}/../dist/mitbringliste}"

if [[ "$(id -u)" -ne 0 ]]; then
  echo "Run as root (e.g. sudo $0)" >&2
  exit 1
fi

if [[ ! -f "${BIN_SRC}" ]]; then
  echo "Binary not found at ${BIN_SRC}" >&2
  echo "Usage: $0 /path/to/mitbringliste" >&2
  exit 1
fi

if ! id -u mitbringliste >/dev/null 2>&1; then
  useradd --system --no-create-home --shell /usr/sbin/nologin mitbringliste
fi

install -m 0755 "${BIN_SRC}" /usr/local/bin/mitbringliste
install -d -m 0750 -o root -g mitbringliste /etc/mitbringliste

if [[ ! -f /etc/mitbringliste/mitbringliste.env ]]; then
  install -m 0640 -o root -g mitbringliste "${SCRIPT_DIR}/mitbringliste.env.example" /etc/mitbringliste/mitbringliste.env
  echo "Created /etc/mitbringliste/mitbringliste.env -- edit it with your guests and items."
else
  echo "Keeping existing /etc/mitbringliste/mitbringliste.env"
fi

install -m 0644 "${SCRIPT_DIR}/mitbringliste.service" /etc/systemd/system/mitbringliste.service
systemctl daemon-reload
systemctl enable mitbringliste
systemctl restart mitbringliste
systemctl --no-pager --lines=5 status mitbringliste
