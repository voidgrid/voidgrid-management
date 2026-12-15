package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// stubAPI stands in for the API router: it answers GET /ping and nothing else.
func stubAPI() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("pong")) })
	return mux
}

func do(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHealthz(t *testing.T) {
	rec := do(Handler(stubAPI(), nil), httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Fatalf("healthz = %d %q, want 200 \"ok\\n\"", rec.Code, rec.Body.String())
	}
}

func TestOtherPathsGoToTheAPIRouter(t *testing.T) {
	rec := do(Handler(stubAPI(), nil), httptest.NewRequest(http.MethodGet, "/ping", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "pong" {
		t.Fatalf("/ping = %d %q, want 200 pong", rec.Code, rec.Body.String())
	}
}

func TestCrossOriginWriteIsRefused(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/ping", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := do(Handler(stubAPI(), nil), req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("content type = %q, want application/problem+json", ct)
	}
}

func TestSameOriginWriteReachesTheRouter(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/ping", nil)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if rec := do(Handler(stubAPI(), nil), req); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405 from the router", rec.Code)
	}
}
