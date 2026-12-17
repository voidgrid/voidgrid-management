package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/voidgrid/voidgrid-management/internal/auth/session"
	"github.com/voidgrid/voidgrid-management/internal/model"
	"github.com/voidgrid/voidgrid-management/internal/recovery"
)

// RecoveryCodesHandler shows and replaces the signed-in account's recovery codes.
type RecoveryCodesHandler struct {
	svc   *recovery.Service
	login *session.LoginService
}

// NewRecoveryCodesHandler returns a handler backed by svc. login re-checks the
// password and a fresh TOTP code before the codes are replaced.
func NewRecoveryCodesHandler(svc *recovery.Service, login *session.LoginService) *RecoveryCodesHandler {
	return &RecoveryCodesHandler{svc: svc, login: login}
}

// RegisterRecoveryCodes registers the recovery-code operations. The group passed
// in must already require a session.
func RegisterRecoveryCodes(api huma.API, h *RecoveryCodesHandler) {
	huma.Register(api, huma.Operation{
		OperationID: "get-recovery-codes",
		Method:      http.MethodGet,
		Path:        "/auth/recovery-codes",
		Summary:     "Count the unused recovery codes",
		Tags:        []string{"auth"},
		Security:    sessionOnly,
	}, h.Count)

	huma.Register(api, huma.Operation{
		OperationID: "regenerate-recovery-codes",
		Method:      http.MethodPost,
		Path:        "/auth/recovery-codes/regenerate",
		Summary:     "Replace the recovery codes with a new set",
		Description: "Needs the password and a current TOTP code again. Every earlier code stops working. " +
			"The new codes are shown only in this response. Password accounts only for now.",
		Tags:     []string{"auth"},
		Security: sessionOnly,
	}, h.Regenerate)
}

// RecoveryCodesCountOutput says how many codes are left.
type RecoveryCodesCountOutput struct {
	Body struct {
		Unused int `json:"unused"`
	}
}

// Count returns how many recovery codes are unused.
func (h *RecoveryCodesHandler) Count(ctx context.Context, _ *struct{}) (*RecoveryCodesCountOutput, error) {
	user, ok := session.FromContext(ctx)
	if !ok {
		return nil, huma.Error401Unauthorized("missing session")
	}
	n, err := h.svc.UnusedCodes(ctx, user.ID)
	if err != nil {
		return nil, huma.Error500InternalServerError("internal error", err)
	}
	out := &RecoveryCodesCountOutput{}
	out.Body.Unused = n
	return out, nil
}

// RegenerateInput re-authenticates the account.
type RegenerateInput struct {
	Body struct {
		Password string `json:"password"`
		TOTPCode string `json:"totp_code"`
	}
}

// RegenerateOutput carries the new codes, shown only here.
type RegenerateOutput struct {
	Body struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}
}

// Regenerate replaces the recovery codes after re-checking the account.
func (h *RecoveryCodesHandler) Regenerate(ctx context.Context, in *RegenerateInput) (*RegenerateOutput, error) {
	user, ok := session.FromContext(ctx)
	if !ok {
		return nil, huma.Error401Unauthorized("missing session")
	}
	if user.AuthMethod != model.AuthPasswordTOTP {
		return nil, huma.Error501NotImplemented("regenerating recovery codes isn't supported for OIDC accounts yet")
	}
	if err := h.login.Reauth(ctx, user.Username, in.Body.Password, in.Body.TOTPCode); err != nil {
		if errors.Is(err, session.ErrTooManyAttempts) {
			return nil, huma.Error429TooManyRequests("too many failed attempts, try again later")
		}
		return nil, huma.Error401Unauthorized("invalid password or TOTP code")
	}
	codes, err := h.svc.RegenerateCodes(ctx, user.ID, "password")
	if err != nil {
		return nil, huma.Error500InternalServerError("internal error", err)
	}
	out := &RegenerateOutput{}
	out.Body.RecoveryCodes = codes
	return out, nil
}
