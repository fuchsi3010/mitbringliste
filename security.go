package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SessionManager signs and verifies stateless HMAC-SHA256 session cookies so raw
// passwords are never stored in browser cookies. Changing the configured password
// automatically invalidates all existing sessions for that scope.
type SessionManager struct {
	secret []byte
}

func NewSessionManager(configuredSecret string) *SessionManager {
	if configuredSecret != "" {
		sum := sha256.Sum256([]byte("mitbringliste-session-key-v1:" + configuredSecret))
		return &SessionManager{secret: sum[:]}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		panic("failed to generate random session key: " + err.Error())
	}
	return &SessionManager{secret: buf}
}

func (sm *SessionManager) scopeKey(scope, password string) []byte {
	mac := hmac.New(sha256.New, sm.secret)
	mac.Write([]byte(scope))
	mac.Write([]byte{0})
	mac.Write([]byte(password))
	return mac.Sum(nil)
}

func (sm *SessionManager) Issue(scope, password string, ttl time.Duration) string {
	exp := time.Now().UTC().Add(ttl).Unix()
	nonce := make([]byte, 12)
	_, _ = rand.Read(nonce)
	payload := fmt.Sprintf("%s.%d.%s", scope, exp, hex.EncodeToString(nonce))

	mac := hmac.New(sha256.New, sm.scopeKey(scope, password))
	mac.Write([]byte(payload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return payload + "." + sig
}

func (sm *SessionManager) Verify(token, scope, password string) bool {
	if token == "" || password == "" {
		return false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 4 {
		return false
	}
	if parts[0] != scope {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().UTC().Unix() > exp {
		return false
	}

	payload := strings.Join(parts[:3], ".")
	mac := hmac.New(sha256.New, sm.scopeKey(scope, password))
	mac.Write([]byte(payload))
	expected := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return subtle.ConstantTimeCompare([]byte(parts[3]), []byte(expected)) == 1
}

// RateLimiter implements a lightweight per-IP token bucket with periodic cleanup.
type RateLimiter struct {
	mu       sync.Mutex
	buckets  map[string]*tokenBucket
	rate     float64 // tokens per second
	burst    float64
	lastGC   time.Time
}

type tokenBucket struct {
	tokens   float64
	lastSeen time.Time
}

func NewRateLimiter(perMinute int, burst int) *RateLimiter {
	if perMinute < 1 {
		perMinute = 1
	}
	if burst < 1 {
		burst = 1
	}
	return &RateLimiter{
		buckets: make(map[string]*tokenBucket),
		rate:    float64(perMinute) / 60.0,
		burst:   float64(burst),
		lastGC:  time.Now(),
	}
}

func (rl *RateLimiter) Allow(key string) (allowed bool, retryAfterSec int) {
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()

	if now.Sub(rl.lastGC) > 5*time.Minute {
		for k, b := range rl.buckets {
			if now.Sub(b.lastSeen) > 15*time.Minute {
				delete(rl.buckets, k)
			}
		}
		rl.lastGC = now
	}

	b, ok := rl.buckets[key]
	if !ok {
		rl.buckets[key] = &tokenBucket{
			tokens:   rl.burst - 1,
			lastSeen: now,
		}
		return true, 0
	}

	elapsed := now.Sub(b.lastSeen).Seconds()
	b.tokens += elapsed * rl.rate
	if b.tokens > rl.burst {
		b.tokens = rl.burst
	}
	b.lastSeen = now

	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	need := (1 - b.tokens) / rl.rate
	sec := int(need) + 1
	if sec < 1 {
		sec = 1
	}
	return false, sec
}

// TrustedProxies parses CIDR blocks / IPs allowed to supply X-Forwarded-For and X-Forwarded-Proto.
type TrustedProxies struct {
	nets []*net.IPNet
}

func ParseTrustedProxies(csv string) *TrustedProxies {
	tp := &TrustedProxies{}
	for _, entry := range strings.Split(csv, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if !strings.Contains(entry, "/") {
			ip := net.ParseIP(entry)
			if ip == nil {
				continue
			}
			bits := 128
			if ip.To4() != nil {
				bits = 32
			}
			tp.nets = append(tp.nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		if _, ipNet, err := net.ParseCIDR(entry); err == nil {
			tp.nets = append(tp.nets, ipNet)
		}
	}
	return tp
}

func (tp *TrustedProxies) IsTrusted(remoteAddr string) bool {
	if tp == nil || len(tp.nets) == 0 {
		return false
	}
	ip := extractIP(remoteAddr)
	if ip == nil {
		return false
	}
	for _, n := range tp.nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func (tp *TrustedProxies) ClientIP(r *http.Request) string {
	if tp.IsTrusted(r.RemoteAddr) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			// Walk from right to left and take the first non-trusted IP.
			for i := len(parts) - 1; i >= 0; i-- {
				cand := strings.TrimSpace(parts[i])
				if cand == "" {
					continue
				}
				if !tp.IsTrusted(cand) {
					return cand
				}
			}
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			return xri
		}
	}
	if ip := extractIP(r.RemoteAddr); ip != nil {
		return ip.String()
	}
	return r.RemoteAddr
}

func (tp *TrustedProxies) IsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if tp.IsTrusted(r.RemoteAddr) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return true
	}
	return false
}

func extractIP(addr string) net.IP {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = strings.Trim(addr, "[]")
	}
	return net.ParseIP(host)
}

func isLoopbackIP(ipStr string) bool {
	ip := extractIP(ipStr)
	return ip != nil && ip.IsLoopback()
}

// isLocalRequest: direct loopback connection, not forwarded by a local proxy.
func isLocalRequest(r *http.Request) bool {
	return isLoopbackIP(r.RemoteAddr) && r.Header.Get("X-Forwarded-For") == ""
}

// securityHeadersMiddleware applies strict OWASP security headers to every response.
func (s *Server) securityHeadersMiddleware(next http.Handler) http.Handler {
	const csp = "default-src 'self'; " +
		"script-src 'self'; " +
		"style-src 'self' https://fonts.googleapis.com; " +
		"font-src 'self' https://fonts.gstatic.com; " +
		"img-src 'self' data:; " +
		"connect-src 'self'; " +
		"frame-ancestors 'none'; " +
		"base-uri 'self'; " +
		"form-action 'self'"

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=(), payment=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if s.proxies.IsHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

// csrfMiddleware enforces Fetch Metadata + Origin checks on state-changing requests.
func (s *Server) csrfMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}

		// Modern browsers always send Sec-Fetch-Site.
		if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "none" {
			s.logger.Warn("csrf_blocked", "reason", "sec_fetch_site", "value", sfs, "path", r.URL.Path, "remote_ip", s.proxies.ClientIP(r))
			writeError(w, http.StatusForbidden, "Cross-Origin-Anfrage abgelehnt")
			return
		}

		// Fallback Origin check against Host header.
		if origin := r.Header.Get("Origin"); origin != "" && origin != "null" {
			originHost := strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://")
			if !strings.EqualFold(originHost, r.Host) {
				s.logger.Warn("csrf_blocked", "reason", "origin_mismatch", "origin", origin, "host", r.Host, "path", r.URL.Path, "remote_ip", s.proxies.ClientIP(r))
				writeError(w, http.StatusForbidden, "Ungültige Herkunft")
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

// writeRateLimitMiddleware limits state-changing API calls per IP.
func (s *Server) writeRateLimitMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.RateLimitEnabled {
			next.ServeHTTP(w, r)
			return
		}
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			// Auth endpoints use their own stricter limiter.
			if r.URL.Path == "/auth" || r.URL.Path == "/admin/auth" {
				next.ServeHTTP(w, r)
				return
			}
			ip := s.proxies.ClientIP(r)
			if ok, retry := s.writeLimiter.Allow(ip); !ok {
				s.metrics.IncRateLimited("write")
				s.logger.Warn("rate_limited", "bucket", "write", "remote_ip", ip, "path", r.URL.Path)
				w.Header().Set("Retry-After", strconv.Itoa(retry))
				writeError(w, http.StatusTooManyRequests, "Zu viele Anfragen, bitte kurz warten")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
