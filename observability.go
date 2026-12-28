package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func newLogger(format, level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: lvl}
	if strings.EqualFold(format, "text") {
		return slog.New(slog.NewTextHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, opts))
}

// Metrics stores Prometheus counters, gauges, and latency stats without external dependencies.
type Metrics struct {
	startTime time.Time

	mu           sync.Mutex
	httpRequests map[string]uint64
	httpDurSum   map[string]float64
	httpDurCount map[string]uint64
	authFailures map[string]uint64
	rateLimited  map[string]uint64
	backupsTotal map[string]uint64

	sseClients        atomic.Int64
	lastBackupUnix    atomic.Int64
	lastBackupBytes   atomic.Int64
}

func NewMetrics() *Metrics {
	return &Metrics{
		startTime:    time.Now(),
		httpRequests: make(map[string]uint64),
		httpDurSum:   make(map[string]float64),
		httpDurCount: make(map[string]uint64),
		authFailures: make(map[string]uint64),
		rateLimited:  make(map[string]uint64),
		backupsTotal: make(map[string]uint64),
	}
}

func (m *Metrics) ObserveHTTP(method, route string, status int, dur time.Duration) {
	reqKey := fmt.Sprintf(`method=%q,route=%q,status="%d"`, method, route, status)
	durKey := fmt.Sprintf(`method=%q,route=%q`, method, route)
	m.mu.Lock()
	m.httpRequests[reqKey]++
	m.httpDurSum[durKey] += dur.Seconds()
	m.httpDurCount[durKey]++
	m.mu.Unlock()
}

func (m *Metrics) IncAuthFailure(scope string) {
	m.mu.Lock()
	m.authFailures[scope]++
	m.mu.Unlock()
}

func (m *Metrics) IncRateLimited(bucket string) {
	m.mu.Lock()
	m.rateLimited[bucket]++
	m.mu.Unlock()
}

func (m *Metrics) RecordBackup(ok bool, sizeBytes int64) {
	m.mu.Lock()
	if ok {
		m.backupsTotal["ok"]++
	} else {
		m.backupsTotal["error"]++
	}
	m.mu.Unlock()
	if ok {
		m.lastBackupUnix.Store(time.Now().Unix())
		m.lastBackupBytes.Store(sizeBytes)
	}
}

func (m *Metrics) SetSSEClients(n int) {
	m.sseClients.Store(int64(n))
}

func (m *Metrics) RenderPrometheus(w http.ResponseWriter, store *Store) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")

	var b strings.Builder

	fmt.Fprintf(&b, "# HELP mitbringliste_build_info Build and runtime information.\n")
	fmt.Fprintf(&b, "# TYPE mitbringliste_build_info gauge\n")
	fmt.Fprintf(&b, "mitbringliste_build_info{go_version=%q} 1\n", runtime.Version())

	fmt.Fprintf(&b, "# HELP process_start_time_seconds Start time of the process since unix epoch in seconds.\n")
	fmt.Fprintf(&b, "# TYPE process_start_time_seconds gauge\n")
	fmt.Fprintf(&b, "process_start_time_seconds %.3f\n", float64(m.startTime.UnixMilli())/1000.0)

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	fmt.Fprintf(&b, "# HELP go_goroutines Number of goroutines that currently exist.\n")
	fmt.Fprintf(&b, "# TYPE go_goroutines gauge\n")
	fmt.Fprintf(&b, "go_goroutines %d\n", runtime.NumGoroutine())
	fmt.Fprintf(&b, "# HELP go_memstats_alloc_bytes Number of bytes allocated and still in use.\n")
	fmt.Fprintf(&b, "# TYPE go_memstats_alloc_bytes gauge\n")
	fmt.Fprintf(&b, "go_memstats_alloc_bytes %d\n", mem.Alloc)

	fmt.Fprintf(&b, "# HELP mitbringliste_sse_clients Currently connected SSE clients.\n")
	fmt.Fprintf(&b, "# TYPE mitbringliste_sse_clients gauge\n")
	fmt.Fprintf(&b, "mitbringliste_sse_clients %d\n", m.sseClients.Load())

	// Domain gauges from SQLite.
	if parties, basics, openBasics, contribs, claims, err := store.GlobalStats(); err == nil {
		fmt.Fprintf(&b, "# HELP mitbringliste_parties_total Total parties stored.\n")
		fmt.Fprintf(&b, "# TYPE mitbringliste_parties_total gauge\n")
		fmt.Fprintf(&b, "mitbringliste_parties_total %d\n", parties)
		fmt.Fprintf(&b, "# HELP mitbringliste_items_total Total items stored by kind.\n")
		fmt.Fprintf(&b, "# TYPE mitbringliste_items_total gauge\n")
		fmt.Fprintf(&b, "mitbringliste_items_total{kind=\"basic\"} %d\n", basics)
		fmt.Fprintf(&b, "mitbringliste_items_total{kind=\"contribution\"} %d\n", contribs)
		fmt.Fprintf(&b, "# HELP mitbringliste_basics_open Number of basic items not yet fully claimed.\n")
		fmt.Fprintf(&b, "# TYPE mitbringliste_basics_open gauge\n")
		fmt.Fprintf(&b, "mitbringliste_basics_open %d\n", openBasics)
		fmt.Fprintf(&b, "# HELP mitbringliste_claims_total Total number of guest claims.\n")
		fmt.Fprintf(&b, "# TYPE mitbringliste_claims_total gauge\n")
		fmt.Fprintf(&b, "mitbringliste_claims_total %d\n", claims)
	}

	fmt.Fprintf(&b, "# HELP mitbringliste_backup_last_success_timestamp_seconds Unix timestamp of last successful backup.\n")
	fmt.Fprintf(&b, "# TYPE mitbringliste_backup_last_success_timestamp_seconds gauge\n")
	fmt.Fprintf(&b, "mitbringliste_backup_last_success_timestamp_seconds %d\n", m.lastBackupUnix.Load())
	fmt.Fprintf(&b, "# HELP mitbringliste_backup_last_size_bytes Size in bytes of last successful backup.\n")
	fmt.Fprintf(&b, "# TYPE mitbringliste_backup_last_size_bytes gauge\n")
	fmt.Fprintf(&b, "mitbringliste_backup_last_size_bytes %d\n", m.lastBackupBytes.Load())

	m.mu.Lock()
	writeSortedCounter(&b, "mitbringliste_http_requests_total", "Total HTTP requests processed.", m.httpRequests, false)

	fmt.Fprintf(&b, "# HELP mitbringliste_http_request_duration_seconds_sum Total HTTP request duration in seconds.\n")
	fmt.Fprintf(&b, "# TYPE mitbringliste_http_request_duration_seconds_sum counter\n")
	durKeys := sortedKeys(m.httpDurSum)
	for _, k := range durKeys {
		fmt.Fprintf(&b, "mitbringliste_http_request_duration_seconds_sum{%s} %.6f\n", k, m.httpDurSum[k])
	}
	fmt.Fprintf(&b, "# HELP mitbringliste_http_request_duration_seconds_count Total HTTP request count for duration.\n")
	fmt.Fprintf(&b, "# TYPE mitbringliste_http_request_duration_seconds_count counter\n")
	for _, k := range durKeys {
		fmt.Fprintf(&b, "mitbringliste_http_request_duration_seconds_count{%s} %d\n", k, m.httpDurCount[k])
	}

	writeSortedCounter(&b, "mitbringliste_auth_failures_total", "Failed authentication attempts by scope.", m.authFailures, true, "scope")
	writeSortedCounter(&b, "mitbringliste_rate_limited_total", "Rate-limited requests by bucket.", m.rateLimited, true, "bucket")
	writeSortedCounter(&b, "mitbringliste_backups_total", "Backup attempts by result.", m.backupsTotal, true, "result")
	m.mu.Unlock()

	_, _ = w.Write([]byte(b.String()))
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func writeSortedCounter(b *strings.Builder, name, help string, data map[string]uint64, wrapLabel bool, labelName ...string) {
	fmt.Fprintf(b, "# HELP %s %s\n", name, help)
	fmt.Fprintf(b, "# TYPE %s counter\n", name)
	for _, k := range sortedKeys(data) {
		if wrapLabel && len(labelName) == 1 {
			fmt.Fprintf(b, "%s{%s=%q} %d\n", name, labelName[0], k, data[k])
		} else {
			fmt.Fprintf(b, "%s{%s} %d\n", name, k, data[k])
		}
	}
}

// statusRecorder captures HTTP status code and byte count while preserving http.Flusher for SSE.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Write(p []byte) (int, error) {
	if sr.status == 0 {
		sr.status = http.StatusOK
	}
	n, err := sr.ResponseWriter.Write(p)
	sr.bytes += n
	return n, err
}

func (sr *statusRecorder) Flush() {
	if f, ok := sr.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

func normalizeRoute(path string) string {
	switch {
	case path == "/" || path == "/new" || path == "/admin" || path == "/healthz" || path == "/readyz" || path == "/metrics":
		return path
	case path == "/auth" || path == "/admin/auth" || path == "/admin/logout":
		return path
	case strings.HasPrefix(path, "/assets/") || path == "/app.css" || path == "/theme.js" || path == "/dialog.js" || path == "/app.js" || path == "/new.js" || path == "/admin.js" || path == "/party-admin.js" || path == "/favicon.svg":
		return "/static"
	case strings.HasPrefix(path, "/p/") && strings.HasSuffix(path, "/admin"):
		return "/p/{slug}/admin"
	case strings.HasPrefix(path, "/p/"):
		return "/p/{slug}"
	case strings.HasPrefix(path, "/api/p/") && strings.HasSuffix(path, "/events"):
		return "/api/p/{slug}/events"
	case strings.HasPrefix(path, "/api/p/") && strings.HasSuffix(path, "/state"):
		return "/api/p/{slug}/state"
	case strings.HasPrefix(path, "/api/p/") && strings.HasSuffix(path, "/claims"):
		return "/api/p/{slug}/items/{id}/claims"
	case strings.HasPrefix(path, "/api/p/") && strings.Contains(path, "/claims/"):
		return "/api/p/{slug}/claims/{id}"
	case strings.HasPrefix(path, "/api/p/") && strings.Contains(path, "/items"):
		return "/api/p/{slug}/items"
	case strings.HasPrefix(path, "/api/admin/backups/") && strings.HasSuffix(path, "/restore"):
		return "/api/admin/backups/{name}/restore"
	case strings.HasPrefix(path, "/api/admin/backups/"):
		return "/api/admin/backups/{name}"
	case strings.HasPrefix(path, "/api/admin/p/"):
		return "/api/admin/p/{slug}"
	case path == "/api/admin/overview" || path == "/api/admin/templates" || path == "/api/admin/parties" || path == "/api/admin/backups":
		return path
	case strings.HasPrefix(path, "/api/"):
		// Never the raw path: arbitrary /api/<x> would add a metric series per request.
		return "/api/other"
	default:
		return "/other"
	}
}

func genRequestID() string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}

func (s *Server) observabilityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := strings.TrimSpace(r.Header.Get("X-Request-Id"))
		if reqID == "" || len(reqID) > 64 {
			reqID = genRequestID()
		}
		w.Header().Set("X-Request-Id", reqID)

		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		dur := time.Since(start)
		route := normalizeRoute(r.URL.Path)

		// Skip long-lived SSE streams from duration sums, but still count the request.
		if route != "/api/p/{slug}/events" {
			s.metrics.ObserveHTTP(r.Method, route, rec.status, dur)
		}

		// Never log query strings (may contain ?code=...).
		if route != "/healthz" {
			level := slog.LevelInfo
			if rec.status >= 500 {
				level = slog.LevelError
			} else if rec.status >= 400 {
				level = slog.LevelWarn
			}
			s.logger.Log(r.Context(), level, "http_request",
				"request_id", reqID,
				"method", r.Method,
				"path", r.URL.Path,
				"status", rec.status,
				"duration_ms", dur.Milliseconds(),
				"bytes", rec.bytes,
				"remote_ip", s.proxies.ClientIP(r),
			)
		}
	})
}
