# <img src="web/assets/app-icon.svg" alt="" width="28" height="28" align="absmiddle"> Mitbringliste

Minimal self-hosted potluck and party checklist built with Go, embedded static assets, and pure-Go SQLite (`modernc.org/sqlite`).

> **AI-assisted development notice:** This project was built collaboratively with **Gemini Neon** (Google Antigravity).

## Screenshots

### Desktop (Light & Dark)

| Light | Dark |
| --- | --- |
| ![Desktop Light](docs/screenshots/desktop-light.png) | ![Desktop Dark](docs/screenshots/desktop-dark.png) |

### Mobile

<img src="docs/screenshots/mobile-light.png" alt="Mobile View" width="320">

## Features

- Private multi-party architecture: no public party directory (`/` shows a minimal invite-link prompt); each party lives at its own link `/p/<slug>` (e.g. `/p/silvester-2026`)
- Guided 3-step party creation wizard (`/new`) with party-type presets (Raclette, BBQ, Brunch, Buffet) and 1-click adaptation from previous parties
- Single static Go binary (~10 MB) with hardened systemd unit for Proxmox LXC and tiny Alpine Docker image
- First-visit guest picker saved in a per-party cookie (`mb_person_<slug>`) with instant switcher
- Single-field add dialog with default-checked **"Bringe ich mit"** checkbox (uncheck to create an open basic/need)
- Compact list separating **"Fehlt noch"** (prominent) from **"Wird schon mitgebracht"** (quiet), with delete/edit only inside the item detail view and in-app confirmation modals
- Prominent optional **party notice / allergy banner** (e.g. allergies, what is already on-site)
- Multiline editable **item comments** and optional per-person **claim details** (e.g. splitting vegetables or listing specific board games)
- Global admin at `/admin` (all parties, backups, restore) and per-party settings at `/p/<slug>/admin`
- Live updates across all open devices via Server-Sent Events (SSE)
- Light (Stone) and Dark (Charcoal) themes with zero-flash persistence

## Security

- **Stateless HMAC-SHA256 session cookies** (`HttpOnly`, `SameSite=Lax`, `Secure` on HTTPS); raw passwords are never stored in cookies, and changing a password immediately invalidates existing sessions
- **Rate limiting** per client IP: strict limiter on auth endpoints (5 attempts/min, HTTP 429 with `Retry-After`), write limiter on mutating API calls, and per-IP SSE connection cap
- **CSRF protection** on all state-changing requests via Fetch Metadata (`Sec-Fetch-Site`) and `Origin`/`Host` validation
- **Strict security headers**: `Content-Security-Policy` (no `unsafe-inline`), `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, `Cross-Origin-Opener-Policy`, `Cross-Origin-Resource-Policy`, `Permissions-Policy`, and `Strict-Transport-Security` over HTTPS
- **Trusted proxy handling** (`TRUSTED_PROXIES` CIDR allowlist) so `X-Forwarded-For` / `X-Forwarded-Proto` cannot be spoofed
- **Hardened systemd service** (`ProtectSystem=strict`, `PrivateDevices=true`, `MemoryDenyWriteExecute=true`, empty `CapabilityBoundingSet`, `UMask=0027`, graceful shutdown)

## Observability

- **Structured logging** via Go `log/slog` (`LOG_FORMAT=json|text`, `LOG_LEVEL=debug|info|warn|error`) with `X-Request-Id` correlation and audit events (`auth_failed`, `rate_limited`, `csrf_blocked`, `backup_created`, `backup_restored`); query strings are never logged
- **Health & readiness probes**: `GET /healthz` (liveness) and `GET /readyz` (live SQLite `SELECT 1` check + uptime + SSE client count)
- **Prometheus metrics** at `GET /metrics` (HTTP request counts & durations, SSE clients, item/claim/open-basic gauges, auth failures, rate limits, backup timestamps/sizes, Go runtime). Accessible from loopback (`127.0.0.1`/`::1`), via authenticated admin session, or with `Authorization: Bearer <METRICS_TOKEN>`

## Backups & Restore

- Automated WAL-safe hot backups using SQLite `VACUUM INTO` (atomic temp-file + rename, `0600` permissions)
- Every backup is verified immediately via `PRAGMA integrity_check` before being kept
- Configurable interval (`BACKUP_INTERVAL`, default `6h`) and retention (`BACKUP_RETENTION`, default `14` files)
- Manual backup trigger, `.db` download, and **transactional zero-downtime restore** (via `ATTACH DATABASE`) directly from `/admin` — restore automatically takes a `pre-restore` safety backup first

## Quick Start (Proxmox LXC / systemd)

Build a static Linux amd64 binary (works without Go installed locally via Docker, or directly with `CGO_ENABLED=0 go build`):

```bash
docker run --rm -u "$(id -u):$(id -g)" -e HOME=/tmp -e GOCACHE=/tmp/go-build -e GOMODCACHE=/tmp/go-mod \
  -v "$PWD":/src -w /src golang:1.24-alpine \
  sh -c 'CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/mitbringliste .'
```

Copy `dist/mitbringliste` and `deploy/` into your Debian/Ubuntu LXC and run as root:

```bash
./deploy/install.sh ./dist/mitbringliste
```

Edit `/etc/mitbringliste/mitbringliste.env` (set `ADMIN_PASSWORD`, `SESSION_SECRET`, guests, seed items, and optionally `ACCESS_CODE` / `TRUSTED_PROXIES`), then restart:

```bash
systemctl restart mitbringliste
```

Data and backups live in `/var/lib/mitbringliste/`. Put your reverse proxy (Caddy/Nginx/Traefik) in front of `127.0.0.1:8080` (for Nginx, disable SSE buffering with `proxy_buffering off;`).

## Quick Start (Docker / Local Preview)

```bash
docker compose up -d --build
```

## Environment Variables

| Variable | Default | Description |
| --- | --- | --- |
| `PORT` | `8080` | HTTP listen port |
| `DB_PATH` | `/data/mitbringliste.db` | SQLite database file path |
| `EVENT_SLUG` | *(from title)* | Optional URL slug for the initial party (e.g. `silvester-2026` → `/p/silvester-2026`) |
| `EVENT_TITLE` | `Silvester 2026` | Initial party title (editable in `/p/<slug>/admin`) |
| `EVENT_SUBTITLE` | `Fondue, Raclette & Mitbringliste` | Initial subtitle (editable in `/admin`) |
| `GUESTS` | *(empty)* | Initial comma-separated guest list (editable in `/admin`) |
| `CATEGORIES` | `Geräte & Basics,...` | Initial ordered categories (editable in `/admin`) |
| `SEED_ITEMS` | *(empty)* | Initial basics seeded once on an empty DB (`Category\|Name\|Needed\|Note;...`) |
| `ACCESS_CODE` | *(empty)* | Optional shared access code for guests |
| `ADMIN_PASSWORD` | *(empty)* | Password protecting `/admin` and `/api/admin/*` |
| `SESSION_SECRET` | *(random per boot)* | Secret key for signing session cookies (`openssl rand -hex 32`) |
| `TRUSTED_PROXIES` | `127.0.0.1/32,::1/128` | CIDRs/IPs trusted for `X-Forwarded-For` / `X-Forwarded-Proto` |
| `RATE_LIMIT_ENABLED` | `true` | Built-in per-IP rate limiting (`false` when handled by an edge proxy like Pangolin) |
| `LOG_FORMAT` | `json` | Structured log output format (`json` or `text`) |
| `LOG_LEVEL` | `info` | Log level (`debug`, `info`, `warn`, `error`) |
| `METRICS_TOKEN` | *(empty)* | Optional Bearer token for remote Prometheus scrapes of `/metrics` |
| `BACKUP_DIR` | `<dir(DB_PATH)>/backups` | Directory for SQLite hot backups |
| `BACKUP_INTERVAL` | `6h` | Automatic backup schedule (`0` to disable) |
| `BACKUP_RETENTION` | `14` | Maximum number of backup files kept |

## Contributors

- **Daniel Fuchs** ([@fuchsi3010](https://github.com/fuchsi3010)) — concept, design direction, and review
- **Gemini Neon** (Google Antigravity) — AI co-author & implementation

## License

[MIT](LICENSE)
