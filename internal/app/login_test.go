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
	"github.com/voidgrid/voidgrid-management/internal/storage"
)

// account is a completed first-run setup: the account name, its password and its TOTP secret.
type account struct {
	username, password, totpSecret string
	recoveryCodes                  []string
}

// codeAt returns the TOTP code for the 30-second step offset steps from now. The
// server accepts one step either side, and rejects a code it has already seen, so
// different offsets give a test several distinct valid codes.
func (ac account) codeAt(t *testing.T, offset int) string {
	t.Helper()
	code, err := totp.GenerateCode(ac.totpSecret, time.Now().Add(time.Duration(offset)*30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// setupAccount runs first-run setup through the API.
func setupAccount(t *testing.T, a *app.App) account {
	t.Helper()
	ac := account{username: "owner", password: goodPassword}
	init := call(t, a, http.MethodPost, "/api/v1/setup/password/init",
		map[string]string{"setup_token": a.SetupToken, "username": ac.username, "password": ac.password})
	if init.Code != http.StatusOK {
		t.Fatalf("setup init = %d %s", init.Code, init.Body.String())
	}
	ac.totpSecret = decode[struct {
		Secret string `json:"secret"`
	}](t, init).Secret
	// Setup's own confirmation uses the code for the previous step, so the tests'
	// logins have the current and next steps to themselves.
	confirm := call(t, a, http.MethodPost, "/api/v1/setup/password/confirm",
		map[string]string{"setup_token": a.SetupToken, "username": ac.username, "code": ac.codeAt(t, -1)})
	if confirm.Code != http.StatusOK {
		t.Fatalf("setup confirm = %d %s", confirm.Code, confirm.Body.String())
	}
	ac.recoveryCodes = decode[struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}](t, confirm).RecoveryCodes
	return ac
}

// callWithCookie sends a bodiless request with a session cookie, as a browser would
// through an HTTPS proxy.
func callWithCookie(t *testing.T, a *app.App, method, path, cookie string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	rec := httptest.NewRecorder()
	a.Handler.ServeHTTP(rec, req)
	return rec
}

func login(t *testing.T, a *app.App, username, password, code string) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, a, http.MethodPost, "/api/v1/auth/login",
		map[string]string{"username": username, "password": password, "totp_code": code})
}

// sessionCookie returns the session cookie a response set, failing the test if there is none.
func sessionCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == "vgm_session" {
			return c
		}
	}
	t.Fatalf("no vgm_session cookie in %v", rec.Result().Header["Set-Cookie"])
	return nil
}

func TestLoginIsClosedUntilSetupCompletes(t *testing.T) {
	a := newApp(t, testConfig(t))
	rec := login(t, a, "owner", goodPassword, "123456")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("login before setup = %d %s, want 503", rec.Code, rec.Body.String())
	}
}

func TestLoginSetsAHardenedSessionCookieThatOpensTheAccount(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac := setupAccount(t, a)

	rec := login(t, a, ac.username, ac.password, ac.codeAt(t, 0))
	if rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	c := sessionCookie(t, rec)
	if !strings.HasPrefix(c.Value, "vgm_sess_") {
		t.Errorf("session value %q lacks the vgm_sess_ prefix", c.Value)
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Errorf("cookie attributes = HttpOnly %v Secure %v SameSite %v Path %q, want HttpOnly, Secure, Strict, /",
			c.HttpOnly, c.Secure, c.SameSite, c.Path)
	}
	if d := time.Until(c.Expires); d < 23*time.Hour || d > 25*time.Hour {
		t.Errorf("session expires in %v, want about 24h", d)
	}

	me := callWithCookie(t, a, http.MethodGet, "/api/v1/auth/me", c.String())
	if me.Code != http.StatusOK {
		t.Fatalf("me = %d %s", me.Code, me.Body.String())
	}
	got := decode[struct {
		Username   string `json:"username"`
		AuthMethod string `json:"auth_method"`
	}](t, me)
	if got.Username != "owner" || got.AuthMethod != "password_totp" {
		t.Fatalf("me = %+v", got)
	}
}

func TestMeNeedsAValidSession(t *testing.T) {
	a := newApp(t, testConfig(t))
	setupAccount(t, a)
	for name, cookie := range map[string]string{
		"no cookie":      "",
		"garbage cookie": "vgm_session=vgm_sess_not-a-real-session",
		"wrong name":     "vgs_session=anything",
	} {
		if rec := callWithCookie(t, a, http.MethodGet, "/api/v1/auth/me", cookie); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: me = %d, want 401", name, rec.Code)
		}
	}
}

func TestLoginFailuresDoNotSayWhichCheckFailed(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac := setupAccount(t, a)

	wrongPassword := login(t, a, ac.username, "not the right password", ac.codeAt(t, 0))
	unknownUser := login(t, a, "nobody", ac.password, ac.codeAt(t, 0))
	wrongCode := login(t, a, ac.username, ac.password, "000000")
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"wrong password": wrongPassword, "unknown user": unknownUser, "wrong code": wrongCode,
	} {
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s = %d, want 401", name, rec.Code)
		}
		if len(rec.Result().Cookies()) != 0 {
			t.Errorf("%s set a cookie", name)
		}
	}
	if wrongPassword.Body.String() != unknownUser.Body.String() || wrongPassword.Body.String() != wrongCode.Body.String() {
		t.Fatalf("failure bodies differ, so they reveal which check failed:\n%s\n%s\n%s",
			wrongPassword.Body.String(), unknownUser.Body.String(), wrongCode.Body.String())
	}
}

func TestATOTPCodeWorksOnlyOnce(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac := setupAccount(t, a)
	code := ac.codeAt(t, 0)

	if rec := login(t, a, ac.username, ac.password, code); rec.Code >= 300 {
		t.Fatalf("first login = %d %s", rec.Code, rec.Body.String())
	}
	if rec := login(t, a, ac.username, ac.password, code); rec.Code != http.StatusUnauthorized {
		t.Fatalf("replayed code = %d, want 401", rec.Code)
	}
	// A different, still valid code works.
	if rec := login(t, a, ac.username, ac.password, ac.codeAt(t, 1)); rec.Code >= 300 {
		t.Fatalf("login with the next code = %d %s", rec.Code, rec.Body.String())
	}
}

func TestRepeatedFailuresLockTheAccountOut(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac := setupAccount(t, a)

	for i := 0; i < 10; i++ {
		if rec := login(t, a, ac.username, "wrong password number "+string(rune('a'+i)), "000000"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d = %d, want 401", i+1, rec.Code)
		}
	}
	// Even the right credentials are refused while locked out.
	if rec := login(t, a, ac.username, ac.password, ac.codeAt(t, 0)); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("login while locked out = %d %s, want 429", rec.Code, rec.Body.String())
	}
}

func TestLogoutRevokesTheSession(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac := setupAccount(t, a)
	c := sessionCookie(t, login(t, a, ac.username, ac.password, ac.codeAt(t, 0)))

	if rec := callWithCookie(t, a, http.MethodGet, "/api/v1/auth/me", c.String()); rec.Code != http.StatusOK {
		t.Fatalf("me before logout = %d", rec.Code)
	}
	out := callWithCookie(t, a, http.MethodPost, "/api/v1/auth/logout", c.String())
	if out.Code >= 300 {
		t.Fatalf("logout = %d %s", out.Code, out.Body.String())
	}
	if cleared := sessionCookie(t, out); cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Errorf("logout cookie = %+v, want an expired empty cookie", cleared)
	}
	// The old cookie is dead on the server, not just removed from the browser.
	if rec := callWithCookie(t, a, http.MethodGet, "/api/v1/auth/me", c.String()); rec.Code != http.StatusUnauthorized {
		t.Fatalf("me with the revoked session = %d, want 401", rec.Code)
	}
}

func TestLogoutWithoutASessionIsNotAnError(t *testing.T) {
	a := newApp(t, testConfig(t))
	setupAccount(t, a)
	if rec := callWithCookie(t, a, http.MethodPost, "/api/v1/auth/logout", ""); rec.Code >= 300 {
		t.Fatalf("logout with no session = %d %s, want success", rec.Code, rec.Body.String())
	}
}

func TestLoginOverPlainHTTPIsRefusedFromAnUnlistedNetwork(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac := setupAccount(t, a)
	body := `{"username":"` + ac.username + `","password":"` + ac.password + `","totp_code":"` + ac.codeAt(t, 0) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	a.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("plain HTTP login = %d, want 403", rec.Code)
	}
}

func TestSignInsAndFailuresAreAudited(t *testing.T) {
	cfg := testConfig(t)
	a := newApp(t, cfg)
	ac := setupAccount(t, a)

	login(t, a, ac.username, "not the right password", ac.codeAt(t, 0))
	c := sessionCookie(t, login(t, a, ac.username, ac.password, ac.codeAt(t, 1)))
	callWithCookie(t, a, http.MethodPost, "/api/v1/auth/logout", c.String())

	db, err := storage.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := storage.NewAuditRepo(db)
	count := func(action string) int {
		entries, err := repo.List(t.Context(), storage.AuditFilter{Action: action})
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}
	for _, action := range []string{audit.Login, audit.LoginFailed, audit.Logout, audit.SetupCompleted} {
		if count(action) != 1 {
			t.Errorf("audit entries for %q = %d, want 1", action, count(action))
		}
	}
	failed, _ := repo.List(t.Context(), storage.AuditFilter{Action: audit.LoginFailed})
	if len(failed) == 1 {
		for k, v := range failed[0].Details {
			if strings.Contains(v, ac.password) || strings.Contains(v, "not the right password") {
				t.Errorf("failed-login audit entry holds a password: %s=%s", k, v)
			}
		}
		if failed[0].Details["reason"] != "wrong password" {
			t.Errorf("failure reason = %q, want it recorded for the admin", failed[0].Details["reason"])
		}
	}
}
