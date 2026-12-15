package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
)

type fakeChecker struct{ complete bool }

func (f *fakeChecker) IsComplete(context.Context) (bool, error) { return f.complete, nil }

type okOutput struct{ Body struct{ OK bool } }

func gateAPI(t *testing.T, complete bool) humatest.TestAPI {
	t.Helper()
	_, a := humatest.New(t)
	a.UseMiddleware(setupGateMiddleware(a, &fakeChecker{complete: complete}))
	for _, id := range []string{"setup-status", "get-version", "setup-password-init", "other-operation"} {
		huma.Register(a, huma.Operation{OperationID: id, Method: http.MethodGet, Path: "/" + id},
			func(context.Context, *struct{}) (*okOutput, error) { return &okOutput{}, nil })
	}
	return a
}

func TestGateBeforeSetup(t *testing.T) {
	a := gateAPI(t, false)
	for path, want := range map[string]int{
		"/setup-status":        http.StatusOK,
		"/get-version":         http.StatusOK,
		"/setup-password-init": http.StatusOK,
		"/other-operation":     http.StatusServiceUnavailable,
	} {
		if got := a.Get(path).Code; got != want {
			t.Errorf("before setup, %s = %d, want %d", path, got, want)
		}
	}
}

func TestGateAfterSetup(t *testing.T) {
	a := gateAPI(t, true)
	for path, want := range map[string]int{
		"/setup-status":        http.StatusOK,
		"/get-version":         http.StatusOK,
		"/setup-password-init": http.StatusConflict,
		"/other-operation":     http.StatusOK,
	} {
		if got := a.Get(path).Code; got != want {
			t.Errorf("after setup, %s = %d, want %d", path, got, want)
		}
	}
}
