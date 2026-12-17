package config

import "testing"

func TestLoadDefaults(t *testing.T) {
	for _, k := range []string{"VGM_LISTEN_ADDR", "VGM_DB_PATH", "VGM_ROOT_KEY_PATH", "VGM_HTTP_ALLOWED_NETS", "VGM_DOCKER_SOCKET", "VGM_STACK_DIRS"} {
		t.Setenv(k, "")
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != "127.0.0.1:8800" || cfg.DBPath != "/data/management.db" ||
		cfg.RootKeyPath != "/run/secrets/vgm-root-key" || len(cfg.HTTPAllowedNets) != 0 ||
		cfg.DockerSocket != "/var/run/docker.sock" || len(cfg.StackDirs) != 0 {
		t.Fatalf("defaults = %+v", cfg)
	}
}

func TestLoadFromEnvironment(t *testing.T) {
	t.Setenv("VGM_LISTEN_ADDR", ":9000")
	t.Setenv("VGM_DB_PATH", "/tmp/x.db")
	t.Setenv("VGM_ROOT_KEY_PATH", "/tmp/key")
	t.Setenv("VGM_HTTP_ALLOWED_NETS", "192.168.1.0/24, 10.0.0.0/8")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != ":9000" || cfg.DBPath != "/tmp/x.db" || cfg.RootKeyPath != "/tmp/key" {
		t.Fatalf("config = %+v", cfg)
	}
	if len(cfg.HTTPAllowedNets) != 2 {
		t.Fatalf("nets = %v, want 2", cfg.HTTPAllowedNets)
	}
}

func TestLoadRejectsABadNetwork(t *testing.T) {
	t.Setenv("VGM_HTTP_ALLOWED_NETS", "not-a-cidr")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error for an invalid network")
	}
}

func TestLoadStackDirs(t *testing.T) {
	t.Setenv("VGM_STACK_DIRS", " /srv/stacks/ ,, /opt/apps/../compose ")
	t.Setenv("VGM_DOCKER_SOCKET", "/tmp/d.sock")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.StackDirs) != 2 || cfg.StackDirs[0] != "/srv/stacks" || cfg.StackDirs[1] != "/opt/compose" {
		t.Fatalf("dirs = %v", cfg.StackDirs)
	}
	if cfg.DockerSocket != "/tmp/d.sock" {
		t.Fatalf("socket = %q", cfg.DockerSocket)
	}
}

func TestLoadRefusesBadStackDirs(t *testing.T) {
	for _, raw := range []string{"stacks", "./stacks", "/", "/srv/..", "/srv/stacks,relative"} {
		t.Setenv("VGM_STACK_DIRS", raw)
		if _, err := Load(); err == nil {
			t.Errorf("VGM_STACK_DIRS=%q was accepted", raw)
		}
	}
}
