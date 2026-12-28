package main

import (
	"net/http/httptest"
	"testing"
)

func TestNormalizeRouteIsBounded(t *testing.T) {
	for path, want := range map[string]string{
		"/api/xyz123":         "/api/other",
		"/api/admin/overview": "/api/admin/overview",
		"/api/p/x/events":     "/api/p/{slug}/events",
		"/api/p/x/items/7":    "/api/p/{slug}/items",
	} {
		if got := normalizeRoute(path); got != want {
			t.Errorf("normalizeRoute(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestAdminHeaderAuthLoopbackOnly(t *testing.T) {
	s := &Server{cfg: Config{AdminPassword: "pw"}, sessions: NewSessionManager("k")}
	req := func(remote, xff string) bool {
		r := httptest.NewRequest("GET", "/api/admin/overview", nil)
		r.RemoteAddr = remote
		r.Header.Set("X-Admin-Password", "pw")
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		return s.isAdmin(r)
	}
	if !req("127.0.0.1:5000", "") {
		t.Error("loopback header auth rejected")
	}
	if req("203.0.113.9:5000", "") {
		t.Error("remote header auth accepted")
	}
	if req("127.0.0.1:5000", "203.0.113.9") {
		t.Error("proxied header auth accepted")
	}
}
