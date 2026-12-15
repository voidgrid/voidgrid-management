package api

import (
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	gosession "github.com/voidgrid/voidgrid-management/internal/auth/session"
)

// sessionAuthMiddleware requires a valid session cookie. Everything that acts
// on the account goes through it: only a signed-in human reaches those routes.
func sessionAuthMiddleware(api huma.API, sessionAuthr gosession.Authenticator) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		sessionToken := cookieValue(ctx, gosession.CookieName)
		if sessionToken == "" {
			_ = huma.WriteErr(api, ctx, http.StatusUnauthorized, "missing session")
			return
		}

		user, err := sessionAuthr.Authenticate(ctx.Context(), sessionToken)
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

// cookieValue extracts a cookie's value from the request's raw Cookie
// header using net/http's standard parser, which correctly handles
// multiple cookies and escaping that naive string splitting would not.
func cookieValue(ctx huma.Context, name string) string {
	raw := ctx.Header("Cookie")
	if raw == "" {
		return ""
	}
	req := http.Request{Header: http.Header{"Cookie": []string{raw}}}
	c, err := req.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}
