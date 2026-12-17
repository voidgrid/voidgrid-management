package app_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/voidgrid/voidgrid-management/internal/app"
	"github.com/voidgrid/voidgrid-management/internal/audit"
	"github.com/voidgrid/voidgrid-management/internal/storage"
)

// do sends a request with optional JSON body, cookie and bearer token.
func do(t *testing.T, a *app.App, method, path string, body any, cookie, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr *strings.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = strings.NewReader(string(b))
	} else {
		rdr = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("X-Forwarded-Proto", "https")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	a.Handler.ServeHTTP(rec, req)
	return rec
}

type createdToken struct {
	Token       string     `json:"token"`
	ID          int64      `json:"id"`
	Description string     `json:"description"`
	Scopes      []string   `json:"scopes"`
	ExpiresAt   *time.Time `json:"expires_at"`
}

// signedIn sets up the account and signs in. Setup used the code for step -1 and
// login the one for step 0. The server refuses only a code identical to the last
// one it accepted, and takes steps -1 to +1, so a test's first creation uses step 1,
// the next step 0, and they can alternate from there.
func signedIn(t *testing.T, a *app.App) (account, string) {
	t.Helper()
	ac := setupAccount(t, a)
	return ac, sessionCookie(t, login(t, a, ac.username, ac.password, ac.codeAt(t, 0))).String()
}

func makeToken(t *testing.T, a *app.App, ac account, cookie string, step int, scopes ...string) createdToken {
	t.Helper()
	rec := do(t, a, http.MethodPost, "/api/v1/tokens", map[string]any{
		"description": "test token", "scopes": scopes, "password": ac.password, "totp_code": ac.codeAt(t, step),
	}, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("create token = %d %s", rec.Code, rec.Body.String())
	}
	return decode[createdToken](t, rec)
}

func TestTokenRoutesAreClosedUntilSetupCompletes(t *testing.T) {
	a := newApp(t, testConfig(t))
	for _, path := range []string{"/api/v1/tokens", "/api/v1/audit"} {
		if rec := do(t, a, http.MethodGet, path, nil, "", ""); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("GET %s before setup = %d, want 503", path, rec.Code)
		}
	}
}

func TestCreatingATokenNeedsASessionThePasswordAndAFreshCode(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac, cookie := signedIn(t, a)
	body := func(password, code string, scopes ...string) map[string]any {
		return map[string]any{"description": "d", "scopes": scopes, "password": password, "totp_code": code}
	}

	if rec := do(t, a, http.MethodPost, "/api/v1/tokens", body(ac.password, ac.codeAt(t, 1), "audit:read"), "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("create without a session = %d, want 401", rec.Code)
	}
	if rec := do(t, a, http.MethodPost, "/api/v1/tokens", body("wrong password entirely", ac.codeAt(t, 1), "audit:read"), cookie, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d, want 401", rec.Code)
	}
	if rec := do(t, a, http.MethodPost, "/api/v1/tokens", body(ac.password, "000000", "audit:read"), cookie, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong code = %d, want 401", rec.Code)
	}
	if rec := do(t, a, http.MethodGet, "/api/v1/tokens", nil, cookie, ""); decode[struct {
		Tokens []any `json:"tokens"`
	}](t, rec).Tokens == nil || len(decode[struct {
		Tokens []any `json:"tokens"`
	}](t, rec).Tokens) != 0 {
		t.Fatalf("failed attempts created a token: %s", rec.Body.String())
	}

	tok := makeToken(t, a, ac, cookie, 1, "audit:read")
	if !strings.HasPrefix(tok.Token, "vgm_tok_") || tok.ID == 0 {
		t.Fatalf("created = %+v", tok)
	}
}

func TestCreatingATokenChecksScopesDescriptionAndExpiry(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac, cookie := signedIn(t, a)
	create := func(step int, mutate func(map[string]any)) *httptest.ResponseRecorder {
		b := map[string]any{"description": "d", "scopes": []string{"audit:read"}, "password": ac.password, "totp_code": ac.codeAt(t, step)}
		mutate(b)
		return do(t, a, http.MethodPost, "/api/v1/tokens", b, cookie, "")
	}

	for name, mutate := range map[string]func(map[string]any){
		"an unknown scope":      func(b map[string]any) { b["scopes"] = []string{"audit:read", "root"} },
		"no scopes":             func(b map[string]any) { b["scopes"] = []string{} },
		"a wildcard scope":      func(b map[string]any) { b["scopes"] = []string{"*"} },
		"an expiry in the past": func(b map[string]any) { b["expires_at"] = time.Now().Add(-time.Hour).Format(time.RFC3339) },
		"a long description":    func(b map[string]any) { b["description"] = strings.Repeat("x", 201) },
	} {
		if rec := create(1, mutate); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d %s, want 422", name, rec.Code, rec.Body.String())
		}
	}
	// None of those cost a failed sign-in attempt or used the code: it still works.
	rec := create(1, func(b map[string]any) {
		b["scopes"] = []string{"exec", "audit:read", "exec"}
		b["expires_at"] = time.Now().Add(time.Hour).Format(time.RFC3339)
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	got := decode[createdToken](t, rec)
	if strings.Join(got.Scopes, ",") != "audit:read,exec" || got.ExpiresAt == nil {
		t.Errorf("created = %+v, want sorted, de-duplicated scopes and an expiry", got)
	}
}

func TestATokenReadsWhatItsScopeAllows(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac, cookie := signedIn(t, a)
	tok := makeToken(t, a, ac, cookie, 1, "audit:read")

	rec := do(t, a, http.MethodGet, "/api/v1/audit", nil, "", tok.Token)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit with an audit:read token = %d %s", rec.Code, rec.Body.String())
	}
	entries := decode[struct {
		Entries []struct {
			Action    string `json:"action"`
			ActorName string `json:"actor_name"`
		} `json:"entries"`
	}](t, rec).Entries
	var sawCreated bool
	for _, e := range entries {
		if e.Action == audit.TokenCreated {
			sawCreated = true
		}
	}
	if !sawCreated {
		t.Errorf("the audit list doesn't show the token being created: %+v", entries)
	}
	if h := rec.Header().Get("Cache-Control"); h != "no-store" {
		t.Errorf("Cache-Control = %q", h)
	}
}

func TestATokenWithoutTheScopeIsRefusedAndRecorded(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac, cookie := signedIn(t, a)
	exec := makeToken(t, a, ac, cookie, 1, "exec")

	if rec := do(t, a, http.MethodGet, "/api/v1/audit", nil, "", exec.Token); rec.Code != http.StatusForbidden {
		t.Fatalf("audit with an exec-only token = %d, want 403: exec doesn't include read", rec.Code)
	}

	denied := auditEntries(t, a, cookie, audit.AccessDenied)
	if len(denied) != 1 || denied[0].ActorType != "token" || denied[0].ActorID != exec.ID ||
		denied[0].ActorName != "test token" || denied[0].Details["scope"] != "audit:read" {
		t.Fatalf("access_denied entries = %+v", denied)
	}
}

func TestATokenNeverReachesTheAccountOrTokenRoutes(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac, cookie := signedIn(t, a)
	// Every scope there is, and still no way in.
	tok := makeToken(t, a, ac, cookie, 1, "audit:read", "exec")

	for _, r := range []struct{ method, path string }{
		{http.MethodGet, "/api/v1/auth/me"},
		{http.MethodGet, "/api/v1/auth/recovery-codes"},
		{http.MethodPost, "/api/v1/auth/recovery-codes/regenerate"},
		{http.MethodGet, "/api/v1/tokens"},
		{http.MethodGet, "/api/v1/tokens/scopes"},
		{http.MethodPost, "/api/v1/tokens"},
		{http.MethodDelete, "/api/v1/tokens/" + strconv.FormatInt(tok.ID, 10)},
	} {
		if rec := do(t, a, r.method, r.path, map[string]string{"password": ac.password, "totp_code": ac.codeAt(t, 2)}, "", tok.Token); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with a token = %d, want 401", r.method, r.path, rec.Code)
		}
	}
	// And it was not revoked by the attempt.
	if rec := do(t, a, http.MethodGet, "/api/v1/audit", nil, "", tok.Token); rec.Code != http.StatusOK {
		t.Errorf("token after the attempts = %d, want 200", rec.Code)
	}
}

func TestASessionReadsFeatureRoutesWithoutAToken(t *testing.T) {
	a := newApp(t, testConfig(t))
	_, cookie := signedIn(t, a)
	if rec := do(t, a, http.MethodGet, "/api/v1/audit", nil, cookie, ""); rec.Code != http.StatusOK {
		t.Fatalf("audit with a session = %d, want 200", rec.Code)
	}
	if rec := do(t, a, http.MethodGet, "/api/v1/audit", nil, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("audit with nothing = %d, want 401", rec.Code)
	}
	if rec := do(t, a, http.MethodGet, "/api/v1/audit", nil, "vgm_session=vgm_sess_bogus", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("audit with a bogus session = %d, want 401", rec.Code)
	}
}

func TestABearerHeaderAloneDecidesEvenWithASessionCookie(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac, cookie := signedIn(t, a)
	exec := makeToken(t, a, ac, cookie, 1, "exec")

	// A good session must not rescue a token that lacks the scope.
	if rec := do(t, a, http.MethodGet, "/api/v1/audit", nil, cookie, exec.Token); rec.Code != http.StatusForbidden {
		t.Fatalf("session plus a weaker token = %d, want 403", rec.Code)
	}
	if rec := do(t, a, http.MethodGet, "/api/v1/audit", nil, cookie, "vgm_tok_bogus"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("session plus a bogus token = %d, want 401", rec.Code)
	}
}

func TestBadTokensAreRefusedTheSameWayAndRecordedWithoutTheValue(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac, cookie := signedIn(t, a)
	live := makeToken(t, a, ac, cookie, 1, "audit:read")
	revoked := makeToken(t, a, ac, cookie, 0, "audit:read")
	if rec := do(t, a, http.MethodDelete, "/api/v1/tokens/"+strconv.FormatInt(revoked.ID, 10), nil, cookie, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body.String())
	}

	bad := []string{revoked.Token, "vgm_tok_" + strings.Repeat("A", 43), "not-our-token", live.Token + "x"}
	for _, tok := range bad {
		rec := do(t, a, http.MethodGet, "/api/v1/audit", nil, "", tok)
		if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("bad token %q = %d (WWW-Authenticate %q), want 401 Bearer", tok, rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
	}
	failed := auditEntries(t, a, cookie, audit.TokenAuthFailed)
	if len(failed) != len(bad) {
		t.Fatalf("token_auth_failed entries = %d, want %d", len(failed), len(bad))
	}
	all := do(t, a, http.MethodGet, "/api/v1/audit", nil, cookie, "").Body.String()
	for _, tok := range append(bad, live.Token) {
		if strings.Contains(all, tok) || strings.Contains(all, tok[len(tok)/2:]) {
			t.Errorf("the audit log holds token material %q", tok)
		}
	}
}

func TestRevokingATokenStopsItAtOnceAndKeepsItListed(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac, cookie := signedIn(t, a)
	tok := makeToken(t, a, ac, cookie, 1, "audit:read")
	url := "/api/v1/tokens/" + strconv.FormatInt(tok.ID, 10)

	if rec := do(t, a, http.MethodGet, "/api/v1/audit", nil, "", tok.Token); rec.Code != http.StatusOK {
		t.Fatalf("before revoking = %d", rec.Code)
	}
	if rec := do(t, a, http.MethodDelete, url, nil, cookie, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(t, a, http.MethodDelete, url, nil, cookie, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("revoking twice = %d, want 204", rec.Code)
	}
	if rec := do(t, a, http.MethodDelete, "/api/v1/tokens/9999", nil, cookie, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("revoking an unknown token = %d, want 404", rec.Code)
	}
	if rec := do(t, a, http.MethodDelete, url, nil, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoking without a session = %d, want 401", rec.Code)
	}
	if rec := do(t, a, http.MethodGet, "/api/v1/audit", nil, "", tok.Token); rec.Code != http.StatusUnauthorized {
		t.Fatalf("after revoking = %d, want 401", rec.Code)
	}

	list := decode[struct {
		Tokens []struct {
			ID         int64      `json:"id"`
			RevokedAt  *time.Time `json:"revoked_at"`
			LastUsedAt *time.Time `json:"last_used_at"`
		} `json:"tokens"`
	}](t, do(t, a, http.MethodGet, "/api/v1/tokens", nil, cookie, "")).Tokens
	if len(list) != 1 || list[0].ID != tok.ID || list[0].RevokedAt == nil || list[0].LastUsedAt == nil {
		t.Fatalf("list = %+v, want the revoked token with its last use", list)
	}
	if n := len(auditEntries(t, a, cookie, audit.TokenRevoked)); n != 2 {
		t.Errorf("token_revoked entries = %d, want 2 (both revoke calls on a real token)", n)
	}
}

func TestTokenListAndAuditNeverShowTheTokenValue(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac, cookie := signedIn(t, a)
	tok := makeToken(t, a, ac, cookie, 1, "audit:read")

	for _, path := range []string{"/api/v1/tokens", "/api/v1/audit"} {
		body := do(t, a, http.MethodGet, path, nil, cookie, "").Body.String()
		if strings.Contains(body, tok.Token) || strings.Contains(body, "token_hash") {
			t.Errorf("%s shows the token value or its hash: %s", path, body)
		}
	}
	created := auditEntries(t, a, cookie, audit.TokenCreated)
	if len(created) != 1 || created[0].ActorType != "user" || created[0].ResourceID != tok.ID || created[0].Details["scopes"] != "audit:read" {
		t.Errorf("token_created entries = %+v", created)
	}
}

func TestAnExpiredTokenIsRefused(t *testing.T) {
	cfg := testConfig(t)
	a := newApp(t, cfg)
	ac, cookie := signedIn(t, a)
	tok := makeToken(t, a, ac, cookie, 1, "audit:read")

	db, err := storage.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.SQL().ExecContext(t.Context(), `UPDATE machine_tokens SET expires_at = '2020-01-01T00:00:00.000Z' WHERE id = ?`, tok.ID); err != nil {
		t.Fatal(err)
	}
	if rec := do(t, a, http.MethodGet, "/api/v1/audit", nil, "", tok.Token); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expired token = %d, want 401", rec.Code)
	}
}

func TestAuditListFiltersAndPages(t *testing.T) {
	a := newApp(t, testConfig(t))
	ac, cookie := signedIn(t, a)
	makeToken(t, a, ac, cookie, 1, "audit:read")
	makeToken(t, a, ac, cookie, 0, "audit:read")

	type page struct {
		Entries []struct {
			ID     int64  `json:"id"`
			Action string `json:"action"`
		} `json:"entries"`
	}
	all := decode[page](t, do(t, a, http.MethodGet, "/api/v1/audit", nil, cookie, ""))
	if len(all.Entries) < 4 {
		t.Fatalf("only %d entries", len(all.Entries))
	}
	for i := 1; i < len(all.Entries); i++ {
		if all.Entries[i].ID >= all.Entries[i-1].ID {
			t.Fatalf("not newest first: %+v", all.Entries)
		}
	}
	only := decode[page](t, do(t, a, http.MethodGet, "/api/v1/audit?action=token_created", nil, cookie, ""))
	if len(only.Entries) != 2 || only.Entries[0].Action != "token_created" {
		t.Errorf("action filter = %+v", only.Entries)
	}
	first := decode[page](t, do(t, a, http.MethodGet, "/api/v1/audit?limit=1", nil, cookie, ""))
	next := decode[page](t, do(t, a, http.MethodGet, "/api/v1/audit?limit=1&before_id="+strconv.FormatInt(first.Entries[0].ID, 10), nil, cookie, ""))
	if len(first.Entries) != 1 || len(next.Entries) != 1 || next.Entries[0].ID >= first.Entries[0].ID {
		t.Errorf("paging = %+v then %+v", first.Entries, next.Entries)
	}
	if rec := do(t, a, http.MethodGet, "/api/v1/audit?limit=501", nil, cookie, ""); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("limit=501 = %d, want 422", rec.Code)
	}
}

func TestTheOpenAPIDocumentSaysHowEachRouteIsAuthenticated(t *testing.T) {
	a := newApp(t, testConfig(t))
	doc := decode[struct {
		Paths map[string]map[string]struct {
			OperationID string                `json:"operationId"`
			Security    []map[string][]string `json:"security"`
		} `json:"paths"`
		Components struct {
			SecuritySchemes map[string]map[string]any `json:"securitySchemes"`
		} `json:"components"`
	}](t, do(t, a, http.MethodGet, "/openapi.json", nil, "", ""))

	if doc.Components.SecuritySchemes["bearer"]["scheme"] != "bearer" || doc.Components.SecuritySchemes["session"]["in"] != "cookie" {
		t.Fatalf("security schemes = %+v", doc.Components.SecuritySchemes)
	}
	audit := doc.Paths["/api/v1/audit"]["get"]
	if len(audit.Security) != 2 || audit.Security[0]["bearer"][0] != "audit:read" {
		t.Errorf("audit security = %+v, want bearer audit:read or session", audit.Security)
	}
	for _, p := range []string{"/api/v1/tokens", "/api/v1/auth/me"} {
		sec := doc.Paths[p]["get"].Security
		if len(sec) != 1 || sec[0]["session"] == nil {
			t.Errorf("%s security = %+v, want the session only", p, sec)
		}
	}
}

type auditRow struct {
	ActorType  string            `json:"actor_type"`
	ActorID    int64             `json:"actor_id"`
	ActorName  string            `json:"actor_name"`
	ResourceID int64             `json:"resource_id"`
	Details    map[string]string `json:"details"`
}

func auditEntries(t *testing.T, a *app.App, cookie, action string) []auditRow {
	t.Helper()
	rec := do(t, a, http.MethodGet, "/api/v1/audit?action="+action, nil, cookie, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("audit list = %d %s", rec.Code, rec.Body.String())
	}
	return decode[struct {
		Entries []auditRow `json:"entries"`
	}](t, rec).Entries
}
