// Package app wires the storage, the services and the HTTP handler together.
package app

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/voidgrid/voidgrid-management/internal/api"
	"github.com/voidgrid/voidgrid-management/internal/audit"
	oidcclient "github.com/voidgrid/voidgrid-management/internal/auth/oidc"
	"github.com/voidgrid/voidgrid-management/internal/auth/recoverycode"
	"github.com/voidgrid/voidgrid-management/internal/auth/session"
	"github.com/voidgrid/voidgrid-management/internal/auth/totp"
	"github.com/voidgrid/voidgrid-management/internal/config"
	"github.com/voidgrid/voidgrid-management/internal/crypto"
	"github.com/voidgrid/voidgrid-management/internal/docker"
	"github.com/voidgrid/voidgrid-management/internal/model"
	"github.com/voidgrid/voidgrid-management/internal/recovery"
	"github.com/voidgrid/voidgrid-management/internal/server"
	"github.com/voidgrid/voidgrid-management/internal/setup"
	"github.com/voidgrid/voidgrid-management/internal/stack"
	"github.com/voidgrid/voidgrid-management/internal/storage"
)

// auditRetention is how long audit entries are kept.
const auditRetention = 14 * 24 * time.Hour

// App is the running application: its database and HTTP handler.
type App struct {
	// Handler serves everything.
	Handler http.Handler
	// SetupToken is the one-time token the setup wizard needs, or "" once
	// setup is complete. It is also printed to the log.
	SetupToken string

	db *storage.DB
}

// New loads the root key, opens the database, runs the migrations and wires up
// the services. ctx bounds the background work (the daily audit pruning).
func New(ctx context.Context, cfg config.Config) (*App, error) {
	rootKey, err := crypto.LoadRootKey(cfg.RootKeyPath)
	if err != nil {
		return nil, fmt.Errorf("load root key (run 'voidgrid-management keygen' first if this is a new deployment): %w", err)
	}

	db, err := storage.Open(cfg.DBPath)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := db.Migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("run migrations: %w", err)
	}
	if problems, err := db.CheckIntegrity(ctx); err != nil {
		log.Printf("database check could not run: %v", err)
	} else {
		for _, p := range problems {
			log.Printf("DATABASE PROBLEM: %s", p)
		}
	}

	auditRepo := storage.NewAuditRepo(db)
	userRepo := storage.NewUserRepo(db, rootKey)
	authConfigRepo := storage.NewAuthConfigRepo(db, rootKey)
	recoveryCodeRepo := storage.NewRecoveryCodeRepo(db)
	resetRepo := storage.NewResetRepo(db, rootKey)
	sessionRepo := storage.NewSessionRepo(db)
	tokenRepo := storage.NewTokenRepo(db)

	go pruneAuditLog(ctx, auditRepo)

	oidcProvider := loadOIDCProvider(authConfigRepo)

	setupToken, err := setupTokenIfNeeded(ctx, authConfigRepo)
	if err != nil {
		db.Close()
		return nil, err
	}

	wizard := &setup.Wizard{
		SetupToken:            setupToken,
		Users:                 userRepo,
		AuthConfig:            authConfigRepo,
		RecoveryCodes:         recoveryCodeRepo,
		GenerateTOTP:          totp.Generate,
		ValidateTOTP:          totp.Validate,
		HashPassword:          crypto.HashPassword,
		GenerateRecoveryCodes: recoverycode.Generate,
		HashRecoveryCode:      crypto.HashToken,
		Audit:                 auditRepo,
	}

	// 10 failures in 15 minutes locks sign-in (and, separately, recovery) out
	// until the 15 minutes are up.
	limiter := session.NewAttemptLimiter(10, 15*time.Minute)
	loginService := &session.LoginService{
		Users:          userRepo,
		Sessions:       sessionRepo,
		VerifyPassword: crypto.VerifyPassword,
		ValidateTOTP:   totp.Validate,
		Limiter:        limiter,
		Audit:          auditRepo,
	}
	recoveryService := recovery.NewService(userRepo, resetRepo, recoveryCodeRepo, limiter, auditRepo)

	apiRouter := api.NewRouter(api.Deps{
		SetupChecker: authConfigRepo,
		SessionAuth:  sessionRepo,
		SetupHandler: api.NewSetupHandler(wizard, oidcProvider),
		AuthHandler:  api.NewAuthHandler(loginService, sessionRepo, auditRepo),

		RecoverHandler:       api.NewRecoverHandler(recoveryService),
		RecoveryCodesHandler: api.NewRecoveryCodesHandler(recoveryService, loginService),
		TokensHandler:        api.NewTokensHandler(tokenRepo, loginService, auditRepo),
		AuditHandler:         api.NewAuditHandler(auditRepo),
		StacksHandler:        api.NewStacksHandler(stack.NewReader(docker.New(cfg.DockerSocket), cfg.StackDirs)),
		TokenAuth:            tokenRepo,
		AuditLog:             auditRepo,
	})

	return &App{
		Handler:    server.Handler(apiRouter, cfg.HTTPAllowedNets),
		SetupToken: setupToken,
		db:         db,
	}, nil
}

// Close closes the database, which checkpoints its write-ahead log.
func (a *App) Close() { a.db.Close() }

// setupTokenIfNeeded generates the one-time setup token while setup is
// incomplete and prints it to the log, which only the operator can read.
// The setup wizard refuses every step without it. It lives only in this
// process: a restart prints a new one.
func setupTokenIfNeeded(ctx context.Context, authConfigRepo *storage.AuthConfigRepo) (string, error) {
	complete, err := authConfigRepo.IsComplete(ctx)
	if err != nil {
		return "", fmt.Errorf("check setup status: %w", err)
	}
	if complete {
		return "", nil
	}
	token, err := crypto.GenerateOpaqueToken("vgm_setup_")
	if err != nil {
		return "", fmt.Errorf("generate setup token: %w", err)
	}
	log.Printf("setup is not complete. Use this setup token with the setup API (valid until this server restarts):")
	log.Printf("setup token: %s", token)
	return token, nil
}

// loadOIDCProvider builds the deployment's OIDC client at startup, if
// setup already chose OIDC. A failure here (e.g. the issuer is
// temporarily unreachable) is logged, not fatal: the server must still
// start, and the provider tries again on the next sign-in. The provider
// can also be set later, directly, by a successful SetupOIDC call.
func loadOIDCProvider(authConfigRepo *storage.AuthConfigRepo) *oidcclient.Provider {
	provider := &oidcclient.Provider{Load: func(ctx context.Context) (*oidcclient.Client, error) {
		// A pending config (OIDC saved, operator not signed in yet) is
		// loaded too, so a restart mid-setup doesn't strand the sign-in
		// step.
		cfg, err := authConfigRepo.Get(ctx)
		if err != nil || cfg.AuthMethod != model.AuthOIDC {
			return nil, nil //nolint:nilerr,nilnil // no OIDC config (yet) is not a failure
		}
		return oidcclient.New(ctx, oidcclient.Config{
			Issuer:       cfg.OIDCIssuer,
			ClientID:     cfg.OIDCClientID,
			ClientSecret: cfg.OIDCClientSecret,
			RedirectURI:  cfg.OIDCRedirectURI,
		})
	}}
	provider.Get() // first attempt now; a failure is logged and retried on sign-in
	return provider
}

// pruneAuditLog deletes audit entries older than auditRetention now and
// then once a day, until ctx ends.
func pruneAuditLog(ctx context.Context, repo *storage.AuditRepo) {
	for {
		n, err := repo.Prune(ctx, time.Now().Add(-auditRetention))
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return
			}
			log.Printf("audit: prune failed: %v", err)
		case n > 0:
			audit.Record(ctx, repo, audit.Event{
				Actor: audit.System(), Action: audit.AuditPruned, ResourceType: "audit",
				Details: map[string]string{"deleted": strconv.FormatInt(n, 10), "older_than_days": "14"},
			})
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(24 * time.Hour):
		}
	}
}
