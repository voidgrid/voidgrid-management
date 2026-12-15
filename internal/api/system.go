package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/voidgrid/voidgrid-management/internal/version"
)

// VersionOutput is the body of GET /api/v1/version.
type VersionOutput struct {
	Body struct {
		Version string `json:"version" doc:"Release tag the running binary was built from, or \"dev\"." example:"v0.0.1"`
	}
}

// RegisterSystem registers the operations about the app itself.
func RegisterSystem(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "get-version",
		Method:      http.MethodGet,
		Path:        "/version",
		Summary:     "Get the running version",
		Tags:        []string{"system"},
	}, func(_ context.Context, _ *struct{}) (*VersionOutput, error) {
		out := &VersionOutput{}
		out.Body.Version = version.Version
		return out, nil
	})
}
