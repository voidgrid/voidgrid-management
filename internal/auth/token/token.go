// Package token implements machine-token authentication: generating the
// high-entropy bearer tokens that scripts and AI clients use, the scopes that
// say what each one may do, and the check the API runs on every request.
//
// Scopes are per feature and by read or write: "<feature>:read" and
// "<feature>:write", where write includes read. "exec" (a shell in a container)
// stands apart and is never part of read or write, so a token only has it when it
// was asked for by name (design A10, S9).
package token

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/voidgrid/voidgrid-management/internal/crypto"
	"github.com/voidgrid/voidgrid-management/internal/model"
)

// Prefix is prepended to every generated token so that tokens are recognizable at
// a glance (in logs, in accidental commits, by secret scanners) as management's.
const Prefix = "vgm_tok_"

// Generate returns a new random bearer token in the form "vgm_tok_<base64url>".
func Generate() (string, error) {
	return crypto.GenerateOpaqueToken(Prefix)
}

// Scope names. Each feature adds its own when it is built.
const (
	// AuditRead reads the audit log.
	AuditRead = "audit:read"
	// StackRead reads the stacks and their containers' state.
	StackRead = "stack:read"
	// Exec opens a shell in a container. It is never implied by another scope.
	Exec = "exec"
)

// registry is every scope a token can be created with, and what it allows.
var registry = map[string]string{
	AuditRead: "Read the audit log.",
	StackRead: "List stacks and the state of their containers.",
	Exec:      "Open a shell in a container. Never part of read or write.",
}

// Valid reports whether scope is one a token can be created with.
func Valid(scope string) bool {
	_, ok := registry[scope]
	return ok
}

// Scopes returns every valid scope with its description, sorted by name.
func Scopes() []ScopeInfo {
	out := make([]ScopeInfo, 0, len(registry))
	for name, desc := range registry {
		out = append(out, ScopeInfo{Name: name, Description: desc})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ScopeInfo is a scope and what it allows.
type ScopeInfo struct {
	Name        string
	Description string
}

// Has reports whether held satisfies required: the same scope, or, for a
// "<feature>:read" requirement, "<feature>:write". Nothing implies "exec".
func Has(held []string, required string) bool {
	for _, s := range held {
		if s == required {
			return true
		}
	}
	if feature, ok := strings.CutSuffix(required, ":read"); ok {
		for _, s := range held {
			if s == feature+":write" {
				return true
			}
		}
	}
	return false
}

// ErrInvalidToken is returned by an Authenticator when the presented token
// doesn't exist, is revoked, or has expired. The API maps it to 401; any other
// error is an internal failure (500), so a storage error is never mistaken for
// "bad credentials" by a caller probing the API.
var ErrInvalidToken = errors.New("token: invalid, expired, or revoked")

// Authenticator validates a plaintext bearer token and returns the token it
// identifies.
type Authenticator interface {
	Authenticate(ctx context.Context, plaintext string) (model.MachineToken, error)
}

type contextKey int

const tokenContextKey contextKey = iota

// FromContext returns the machine token the request authenticated with, if it did.
func FromContext(ctx context.Context) (model.MachineToken, bool) {
	t, ok := ctx.Value(tokenContextKey).(model.MachineToken)
	return t, ok
}

// WithAuth returns a copy of ctx carrying the authenticated machine token.
func WithAuth(ctx context.Context, t model.MachineToken) context.Context {
	return context.WithValue(ctx, tokenContextKey, t)
}
