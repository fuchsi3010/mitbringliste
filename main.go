package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed web/*
var webFS embed.FS

type Config struct {
	Port            string
	DBPath          string
	EventSlug       string
	EventTitle      string
	EventSubtitle   string
	Guests          []string
	Categories      []string
	SeedItems       string
	AccessCode      string
	AdminPassword   string
	SessionSecret    string
	TrustedProxies   string
	RateLimitEnabled bool
	LogFormat        string
	LogLevel        string
	MetricsToken    string
	BackupDir       string
	BackupInterval  time.Duration
	BackupRetention int
}

func loadConfig() Config {
	env := func(key, fallback string) string {
		if v, ok := os.LookupEnv(key); ok {
			return strings.TrimSpace(v)
		}
		return fallback
	}

	splitCSV := func(s string) []string {
		out := make([]string, 0)
		for _, part := range strings.Split(s, ",") {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
		return out
	}

	categories := splitCSV(env("CATEGORIES", "Geräte & Basics,Raclette,Fondue,Beilagen & Saucen,Getränke,Nachtisch"))
	if len(categories) == 0 {
		categories = []string{"Basics", "Essen", "Getränke", "Sonstiges"}
	}

	dbPath := env("DB_PATH", "/data/mitbringliste.db")
	backupDir := env("BACKUP_DIR", filepath.Join(filepath.Dir(dbPath), "backups"))

	backupInterval := 6 * time.Hour
	if raw := env("BACKUP_INTERVAL", "6h"); raw != "" {
		if raw == "0" {
			backupInterval = 0
		} else if d, err := time.ParseDuration(raw); err == nil && d >= 0 {
			backupInterval = d
		}
	}

	backupRetention := 14
	if raw := env("BACKUP_RETENTION", "14"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			backupRetention = n
		}
	}

	rateLimitEnabled := true
	if raw := strings.ToLower(env("RATE_LIMIT_ENABLED", "true")); raw == "false" || raw == "0" || raw == "no" || raw == "off" {
		rateLimitEnabled = false
	}

	return Config{
		Port:             env("PORT", "8080"),
		DBPath:           dbPath,
		EventSlug:        env("EVENT_SLUG", ""),
		EventTitle:       env("EVENT_TITLE", "Silvester 2026"),
		EventSubtitle:    env("EVENT_SUBTITLE", "Fondue, Raclette & Mitbringliste"),
		Guests:           splitCSV(env("GUESTS", "")),
		Categories:       categories,
		SeedItems:        env("SEED_ITEMS", ""),
		AccessCode:       env("ACCESS_CODE", ""),
		AdminPassword:    env("ADMIN_PASSWORD", ""),
		SessionSecret:    env("SESSION_SECRET", ""),
		TrustedProxies:   env("TRUSTED_PROXIES", "127.0.0.1/32,::1/128"),
		RateLimitEnabled: rateLimitEnabled,
		LogFormat:        env("LOG_FORMAT", "json"),
		LogLevel:        env("LOG_LEVEL", "info"),
		MetricsToken:    env("METRICS_TOKEN", ""),
		BackupDir:       backupDir,
		BackupInterval:  backupInterval,
		BackupRetention: backupRetention,
	}
}

type Server struct {
	cfg          Config
	store        *Store
	hub          *Hub
	web          fs.FS
	logger       *slog.Logger
	metrics      *Metrics
	sessions     *SessionManager
	proxies      *TrustedProxies
	authLimiter  *RateLimiter
	writeLimiter *RateLimiter
	backups      *BackupManager
	startedAt    time.Time
	shutdownCtx  context.Context
}

type PartyStateResponse struct {
	Slug       string   `json:"slug"`
	Title      string   `json:"title"`
	Subtitle   string   `json:"subtitle"`
	Notice     string   `json:"notice"`
	Guests     []string `json:"guests"`
	Categories []string `json:"categories"`
	Unlisted   bool     `json:"unlisted"`
	Items      []Item   `json:"items"`
}

type AdminOverviewResponse struct {
	Parties          []PartySummary `json:"parties"`
	Backups          []BackupInfo   `json:"backups"`
	HasAdminPassword bool           `json:"has_admin_password"`
	BackupInterval   string         `json:"backup_interval"`
	BackupRetention  int            `json:"backup_retention"`
	SSEClients       int            `json:"sse_clients"`
	UptimeSeconds    int64          `json:"uptime_seconds"`
}

type AdminPartyStateResponse struct {
	Party            Party  `json:"party"`
	Items            []Item `json:"items"`
	HasAdminPassword bool   `json:"has_admin_password"`
}

func main() {
	cfg := loadConfig()
	logger := newLogger(cfg.LogFormat, cfg.LogLevel)
	slog.SetDefault(logger)

	store, err := OpenStore(cfg.DBPath)
	if err != nil {
		logger.Error("database_open_failed", "path", cfg.DBPath, "error", err)
		os.Exit(1)
	}
	defer store.Close()

	if err := store.BootstrapDefaultParty(cfg); err != nil {
		logger.Error("bootstrap_failed", "error", err)
		os.Exit(1)
	}

	subWeb, err := fs.Sub(webFS, "web")
	if err != nil {
		logger.Error("embedded_web_failed", "error", err)
		os.Exit(1)
	}

	metrics := NewMetrics()
	hub := NewHub(20, metrics.SetSSEClients)

	backups, err := NewBackupManager(store, cfg.BackupDir, cfg.BackupInterval, cfg.BackupRetention, logger, metrics)
	if err != nil {
		logger.Error("backup_manager_init_failed", "dir", cfg.BackupDir, "error", err)
		os.Exit(1)
	}

	sessionSeed := cfg.SessionSecret
	if sessionSeed == "" && (cfg.AdminPassword != "" || cfg.AccessCode != "") {
		logger.Warn("session_secret_ephemeral", "hint", "Set SESSION_SECRET so login sessions survive restarts")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	srv := &Server{
		cfg:          cfg,
		store:        store,
		hub:          hub,
		web:          subWeb,
		logger:       logger,
		metrics:      metrics,
		sessions:     NewSessionManager(sessionSeed),
		proxies:      ParseTrustedProxies(cfg.TrustedProxies),
		authLimiter:  NewRateLimiter(5, 5),
		writeLimiter: NewRateLimiter(60, 20),
		backups:      backups,
		startedAt:    time.Now(),
		shutdownCtx:  ctx,
	}

	backups.StartScheduler(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", srv.handleHealthz)
	mux.HandleFunc("GET /readyz", srv.handleReadyz)
	mux.HandleFunc("GET /metrics", srv.handleMetrics)

	// Auth endpoints.
	mux.HandleFunc("POST /auth", srv.handleAuth)
	mux.HandleFunc("POST /admin/auth", srv.handleAdminAuth)
	mux.HandleFunc("POST /admin/logout", srv.handleAdminLogout)

	// Static assets.
	fileServer := http.FileServer(http.FS(subWeb))
	mux.Handle("GET /assets/", fileServer)
	mux.Handle("GET /app.css", fileServer)
	mux.Handle("GET /theme.js", fileServer)
	mux.Handle("GET /dialog.js", fileServer)
	mux.Handle("GET /app.js", fileServer)
	mux.Handle("GET /new.js", fileServer)
	mux.Handle("GET /admin.js", fileServer)
	mux.Handle("GET /party-admin.js", fileServer)
	mux.HandleFunc("GET /favicon.svg", func(w http.ResponseWriter, r *http.Request) {
		data, err := fs.ReadFile(subWeb, "assets/favicon.svg")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write(data)
	})

	// Scoped party guest API.
	mux.HandleFunc("GET /api/p/{slug}/state", srv.requireAuth(srv.handleGetPartyState))
	mux.HandleFunc("GET /api/p/{slug}/events", srv.requireAuth(srv.handlePartyEvents))
	mux.HandleFunc("POST /api/p/{slug}/items", srv.requireAuth(srv.handleCreateItem))
	mux.HandleFunc("PATCH /api/p/{slug}/items/{id}", srv.requireAuth(srv.handlePatchItem))
	mux.HandleFunc("DELETE /api/p/{slug}/items/{id}", srv.requireAuth(srv.handleDeleteItem))
	mux.HandleFunc("POST /api/p/{slug}/items/{id}/claims", srv.requireAuth(srv.handleCreateClaim))
	mux.HandleFunc("DELETE /api/p/{slug}/claims/{id}", srv.requireAuth(srv.handleDeleteClaim))

	// Admin APIs (global & per-party).
	mux.HandleFunc("GET /api/admin/overview", srv.requireAdmin(srv.handleAdminOverview))
	mux.HandleFunc("GET /api/admin/templates", srv.requireAdmin(srv.handleAdminTemplates))
	mux.HandleFunc("POST /api/admin/parties", srv.requireAdmin(srv.handleCreateParty))
	mux.HandleFunc("GET /api/admin/p/{slug}/state", srv.requireAdmin(srv.handleAdminPartyState))
	mux.HandleFunc("PUT /api/admin/p/{slug}/settings", srv.requireAdmin(srv.handleAdminPutPartySettings))
	mux.HandleFunc("POST /api/admin/p/{slug}/guests/remove", srv.requireAdmin(srv.handleAdminRemoveGuest))
	mux.HandleFunc("DELETE /api/admin/p/{slug}", srv.requireAdmin(srv.handleAdminDeleteParty))
	mux.HandleFunc("POST /api/admin/p/{slug}/items", srv.requireAdmin(srv.handleCreateItem))
	mux.HandleFunc("PATCH /api/admin/p/{slug}/items/{id}", srv.requireAdmin(srv.handlePatchItem))
	mux.HandleFunc("DELETE /api/admin/p/{slug}/items/{id}", srv.requireAdmin(srv.handleDeleteItem))
	mux.HandleFunc("GET /api/admin/backups", srv.requireAdmin(srv.handleAdminListBackups))
	mux.HandleFunc("POST /api/admin/backups", srv.requireAdmin(srv.handleAdminCreateBackup))
	mux.HandleFunc("GET /api/admin/backups/{name}", srv.requireAdmin(srv.handleAdminDownloadBackup))
	mux.HandleFunc("POST /api/admin/backups/{name}/restore", srv.requireAdmin(srv.handleAdminRestoreBackup))

	// HTML pages.
	mux.HandleFunc("GET /new", srv.handleNewPartyPage)
	mux.HandleFunc("GET /admin", srv.handleAdminOverviewPage)
	mux.HandleFunc("GET /p/{slug}/admin", srv.handlePartyAdminPage)
	mux.HandleFunc("GET /p/{slug}", srv.handlePartyPage)
	mux.HandleFunc("GET /", srv.handleHomePage)

	handler := srv.observabilityMiddleware(
		srv.securityHeadersMiddleware(
			srv.csrfMiddleware(
				srv.writeRateLimitMiddleware(mux),
			),
		),
	)

	addr := ":" + cfg.Port
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}

	go func() {
		logger.Info("server_starting",
			"addr", addr,
			"db_path", cfg.DBPath,
			"backup_dir", cfg.BackupDir,
			"backup_interval", cfg.BackupInterval.String(),
			"backup_retention", cfg.BackupRetention,
			"rate_limit_enabled", cfg.RateLimitEnabled,
			"access_code_enabled", cfg.AccessCode != "",
			"admin_password_enabled", cfg.AdminPassword != "",
		)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server_listen_failed", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("server_shutting_down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("server_shutdown_error", "error", err)
	}
	logger.Info("server_stopped")
}

// --- Health & Observability ---

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		s.logger.Error("readiness_db_failed", "error", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status": "degraded",
			"db_ok":  false,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"db_ok":          true,
		"sse_clients":    s.hub.Count(),
		"uptime_seconds": int64(time.Since(s.startedAt).Seconds()),
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	authorized := false
	if s.cfg.MetricsToken != "" {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if strings.HasPrefix(auth, "Bearer ") {
			token := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
			if subtle.ConstantTimeCompare([]byte(token), []byte(s.cfg.MetricsToken)) == 1 {
				authorized = true
			}
		}
	}
	if !authorized && s.cfg.AdminPassword != "" && s.isAdmin(r) {
		authorized = true
	}
	if !authorized && isLocalRequest(r) {
		authorized = true
	}
	if !authorized {
		writeError(w, http.StatusUnauthorized, "Metrics-Zugriff nicht autorisiert")
		return
	}
	s.metrics.RenderPrometheus(w, s.store)
}

// --- Auth ---

func safeRedirectPath(raw, fallback string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return fallback
	}
	return raw
}

func (s *Server) isAuthorized(r *http.Request) bool {
	if s.cfg.AccessCode == "" {
		return true
	}
	if s.cfg.AdminPassword != "" && s.isAdmin(r) {
		return true
	}
	if c, err := r.Cookie("mb_code"); err == nil {
		if s.sessions.Verify(c.Value, "guest", s.cfg.AccessCode) {
			return true
		}
	}
	if hdr := r.Header.Get("X-Access-Code"); hdr != "" && isLocalRequest(r) {
		if subtle.ConstantTimeCompare([]byte(hdr), []byte(s.cfg.AccessCode)) == 1 {
			return true
		}
	}
	return false
}

func (s *Server) isAdmin(r *http.Request) bool {
	if s.cfg.AdminPassword == "" {
		return true
	}
	if c, err := r.Cookie("mb_admin"); err == nil {
		if s.sessions.Verify(c.Value, "admin", s.cfg.AdminPassword) {
			return true
		}
	}
	// Header auth bypasses the auth rate limiter, so it is loopback-only
	// (scripts on the host); remote clients go through /admin/auth.
	if hdr := r.Header.Get("X-Admin-Password"); hdr != "" && isLocalRequest(r) {
		if subtle.ConstantTimeCompare([]byte(hdr), []byte(s.cfg.AdminPassword)) == 1 {
			return true
		}
	}
	return false
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, name, scope, password string) {
	ttl := 30 * 24 * time.Hour
	token := s.sessions.Issue(scope, password, ttl)
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    token,
		Path:     "/",
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.proxies.IsHTTPS(r),
	})
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isAuthorized(r) {
			writeError(w, http.StatusUnauthorized, "Zugangscode erforderlich")
			return
		}
		next(w, r)
	}
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isAdmin(r) {
			writeError(w, http.StatusUnauthorized, "Admin-Passwort erforderlich")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleAuth(w http.ResponseWriter, r *http.Request) {
	nextPath := safeRedirectPath(r.FormValue("next"), "/")
	if s.cfg.AccessCode == "" {
		http.Redirect(w, r, nextPath, http.StatusSeeOther)
		return
	}
	ip := s.proxies.ClientIP(r)
	if s.cfg.RateLimitEnabled {
		if ok, retry := s.authLimiter.Allow("guest:" + ip); !ok {
			s.metrics.IncRateLimited("auth")
			s.logger.Warn("rate_limited", "bucket", "auth", "scope", "guest", "remote_ip", ip)
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			http.Error(w, "Zu viele Versuche, bitte kurz warten.", http.StatusTooManyRequests)
			return
		}
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	nextPath = safeRedirectPath(r.FormValue("next"), "/")
	code := strings.TrimSpace(r.FormValue("code"))
	if subtle.ConstantTimeCompare([]byte(code), []byte(s.cfg.AccessCode)) == 1 {
		s.setSessionCookie(w, r, "mb_code", "guest", s.cfg.AccessCode)
		s.logger.Info("auth_success", "scope", "guest", "remote_ip", ip)
		http.Redirect(w, r, nextPath, http.StatusSeeOther)
		return
	}
	s.metrics.IncAuthFailure("guest")
	s.logger.Warn("auth_failed", "scope", "guest", "remote_ip", ip)
	http.Redirect(w, r, nextPath+"?err=1", http.StatusSeeOther)
}

func (s *Server) handleAdminAuth(w http.ResponseWriter, r *http.Request) {
	nextPath := safeRedirectPath(r.FormValue("next"), "/admin")
	if s.cfg.AdminPassword == "" {
		http.Redirect(w, r, nextPath, http.StatusSeeOther)
		return
	}
	ip := s.proxies.ClientIP(r)
	if s.cfg.RateLimitEnabled {
		if ok, retry := s.authLimiter.Allow("admin:" + ip); !ok {
			s.metrics.IncRateLimited("auth")
			s.logger.Warn("rate_limited", "bucket", "auth", "scope", "admin", "remote_ip", ip)
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			http.Error(w, "Zu viele Anmeldeversuche, bitte kurz warten.", http.StatusTooManyRequests)
			return
		}
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	nextPath = safeRedirectPath(r.FormValue("next"), "/admin")
	pw := strings.TrimSpace(r.FormValue("password"))
	if subtle.ConstantTimeCompare([]byte(pw), []byte(s.cfg.AdminPassword)) == 1 {
		s.setSessionCookie(w, r, "mb_admin", "admin", s.cfg.AdminPassword)
		s.logger.Info("auth_success", "scope", "admin", "remote_ip", ip)
		http.Redirect(w, r, nextPath, http.StatusSeeOther)
		return
	}
	s.metrics.IncAuthFailure("admin")
	s.logger.Warn("auth_failed", "scope", "admin", "remote_ip", ip)
	http.Redirect(w, r, nextPath+"?err=1", http.StatusSeeOther)
}

func (s *Server) handleAdminLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     "mb_admin",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.proxies.IsHTTPS(r),
	})
	s.logger.Info("admin_logout", "remote_ip", s.proxies.ClientIP(r))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) checkGuestPageAccess(w http.ResponseWriter, r *http.Request, title string) bool {
	if s.cfg.AccessCode == "" {
		return true
	}
	if q := strings.TrimSpace(r.URL.Query().Get("code")); q != "" {
		ip := s.proxies.ClientIP(r)
		if s.cfg.RateLimitEnabled {
			if ok, retry := s.authLimiter.Allow("guest:" + ip); !ok {
				s.metrics.IncRateLimited("auth")
				w.Header().Set("Retry-After", strconv.Itoa(retry))
				http.Error(w, "Zu viele Versuche, bitte kurz warten.", http.StatusTooManyRequests)
				return false
			}
		}
		if subtle.ConstantTimeCompare([]byte(q), []byte(s.cfg.AccessCode)) == 1 {
			s.setSessionCookie(w, r, "mb_code", "guest", s.cfg.AccessCode)
			s.logger.Info("auth_success", "scope", "guest_link", "remote_ip", ip)
			http.Redirect(w, r, r.URL.Path, http.StatusSeeOther)
			return false
		}
		s.metrics.IncAuthFailure("guest")
		s.logger.Warn("auth_failed", "scope", "guest_link", "remote_ip", ip)
	}
	if !s.isAuthorized(r) {
		s.serveGate(w, title, "/auth", "code", "Party-Code", "Bitte gib den Party-Code ein, um die Mitbringliste zu öffnen.", r.URL.Path, r.URL.Query().Get("err") != "")
		return false
	}
	return true
}

// --- HTML Pages ---

func (s *Server) serveEmbeddedHTML(w http.ResponseWriter, file string) {
	data, err := fs.ReadFile(s.web, file)
	if err != nil {
		http.Error(w, "missing "+file, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

func (s *Server) handleHomePage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		s.serveNotFound(w)
		return
	}
	s.serveEmbeddedHTML(w, "home.html")
}

func (s *Server) handlePartyPage(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	party, err := s.store.GetPartyBySlug(slug)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			s.serveNotFound(w)
			return
		}
		http.Error(w, "Datenbankfehler", http.StatusInternalServerError)
		return
	}
	if !s.checkGuestPageAccess(w, r, party.Title) {
		return
	}
	s.serveEmbeddedHTML(w, "index.html")
}

func (s *Server) handleNewPartyPage(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AdminPassword != "" && !s.isAdmin(r) {
		s.serveGate(w, "Neue Party · Mitbringliste", "/admin/auth", "password", "Admin-Passwort", "Bitte gib das Admin-Passwort ein, um eine neue Party anzulegen.", "/new", r.URL.Query().Get("err") != "")
		return
	}
	s.serveEmbeddedHTML(w, "new.html")
}

func (s *Server) handleAdminOverviewPage(w http.ResponseWriter, r *http.Request) {
	if s.cfg.AdminPassword != "" && !s.isAdmin(r) {
		s.serveGate(w, "Mitbringliste · Admin", "/admin/auth", "password", "Admin-Passwort", "Bitte gib das Admin-Passwort ein, um Einstellungen zu bearbeiten.", "/admin", r.URL.Query().Get("err") != "")
		return
	}
	s.serveEmbeddedHTML(w, "admin.html")
}

func (s *Server) handlePartyAdminPage(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	party, err := s.store.GetPartyBySlug(slug)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			s.serveNotFound(w)
			return
		}
		http.Error(w, "Datenbankfehler", http.StatusInternalServerError)
		return
	}
	if s.cfg.AdminPassword != "" && !s.isAdmin(r) {
		s.serveGate(w, party.Title+" · Admin", "/admin/auth", "password", "Admin-Passwort", "Bitte gib das Admin-Passwort ein, um diese Party zu verwalten.", "/p/"+url.PathEscape(slug)+"/admin", r.URL.Query().Get("err") != "")
		return
	}
	s.serveEmbeddedHTML(w, "party-admin.html")
}

func (s *Server) serveNotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = fmt.Fprint(w, `<!doctype html>
<html lang="de" data-theme="light">
<head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Nicht gefunden · Mitbringliste</title>
<link rel="icon" href="/favicon.svg" type="image/svg+xml">
<link rel="preconnect" href="https://fonts.googleapis.com">
<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Asap+Condensed:wght@400;600;700&display=swap">
<script src="/theme.js"></script>
<link rel="stylesheet" href="/assets/tokens.css">
<link rel="stylesheet" href="/app.css">
</head>
<body>
<main class="gate-wrap">
  <div class="gate-card">
    <div class="gate-brand">
      <img src="/assets/logo-on-light.svg" alt="" width="36" height="36">
      <span class="h2">Party nicht gefunden</span>
    </div>
    <p class="small muted">Dieser Link existiert nicht oder die Party wurde entfernt. Bitte prüfe den Link, den du erhalten hast.</p>
  </div>
</main>
</body>
</html>`)
}

func (s *Server) serveGate(w http.ResponseWriter, title, action, fieldName, placeholder, prompt, nextPath string, showErr bool) {
	errHTML := ""
	if showErr {
		errHTML = `<p class="gate-error">Das Passwort stimmt nicht.</p>`
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="de" data-theme="light">
<head>
<meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title>
<link rel="icon" href="/favicon.svg" type="image/svg+xml">
<link rel="preconnect" href="https://fonts.googleapis.com">
<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=Asap+Condensed:wght@400;600;700&display=swap">
<script src="/theme.js"></script>
<link rel="stylesheet" href="/assets/tokens.css">
<link rel="stylesheet" href="/app.css">
</head>
<body>
<main class="gate-wrap">
  <div class="gate-card">
    <div class="gate-brand">
      <img src="/assets/logo-on-light.svg" alt="" width="36" height="36">
      <span class="h2">%s</span>
    </div>
    <p class="small muted">%s</p>
    %s
    <form method="post" action="%s" class="gate-form">
      <input type="hidden" name="next" value="%s">
      <input class="input" type="password" name="%s" placeholder="%s" required autofocus>
      <button class="btn btn-primary" type="submit">Öffnen</button>
    </form>
  </div>
</main>
</body>
</html>`, htmlEscape(title), htmlEscape(title), htmlEscape(prompt), errHTML, action, htmlEscape(nextPath), fieldName, htmlEscape(placeholder))
}

// --- Party Creation & Templates ---

var builtinPartyPresets = []PartyPreset{
	{
		ID:         "raclette",
		Label:      "Raclette-Party",
		Subtitle:   "Raclette & Mitbringliste",
		Categories: []string{"Geräte & Basics", "Käse & Hauptzutaten", "Beilagen & Dips", "Getränke", "Nachtisch"},
		Basics: []SeedBasic{
			{Category: "Geräte & Basics", Name: "Raclette-Grill", Note: "mit Pfännchen", Needed: 2},
			{Category: "Geräte & Basics", Name: "Mehrfachsteckdose", Needed: 2},
			{Category: "Beilagen & Dips", Name: "Baguette", Needed: 2},
			{Category: "Beilagen & Dips", Name: "Kartoffeln", Note: "vorgekocht", Needed: 1},
			{Category: "Beilagen & Dips", Name: "Essiggurken & Silberzwiebeln", Needed: 1},
		},
	},
	{
		ID:         "raclette-fondue",
		Label:      "Raclette & Fondue",
		Subtitle:   "Fondue, Raclette & Mitbringliste",
		Categories: []string{"Geräte & Basics", "Raclette", "Fondue", "Beilagen & Saucen", "Getränke", "Nachtisch"},
		Basics: []SeedBasic{
			{Category: "Geräte & Basics", Name: "Raclette-Grill", Note: "mit Pfännchen", Needed: 2},
			{Category: "Geräte & Basics", Name: "Fondue-Topf + Brenner", Note: "inkl. Brennpaste", Needed: 1},
			{Category: "Geräte & Basics", Name: "Mehrfachsteckdose", Needed: 2},
			{Category: "Beilagen & Saucen", Name: "Baguette", Needed: 3},
			{Category: "Beilagen & Saucen", Name: "Kartoffeln", Note: "vorgekocht", Needed: 1},
		},
	},
	{
		ID:         "bbq",
		Label:      "Grillen / BBQ",
		Subtitle:   "BBQ & Mitbringliste",
		Categories: []string{"Grill & Basics", "Fleisch & Veggie", "Salate & Beilagen", "Brot & Dips", "Getränke", "Nachtisch"},
		Basics: []SeedBasic{
			{Category: "Grill & Basics", Name: "Grillkohle / Gas", Needed: 1},
			{Category: "Grill & Basics", Name: "Grillzange & Anzünder", Needed: 1},
			{Category: "Brot & Dips", Name: "Baguette / Fladenbrot", Needed: 2},
			{Category: "Salate & Beilagen", Name: "Salat", Needed: 2},
			{Category: "Getränke", Name: "Eiswürfel", Needed: 1},
		},
	},
	{
		ID:         "brunch",
		Label:      "Brunch",
		Subtitle:   "Gemeinsamer Brunch",
		Categories: []string{"Basics", "Gebäck & Brot", "Aufstriche & Käse", "Warmes & Eier", "Obst & Süßes", "Getränke"},
		Basics: []SeedBasic{
			{Category: "Basics", Name: "Kaffee & Milch", Needed: 1},
			{Category: "Gebäck & Brot", Name: "Gebäck / Semmeln", Needed: 2},
			{Category: "Aufstriche & Käse", Name: "Butter", Needed: 1},
			{Category: "Getränke", Name: "Orangensaft", Needed: 1},
		},
	},
	{
		ID:         "buffet",
		Label:      "Party-Buffet",
		Subtitle:   "Snacks, Buffet & Getränke",
		Categories: []string{"Basics", "Snacks & Fingerfood", "Salate & Warmes", "Getränke", "Nachtisch"},
		Basics: []SeedBasic{
			{Category: "Basics", Name: "Eiswürfel", Needed: 1},
			{Category: "Snacks & Fingerfood", Name: "Snacks / Chips", Needed: 2},
			{Category: "Salate & Warmes", Name: "Salat", Needed: 2},
		},
	},
	{
		ID:         "blank",
		Label:      "Leer starten",
		Subtitle:   "Mitbringliste",
		Categories: []string{"Basics", "Essen", "Getränke", "Sonstiges"},
		Basics:     []SeedBasic{},
	},
}

func (s *Server) handleAdminTemplates(w http.ResponseWriter, r *http.Request) {
	prev, err := s.store.ListPreviousPartyTemplates(10)
	if err != nil {
		s.logger.Error("list_templates_failed", "error", err)
		prev = []PreviousPartyTemplate{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"presets":  builtinPartyPresets,
		"previous": prev,
	})
}

func (s *Server) handleCreateParty(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Slug       string      `json:"slug"`
		Title      string      `json:"title"`
		Subtitle   string      `json:"subtitle"`
		Notice     string      `json:"notice"`
		Guests     []string    `json:"guests"`
		Categories []string    `json:"categories"`
		Unlisted   bool        `json:"unlisted"`
		Basics     []SeedBasic `json:"basics"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Ungültige Anfrage")
		return
	}
	req.Title = trimLimit(req.Title, 80)
	req.Subtitle = trimLimit(req.Subtitle, 120)
	req.Notice = trimLimit(req.Notice, 800)
	req.Slug = trimLimit(req.Slug, 60)
	if req.Title == "" {
		writeError(w, http.StatusBadRequest, "Titel darf nicht leer sein")
		return
	}
	guests := cleanUniqueList(req.Guests, 60)
	cats := cleanUniqueList(req.Categories, 60)
	if len(cats) == 0 {
		cats = append([]string{}, s.cfg.Categories...)
	}

	basics := make([]SeedBasic, 0, len(req.Basics))
	for _, b := range req.Basics {
		name := trimLimit(b.Name, 120)
		if name == "" {
			continue
		}
		cat := trimLimit(b.Category, 60)
		if cat == "" {
			cat = cats[0]
		}
		needed := b.Needed
		if needed < 1 {
			needed = 1
		}
		if needed > 99 {
			needed = 99
		}
		basics = append(basics, SeedBasic{
			Category: cat,
			Name:     name,
			Note:     trimLimit(b.Note, 200),
			Needed:   needed,
		})
	}

	party, err := s.store.CreatePartyWithBasics(req.Slug, req.Title, req.Subtitle, req.Notice, guests, cats, req.Unlisted, basics)
	if err != nil {
		s.logger.Error("create_party_failed", "error", err)
		writeError(w, http.StatusInternalServerError, "Konnte Party nicht anlegen")
		return
	}
	s.logger.Info("party_created", "slug", party.Slug, "unlisted", party.Unlisted, "basics_count", len(basics), "remote_ip", s.proxies.ClientIP(r))
	writeJSON(w, http.StatusCreated, party)
}

// --- Scoped Party API ---

func (s *Server) resolvePartyOr404(w http.ResponseWriter, r *http.Request) (Party, bool) {
	slug := r.PathValue("slug")
	party, err := s.store.GetPartyBySlug(slug)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Party nicht gefunden")
			return Party{}, false
		}
		s.logger.Error("get_party_failed", "slug", slug, "error", err)
		writeError(w, http.StatusInternalServerError, "Datenbankfehler")
		return Party{}, false
	}
	return party, true
}

func (s *Server) handleGetPartyState(w http.ResponseWriter, r *http.Request) {
	party, ok := s.resolvePartyOr404(w, r)
	if !ok {
		return
	}
	items, err := s.store.ListItemsForParty(party.ID)
	if err != nil {
		s.logger.Error("list_items_failed", "slug", party.Slug, "error", err)
		writeError(w, http.StatusInternalServerError, "Datenbankfehler")
		return
	}
	writeJSON(w, http.StatusOK, PartyStateResponse{
		Slug:       party.Slug,
		Title:      party.Title,
		Subtitle:   party.Subtitle,
		Notice:     party.Notice,
		Guests:     party.Guests,
		Categories: party.Categories,
		Unlisted:   party.Unlisted,
		Items:      items,
	})
}

func (s *Server) handlePartyEvents(w http.ResponseWriter, r *http.Request) {
	party, ok := s.resolvePartyOr404(w, r)
	if !ok {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	ip := s.proxies.ClientIP(r)
	ch, allowed := s.hub.Subscribe(party.Slug, ip)
	if !allowed {
		s.metrics.IncRateLimited("sse")
		s.logger.Warn("sse_limit_exceeded", "slug", party.Slug, "remote_ip", ip)
		writeError(w, http.StatusTooManyRequests, "Zu viele gleichzeitige Live-Verbindungen")
		return
	}
	defer s.hub.Unsubscribe(ch)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	_, _ = fmt.Fprintf(w, "event: ping\ndata: connected\n\n")
	flusher.Flush()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.shutdownCtx.Done():
			return
		case <-ch:
			_, _ = fmt.Fprintf(w, "event: update\ndata: 1\n\n")
			flusher.Flush()
		case <-ticker.C:
			_, _ = fmt.Fprintf(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handleCreateItem(w http.ResponseWriter, r *http.Request) {
	party, ok := s.resolvePartyOr404(w, r)
	if !ok {
		return
	}
	var req struct {
		Category string `json:"category"`
		Name     string `json:"name"`
		Note     string `json:"note"`
		Needed   int    `json:"needed"`
		IsBasic  bool   `json:"is_basic"`
		Person   string `json:"person"`
		Qty      int    `json:"qty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Ungültige Anfrage")
		return
	}

	req.Name = trimLimit(req.Name, 120)
	req.Note = trimLimit(req.Note, 800)
	req.Person = trimLimit(req.Person, 60)
	req.Category = trimLimit(req.Category, 60)
	if req.Category == "" {
		if len(party.Categories) > 0 {
			req.Category = party.Categories[0]
		} else {
			req.Category = "Basics"
		}
	}
	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "Bitte gib an, was mitgebracht wird")
		return
	}
	if !req.IsBasic && req.Person == "" {
		writeError(w, http.StatusBadRequest, "Bitte wähle zuerst eine Person")
		return
	}
	if req.Needed < 1 {
		req.Needed = 1
	}
	if req.Needed > 99 {
		req.Needed = 99
	}
	if req.Qty < 1 {
		req.Qty = 1
	}
	if req.Qty > 99 {
		req.Qty = 99
	}

	id, err := s.store.CreateItem(party.ID, req.Category, req.Name, req.Note, req.Needed, req.IsBasic, req.Person, req.Qty)
	if err != nil {
		s.logger.Error("create_item_failed", "slug", party.Slug, "error", err)
		writeError(w, http.StatusInternalServerError, "Konnte Eintrag nicht speichern")
		return
	}
	s.hub.Broadcast(party.Slug)
	writeJSON(w, http.StatusCreated, map[string]int64{"id": id})
}

func (s *Server) handlePatchItem(w http.ResponseWriter, r *http.Request) {
	party, ok := s.resolvePartyOr404(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Ungültige ID")
		return
	}
	var req struct {
		Category string  `json:"category"`
		Name     string  `json:"name"`
		Note     *string `json:"note"`
		Needed   *int    `json:"needed"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Ungültige Anfrage")
		return
	}
	if req.Needed != nil && (*req.Needed < 1 || *req.Needed > 99) {
		writeError(w, http.StatusBadRequest, "Menge muss zwischen 1 und 99 liegen")
		return
	}
	if strings.TrimSpace(req.Name) != "" {
		req.Name = trimLimit(req.Name, 120)
		note := ""
		if req.Note != nil {
			note = trimLimit(*req.Note, 800)
		}
		needed := 1
		if req.Needed != nil {
			needed = *req.Needed
		}
		req.Category = trimLimit(req.Category, 60)
		err = s.store.UpdateItem(party.ID, id, req.Category, req.Name, note, needed)
	} else {
		if req.Needed != nil {
			err = s.store.UpdateItemNeeded(party.ID, id, *req.Needed)
		}
		if err == nil && req.Note != nil {
			err = s.store.UpdateItemNote(party.ID, id, trimLimit(*req.Note, 800))
		}
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Eintrag nicht gefunden")
			return
		}
		s.logger.Error("patch_item_failed", "slug", party.Slug, "id", id, "error", err)
		writeError(w, http.StatusInternalServerError, "Konnte Eintrag nicht ändern")
		return
	}
	s.hub.Broadcast(party.Slug)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	party, ok := s.resolvePartyOr404(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Ungültige ID")
		return
	}
	if err := s.store.DeleteItem(party.ID, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Eintrag nicht gefunden")
			return
		}
		s.logger.Error("delete_item_failed", "slug", party.Slug, "id", id, "error", err)
		writeError(w, http.StatusInternalServerError, "Konnte Eintrag nicht löschen")
		return
	}
	s.hub.Broadcast(party.Slug)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCreateClaim(w http.ResponseWriter, r *http.Request) {
	party, ok := s.resolvePartyOr404(w, r)
	if !ok {
		return
	}
	itemID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Ungültige ID")
		return
	}
	var req struct {
		Person string `json:"person"`
		Qty    int    `json:"qty"`
		Note   string `json:"note"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Ungültige Anfrage")
		return
	}
	req.Person = trimLimit(req.Person, 60)
	req.Note = trimLimit(req.Note, 120)
	if req.Person == "" {
		writeError(w, http.StatusBadRequest, "Bitte wähle zuerst eine Person")
		return
	}
	if req.Qty < 1 {
		req.Qty = 1
	}
	if req.Qty > 99 {
		req.Qty = 99
	}

	if err := s.store.AddOrIncrementClaim(party.ID, itemID, req.Person, req.Qty, req.Note); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Eintrag nicht gefunden")
			return
		}
		s.logger.Error("create_claim_failed", "slug", party.Slug, "item_id", itemID, "error", err)
		writeError(w, http.StatusInternalServerError, "Konnte Zuordnung nicht speichern")
		return
	}
	s.hub.Broadcast(party.Slug)
	w.WriteHeader(http.StatusCreated)
}

func (s *Server) handleDeleteClaim(w http.ResponseWriter, r *http.Request) {
	party, ok := s.resolvePartyOr404(w, r)
	if !ok {
		return
	}
	claimID, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "Ungültige ID")
		return
	}
	if err := s.store.DeleteClaim(party.ID, claimID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Eintrag nicht gefunden")
			return
		}
		s.logger.Error("delete_claim_failed", "slug", party.Slug, "claim_id", claimID, "error", err)
		writeError(w, http.StatusInternalServerError, "Konnte Zuordnung nicht entfernen")
		return
	}
	s.hub.Broadcast(party.Slug)
	w.WriteHeader(http.StatusNoContent)
}

// --- Admin APIs ---

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	parties, err := s.store.ListPartySummaries(true, nil)
	if err != nil {
		s.logger.Error("admin_list_parties_failed", "error", err)
		writeError(w, http.StatusInternalServerError, "Datenbankfehler")
		return
	}
	backups, err := s.backups.List()
	if err != nil {
		s.logger.Error("admin_list_backups_failed", "error", err)
		backups = []BackupInfo{}
	}
	intervalLabel := "Deaktiviert"
	if s.cfg.BackupInterval > 0 {
		intervalLabel = s.cfg.BackupInterval.String()
	}
	writeJSON(w, http.StatusOK, AdminOverviewResponse{
		Parties:          parties,
		Backups:          backups,
		HasAdminPassword: s.cfg.AdminPassword != "",
		BackupInterval:   intervalLabel,
		BackupRetention:  s.cfg.BackupRetention,
		SSEClients:       s.hub.Count(),
		UptimeSeconds:    int64(time.Since(s.startedAt).Seconds()),
	})
}

func (s *Server) handleAdminPartyState(w http.ResponseWriter, r *http.Request) {
	party, ok := s.resolvePartyOr404(w, r)
	if !ok {
		return
	}
	items, err := s.store.ListItemsForParty(party.ID)
	if err != nil {
		s.logger.Error("admin_list_items_failed", "slug", party.Slug, "error", err)
		writeError(w, http.StatusInternalServerError, "Datenbankfehler")
		return
	}
	writeJSON(w, http.StatusOK, AdminPartyStateResponse{
		Party:            party,
		Items:            items,
		HasAdminPassword: s.cfg.AdminPassword != "",
	})
}

func (s *Server) handleAdminPutPartySettings(w http.ResponseWriter, r *http.Request) {
	party, ok := s.resolvePartyOr404(w, r)
	if !ok {
		return
	}
	var req struct {
		Title      string   `json:"title"`
		Subtitle   string   `json:"subtitle"`
		Notice     string   `json:"notice"`
		Guests     []string `json:"guests"`
		Categories []string `json:"categories"`
		Unlisted   bool     `json:"unlisted"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Ungültige Anfrage")
		return
	}
	req.Title = trimLimit(req.Title, 80)
	req.Subtitle = trimLimit(req.Subtitle, 120)
	req.Notice = trimLimit(req.Notice, 800)
	if req.Title == "" {
		writeError(w, http.StatusBadRequest, "Titel darf nicht leer sein")
		return
	}
	guests := cleanUniqueList(req.Guests, 60)
	cats := cleanUniqueList(req.Categories, 60)
	if len(cats) == 0 {
		writeError(w, http.StatusBadRequest, "Mindestens eine Kategorie ist erforderlich")
		return
	}

	updated, err := s.store.UpdateParty(party.ID, req.Title, req.Subtitle, req.Notice, guests, cats, req.Unlisted)
	if err != nil {
		s.logger.Error("admin_save_party_failed", "slug", party.Slug, "error", err)
		writeError(w, http.StatusInternalServerError, "Konnte Einstellungen nicht speichern")
		return
	}
	s.logger.Info("admin_party_updated",
		"slug", party.Slug,
		"guests_count", len(guests),
		"categories_count", len(cats),
		"unlisted", req.Unlisted,
		"remote_ip", s.proxies.ClientIP(r),
	)
	s.hub.Broadcast(party.Slug)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAdminRemoveGuest(w http.ResponseWriter, r *http.Request) {
	party, ok := s.resolvePartyOr404(w, r)
	if !ok {
		return
	}
	var req struct {
		Person        string              `json:"person"`
		DefaultTarget string              `json:"default_target"`
		Reassignments []ClaimReassignment `json:"reassignments"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "Ungültige Anfrage")
		return
	}
	req.Person = trimLimit(req.Person, 60)
	req.DefaultTarget = trimLimit(req.DefaultTarget, 60)
	if req.Person == "" {
		writeError(w, http.StatusBadRequest, "Person darf nicht leer sein")
		return
	}
	for i := range req.Reassignments {
		req.Reassignments[i].Target = trimLimit(req.Reassignments[i].Target, 60)
	}

	res, err := s.store.RemovePersonFromParty(party.ID, req.Person, req.DefaultTarget, req.Reassignments)
	if err != nil {
		if errors.Is(err, ErrInvalidReassignTarget) {
			writeError(w, http.StatusBadRequest, "Einträge können nicht der entfernten Person zugewiesen werden")
			return
		}
		s.logger.Error("admin_remove_guest_failed", "slug", party.Slug, "error", err)
		writeError(w, http.StatusInternalServerError, "Konnte Person nicht entfernen")
		return
	}

	updatedParty, err := s.store.GetPartyBySlug(party.Slug)
	if err != nil {
		s.logger.Error("admin_reload_party_failed", "slug", party.Slug, "error", err)
		writeError(w, http.StatusInternalServerError, "Konnte Party nicht neu laden")
		return
	}
	items, err := s.store.ListItemsForParty(updatedParty.ID)
	if err != nil {
		s.logger.Error("admin_reload_items_failed", "slug", party.Slug, "error", err)
		writeError(w, http.StatusInternalServerError, "Konnte Einträge nicht neu laden")
		return
	}

	s.logger.Info("admin_guest_removed",
		"slug", party.Slug,
		"reassigned_claims", res.Reassigned,
		"unassigned_claims", res.Unassigned,
		"remote_ip", s.proxies.ClientIP(r),
	)
	s.hub.Broadcast(party.Slug)
	writeJSON(w, http.StatusOK, map[string]any{
		"party":      updatedParty,
		"items":      items,
		"reassigned": res.Reassigned,
		"unassigned": res.Unassigned,
	})
}

func (s *Server) handleAdminDeleteParty(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	if err := s.store.DeletePartyBySlug(slug); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "Party nicht gefunden")
			return
		}
		s.logger.Error("admin_delete_party_failed", "slug", slug, "error", err)
		writeError(w, http.StatusInternalServerError, "Konnte Party nicht löschen")
		return
	}
	s.logger.Warn("party_deleted", "slug", slug, "remote_ip", s.proxies.ClientIP(r))
	s.hub.Broadcast(slug)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAdminListBackups(w http.ResponseWriter, r *http.Request) {
	list, err := s.backups.List()
	if err != nil {
		s.logger.Error("backup_list_failed", "error", err)
		writeError(w, http.StatusInternalServerError, "Konnte Backups nicht laden")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"backups": list})
}

func (s *Server) handleAdminCreateBackup(w http.ResponseWriter, r *http.Request) {
	info, err := s.backups.Create("manual")
	if err != nil {
		s.logger.Error("backup_failed", "reason", "manual", "error", err, "remote_ip", s.proxies.ClientIP(r))
		writeError(w, http.StatusInternalServerError, "Backup fehlgeschlagen")
		return
	}
	s.logger.Info("backup_created", "reason", "manual", "file", info.Name, "size_bytes", info.SizeBytes, "remote_ip", s.proxies.ClientIP(r))
	writeJSON(w, http.StatusCreated, info)
}

func (s *Server) handleAdminDownloadBackup(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	fullPath, err := s.backups.ResolvePath(name)
	if err != nil {
		writeError(w, http.StatusNotFound, "Backup nicht gefunden")
		return
	}
	s.logger.Info("backup_downloaded", "file", name, "remote_ip", s.proxies.ClientIP(r))
	w.Header().Set("Content-Type", "application/vnd.sqlite3")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, name))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, fullPath)
}

func (s *Server) handleAdminRestoreBackup(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	safety, err := s.backups.Restore(name)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "Backup nicht gefunden")
			return
		}
		s.logger.Error("backup_restore_failed", "file", name, "error", err, "remote_ip", s.proxies.ClientIP(r))
		writeError(w, http.StatusInternalServerError, "Wiederherstellung fehlgeschlagen")
		return
	}
	s.logger.Warn("backup_restored", "file", name, "safety_backup", safety.Name, "remote_ip", s.proxies.ClientIP(r))
	s.hub.BroadcastAll()
	writeJSON(w, http.StatusOK, map[string]any{
		"restored":      name,
		"safety_backup": safety.Name,
	})
}

// --- Helpers ---

func cleanUniqueList(in []string, maxLen int) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool)
	for _, v := range in {
		v = trimLimit(v, maxLen)
		if v == "" {
			continue
		}
		key := strings.ToLower(v)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, v)
	}
	return out
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 32*1024))
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func trimLimit(s string, max int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) > max {
		return string(runes[:max])
	}
	return s
}

func htmlEscape(s string) string {
	r := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"'", "&#39;",
	)
	return r.Replace(s)
}
