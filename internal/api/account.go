package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	gosession "github.com/voidgrid/voidgrid-management/internal/auth/session"
)

// MeOutput describes the signed-in account.
type MeOutput struct {
	Body struct {
		Username   string `json:"username" doc:"The account's name."`
		AuthMethod string `json:"auth_method" enum:"password_totp,oidc" doc:"How the account signs in."`
	}
}

// RegisterAccount registers the operations about the signed-in account. The
// group passed in must already require a session.
func RegisterAccount(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-me",
		Method:      http.MethodGet,
		Path:        "/auth/me",
		Summary:     "Get the signed-in account",
		Tags:        []string{"auth"},
		Security:    sessionOnly,
	}, func(ctx context.Context, _ *struct{}) (*MeOutput, error) {
		user, ok := gosession.FromContext(ctx)
		if !ok {
			return nil, huma.Error401Unauthorized("missing session")
		}
		out := &MeOutput{}
		out.Body.Username = user.Username
		out.Body.AuthMethod = string(user.AuthMethod)
		return out, nil
	})
}
