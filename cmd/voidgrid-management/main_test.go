package main

import (
	"os"
	"path/filepath"
	"testing"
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
