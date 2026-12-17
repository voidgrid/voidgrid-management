package storage_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/voidgrid/voidgrid-management/internal/auth/token"
	"github.com/voidgrid/voidgrid-management/internal/storage"
)

func TestTokenCreateStoresOnlyTheHashAndAuthenticates(t *testing.T) {
	db := newTestDB(t)
	repo := storage.NewTokenRepo(db)
	ctx := context.Background()

	plain, mt, err := repo.Create(ctx, "nightly check", []string{"exec", "audit:read"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(plain, "vgm_tok_") || mt.ID == 0 || mt.Description != "nightly check" {
		t.Fatalf("Create = %q, %+v", plain, mt)
	}
	if strings.Join(mt.Scopes, ",") != "audit:read,exec" {
		t.Errorf("scopes = %v, want sorted audit:read,exec", mt.Scopes)
	}

	// The plaintext appears nowhere in the database.
	var hits int
	row := db.SQL().QueryRowContext(ctx, `SELECT count(*) FROM machine_tokens WHERE token_hash = ? OR description = ?`, plain, plain)
	if err := row.Scan(&hits); err != nil || hits != 0 {
		t.Fatalf("plaintext token found in the table: %d, %v", hits, err)
	}

	got, err := repo.Authenticate(ctx, plain)
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if got.ID != mt.ID || strings.Join(got.Scopes, ",") != "audit:read,exec" || got.LastUsedAt == nil {
		t.Errorf("Authenticate = %+v", got)
	}
}

func TestTokenAuthenticateRefusesUnknownRevokedAndExpired(t *testing.T) {
	db := newTestDB(t)
	repo := storage.NewTokenRepo(db)
	ctx := context.Background()

	if _, err := repo.Authenticate(ctx, "vgm_tok_nope"); !errors.Is(err, token.ErrInvalidToken) {
		t.Errorf("unknown token: %v, want ErrInvalidToken", err)
	}

	revoked, mt, _ := repo.Create(ctx, "r", []string{"audit:read"}, nil)
	if err := repo.Revoke(ctx, mt.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Authenticate(ctx, revoked); !errors.Is(err, token.ErrInvalidToken) {
		t.Errorf("revoked token: %v, want ErrInvalidToken", err)
	}

	past := time.Now().Add(-time.Minute)
	expired, _, err := repo.Create(ctx, "e", []string{"audit:read"}, &past)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Authenticate(ctx, expired); !errors.Is(err, token.ErrInvalidToken) {
		t.Errorf("expired token: %v, want ErrInvalidToken", err)
	}

	future := time.Now().Add(time.Hour)
	live, mt2, _ := repo.Create(ctx, "l", []string{"audit:read"}, &future)
	if mt2.ExpiresAt == nil {
		t.Fatal("expiry was not stored")
	}
	if _, err := repo.Authenticate(ctx, live); err != nil {
		t.Errorf("token that has not expired yet: %v", err)
	}
}

func TestTokenRevokeIsIdempotentAndKnowsUnknownIDs(t *testing.T) {
	db := newTestDB(t)
	repo := storage.NewTokenRepo(db)
	ctx := context.Background()
	_, mt, _ := repo.Create(ctx, "x", []string{"audit:read"}, nil)

	if err := repo.Revoke(ctx, mt.ID); err != nil {
		t.Fatal(err)
	}
	first, _ := repo.Get(ctx, mt.ID)
	if first.RevokedAt == nil {
		t.Fatal("not revoked")
	}
	if err := repo.Revoke(ctx, mt.ID); err != nil {
		t.Fatalf("second revoke: %v", err)
	}
	second, _ := repo.Get(ctx, mt.ID)
	if !second.RevokedAt.Equal(*first.RevokedAt) {
		t.Errorf("revoking again moved revoked_at from %v to %v", first.RevokedAt, second.RevokedAt)
	}
	if err := repo.Revoke(ctx, 9999); !errors.Is(err, storage.ErrTokenNotFound) {
		t.Errorf("unknown id: %v, want ErrTokenNotFound", err)
	}
	if _, err := repo.Get(ctx, 9999); !errors.Is(err, storage.ErrTokenNotFound) {
		t.Errorf("Get unknown id: %v, want ErrTokenNotFound", err)
	}
}

func TestTokenListIsNewestFirstWithScopesAndKeepsRevokedOnes(t *testing.T) {
	db := newTestDB(t)
	repo := storage.NewTokenRepo(db)
	ctx := context.Background()

	if list, err := repo.List(ctx); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("empty List = %v, %v; want an empty, non-nil slice", list, err)
	}
	_, a, _ := repo.Create(ctx, "first", []string{"audit:read"}, nil)
	_, b, _ := repo.Create(ctx, "second", []string{"exec"}, nil)
	_ = repo.Revoke(ctx, a.ID)

	list, err := repo.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("List = %v, %v", list, err)
	}
	if list[0].ID != b.ID || list[1].ID != a.ID {
		t.Errorf("order = %d, %d; want newest first", list[0].ID, list[1].ID)
	}
	if list[0].Scopes[0] != "exec" || list[1].Scopes[0] != "audit:read" || list[1].RevokedAt == nil {
		t.Errorf("List = %+v", list)
	}
}

func TestTokenLastUsedIsWrittenAtMostOncePerMinute(t *testing.T) {
	db := newTestDB(t)
	repo := storage.NewTokenRepo(db)
	ctx := context.Background()
	plain, mt, _ := repo.Create(ctx, "busy", []string{"audit:read"}, nil)

	if got, _ := repo.Get(ctx, mt.ID); got.LastUsedAt != nil {
		t.Fatalf("a new token has last_used_at %v", got.LastUsedAt)
	}
	if _, err := repo.Authenticate(ctx, plain); err != nil {
		t.Fatal(err)
	}
	first, _ := repo.Get(ctx, mt.ID)
	if first.LastUsedAt == nil {
		t.Fatal("last_used_at not set by the first use")
	}
	if _, err := repo.Authenticate(ctx, plain); err != nil {
		t.Fatal(err)
	}
	if again, _ := repo.Get(ctx, mt.ID); !again.LastUsedAt.Equal(*first.LastUsedAt) {
		t.Errorf("a second use inside a minute rewrote last_used_at: %v -> %v", first.LastUsedAt, again.LastUsedAt)
	}

	// An old value is refreshed.
	rawExec(t, db, `UPDATE machine_tokens SET last_used_at = '2020-01-01T00:00:00.000Z' WHERE id = ?`, mt.ID)
	if _, err := repo.Authenticate(ctx, plain); err != nil {
		t.Fatal(err)
	}
	if later, _ := repo.Get(ctx, mt.ID); later.LastUsedAt.Year() < 2026 {
		t.Errorf("a use after a long gap left last_used_at at %v", later.LastUsedAt)
	}
}

func TestDeletingATokenRemovesItsScopes(t *testing.T) {
	db := newTestDB(t)
	repo := storage.NewTokenRepo(db)
	_, mt, _ := repo.Create(context.Background(), "x", []string{"audit:read", "exec"}, nil)
	rawExec(t, db, `DELETE FROM machine_tokens WHERE id = ?`, mt.ID)
	var n int
	if err := db.SQL().QueryRow(`SELECT count(*) FROM machine_token_scopes`).Scan(&n); err != nil || n != 0 {
		t.Errorf("scope rows left after deleting the token: %d, %v", n, err)
	}
}

func TestAuditListNamesATokenActorByItsDescription(t *testing.T) {
	db := newTestDB(t)
	tokens := storage.NewTokenRepo(db)
	auditRepo := storage.NewAuditRepo(db)
	ctx := context.Background()
	_, mt, _ := tokens.Create(ctx, "backup script", []string{"audit:read"}, nil)
	rawExec(t, db, `INSERT INTO audit_log (actor_type, actor_id, action, resource_type, metadata, created_at)
		VALUES ('token', ?, 'access_denied', 'token', '{}', '2026-01-01T00:00:00.000Z')`, mt.ID)
	entries, err := auditRepo.List(ctx, storage.AuditFilter{})
	if err != nil || len(entries) != 1 || entries[0].ActorName != "backup script" {
		t.Fatalf("List = %+v, %v", entries, err)
	}
}
