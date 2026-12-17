package api

import (
	"context"
	"log"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/voidgrid/voidgrid-management/internal/auth/token"
	"github.com/voidgrid/voidgrid-management/internal/stack"
)

// StackReader reads the stacks in scope.
type StackReader interface {
	Stacks(ctx context.Context) ([]stack.Stack, error)
	Dirs() []string
}

// StacksHandler serves the read-only view of the host's stacks.
type StacksHandler struct {
	reader StackReader
}

// NewStacksHandler returns a handler reading from reader.
func NewStacksHandler(reader StackReader) *StacksHandler { return &StacksHandler{reader: reader} }

// RegisterStacks registers the stack operations. The group passed in must
// already authenticate with featureAuthMiddleware.
func RegisterStacks(api huma.API, h *StacksHandler) {
	huma.Register(api, scoped(huma.Operation{
		OperationID: "list-stacks",
		Method:      http.MethodGet,
		Path:        "/stacks",
		Summary:     "List the compose stacks",
		Description: "Stacks whose working directory is inside a defined stacks directory. " +
			"A stack that is fully down has no containers and is not listed.",
		Tags: []string{"stacks"},
	}, token.StackRead), h.List)

	huma.Register(api, scoped(huma.Operation{
		OperationID: "get-stack",
		Method:      http.MethodGet,
		Path:        "/stacks/{name}",
		Summary:     "Get one stack's services and containers",
		Tags:        []string{"stacks"},
	}, token.StackRead), h.Get)
}

// StackSummary is one stack in the list.
type StackSummary struct {
	Name       string `json:"name"`
	WorkingDir string `json:"working_dir" doc:"The directory on the host the stack was started from."`
	Status     string `json:"status" enum:"running,partial,stopped" doc:"Whether all, some or none of its containers run. Says nothing about health."`
	Running    int    `json:"running"`
	Total      int    `json:"total"`
	Unhealthy  int    `json:"unhealthy" doc:"Containers whose health check is failing."`
}

// ContainerView is one container.
type ContainerView struct {
	Name   string `json:"name"`
	Image  string `json:"image"`
	State  string `json:"state" doc:"Docker's state, such as running or exited."`
	Health string `json:"health" enum:",healthy,unhealthy,starting" doc:"Empty when there is no health check or the container isn't running."`
}

// ServiceView is one compose service.
type ServiceView struct {
	Name       string          `json:"name"`
	Containers []ContainerView `json:"containers"`
}

func summaryOf(s stack.Stack) StackSummary {
	running, total := s.Counts()
	out := StackSummary{Name: s.Name, WorkingDir: s.WorkingDir, Status: s.Status(), Running: running, Total: total}
	for _, svc := range s.Services {
		for _, c := range svc.Containers {
			if c.Health == "unhealthy" {
				out.Unhealthy++
			}
		}
	}
	return out
}

// ListStacksOutput lists the stacks.
type ListStacksOutput struct {
	Body struct {
		StackDirs []string       `json:"stack_dirs" doc:"The defined stacks directories. With none, no stack is listed."`
		Stacks    []StackSummary `json:"stacks"`
	}
}

// List returns every stack in scope.
func (h *StacksHandler) List(ctx context.Context, _ *struct{}) (*ListStacksOutput, error) {
	stacks, err := h.read(ctx)
	if err != nil {
		return nil, err
	}
	out := &ListStacksOutput{}
	out.Body.StackDirs = h.reader.Dirs()
	out.Body.Stacks = make([]StackSummary, 0, len(stacks))
	for _, s := range stacks {
		out.Body.Stacks = append(out.Body.Stacks, summaryOf(s))
	}
	return out, nil
}

// GetStackInput names a stack.
type GetStackInput struct {
	Name string `path:"name" doc:"The compose project name."`
}

// GetStackOutput is one stack in detail.
type GetStackOutput struct {
	Body struct {
		StackSummary
		Services []ServiceView `json:"services"`
	}
}

// Get returns one stack.
func (h *StacksHandler) Get(ctx context.Context, in *GetStackInput) (*GetStackOutput, error) {
	stacks, err := h.read(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range stacks {
		if s.Name != in.Name {
			continue
		}
		out := &GetStackOutput{}
		out.Body.StackSummary = summaryOf(s)
		out.Body.Services = make([]ServiceView, 0, len(s.Services))
		for _, svc := range s.Services {
			view := ServiceView{Name: svc.Name, Containers: make([]ContainerView, 0, len(svc.Containers))}
			for _, c := range svc.Containers {
				view.Containers = append(view.Containers, ContainerView(c))
			}
			out.Body.Services = append(out.Body.Services, view)
		}
		return out, nil
	}
	return nil, huma.Error404NotFound("no stack with that name")
}

// read lists the stacks. The daemon's error goes to the log, not the caller: it
// can name host paths.
func (h *StacksHandler) read(ctx context.Context) ([]stack.Stack, error) {
	stacks, err := h.reader.Stacks(ctx)
	if err != nil {
		log.Printf("stacks: %v", err)
		return nil, huma.Error503ServiceUnavailable("can't read from Docker; see the server log")
	}
	return stacks, nil
}
