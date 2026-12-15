package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"github.com/voidgrid/voidgrid-management/internal/app"
	"github.com/voidgrid/voidgrid-management/internal/config"
	"github.com/voidgrid/voidgrid-management/internal/crypto"
	"github.com/voidgrid/voidgrid-management/internal/version"
)

const goodPassword = "correct horse battery staple" //nolint:gosec // test fixture, not a real credential

// testConfig returns a config in a fresh temp directory with a generated root key.
func testConfig(t *testing.T) config.Config {
	t.Helper()
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "root-key")
	if err := crypto.GenerateRootKeyFile(keyPath); err != nil {
		t.Fatal(err)
	}
	return config.Config{ListenAddr: "127.0.0.1:0", DBPath: filepath.Join(dir, "management.db"), RootKeyPath: keyPath}
}

func newApp(t *testing.T, cfg config.Config) *app.App {
	t.Helper()
	a, err := app.New(t.Context(), cfg)
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(a.Close)
	return a
}

func call(t *testing.T, a *app.App, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rdr)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// As a reverse proxy would send it: sign-in routes refuse plain HTTP.
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	a.Handler.ServeHTTP(rec, req)
	return rec
}

// plainSetupInit posts to the setup route over plain HTTP from the test peer
// address (192.0.2.1), with no proxy header.
func plainSetupInit(t *testing.T, a *app.App, token string) *httptest.ResponseRecorder {
	t.Helper()
	body := `{"setup_token":"` + token + `","username":"owner","password":"` + goodPassword + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/setup/password/init", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	a.Handler.ServeHTTP(rec, req)
	return rec
}

func TestSetupOverPlainHTTPIsRefusedFromAnUnlistedNetwork(t *testing.T) {
	a := newApp(t, testConfig(t))
	rec := plainSetupInit(t, a, a.SetupToken)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "VGM_HTTP_ALLOWED_NETS") {
		t.Fatalf("plain HTTP setup = %d %q, want 403 naming VGM_HTTP_ALLOWED_NETS", rec.Code, rec.Body.String())
	}
	// Reading the status is allowed over plain HTTP: it sends no password.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/setup/status", nil)
	status := httptest.NewRecorder()
	a.Handler.ServeHTTP(status, req)
	if status.Code != http.StatusOK {
		t.Fatalf("plain HTTP status = %d, want 200", status.Code)
	}
}

func TestSetupOverPlainHTTPWorksFromAListedNetwork(t *testing.T) {
	cfg := testConfig(t)
	cfg.HTTPAllowedNets = []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	a := newApp(t, cfg)
	if rec := plainSetupInit(t, a, a.SetupToken); rec.Code != http.StatusOK {
		t.Fatalf("plain HTTP setup from a listed network = %d %s, want 200", rec.Code, rec.Body.String())
	}
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return v
}

func TestHealthzAndVersionAreOpenBeforeSetup(t *testing.T) {
	a := newApp(t, testConfig(t))

	if rec := call(t, a, http.MethodGet, "/healthz", nil); rec.Code != http.StatusOK || rec.Body.String() != "ok\n" {
		t.Fatalf("healthz = %d %q", rec.Code, rec.Body.String())
	}

	old := version.Version
	version.Version = "v9.9.9"
	t.Cleanup(func() { version.Version = old })
	rec := call(t, a, http.MethodGet, "/api/v1/version", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("version = %d, want 200 before setup", rec.Code)
	}
	if got := decode[struct{ Version string }](t, rec).Version; got != "v9.9.9" {
		t.Fatalf("version = %q, want v9.9.9", got)
	}
}

func TestOpenAPIDocumentAndDocsPage(t *testing.T) {
	a := newApp(t, testConfig(t))

	rec := call(t, a, http.MethodGet, "/openapi.json", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("openapi.json = %d", rec.Code)
	}
	doc := decode[struct {
		OpenAPI string                     `json:"openapi"`
		Paths   map[string]json.RawMessage `json:"paths"`
	}](t, rec)
	if !strings.HasPrefix(doc.OpenAPI, "3.") {
		t.Fatalf("openapi = %q, want 3.x", doc.OpenAPI)
	}
	for _, p := range []string{"/api/v1/version", "/api/v1/setup/status", "/api/v1/setup/password/init", "/api/v1/setup/password/confirm", "/api/v1/setup/oidc"} {
		if _, ok := doc.Paths[p]; !ok {
			t.Errorf("OpenAPI document has no %s", p)
		}
	}

	docs := call(t, a, http.MethodGet, "/docs", nil)
	if docs.Code != http.StatusOK || !strings.HasPrefix(docs.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("docs = %d %q", docs.Code, docs.Header().Get("Content-Type"))
	}
}

func TestAPIResponsesAreHardened(t *testing.T) {
	a := newApp(t, testConfig(t))
	rec := call(t, a, http.MethodGet, "/api/v1/version", nil)
	want := map[string]string{
		"Cache-Control":          "no-store",
		"X-Frame-Options":        "DENY",
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "same-origin",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func TestCrossOriginSetupRequestIsRefused(t *testing.T) {
	a := newApp(t, testConfig(t))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/setup/password/init", strings.NewReader(`{}`))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	a.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestSetupStatusIsIncompleteOnAFreshDatabase(t *testing.T) {
	a := newApp(t, testConfig(t))
	if a.SetupToken == "" || !strings.HasPrefix(a.SetupToken, "vgm_setup_") {
		t.Fatalf("setup token = %q, want a vgm_setup_ token on a fresh database", a.SetupToken)
	}
	rec := call(t, a, http.MethodGet, "/api/v1/setup/status", nil)
	if rec.Code != http.StatusOK || decode[struct{ Complete bool }](t, rec).Complete {
		t.Fatalf("status = %d %s, want complete=false", rec.Code, rec.Body.String())
	}
}

func TestSetupRefusesAWrongToken(t *testing.T) {
	a := newApp(t, testConfig(t))
	rec := call(t, a, http.MethodPost, "/api/v1/setup/password/init",
		map[string]string{"setup_token": "vgm_setup_wrong", "username": "owner", "password": goodPassword}) //nolint:gosec // fake token and password in a test
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := call(t, a, http.MethodGet, "/api/v1/setup/status", nil); decode[struct{ Complete bool }](t, rec).Complete {
		t.Fatal("setup completed with a wrong token")
	}
}

func TestSetupRefusesAShortPassword(t *testing.T) {
	a := newApp(t, testConfig(t))
	rec := call(t, a, http.MethodPost, "/api/v1/setup/password/init",
		map[string]string{"setup_token": a.SetupToken, "username": "owner", "password": "too short"})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d %s, want 422", rec.Code, rec.Body.String())
	}
}

func TestSetupRefusesAWrongTOTPCode(t *testing.T) {
	a := newApp(t, testConfig(t))
	init := call(t, a, http.MethodPost, "/api/v1/setup/password/init",
		map[string]string{"setup_token": a.SetupToken, "username": "owner", "password": goodPassword})
	if init.Code != http.StatusOK {
		t.Fatalf("init = %d %s", init.Code, init.Body.String())
	}
	rec := call(t, a, http.MethodPost, "/api/v1/setup/password/confirm",
		map[string]string{"setup_token": a.SetupToken, "username": "owner", "code": "000000"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("confirm with a wrong code = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if rec := call(t, a, http.MethodGet, "/api/v1/setup/status", nil); decode[struct{ Complete bool }](t, rec).Complete {
		t.Fatal("setup completed with a wrong TOTP code")
	}
}

func TestPasswordSetupEndToEndAndItSurvivesARestart(t *testing.T) {
	cfg := testConfig(t)
	ctx, cancel := context.WithCancel(context.Background())
	first, err := app.New(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	init := call(t, first, http.MethodPost, "/api/v1/setup/password/init",
		map[string]string{"setup_token": first.SetupToken, "username": "owner", "password": goodPassword})
	if init.Code != http.StatusOK {
		t.Fatalf("init = %d %s", init.Code, init.Body.String())
	}
	secret := decode[struct {
		Secret          string `json:"secret"`
		ProvisioningURI string `json:"provisioning_uri"`
	}](t, init)
	if secret.Secret == "" || !strings.Contains(secret.ProvisioningURI, "voidgrid-management") {
		t.Fatalf("init response = %+v, want a secret and a provisioning URI naming the app", secret)
	}

	code, err := totp.GenerateCode(secret.Secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	confirm := call(t, first, http.MethodPost, "/api/v1/setup/password/confirm",
		map[string]string{"setup_token": first.SetupToken, "username": "owner", "code": code})
	if confirm.Code != http.StatusOK {
		t.Fatalf("confirm = %d %s", confirm.Code, confirm.Body.String())
	}
	codes := decode[struct {
		RecoveryCodes []string `json:"recovery_codes"`
	}](t, confirm).RecoveryCodes
	if len(codes) == 0 {
		t.Fatal("no recovery codes returned on completion")
	}

	if rec := call(t, first, http.MethodGet, "/api/v1/setup/status", nil); !decode[struct{ Complete bool }](t, rec).Complete {
		t.Fatal("status still incomplete after setup")
	}
	// The wizard can't be run again against a finished setup.
	again := call(t, first, http.MethodPost, "/api/v1/setup/password/init",
		map[string]string{"setup_token": first.SetupToken, "username": "other", "password": goodPassword})
	if again.Code != http.StatusConflict {
		t.Fatalf("init after setup = %d %s, want 409", again.Code, again.Body.String())
	}

	// A restart on the same data: setup is still complete and there is no new token.
	cancel()
	first.Close()
	second := newApp(t, cfg)
	if second.SetupToken != "" {
		t.Fatalf("setup token after restart = %q, want none once setup is complete", second.SetupToken)
	}
	if rec := call(t, second, http.MethodGet, "/api/v1/setup/status", nil); !decode[struct{ Complete bool }](t, rec).Complete {
		t.Fatal("setup status lost across a restart")
	}
}

func TestStartRefusesAMissingRootKeyAndSaysHowToMakeOne(t *testing.T) {
	cfg := testConfig(t)
	cfg.RootKeyPath = filepath.Join(t.TempDir(), "absent")
	_, err := app.New(t.Context(), cfg)
	if err == nil || !strings.Contains(err.Error(), "keygen") {
		t.Fatalf("New with no key = %v, want an error pointing at keygen", err)
	}
}

func TestStartRefusesAnOpenRootKeyFile(t *testing.T) {
	cfg := testConfig(t)
	if err := os.Chmod(cfg.RootKeyPath, 0o644); err != nil { //nolint:gosec // making the test key world-readable on purpose
		t.Fatal(err)
	}
	_, err := app.New(t.Context(), cfg)
	if err == nil || !strings.Contains(err.Error(), "0600") {
		t.Fatalf("New with an open key file = %v, want a permissions error", err)
	}
}
