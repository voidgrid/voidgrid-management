package app_test

import (
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voidgrid/voidgrid-management/internal/config"
)

// fakeDocker serves body as the container list on a unix socket in cfg.
func fakeDocker(t *testing.T, cfg *config.Config, body string) {
	t.Helper()
	cfg.DockerSocket = filepath.Join(t.TempDir(), "d.sock")
	l, err := net.Listen("unix", cfg.DockerSocket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { //nolint:gosec // test server
		_, _ = w.Write([]byte(body))
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
}

const twoContainers = `[
 {"Names":["/web-app-1"],"Image":"nginx:1","State":"running","Status":"Up 1 hour (unhealthy)","Labels":{
  "com.docker.compose.project":"web","com.docker.compose.service":"app","com.docker.compose.project.working_dir":"/srv/stacks/web"}},
 {"Names":["/hidden-1"],"Image":"x","State":"running","Status":"Up","Labels":{
  "com.docker.compose.project":"hidden","com.docker.compose.service":"x","com.docker.compose.project.working_dir":"/elsewhere"}}]`

func TestStacksAreListedForASessionAndAScopedToken(t *testing.T) {
	cfg := testConfig(t)
	cfg.StackDirs = []string{"/srv/stacks"}
	fakeDocker(t, &cfg, twoContainers)
	a := newApp(t, cfg)
	if rec := do(t, a, http.MethodGet, "/api/v1/stacks", nil, "", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("before setup = %d, want 503", rec.Code)
	}
	ac, cookie := signedIn(t, a)
	reader := makeToken(t, a, ac, cookie, 1, "stack:read")
	other := makeToken(t, a, ac, cookie, 0, "audit:read")

	for name, rec := range map[string]struct{ cookie, bearer string }{"session": {cookie, ""}, "token": {"", reader.Token}} {
		res := do(t, a, http.MethodGet, "/api/v1/stacks", nil, rec.cookie, rec.bearer)
		body := res.Body.String()
		if res.Code != http.StatusOK || !strings.Contains(body, `"name":"web"`) || !strings.Contains(body, `"unhealthy":1`) {
			t.Errorf("%s list = %d %s", name, res.Code, body)
		}
		if strings.Contains(body, "hidden") || strings.Contains(body, "/elsewhere") {
			t.Errorf("%s list shows a stack outside the directories: %s", name, body)
		}
	}
	one := do(t, a, http.MethodGet, "/api/v1/stacks/web", nil, "", reader.Token)
	if one.Code != http.StatusOK || !strings.Contains(one.Body.String(), `"health":"unhealthy"`) || !strings.Contains(one.Body.String(), `"image":"nginx:1"`) {
		t.Errorf("get web = %d %s", one.Code, one.Body.String())
	}
	for _, name := range []string{"hidden", "nope"} {
		if res := do(t, a, http.MethodGet, "/api/v1/stacks/"+name, nil, "", reader.Token); res.Code != http.StatusNotFound {
			t.Errorf("get %s = %d, want 404", name, res.Code)
		}
	}
	if res := do(t, a, http.MethodGet, "/api/v1/stacks", nil, "", other.Token); res.Code != http.StatusForbidden {
		t.Errorf("audit:read token on stacks = %d, want 403", res.Code)
	}
	if res := do(t, a, http.MethodGet, "/api/v1/stacks", nil, "", ""); res.Code != http.StatusUnauthorized {
		t.Errorf("no credentials = %d, want 401", res.Code)
	}
}

func TestStacksSaysWhenDockerCannotBeReached(t *testing.T) {
	cfg := testConfig(t)
	cfg.StackDirs = []string{"/srv/stacks"}
	cfg.DockerSocket = filepath.Join(t.TempDir(), "absent.sock")
	a := newApp(t, cfg)
	_, cookie := signedIn(t, a)
	res := do(t, a, http.MethodGet, "/api/v1/stacks", nil, cookie, "")
	if res.Code != http.StatusServiceUnavailable || strings.Contains(res.Body.String(), "absent.sock") {
		t.Fatalf("no daemon = %d %s, want 503 without the socket path", res.Code, res.Body.String())
	}
}
