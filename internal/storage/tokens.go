package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/voidgrid/voidgrid-management/internal/auth/token"
	"github.com/voidgrid/voidgrid-management/internal/crypto"
	"github.com/voidgrid/voidgrid-management/internal/model"
)

// ErrTokenNotFound is returned when no machine token has the id given.
var ErrTokenNotFound = errors.New("storage: machine token not found")

// lastUsedGranularity is how often a busy token's last_used_at is written. A
// client that polls would otherwise queue a synced write behind every request.
const lastUsedGranularity = time.Minute

// TokenRepo provides access to machine tokens and their scopes. It implements
// token.Authenticator.
type TokenRepo struct {
	db *DB
}

// NewTokenRepo returns a TokenRepo backed by db.
func NewTokenRepo(db *DB) *TokenRepo {
	return &TokenRepo{db: db}
}

const tokenColumns = `id, description, created_at, expires_at, revoked_at, last_used_at`

// Create generates a new machine token with the given scopes, stores only its
// hash, and returns the plaintext (shown to the caller exactly once) with its
// stored metadata. Scopes must already have been checked with token.Valid.
func (r *TokenRepo) Create(ctx context.Context, description string, scopes []string, expiresAt *time.Time) (plaintext string, mt model.MachineToken, err error) {
	plaintext, err = token.Generate()
	if err != nil {
		return "", model.MachineToken{}, err
	}
	hash := crypto.HashToken(plaintext)
	var expires interface{}
	if expiresAt != nil {
		expires = formatTimestamp(*expiresAt)
	}
	stmts := []Statement{{
		Query:     `INSERT INTO machine_tokens (token_hash, description, expires_at, created_at) VALUES (?, ?, ?, ?)`,
		Arguments: []interface{}{hash, description, expires, nowTimestamp()},
	}}
	for _, s := range scopes {
		stmts = append(stmts, Statement{
			Query:     `INSERT INTO machine_token_scopes (token_id, scope) SELECT id, ? FROM machine_tokens WHERE token_hash = ?`,
			Arguments: []interface{}{s, hash},
		})
	}
	results, err := r.db.write(ctx, stmts)
	if err := writeErrAll("create machine token", results, err); err != nil {
		return "", model.MachineToken{}, err
	}
	mt, err = r.Get(ctx, results[0].LastInsertID)
	if err != nil {
		return "", model.MachineToken{}, err
	}
	return plaintext, mt, nil
}

// Authenticate implements token.Authenticator: it hashes plaintext, looks up the
// matching token, rejects it if revoked or expired, notes that it was used, and
// returns it with its scopes.
func (r *TokenRepo) Authenticate(ctx context.Context, plaintext string) (model.MachineToken, error) {
	qr, err := r.db.queryOne(ctx, Statement{
		Query:     `SELECT ` + tokenColumns + ` FROM machine_tokens WHERE token_hash = ?`,
		Arguments: []interface{}{crypto.HashToken(plaintext)},
	})
	if err != nil {
		return model.MachineToken{}, fmt.Errorf("storage: authenticate token: %w", err)
	}
	if !qr.Next() {
		return model.MachineToken{}, token.ErrInvalidToken
	}
	mt, err := scanMachineToken(qr)
	if err != nil {
		return model.MachineToken{}, err
	}
	now := time.Now()
	if mt.RevokedAt != nil || (mt.ExpiresAt != nil && !mt.ExpiresAt.After(now)) {
		return model.MachineToken{}, token.ErrInvalidToken
	}
	if mt.Scopes, err = r.scopes(ctx, mt.ID); err != nil {
		return model.MachineToken{}, err
	}

	if mt.LastUsedAt == nil || now.Sub(*mt.LastUsedAt) >= lastUsedGranularity {
		results, err := r.db.write(ctx, []Statement{{
			Query: `UPDATE machine_tokens SET last_used_at = ? WHERE id = ?`, Arguments: []interface{}{formatTimestamp(now), mt.ID},
		}})
		if err := writeErr("record token use", results, err); err != nil {
			return model.MachineToken{}, err
		}
		mt.LastUsedAt = &now
	}
	return mt, nil
}

// Get returns the token with id, or ErrTokenNotFound.
func (r *TokenRepo) Get(ctx context.Context, id int64) (model.MachineToken, error) {
	qr, err := r.db.queryOne(ctx, Statement{
		Query: `SELECT ` + tokenColumns + ` FROM machine_tokens WHERE id = ?`, Arguments: []interface{}{id},
	})
	if err != nil {
		return model.MachineToken{}, fmt.Errorf("storage: get token: %w", err)
	}
	if !qr.Next() {
		return model.MachineToken{}, ErrTokenNotFound
	}
	mt, err := scanMachineToken(qr)
	if err != nil {
		return model.MachineToken{}, err
	}
	mt.Scopes, err = r.scopes(ctx, id)
	return mt, err
}

// List returns every token, revoked and expired ones included, newest first.
func (r *TokenRepo) List(ctx context.Context) ([]model.MachineToken, error) {
	qr, err := r.db.queryOne(ctx, Statement{Query: `SELECT ` + tokenColumns + ` FROM machine_tokens ORDER BY id DESC`})
	if err != nil {
		return nil, fmt.Errorf("storage: list tokens: %w", err)
	}
	tokens := []model.MachineToken{}
	for qr.Next() {
		mt, err := scanMachineToken(qr)
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, mt)
	}
	for i := range tokens {
		if tokens[i].Scopes, err = r.scopes(ctx, tokens[i].ID); err != nil {
			return nil, err
		}
	}
	return tokens, nil
}

// Revoke marks a token revoked; it can never authenticate again. Revoking one
// that is already revoked is not an error. It returns ErrTokenNotFound for an
// id that doesn't exist.
func (r *TokenRepo) Revoke(ctx context.Context, id int64) error {
	if _, err := r.Get(ctx, id); err != nil {
		return err
	}
	results, err := r.db.write(ctx, []Statement{{
		Query:     `UPDATE machine_tokens SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`,
		Arguments: []interface{}{nowTimestamp(), id},
	}})
	return writeErr("revoke token", results, err)
}

func (r *TokenRepo) scopes(ctx context.Context, id int64) ([]string, error) {
	qr, err := r.db.queryOne(ctx, Statement{
		Query: `SELECT scope FROM machine_token_scopes WHERE token_id = ?`, Arguments: []interface{}{id},
	})
	if err != nil {
		return nil, fmt.Errorf("storage: token scopes: %w", err)
	}
	scopes := []string{}
	for qr.Next() {
		var s string
		if err := qr.Scan(&s); err != nil {
			return nil, fmt.Errorf("storage: scan token scope: %w", err)
		}
		scopes = append(scopes, s)
	}
	sort.Strings(scopes)
	return scopes, nil
}

func scanMachineToken(qr *QueryResult) (model.MachineToken, error) {
	var (
		mt                           model.MachineToken
		createdRaw                   string
		expiresRaw, revokedRaw, used sql.NullString
	)
	if err := qr.Scan(&mt.ID, &mt.Description, &createdRaw, &expiresRaw, &revokedRaw, &used); err != nil {
		return model.MachineToken{}, fmt.Errorf("storage: scan token: %w", err)
	}
	var err error
	if mt.CreatedAt, err = parseTimestamp(createdRaw); err != nil {
		return model.MachineToken{}, fmt.Errorf("storage: parse token created_at: %w", err)
	}
	if mt.ExpiresAt, err = parseNullableTimestamp(expiresRaw.String, expiresRaw.Valid); err != nil {
		return model.MachineToken{}, fmt.Errorf("storage: parse token expires_at: %w", err)
	}
	if mt.RevokedAt, err = parseNullableTimestamp(revokedRaw.String, revokedRaw.Valid); err != nil {
		return model.MachineToken{}, fmt.Errorf("storage: parse token revoked_at: %w", err)
	}
	if mt.LastUsedAt, err = parseNullableTimestamp(used.String, used.Valid); err != nil {
		return model.MachineToken{}, fmt.Errorf("storage: parse token last_used_at: %w", err)
	}
	return mt, nil
}
