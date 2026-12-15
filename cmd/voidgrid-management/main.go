// Command voidgrid-management is the management app.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/voidgrid/voidgrid-management/internal/app"
	"github.com/voidgrid/voidgrid-management/internal/config"
	"github.com/voidgrid/voidgrid-management/internal/crypto"
	"github.com/voidgrid/voidgrid-management/internal/version"
)

func main() {
	var err error
	switch {
	case len(os.Args) > 1 && os.Args[1] == "keygen":
		err = runKeygen(os.Args[2:])
	case len(os.Args) > 1 && os.Args[1] == "recover":
		err = runRecover(os.Args[2:])
	case len(os.Args) > 1 && os.Args[1] == "version":
		fmt.Println(version.Version)
	default:
		err = runServer()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// runKeygen implements "voidgrid-management keygen", which generates the root
// key file with the right permissions. It refuses to overwrite an existing one.
func runKeygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ExitOnError)
	path := fs.String("path", "", "path to write the root key file (default: VGM_ROOT_KEY_PATH)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	keyPath := *path
	if keyPath == "" {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		keyPath = cfg.RootKeyPath
	}
	if err := crypto.GenerateRootKeyFile(keyPath); err != nil {
		return err
	}
	fmt.Printf("generated root key: %s\n", keyPath)
	return nil
}

func runServer() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// This process is PID 1 in the container: handle SIGTERM (docker stop)
	// by finishing in-flight requests and closing the database cleanly, so
	// its write-ahead log is checkpointed.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	a, err := app.New(ctx, cfg)
	if err != nil {
		return err
	}
	defer a.Close()

	srv := &http.Server{
		Addr:    cfg.ListenAddr,
		Handler: a.Handler,
		// Bound how long a client can hold a connection without finishing
		// a request (slowloris). Every request here is small and quick.
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	fmt.Printf("voidgrid-management %s listening on %s\n", version.Version, cfg.ListenAddr)
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ListenAndServe() }()
	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		log.Printf("shutting down")
		shutdownCtx, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
		return nil
	}
}
