package token_test

import (
	"strings"
	"testing"

	"github.com/voidgrid/voidgrid-management/internal/auth/token"
)

func TestGenerateGivesDistinctPrefixedTokens(t *testing.T) {
	a, err := token.Generate()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := token.Generate()
	if !strings.HasPrefix(a, "vgm_tok_") || a == b {
		t.Fatalf("tokens %q and %q: want distinct, vgm_tok_ prefixed", a, b)
	}
	if len(a) < len("vgm_tok_")+43 { // 256 bits, base64url
		t.Errorf("token %q is shorter than 256 bits of entropy", a)
	}
}

func TestHas(t *testing.T) {
	tests := []struct {
		name     string
		held     []string
		required string
		want     bool
	}{
		{"the same scope", []string{"audit:read"}, "audit:read", true},
		{"write includes read", []string{"stack:write"}, "stack:read", true},
		{"read does not include write", []string{"stack:read"}, "stack:write", false},
		{"another feature's write", []string{"stack:write"}, "audit:read", false},
		{"write of a longer feature name is not a match", []string{"stacks:write"}, "stack:read", false},
		{"nothing implies exec", []string{"stack:write", "audit:read"}, "exec", false},
		{"exec on its own", []string{"exec"}, "exec", true},
		{"exec grants no read", []string{"exec"}, "audit:read", false},
		{"no scopes", nil, "audit:read", false},
		{"an empty requirement matches nothing", []string{"audit:read"}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := token.Has(tt.held, tt.required); got != tt.want {
				t.Errorf("Has(%v, %q) = %v, want %v", tt.held, tt.required, got, tt.want)
			}
		})
	}
}

func TestValidScopesAreTheRegisteredOnes(t *testing.T) {
	for _, s := range []string{"audit:read", "stack:read", "exec"} {
		if !token.Valid(s) {
			t.Errorf("Valid(%q) = false", s)
		}
	}
	for _, s := range []string{"", "audit", "audit:write", "stack:write", "audit:read ", "*", "admin", "EXEC"} {
		if token.Valid(s) {
			t.Errorf("Valid(%q) = true", s)
		}
	}
	infos := token.Scopes()
	if len(infos) != 3 || infos[0].Name != "audit:read" || infos[1].Name != "exec" || infos[2].Name != "stack:read" || infos[0].Description == "" {
		t.Errorf("Scopes() = %+v", infos)
	}
}
