package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voidgrid/voidgrid-management/internal/app"
	"github.com/voidgrid/voidgrid-management/internal/config"
	"github.com/voidgrid/voidgrid-management/internal/crypto"
)

func TestKeygenWritesAPrivateKeyAndWontOverwriteIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "root-key")
	if err := runKeygen([]string{"-path", path}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("key file = %v, %v; want mode 0600", st.Mode().Perm(), err)
	}
	before, _ := os.ReadFile(path) //nolint:gosec // temp file in a test
	if err := runKeygen([]string{"-path", path}); err == nil {
		t.Fatal("keygen overwrote an existing key; want a refusal")
	}
	after, _ := os.ReadFile(path) //nolint:gosec // temp file in a test
	if string(before) != string(after) {
		t.Fatal("the existing key file changed")
	}
}

func TestKeygenUsesTheConfiguredPathByDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "from-env")
	t.Setenv("VGM_ROOT_KEY_PATH", path)
	if err := runKeygen(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("key not written at VGM_ROOT_KEY_PATH: %v", err)
	}
}

func TestRecoverRefusesBeforeSetupIsComplete(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "root-key")
	if err := crypto.GenerateRootKeyFile(key); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "management.db")
	t.Setenv("VGM_ROOT_KEY_PATH", key)
	t.Setenv("VGM_DB_PATH", db)

	// Start the app once so the database exists with its tables.
	a, err := app.New(t.Context(), config.Config{DBPath: db, RootKeyPath: key})
	if err != nil {
		t.Fatal(err)
	}
	a.Close()

	err = runRecover(nil)
	if err == nil || !strings.Contains(err.Error(), "setup isn't complete") {
		t.Fatalf("recover before setup = %v, want a pointer to the setup token", err)
	}
}

func TestRecoverNeedsTheRootKey(t *testing.T) {
	t.Setenv("VGM_ROOT_KEY_PATH", filepath.Join(t.TempDir(), "absent"))
	t.Setenv("VGM_DB_PATH", filepath.Join(t.TempDir(), "management.db"))
	if err := runRecover(nil); err == nil || !strings.Contains(err.Error(), "root key") {
		t.Fatalf("recover with no key = %v, want a root key error", err)
	}
}
