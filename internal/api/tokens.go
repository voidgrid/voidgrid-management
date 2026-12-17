package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/voidgrid/voidgrid-management/internal/audit"
	"github.com/voidgrid/voidgrid-management/internal/auth/session"
	"github.com/voidgrid/voidgrid-management/internal/auth/token"
	"github.com/voidgrid/voidgrid-management/internal/model"
	"github.com/voidgrid/voidgrid-management/internal/storage"
)

// TokenStore is the subset of token storage the handler needs.
type TokenStore interface {
	Create(ctx context.Context, description string, scopes []string, expiresAt *time.Time) (string, model.MachineToken, error)
	List(ctx context.Context) ([]model.MachineToken, error)
	Revoke(ctx context.Context, id int64) error
}

// TokensHandler creates, lists and revokes machine tokens. Only a signed-in
// person reaches it: a token can never create or revoke tokens, so a leaked one
// can't mint a copy that outlives its own revocation (design A10).
type TokensHandler struct {
	store TokenStore
	login *session.LoginService
	audit audit.Logger
}

// NewTokensHandler returns a handler backed by store. login re-checks the
// password and a fresh TOTP code before a token is created.
func NewTokensHandler(store TokenStore, login *session.LoginService, auditLog audit.Logger) *TokensHandler {
	return &TokensHandler{store: store, login: login, audit: auditLog}
}

// RegisterTokens registers the token operations. The group passed in must already
// require a session.
func RegisterTokens(api huma.API, h *TokensHandler) {
	huma.Register(api, huma.Operation{
		OperationID: "list-token-scopes",
		Method:      http.MethodGet,
		Path:        "/tokens/scopes",
		Summary:     "List the scopes a token can be given",
		Tags:        []string{"tokens"},
		Security:    sessionOnly,
	}, h.Scopes)

	huma.Register(api, huma.Operation{
		OperationID: "list-tokens",
		Method:      http.MethodGet,
		Path:        "/tokens",
		Summary:     "List machine tokens",
		Description: "Revoked and expired tokens are listed too. A token's value is never shown again after it is created.",
		Tags:        []string{"tokens"},
		Security:    sessionOnly,
	}, h.List)

	huma.Register(api, huma.Operation{
		OperationID: "create-token",
		Method:      http.MethodPost,
		Path:        "/tokens",
		Summary:     "Create a machine token",
		Description: "Needs the password and a current TOTP code again. The token is shown only in this response. " +
			"Password accounts only for now.",
		Tags:     []string{"tokens"},
		Security: sessionOnly,
	}, h.Create)

	huma.Register(api, huma.Operation{
		OperationID:   "revoke-token",
		Method:        http.MethodDelete,
		Path:          "/tokens/{id}",
		Summary:       "Revoke a machine token",
		Description:   "A revoked token stops working at once and can't be restored. Revoking one twice is not an error.",
		DefaultStatus: http.StatusNoContent,
		Tags:          []string{"tokens"},
		Security:      sessionOnly,
	}, h.Revoke)
}

// TokenView is a token as the API shows it: everything but its value.
type TokenView struct {
	ID          int64      `json:"id"`
	Description string     `json:"description"`
	Scopes      []string   `json:"scopes"`
	CreatedAt   time.Time  `json:"created_at"`
	ExpiresAt   *time.Time `json:"expires_at,omitempty"`
	RevokedAt   *time.Time `json:"revoked_at,omitempty"`
	LastUsedAt  *time.Time `json:"last_used_at,omitempty"`
}

func viewOf(t model.MachineToken) TokenView {
	return TokenView{
		ID: t.ID, Description: t.Description, Scopes: t.Scopes, CreatedAt: t.CreatedAt,
		ExpiresAt: t.ExpiresAt, RevokedAt: t.RevokedAt, LastUsedAt: t.LastUsedAt,
	}
}

// ScopeView is one scope a token can be given.
type ScopeView struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// ScopesOutput lists the scopes.
type ScopesOutput struct {
	Body struct {
		Scopes []ScopeView `json:"scopes"`
	}
}

// Scopes lists every scope a token can be created with.
func (h *TokensHandler) Scopes(_ context.Context, _ *struct{}) (*ScopesOutput, error) {
	out := &ScopesOutput{}
	out.Body.Scopes = []ScopeView{}
	for _, s := range token.Scopes() {
		out.Body.Scopes = append(out.Body.Scopes, ScopeView{Name: s.Name, Description: s.Description})
	}
	return out, nil
}

// TokensOutput lists tokens.
type TokensOutput struct {
	Body struct {
		Tokens []TokenView `json:"tokens"`
	}
}

// List returns every token.
func (h *TokensHandler) List(ctx context.Context, _ *struct{}) (*TokensOutput, error) {
	tokens, err := h.store.List(ctx)
	if err != nil {
		return nil, huma.Error500InternalServerError("internal error", err)
	}
	out := &TokensOutput{}
	out.Body.Tokens = make([]TokenView, 0, len(tokens))
	for _, t := range tokens {
		out.Body.Tokens = append(out.Body.Tokens, viewOf(t))
	}
	return out, nil
}

// CreateTokenInput names the token and re-authenticates the account.
type CreateTokenInput struct {
	Body struct {
		Description string     `json:"description" maxLength:"200" doc:"What the token is for, so it can be told apart in the list."`
		Scopes      []string   `json:"scopes" minItems:"1" doc:"What the token may do. See the list of scopes."`
		ExpiresAt   *time.Time `json:"expires_at,omitempty" doc:"When the token stops working. It never expires if left out."`
		Password    string     `json:"password"`
		TOTPCode    string     `json:"totp_code"`
	}
}

// CreateTokenOutput carries the new token's value, shown only here.
type CreateTokenOutput struct {
	Body struct {
		Token string `json:"token" doc:"The token. It is shown only in this response."`
		TokenView
	}
}

// Create makes a token after re-checking the account.
func (h *TokensHandler) Create(ctx context.Context, in *CreateTokenInput) (*CreateTokenOutput, error) {
	user, ok := session.FromContext(ctx)
	if !ok {
		return nil, huma.Error401Unauthorized("missing session")
	}
	if user.AuthMethod != model.AuthPasswordTOTP {
		return nil, huma.Error501NotImplemented("creating tokens isn't supported for OIDC accounts yet")
	}

	// Checked before the password, so a typo costs no failed attempt.
	scopes := slices.Clone(in.Body.Scopes)
	slices.Sort(scopes)
	scopes = slices.Compact(scopes)
	for _, s := range scopes {
		if !token.Valid(s) {
			return nil, huma.Error422UnprocessableEntity("unknown scope: " + s)
		}
	}
	if in.Body.ExpiresAt != nil && !in.Body.ExpiresAt.After(time.Now()) {
		return nil, huma.Error422UnprocessableEntity("expires_at must be in the future")
	}

	if err := h.login.Reauth(ctx, user.Username, in.Body.Password, in.Body.TOTPCode); err != nil {
		if errors.Is(err, session.ErrTooManyAttempts) {
			return nil, huma.Error429TooManyRequests("too many failed attempts, try again later")
		}
		return nil, huma.Error401Unauthorized("invalid password or TOTP code")
	}

	plaintext, mt, err := h.store.Create(ctx, in.Body.Description, scopes, in.Body.ExpiresAt)
	if err != nil {
		return nil, huma.Error500InternalServerError("internal error", err)
	}
	audit.Record(ctx, h.audit, audit.Event{
		Actor: audit.User(user.ID), Action: audit.TokenCreated, ResourceType: "token", ResourceID: mt.ID,
		Details: map[string]string{"description": mt.Description, "scopes": strings.Join(mt.Scopes, ",")},
	})

	out := &CreateTokenOutput{}
	out.Body.Token = plaintext
	out.Body.TokenView = viewOf(mt)
	return out, nil
}

// RevokeTokenInput names the token to revoke.
type RevokeTokenInput struct {
	ID int64 `path:"id" minimum:"1"`
}

// Revoke ends a token.
func (h *TokensHandler) Revoke(ctx context.Context, in *RevokeTokenInput) (*struct{}, error) {
	user, ok := session.FromContext(ctx)
	if !ok {
		return nil, huma.Error401Unauthorized("missing session")
	}
	if err := h.store.Revoke(ctx, in.ID); err != nil {
		if errors.Is(err, storage.ErrTokenNotFound) {
			return nil, huma.Error404NotFound("no token with id " + strconv.FormatInt(in.ID, 10))
		}
		return nil, huma.Error500InternalServerError("internal error", err)
	}
	audit.Record(ctx, h.audit, audit.Event{
		Actor: audit.User(user.ID), Action: audit.TokenRevoked, ResourceType: "token", ResourceID: in.ID,
	})
	return nil, nil //nolint:nilnil // a 204 has no body
}
