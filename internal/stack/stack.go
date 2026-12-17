// Package stack reads the compose stacks running on the host. It is read-only:
// everything comes from the Docker API and the labels compose puts on
// containers (design S2). It reads no files and changes nothing.
//
// Only containers whose compose working directory is inside one of the defined
// stacks directories exist as far as this package is concerned (design S10).
package stack

import (
	"context"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/voidgrid/voidgrid-management/internal/docker"
)

// Lister lists the containers compose created.
type Lister interface {
	ComposeContainers(ctx context.Context) ([]docker.Container, error)
}

// Stack is one compose project.
type Stack struct {
	Name string
	// WorkingDir is the directory on the host the project was started from.
	WorkingDir string
	Services   []Service
}

// Service is one compose service and its containers.
type Service struct {
	Name       string
	Containers []Container
}

// Container is one of a service's containers.
type Container struct {
	Name   string
	Image  string
	State  string
	Health string
}

// Counts returns how many of the stack's containers are running, and how many
// it has.
func (s Stack) Counts() (running, total int) {
	for _, svc := range s.Services {
		for _, c := range svc.Containers {
			total++
			if c.State == "running" {
				running++
			}
		}
	}
	return running, total
}

// Status is "running" when every container is, "stopped" when none is, and
// "partial" otherwise. It says nothing about health.
func (s Stack) Status() string {
	running, total := s.Counts()
	switch running {
	case total:
		return "running"
	case 0:
		return "stopped"
	}
	return "partial"
}

// Reader reads stacks from a Docker daemon.
type Reader struct {
	docker Lister
	dirs   []string
}

// NewReader returns a Reader limited to stacks under dirs, which must be clean
// absolute paths.
func NewReader(lister Lister, dirs []string) *Reader {
	return &Reader{docker: lister, dirs: slices.Clone(dirs)}
}

// Dirs returns the defined stacks directories.
func (r *Reader) Dirs() []string { return append([]string{}, r.dirs...) }

// inScope reports whether dir is a defined directory or inside one. The
// comparison is on the path text: these are host paths this process can't see.
func (r *Reader) inScope(dir string) bool {
	if !path.IsAbs(dir) {
		return false
	}
	dir = path.Clean(dir)
	for _, d := range r.dirs {
		if dir == d || strings.HasPrefix(dir, d+"/") {
			return true
		}
	}
	return false
}

// Stacks returns the stacks in scope, sorted by name, with their services and
// containers sorted too. With no directories defined it returns none without
// asking the daemon.
func (r *Reader) Stacks(ctx context.Context) ([]Stack, error) {
	if len(r.dirs) == 0 {
		return []Stack{}, nil
	}
	containers, err := r.docker.ComposeContainers(ctx)
	if err != nil {
		return nil, err
	}

	services := map[string]map[string][]Container{}
	dirs := map[string]string{}
	for _, c := range containers {
		project, service := c.Labels[docker.LabelProject], c.Labels[docker.LabelService]
		dir := c.Labels[docker.LabelWorkingDir]
		// "docker compose run" leaves one-off containers that are not part of
		// the stack's state.
		if project == "" || strings.EqualFold(c.Labels[docker.LabelOneOff], "true") || !r.inScope(dir) {
			continue
		}
		if services[project] == nil {
			services[project] = map[string][]Container{}
		}
		// Containers of one project normally agree. If not, pick the same one
		// every time.
		if cur, ok := dirs[project]; !ok || path.Clean(dir) < cur {
			dirs[project] = path.Clean(dir)
		}
		services[project][service] = append(services[project][service], Container{
			Name: c.Name(), Image: c.Image, State: c.State, Health: c.Health(),
		})
	}

	stacks := make([]Stack, 0, len(services))
	for project, byService := range services {
		st := Stack{Name: project, WorkingDir: dirs[project]}
		for name, cs := range byService {
			sort.Slice(cs, func(i, j int) bool { return cs[i].Name < cs[j].Name })
			st.Services = append(st.Services, Service{Name: name, Containers: cs})
		}
		sort.Slice(st.Services, func(i, j int) bool { return st.Services[i].Name < st.Services[j].Name })
		stacks = append(stacks, st)
	}
	sort.Slice(stacks, func(i, j int) bool { return stacks[i].Name < stacks[j].Name })
	return stacks, nil
}
