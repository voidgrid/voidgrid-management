package storage_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/voidgrid/voidgrid-management/internal/audit"
	"github.com/voidgrid/voidgrid-management/internal/storage"
)

func TestOpenCreatesAPrivateFileAndEnforcesForeignKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "voidgrid.db")
	db, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("database file mode = %v, %v; want 0600", st.Mode().Perm(), err)
	}
	// A session pointing at no account must be refused: foreign keys are on.
	_, err = db.SQL().ExecContext(context.Background(),
		`INSERT INTO sessions (session_hash, user_id, created_at, expires_at) VALUES ('h', 999, 'x', 'y')`)
	if err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
		t.Fatalf("dangling session = %v, want a foreign key error", err)
	}
	// Re-running migrations is a no-op.
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
}

func TestMigrateIsAtomicPerFile(t *testing.T) {
	db := newTestDB(t)
	var n int
	if err := db.SQL().QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil || n < 1 {
		t.Fatalf("schema_migrations rows = %d, %v; want every embedded migration recorded", n, err)
	}
	var tables int
	if err := db.SQL().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('users','auth_config','sessions','recovery_codes','account_resets','audit_log')`).Scan(&tables); err != nil || tables != 6 {
		t.Fatalf("expected tables = %d, %v", tables, err)
	}
}

func TestBackupIsAConsistentStandaloneCopy(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	audits := storage.NewAuditRepo(db)
	if err := audits.Log(ctx, audit.Event{Actor: audit.System(), Action: "kept_in_backup", ResourceType: "audit"}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "backup.db")
	if err := db.BackupTo(ctx, out); err != nil {
		t.Fatalf("BackupTo: %v", err)
	}
	if st, err := os.Stat(out); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode = %v, %v", st.Mode().Perm(), err)
	}
	if err := db.BackupTo(ctx, out); err == nil {
		t.Fatal("BackupTo must refuse to overwrite an existing file")
	}

	// Changes after the backup are not in it, and it opens on its own.
	if err := audits.Log(ctx, audit.Event{Actor: audit.System(), Action: "created_after", ResourceType: "audit"}); err != nil {
		t.Fatal(err)
	}
	copyDB, err := storage.Open(out)
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	defer copyDB.Close()
	var actions []string
	rows, err := copyDB.SQL().QueryContext(ctx, `SELECT action FROM audit_log ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		actions = append(actions, a)
	}
	if fmt.Sprint(actions) != "[kept_in_backup]" {
		t.Fatalf("backup holds %v, want only the first entry", actions)
	}
	if problems, err := copyDB.CheckIntegrity(ctx); err != nil || len(problems) != 0 {
		t.Fatalf("backup integrity = %v, %v", problems, err)
	}
}

func TestConcurrentUseDoesNotLockOrRace(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	repo := storage.NewAuditRepo(db)
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				e := audit.Event{Actor: audit.System(), Action: fmt.Sprintf("a-%d-%d", g, i), ResourceType: "audit"}
				if err := repo.Log(ctx, e); err != nil {
					errs <- err
					return
				}
				if _, err := repo.List(ctx, storage.AuditFilter{Limit: 5}); err != nil {
					errs <- err
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent use: %v", err)
	}
	var n int
	if err := db.SQL().QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n); err != nil || n != 120 {
		t.Fatalf("audit rows = %d, %v; want 120", n, err)
	}
}

func TestAFailedStatementRollsBackTheWholeWrite(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	userID := insertTestUser(t, db, "admin")
	repo := storage.NewRecoveryCodeRepo(db)
	if err := repo.ReplaceForUser(ctx, userID, []string{"h1", "h2"}); err != nil {
		t.Fatal(err)
	}
	// The second code repeats the first: its insert violates a unique key, and
	// the delete of the old codes before it must roll back too.
	if err := repo.ReplaceForUser(ctx, userID, []string{"h3", "h3"}); err == nil {
		t.Fatal("expected an error")
	}
	n, err := repo.CountUnused(ctx, userID)
	if err != nil || n != 2 {
		t.Fatalf("unused codes after a failed write = %d, %v; want the original 2", n, err)
	}
}

func TestOpenExplainsAnUnwritableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	dir := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "voidgrid.db")
	first, err := storage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	first.Close()
	// The file exists and is writable, but the directory no longer is.
	for _, f := range []string{path + "-wal", path + "-shm"} {
		_ = os.Remove(f)
	}
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // a directory needs its execute bit; this is a temp dir in a test
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }() //nolint:gosec // restore a temp dir so cleanup can remove it
	_, err = storage.Open(path)
	if err == nil || !strings.Contains(err.Error(), "must be writable by this user") {
		t.Fatalf("Open in a read-only directory = %v, want a hint about writability", err)
	}
}
