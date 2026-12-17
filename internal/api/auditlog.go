package api

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/voidgrid/voidgrid-management/internal/auth/token"
	"github.com/voidgrid/voidgrid-management/internal/storage"
)

// AuditLister reads the audit log.
type AuditLister interface {
	List(ctx context.Context, f storage.AuditFilter) ([]storage.AuditEntry, error)
}

// AuditHandler serves the audit log.
type AuditHandler struct {
	log AuditLister
}

// NewAuditHandler returns a handler reading from log.
func NewAuditHandler(log AuditLister) *AuditHandler { return &AuditHandler{log: log} }

// RegisterAudit registers the audit log operations. The group passed in must
// already authenticate with featureAuthMiddleware.
func RegisterAudit(api huma.API, h *AuditHandler) {
	huma.Register(api, scoped(huma.Operation{
		OperationID: "list-audit",
		Method:      http.MethodGet,
		Path:        "/audit",
		Summary:     "List audit log entries, newest first",
		Description: "To read further back, pass the id of the last entry returned as before_id. " +
			"Details never hold secret values, passwords, tokens or codes.",
		Tags: []string{"audit"},
	}, token.AuditRead), h.List)
}

// ListAuditInput filters and pages the log.
type ListAuditInput struct {
	Action   string `query:"action" doc:"Only entries with this action."`
	BeforeID int64  `query:"before_id" minimum:"1" doc:"Only entries older than this id."`
	Limit    int    `query:"limit" minimum:"1" maximum:"500" default:"100"`
}

// AuditEntryView is one audit entry.
type AuditEntryView struct {
	ID           int64             `json:"id"`
	At           time.Time         `json:"at"`
	ActorType    string            `json:"actor_type" enum:"user,token,anonymous,system"`
	ActorID      int64             `json:"actor_id"`
	ActorName    string            `json:"actor_name" doc:"The account's name, or a token's description. Empty for anonymous and system."`
	Action       string            `json:"action"`
	ResourceType string            `json:"resource_type"`
	ResourceID   int64             `json:"resource_id"`
	Details      map[string]string `json:"details"`
}

// ListAuditOutput lists entries.
type ListAuditOutput struct {
	Body struct {
		Entries []AuditEntryView `json:"entries"`
	}
}

// List returns the entries matching the filter.
func (h *AuditHandler) List(ctx context.Context, in *ListAuditInput) (*ListAuditOutput, error) {
	entries, err := h.log.List(ctx, storage.AuditFilter{Action: in.Action, BeforeID: in.BeforeID, Limit: in.Limit})
	if err != nil {
		return nil, huma.Error500InternalServerError("internal error", err)
	}
	out := &ListAuditOutput{}
	out.Body.Entries = make([]AuditEntryView, 0, len(entries))
	for _, e := range entries {
		out.Body.Entries = append(out.Body.Entries, AuditEntryView(e))
	}
	return out, nil
}
