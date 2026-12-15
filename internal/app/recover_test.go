package app_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/voidgrid/voidgrid-management/internal/app"
	"github.com/voidgrid/voidgrid-management/internal/audit"
	"github.com/voidgrid/voidgrid-management/internal/crypto"
	"github.com/voidgrid/voidgrid-management/internal/recovery"
	"github.com/voidgrid/voidgrid-management/internal/storage"
)

const newPassword = "a brand new passphrase" //nolint:gosec // test fixture, not a real credential

type startedReset struct {
	ResetToken string `json:"reset_token"`
	TOTPSecret string `json:"totp_secret"`
}

func startRecovery(t *testing.T, a *app.App, code string) (int, startedReset) {
	t.Helper()
	rec := call(t, a, http.MethodPost, "/api/v1/recover", map[string]string{"code": code})
	var body startedReset
	if rec.Code == http.StatusOK {
		body = decode[startedReset](t, rec)
	}
	return rec.Code, body
}

func completeRecovery(t *testing.T, a *app.App, s startedReset, password, totpCode string) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, a, http.MethodPost, "/api/v1/recover/complete",
		map[string]string{"reset_token": s.ResetToken, "new_password": password, "totp_code": totpCode})
}

func codeFor(t *testing.T, secret string, offset int) string {
	t.Helper()
	code, err := totp.GenerateCode(secret, time.Now().Add(time.Duration(offset)*30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func unusedCodes(t *testing.T, a *app.App, cookie string) int {
	t.Helper()
	rec := callWithCookie(t, a, http.MethodGet, "/api/v1/auth/recovery-codes", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("recovery-codes count = %d %s", rec.Code, rec.Body.String())
	}
	return decode[struct {
		Unused int `json:"unused"`
	}](t, rec).Unused
}

func TestRecoveryIsClosedUntilSetupCompletes(t *testing.T) {
	a := newApp(t, testConfig(t))
	if code, _ := startRecovery(t, a, "anything"); code != http.StatusServiceUnavailable {
		t.Fatalf("recover before setup = %d, want 503", code)
	}
}

func TestARecoveryCodeResetsTheAccountAndSignsEverythingOut(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac := setupAccount(t, a)
	if len(ac.recoveryCodes) != 10 {
		t.Fatalf("setup issued %d recovery codes, want 10", len(ac.recoveryCodes))
	}
	old := sessionCookie(t, login(t, a, ac.username, ac.password, ac.codeAt(t, 0)))

	// A code typed in lowercase without hyphens still matches.
	typed := strings.ToLower(strings.ReplaceAll(ac.recoveryCodes[0], "-", ""))
	code, started := startRecovery(t, a, typed)
	if code != http.StatusOK || started.ResetToken == "" || started.TOTPSecret == "" {
		t.Fatalf("start = %d %+v", code, started)
	}
	if !strings.HasPrefix(started.ResetToken, "vgm_reset_") {
		t.Errorf("reset token %q lacks the vgm_reset_ prefix", started.ResetToken)
	}
	// Starting uses the code up, finished or not.
	if n := unusedCodes(t, a, old.String()); n != 9 {
		t.Fatalf("unused codes after starting a reset = %d, want 9", n)
	}

	done := completeRecovery(t, a, started, newPassword, codeFor(t, started.TOTPSecret, 0))
	if done.Code != http.StatusOK {
		t.Fatalf("complete = %d %s", done.Code, done.Body.String())
	}
	fresh := decode[struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}](t, done).RecoveryCodes
	if len(fresh) != 10 {
		t.Fatalf("got %d new recovery codes, want 10", len(fresh))
	}

	// Every session was signed out, and the old password and authenticator are dead.
	if rec := callWithCookie(t, a, http.MethodGet, "/api/v1/auth/me", old.String()); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old session after reset = %d, want 401", rec.Code)
	}
	if rec := login(t, a, ac.username, ac.password, ac.codeAt(t, 1)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("old password after reset = %d, want 401", rec.Code)
	}
	if rec := login(t, a, ac.username, newPassword, codeFor(t, started.TOTPSecret, 1)); rec.Code >= 300 {
		t.Fatalf("login with the new password and authenticator = %d %s", rec.Code, rec.Body.String())
	}
	// The earlier recovery codes were replaced by the new set.
	if code, _ := startRecovery(t, a, ac.recoveryCodes[1]); code != http.StatusUnauthorized {
		t.Fatalf("an old, unused recovery code after reset = %d, want 401", code)
	}
	if code, _ := startRecovery(t, a, fresh[0]); code != http.StatusOK {
		t.Fatalf("a new recovery code = %d, want 200", code)
	}
}

func TestARecoveryCodeWorksOnlyOnce(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac := setupAccount(t, a)
	if code, _ := startRecovery(t, a, ac.recoveryCodes[0]); code != http.StatusOK {
		t.Fatalf("first use = %d", code)
	}
	if code, _ := startRecovery(t, a, ac.recoveryCodes[0]); code != http.StatusUnauthorized {
		t.Fatalf("second use = %d, want 401", code)
	}
}

func TestAResetNeedsAGoodPasswordAndTheNewAuthenticator(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac := setupAccount(t, a)
	_, started := startRecovery(t, a, ac.recoveryCodes[0])
	good := codeFor(t, started.TOTPSecret, 0)

	if rec := completeRecovery(t, a, started, "short", good); rec.Code != http.StatusBadRequest && rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a short password = %d %s, want a client error", rec.Code, rec.Body.String())
	}
	if rec := completeRecovery(t, a, started, newPassword, "000000"); rec.Code != http.StatusBadRequest {
		t.Fatalf("a wrong authenticator code = %d %s, want 400", rec.Code, rec.Body.String())
	}
	// The reset is still open after those mistakes.
	if rec := completeRecovery(t, a, started, newPassword, good); rec.Code != http.StatusOK {
		t.Fatalf("complete after retries = %d %s", rec.Code, rec.Body.String())
	}
	// A finished reset can't be finished again.
	if rec := completeRecovery(t, a, started, newPassword, good); rec.Code != http.StatusUnauthorized {
		t.Fatalf("finishing twice = %d, want 401", rec.Code)
	}
	if rec := completeRecovery(t, a, startedReset{ResetToken: "vgm_reset_unknown"}, newPassword, good); rec.Code != http.StatusUnauthorized { //nolint:gosec // fake token in a test
		t.Fatalf("an unknown reset token = %d, want 401", rec.Code)
	}
}

func TestWrongRecoveryCodesLockRecoveryOut(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac := setupAccount(t, a)
	for i := 0; i < 10; i++ {
		if code, _ := startRecovery(t, a, "WRONG-CODE-"+string(rune('A'+i))); code != http.StatusUnauthorized {
			t.Fatalf("wrong code %d = %d, want 401", i+1, code)
		}
	}
	if code, _ := startRecovery(t, a, ac.recoveryCodes[0]); code != http.StatusTooManyRequests {
		t.Fatalf("a right code while locked out = %d, want 429", code)
	}
}

func TestABreakGlassCodeStartsAResetOnce(t *testing.T) {
	cfg := testConfig(t)
	a := newApp(t, cfg)
	setupAccount(t, a)

	issue := func(ttl time.Duration) string {
		t.Helper()
		rootKey, err := crypto.LoadRootKey(cfg.RootKeyPath)
		if err != nil {
			t.Fatal(err)
		}
		db, err := storage.Open(cfg.DBPath)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		svc := recovery.NewService(storage.NewUserRepo(db, rootKey), storage.NewResetRepo(db, rootKey),
			storage.NewRecoveryCodeRepo(db), nil, storage.NewAuditRepo(db))
		svc.TTL = ttl
		code, _, err := svc.IssueBreakGlass(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return code
	}

	code := issue(time.Minute)
	if !strings.HasPrefix(code, "vgm_recover_") {
		t.Errorf("break-glass code %q lacks the vgm_recover_ prefix", code)
	}
	if status, started := startRecovery(t, a, code); status != http.StatusOK || started.ResetToken == "" {
		t.Fatalf("break-glass start = %d %+v", status, started)
	}
	if status, _ := startRecovery(t, a, code); status != http.StatusUnauthorized {
		t.Fatalf("break-glass code used twice = %d, want 401", status)
	}

	expired := issue(time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	if status, _ := startRecovery(t, a, expired); status != http.StatusUnauthorized {
		t.Fatalf("an expired break-glass code = %d, want 401", status)
	}
}

func TestRegeneratingRecoveryCodesNeedsThePasswordAndAFreshCode(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac := setupAccount(t, a)
	c := sessionCookie(t, login(t, a, ac.username, ac.password, ac.codeAt(t, 0)))

	if rec := call(t, a, http.MethodPost, "/api/v1/auth/recovery-codes/regenerate",
		map[string]string{"password": ac.password, "totp_code": ac.codeAt(t, 1)}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("regenerate without a session = %d, want 401", rec.Code)
	}
	regen := func(password, code string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/recovery-codes/regenerate",
			strings.NewReader(`{"password":"`+password+`","totp_code":"`+code+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("Cookie", c.String())
		rec := httptest.NewRecorder()
		a.Handler.ServeHTTP(rec, req)
		return rec
	}
	if rec := regen("wrong password entirely", ac.codeAt(t, 1)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("regenerate with a wrong password = %d, want 401", rec.Code)
	}
	rec := regen(ac.password, ac.codeAt(t, 1))
	if rec.Code != http.StatusOK {
		t.Fatalf("regenerate = %d %s", rec.Code, rec.Body.String())
	}
	fresh := decode[struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}](t, rec).RecoveryCodes
	if len(fresh) != 10 || fresh[0] == ac.recoveryCodes[0] {
		t.Fatalf("regenerated codes = %v", fresh)
	}
	if code, _ := startRecovery(t, a, ac.recoveryCodes[0]); code != http.StatusUnauthorized {
		t.Fatalf("an old code after regenerating = %d, want 401", code)
	}
	if n := unusedCodes(t, a, c.String()); n != 10 {
		t.Fatalf("unused codes = %d, want 10", n)
	}
}

func TestRecoveryEventsAreAudited(t *testing.T) {
	cfg := testConfig(t)
	a := newApp(t, cfg)
	ac := setupAccount(t, a)

	startRecovery(t, a, "WRONG-CODE")
	_, started := startRecovery(t, a, ac.recoveryCodes[0])
	completeRecovery(t, a, started, newPassword, codeFor(t, started.TOTPSecret, 0))

	db, err := storage.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := storage.NewAuditRepo(db)
	for _, action := range []string{audit.RecoveryFailed, audit.RecoveryStarted, audit.RecoveryCompleted} {
		entries, err := repo.List(t.Context(), storage.AuditFilter{Action: action})
		if err != nil || len(entries) != 1 {
			t.Errorf("audit entries for %q = %d, %v; want 1", action, len(entries), err)
		}
	}
	entries, _ := repo.List(t.Context(), storage.AuditFilter{})
	for _, e := range entries {
		for k, v := range e.Details {
			if strings.Contains(v, ac.recoveryCodes[0]) || strings.Contains(v, newPassword) || strings.Contains(v, started.ResetToken) {
				t.Errorf("audit entry %s holds a secret: %s=%s", e.Action, k, v)
			}
		}
	}
}
