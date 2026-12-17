// Package api implements the voidgrid-management HTTP API using huma, which
// generates the OpenAPI 3.1 document and the /docs page from the Go request and
// response types, so there is no separate annotation layer to drift out of sync.
//
// Everything the app exposes goes through this API (design A10): the web UI is
// built on it, and so is any script or AI client.
package api

import (
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"

	"github.com/voidgrid/voidgrid-management/internal/audit"
	gosession "github.com/voidgrid/voidgrid-management/internal/auth/session"
	"github.com/voidgrid/voidgrid-management/internal/auth/token"
	"github.com/voidgrid/voidgrid-management/internal/version"
)

// Deps collects everything NewRouter needs.
type Deps struct {
	SetupChecker SetupStatusChecker
	SessionAuth  gosession.Authenticator
	SetupHandler *SetupHandler
	AuthHandler  *AuthHandler

	RecoverHandler       *RecoverHandler
	RecoveryCodesHandler *RecoveryCodesHandler
	TokensHandler        *TokensHandler
	AuditHandler         *AuditHandler
	StacksHandler        *StacksHandler

	// TokenAuth authenticates the bearer tokens feature routes accept. AuditLog
	// records refused ones.
	TokenAuth token.Authenticator
	AuditLog  audit.Logger
}

// NewRouter builds the API router: the OpenAPI document and docs page served by
// huma (/openapi.json, /openapi.yaml, /docs) and the /api/v1 operations.
//
// Every /api/v1 operation is gated by setupGateMiddleware: until the first-run
// setup wizard completes, only the version, the setup status and the setup
// operations are reachable. Operations on the account also need a session. Once it completes, the setup operations answer 409.
func NewRouter(deps Deps) http.Handler {
	router := chi.NewMux()
	router.Use(hardeningHeaders)

	config := huma.DefaultConfig("voidgrid-management API", strings.TrimPrefix(version.Version, "v"))
	config.Components.SecuritySchemes = map[string]*huma.SecurityScheme{
		schemeBearer: {
			Type: "http", Scheme: "bearer",
			Description: "A machine token (vgm_tok_…), created in the UI or with POST /tokens. Each route needs a scope.",
		},
		schemeSession: {
			Type: "apiKey", In: "cookie", Name: gosession.CookieName,
			Description: "The session cookie from POST /auth/login.",
		},
	}
	humaAPI := humachi.New(router, config)
	humaAPI.UseMiddleware(setupGateMiddleware(humaAPI, deps.SetupChecker))

	v1 := huma.NewGroup(humaAPI, "/api/v1")
	RegisterSystem(v1)
	RegisterSetup(v1, deps.SetupHandler)
	RegisterAuth(v1, deps.AuthHandler)
	RegisterRecover(v1, deps.RecoverHandler)

	account := huma.NewGroup(v1)
	account.UseMiddleware(sessionAuthMiddleware(humaAPI, deps.SessionAuth))
	RegisterAccount(account)
	RegisterRecoveryCodes(account, deps.RecoveryCodesHandler)
	RegisterTokens(account, deps.TokensHandler)

	// Feature routes take a session or a token with the scope the route needs.
	features := huma.NewGroup(v1)
	features.UseMiddleware(featureAuthMiddleware(humaAPI, deps.SessionAuth, deps.TokenAuth, deps.AuditLog))
	RegisterAudit(features, deps.AuditHandler)
	RegisterStacks(features, deps.StacksHandler)

	return router
}

// hardeningHeaders marks every API response uncacheable (later responses carry
// secrets and tokens) and sets the headers that suit a JSON API. There is no CSP
// here: the /docs page huma serves loads its viewer from a CDN.
func hardeningHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}
