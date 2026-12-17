package stack_test

import (
	"context"
	"errors"
	"testing"

	"github.com/voidgrid/voidgrid-management/internal/docker"
	"github.com/voidgrid/voidgrid-management/internal/stack"
)

type fake struct {
	list  []docker.Container
	err   error
	calls int
}

func (f *fake) ComposeContainers(context.Context) ([]docker.Container, error) {
	f.calls++
	return f.list, f.err
}

func ctr(project, service, name, dir, state string) docker.Container {
	return docker.Container{
		Names: []string{"/" + name}, Image: service + ":1", State: state,
		Labels: map[string]string{
			docker.LabelProject: project, docker.LabelService: service, docker.LabelWorkingDir: dir,
		},
	}
}

func TestStacksGroupsAndSorts(t *testing.T) {
	f := &fake{list: []docker.Container{
		ctr("web", "db", "web-db-1", "/srv/stacks/web", "exited"),
		ctr("web", "app", "web-app-2", "/srv/stacks/web", "running"),
		ctr("web", "app", "web-app-1", "/srv/stacks/web/", "running"),
		ctr("blog", "app", "blog-app-1", "/srv/stacks/blog", "running"),
		ctr("old", "app", "old-app-1", "/opt/other/old", "exited"),
	}}
	got, err := stack.NewReader(f, []string{"/srv/stacks", "/opt/other"}).Stacks(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].Name != "blog" || got[1].Name != "old" || got[2].Name != "web" {
		t.Fatalf("stacks = %+v", got)
	}
	web := got[2]
	if web.WorkingDir != "/srv/stacks/web" || len(web.Services) != 2 || web.Services[0].Name != "app" ||
		web.Services[0].Containers[0].Name != "web-app-1" || web.Services[1].Containers[0].State != "exited" {
		t.Errorf("web = %+v", web)
	}
	if r, n := web.Counts(); r != 2 || n != 3 || web.Status() != "partial" {
		t.Errorf("web counts = %d/%d %s", r, n, web.Status())
	}
	if got[0].Status() != "running" || got[1].Status() != "stopped" {
		t.Errorf("statuses = %s, %s", got[0].Status(), got[1].Status())
	}
}

func TestStacksOutsideTheDefinedDirectoriesDoNotExist(t *testing.T) {
	oneOff := ctr("web", "app", "web-app-run-1", "/srv/stacks/web", "exited")
	oneOff.Labels[docker.LabelOneOff] = "True"
	f := &fake{list: []docker.Container{
		ctr("sibling", "a", "a", "/srv/stacks-old/x", "running"),
		ctr("parent", "a", "b", "/srv", "running"),
		ctr("escape", "a", "c", "/srv/stacks/../secret", "running"),
		ctr("relative", "a", "d", "srv/stacks/x", "running"),
		ctr("nodir", "a", "e", "", "running"),
		ctr("", "a", "f", "/srv/stacks/x", "running"),
		oneOff,
	}}
	got, err := stack.NewReader(f, []string{"/srv/stacks"}).Stacks(t.Context())
	if err != nil || len(got) != 0 {
		t.Fatalf("stacks = %+v, %v; want none", got, err)
	}
	f.list = []docker.Container{ctr("root", "a", "a", "/srv/stacks", "running")}
	if got, _ := stack.NewReader(f, []string{"/srv/stacks"}).Stacks(t.Context()); len(got) != 1 {
		t.Errorf("a stack in the defined directory itself = %+v", got)
	}
}

func TestNoDirectoriesMeansNoStacksAndNoDockerCall(t *testing.T) {
	f := &fake{err: errors.New("no daemon")}
	r := stack.NewReader(f, nil)
	got, err := r.Stacks(t.Context())
	if err != nil || got == nil || len(got) != 0 || f.calls != 0 {
		t.Fatalf("stacks = %v, %v, calls %d", got, err, f.calls)
	}
	if r.Dirs() == nil {
		t.Error("Dirs() should be empty, not nil")
	}
	if _, err := stack.NewReader(f, []string{"/srv"}).Stacks(t.Context()); err == nil {
		t.Error("a daemon error was swallowed")
	}
}
