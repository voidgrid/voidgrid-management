package model

import "time"

// MachineToken is a credential for a script, an AI client or another service. It
// carries a set of scopes (see the token package) and nothing else: it has no
// account, so it can never reach the routes that act on the account itself.
type MachineToken struct {
	ID          int64
	Description string
	// Scopes are the scopes it was created with, sorted.
	Scopes     []string
	CreatedAt  time.Time
	ExpiresAt  *time.Time
	RevokedAt  *time.Time
	LastUsedAt *time.Time
}
