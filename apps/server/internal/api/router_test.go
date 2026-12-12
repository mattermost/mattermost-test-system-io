package api

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewRouter_SetsSecurityHeaders(t *testing.T) {
	r := NewRouter(Deps{Logger: slog.New(slog.DiscardHandler)})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/healthz status = %d, want 200", rec.Code)
	}
	for hdr, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "strict-origin-when-cross-origin",
	} {
		if got := rec.Header().Get(hdr); got != want {
			t.Errorf("%s = %q, want %q", hdr, got, want)
		}
	}
}

func TestTrustedRealIPMiddleware(t *testing.T) {
	var seenIP string
	r := NewRouter(Deps{Logger: slog.New(slog.DiscardHandler)})
	r.Get("/probe", func(w http.ResponseWriter, req *http.Request) {
		seenIP = req.RemoteAddr
		w.WriteHeader(http.StatusOK)
	})

	// Untrusted public peer cannot spoof IP via True-Client-IP or X-Forwarded-For.
	reqPub := httptest.NewRequest(http.MethodGet, "/probe", nil)
	reqPub.RemoteAddr = "203.0.113.5:54321"
	reqPub.Header.Set("True-Client-IP", "198.51.100.99")
	reqPub.Header.Set("X-Forwarded-For", "198.51.100.88")
	r.ServeHTTP(httptest.NewRecorder(), reqPub)
	if seenIP != "203.0.113.5:54321" {
		t.Fatalf("public peer IP spoofed to %q, want 203.0.113.5:54321", seenIP)
	}

	// Trusted private proxy resolves X-Forwarded-For, while still ignoring True-Client-IP.
	reqPriv := httptest.NewRequest(http.MethodGet, "/probe", nil)
	reqPriv.RemoteAddr = "10.0.0.4:54321"
	reqPriv.Header.Set("True-Client-IP", "198.51.100.99")
	reqPriv.Header.Set("X-Forwarded-For", "198.51.100.77, 10.0.0.4")
	r.ServeHTTP(httptest.NewRecorder(), reqPriv)
	if seenIP != "198.51.100.77" {
		t.Fatalf("private proxy XFF = %q, want 198.51.100.77", seenIP)
	}

	// Spoofed leftmost XFF must be ignored; rightmost untrusted IP wins.
	seenIP = ""
	reqChain := httptest.NewRequest(http.MethodGet, "/probe", nil)
	reqChain.RemoteAddr = "10.0.0.1:4321"
	reqChain.Header.Set("X-Forwarded-For", "198.51.100.1, 198.51.100.77, 10.0.0.4")
	r.ServeHTTP(httptest.NewRecorder(), reqChain)
	if seenIP != "198.51.100.77" {
		t.Fatalf("chained proxy XFF = %q, want 198.51.100.77", seenIP)
	}
}
