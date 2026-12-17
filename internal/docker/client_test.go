package docker_test

import (
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voidgrid/voidgrid-management/internal/docker"
)

// serve runs h on a unix socket and returns its path.
func serve(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "d.sock")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h} //nolint:gosec // a test server on a private socket
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return socket
}

func TestComposeContainersAsksForAllComposeContainers(t *testing.T) {
	var got string
	socket := serve(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.Path + " all=" + r.URL.Query().Get("all") + " filters=" + r.URL.Query().Get("filters")
		_, _ = w.Write([]byte(`[{"Id":"abc","Names":["/web-app-1"],"Image":"nginx:1","State":"running",
			"Status":"Up 2 hours (healthy)","Labels":{"com.docker.compose.project":"web"}}]`))
	})
	list, err := docker.New(socket).ComposeContainers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := `GET /containers/json all=1 filters={"label":["com.docker.compose.project"]}`; got != want {
		t.Errorf("request = %q, want %q", got, want)
	}
	if len(list) != 1 || list[0].Name() != "web-app-1" || list[0].Health() != "healthy" || list[0].Labels[docker.LabelProject] != "web" {
		t.Errorf("list = %+v", list)
	}
}

func TestHealthComesFromTheStatusText(t *testing.T) {
	for status, want := range map[string]string{
		"Up 2 hours (healthy)":            "healthy",
		"Up 5 minutes (unhealthy)":        "unhealthy",
		"Up 3 seconds (health: starting)": "starting",
		"Up 2 hours":                      "",
		"Exited (0) 3 days ago":           "",
		"":                                "",
	} {
		if got := (docker.Container{Status: status}).Health(); got != want {
			t.Errorf("Health(%q) = %q, want %q", status, got, want)
		}
	}
}

func TestDaemonErrorsAreReported(t *testing.T) {
	socket := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	})
	if _, err := docker.New(socket).ComposeContainers(t.Context()); err == nil || !strings.Contains(err.Error(), "500: boom") {
		t.Errorf("err = %v", err)
	}
	if _, err := docker.New(filepath.Join(t.TempDir(), "absent.sock")).ComposeContainers(t.Context()); err == nil {
		t.Error("expected an error for a missing socket")
	}
}
