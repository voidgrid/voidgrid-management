// Package server builds the outer HTTP handler for voidgrid-management.
package server

import (
	"net/http"
	"net/netip"

	"github.com/voidgrid/voidgrid-management/internal/audit"
	"github.com/voidgrid/voidgrid-management/internal/httpsec"
)

// Handler wraps the API router with what every request needs: the plain-text
// /healthz that the container healthcheck uses (outside the setup gate, so a
// fresh container is healthy before setup), the cross-origin check, the audit
// request info and the plain-HTTP sign-in rule for the allowed networks.
//
// The cross-origin check covers every route, so a state-changing request sent from
// another origin is refused before it reaches a handler (the session cookie
// would otherwise let a same-site page post to the API).
func Handler(apiRouter http.Handler, httpAllowedNets []netip.Prefix) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.Handle("/", apiRouter)

	cop := http.NewCrossOriginProtection()
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"title":"Forbidden","status":403,"detail":"cross-origin request refused"}`))
	}))
	// audit.Middleware attaches the client address to every audit entry
	// recorded while handling a request.
	return audit.Middleware(httpsec.Middleware(httpAllowedNets)(cop.Handler(mux)))
}
