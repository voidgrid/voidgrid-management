package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/voidgrid/voidgrid-management/internal/audit"
	gosession "github.com/voidgrid/voidgrid-management/internal/auth/session"
	"github.com/voidgrid/voidgrid-management/internal/auth/token"
	"github.com/voidgrid/voidgrid-management/internal/model"
)

// scopeKey is the operation metadata key holding the scope an operation needs.
const scopeKey = "scope"

// Security scheme names in the OpenAPI document.
const (
	schemeBearer  = "bearer"
	schemeSession = "session"
)

// sessionOnly marks an operation as reachable with the session cookie only.
var sessionOnly = []map[string][]string{{schemeSession: {}}}

// scoped sets what a feature operation needs: its scope in the metadata the
// middleware reads, and the same in the OpenAPI security requirements.
func scoped(op huma.Operation, scope string) huma.Operation {
	op.Metadata = map[string]any{scopeKey: scope}
	op.Security = []map[string][]string{{schemeBearer: {scope}}, {schemeSession: {}}}
	return op
}

// featureAuthMiddleware guards the feature operations: ones that a script or an AI
// client may call as well as the signed-in person. Each operation names the scope
// it needs (see scoped).
//
//   - A bearer token must hold that scope. A scope can't be skipped by sending a
//     session cookie as well: when a bearer header is present it alone decides.
//   - A session is the account itself and satisfies any scope.
//   - An operation with no scope refuses everyone, so forgetting to declare one
//     can't open a route.
//
// Routes that act on the account (the account itself, tokens, recovery codes) do
// not use this: they use sessionAuthMiddleware, which a token can never pass.
func featureAuthMiddleware(api huma.API, sessions gosession.Authenticator, tokens token.Authenticator, auditLog audit.Logger) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		required, _ := ctx.Operation().Metadata[scopeKey].(string)
		if required == "" {
			_ = huma.WriteErr(api, ctx, http.StatusInternalServerError, "internal error")
			return
		}

		if plaintext, ok := bearerToken(ctx.Header("Authorization")); ok {
			authenticateToken(api, ctx, next, tokens, auditLog, plaintext, required)
			return
		}

		sessionToken := cookieValue(ctx, gosession.CookieName)
		if sessionToken == "" {
			_ = huma.WriteErr(api, ctx, http.StatusUnauthorized, "missing credentials")
			return
		}
		user, err := sessions.Authenticate(ctx.Context(), sessionToken)
		if err != nil {
			if errors.Is(err, gosession.ErrInvalidSession) {
				_ = huma.WriteErr(api, ctx, http.StatusUnauthorized, "invalid or expired session")
				return
			}
			_ = huma.WriteErr(api, ctx, http.StatusInternalServerError, "internal error")
			return
		}
		next(huma.WithContext(ctx, gosession.WithAuth(ctx.Context(), user)))
	}
}

func authenticateToken(api huma.API, ctx huma.Context, next func(huma.Context), tokens token.Authenticator, auditLog audit.Logger, plaintext, required string) {
	// A string without the prefix can't be one of ours: no lookup.
	var (
		mt  model.MachineToken
		err = token.ErrInvalidToken
	)
	if strings.HasPrefix(plaintext, token.Prefix) {
		mt, err = tokens.Authenticate(ctx.Context(), plaintext)
	}
	if err != nil {
		if errors.Is(err, token.ErrInvalidToken) {
			// Never the token itself, not even part of it.
			audit.Record(ctx.Context(), auditLog, audit.Event{
				Actor: audit.Anonymous(), Action: audit.TokenAuthFailed, ResourceType: "token",
			})
			ctx.SetHeader("WWW-Authenticate", "Bearer")
			_ = huma.WriteErr(api, ctx, http.StatusUnauthorized, "invalid, expired or revoked token")
			return
		}
		_ = huma.WriteErr(api, ctx, http.StatusInternalServerError, "internal error")
		return
	}
	if !token.Has(mt.Scopes, required) {
		audit.Record(ctx.Context(), auditLog, audit.Event{
			Actor: audit.Token(mt.ID), Action: audit.AccessDenied, ResourceType: "token", ResourceID: mt.ID,
			Details: map[string]string{"scope": required, "operation": ctx.Operation().OperationID},
		})
		_ = huma.WriteErr(api, ctx, http.StatusForbidden, "this token lacks the "+required+" scope")
		return
	}
	next(huma.WithContext(ctx, token.WithAuth(ctx.Context(), mt)))
}

// bearerToken extracts the token from an "Authorization: Bearer <token>" header.
func bearerToken(header string) (string, bool) {
	const prefix = "bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	tok := strings.TrimSpace(header[len(prefix):])
	return tok, tok != ""
}
