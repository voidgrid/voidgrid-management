// Package server builds the HTTP handler for voidgrid-management.
package server

import (
	"net/http"

	"github.com/voidgrid/voidgrid-management/internal/api"
)

// Handler returns the app's HTTP handler: the plain-text /healthz that the
// container healthcheck uses, and everything else from the API router.
//
// The cross-origin check covers every route, so a state-changing request sent from
// another origin is refused before it reaches a handler (the session cookie
// would otherwise let a same-site page post to the API).
func Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.Handle("/", api.NewRouter())

	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"title":"Forbidden","status":403,"detail":"cross-origin request refused"}`))
	}))
	return cop.Handler(mux)
}
