// Package server builds the HTTP handler for voidgrid-management.
package server

import (
	"encoding/json"
	"net/http"

	"github.com/voidgrid/voidgrid-management/internal/version"
)

// Handler returns the app's HTTP handler. For now it only answers the
// healthcheck and reports the version; the features come later.
func Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"version": version.Version})
	})
	return mux
}
