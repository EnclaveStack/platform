package httpapi_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/enclavestack/platform/internal/testenv"
	"github.com/enclavestack/platform/pkg/api"
	"github.com/enclavestack/platform/pkg/client"
)

// A project's state (L3-002 §19.6, L2-017 ENV-04, ENV-07).

func settle(t *testing.T, c *client.Client, project, state string) api.Project {
	t.Helper()
	ctx := context.Background()
	p, err := c.UpdateProject(ctx, project, api.UpdateProject{State: &state})
	if err != nil {
		t.Fatalf("%s %s: %v", state, project, err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for !p.Settled {
		if time.Now().After(deadline) {
			t.Fatalf("%s isn't %s: waiting for %v", project, state, p.Waiting)
		}
		time.Sleep(20 * time.Millisecond)
		if p, err = c.GetProject(ctx, project); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func phases(t *testing.T, c *client.Client) map[string]api.Phase {
	t.Helper()
	all, err := c.ListAll(context.Background(), client.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]api.Phase{}
	for _, r := range all {
		out[string(r.Kind)+"/"+r.Name] = r.Status.Phase
	}
	return out
}

func TestAProjectIsPausedStoppedAndStarted(t *testing.T) {
	env := testenv.Start(t)
	admin, _ := env.Token(t, "")
	ctx := context.Background()
	if p, err := admin.CreateProject(ctx, api.CreateProject{Name: "shop"}); err != nil || p.State != api.ProjectRunning || !p.Settled || p.Live {
		t.Fatalf("a new project: %+v %v", p, err)
	}
	shop := admin.InProject("shop")
	mk := func(kind api.Kind, name string, spec any) api.Resource {
		t.Helper()
		r, err := shop.CreateResource(ctx, kind, name, spec)
		if err != nil {
			t.Fatalf("create %s %s: %v", kind, name, err)
		}
		return testenv.WaitReady(t, shop, r.ID)
	}
	db := mk(api.KindDatabase, "main", api.DatabaseSpec{Version: "16"})
	mk(api.KindSecret, "key", api.SecretSpec{Value: "v"})
	app := mk(api.KindApp, "web", api.AppSpec{Image: "nginx", Port: 80})
	job := mk(api.KindJob, "nightly", api.JobSpec{App: "web", Schedule: "* * * * *", Command: []string{"true"}})
	other, err := admin.CreateResource(ctx, api.KindApp, "elsewhere", api.AppSpec{Image: "nginx", Port: 80})
	if err != nil {
		t.Fatal(err)
	}
	testenv.WaitReady(t, admin, other.ID)
	env.Fake.SetData(db.ID, "rows=7")
	want := func(what string, w map[string]api.Phase) {
		t.Helper()
		got := phases(t, shop)
		for k, p := range w {
			if got[k] != p {
				t.Errorf("%s: %s is %s, want %s", what, k, got[k], p)
			}
		}
	}

	settle(t, admin, "shop", api.ProjectPaused)
	want("paused", map[string]api.Phase{"app/web": "stopped", "job/nightly": "stopped", "database/main": "ready", "secret/key": "ready"})
	if env.Fake.Running(app.ID) || !env.Fake.Running(db.ID) {
		t.Error("paused: the app's containers run, or the database's don't")
	}
	_, err = shop.RunNow(ctx, job.ID)
	mustCode(t, err, api.CodeActionNotSupported, "running a job of a paused project")
	if !strings.Contains(err.Error(), "Start the project first") {
		t.Errorf("message %q", err)
	}

	// Made and changed while off: it waits, and is applied when the project is turned on.
	late, err := shop.CreateResource(ctx, api.KindApp, "late", api.AppSpec{Image: "nginx", Port: 80})
	if err != nil {
		t.Fatal(err)
	}
	if r, err := shop.WaitReady(ctx, late.ID, 10*time.Millisecond, nil); err != nil || r.Status.Phase != api.PhaseStopped {
		t.Fatalf("made while paused: %+v %v", r.Status, err)
	}
	if _, err := shop.UpdateResource(ctx, app.ID, map[string]any{"image": "nginx:2"}, nil); err != nil {
		t.Fatal(err)
	}

	settle(t, admin, "shop", api.ProjectStopped)
	want("stopped", map[string]api.Phase{"app/web": "stopped", "database/main": "stopped", "secret/key": "ready"})
	if env.Fake.Running(db.ID) {
		t.Error("stopped: the database runs")
	}
	if r, _ := admin.GetResource(ctx, other.ID); r.Status.Phase != api.PhaseReady {
		t.Errorf("another project's app is %s", r.Status.Phase)
	}

	settle(t, admin, "shop", api.ProjectRunning)
	want("started", map[string]api.Phase{"app/web": "ready", "app/late": "ready", "job/nightly": "ready", "database/main": "ready"})
	if d := env.Fake.Data(db.ID); d != "rows=7" {
		t.Errorf("the database holds %q after a stop and a start", d)
	}
	if r, _ := shop.GetResource(ctx, app.ID); r.Status.ObservedGeneration != r.Generation || r.Outputs["servingRevision"] != float64(2) {
		t.Errorf("the change made while paused wasn't applied: %+v %v", r.Status, r.Outputs)
	}

	// Deleting works while it is off.
	settle(t, admin, "shop", api.ProjectStopped)
	if _, err := shop.DeleteResource(ctx, late.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := shop.WaitGone(ctx, late.ID, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

// A state asked for while resources are still busy with the last one wins in the end.
func TestTheLastProjectStateWins(t *testing.T) {
	env := testenv.Start(t)
	admin, _ := env.Token(t, "")
	ctx := context.Background()
	var ids []string
	for _, n := range []string{"one", "two", "three"} {
		r, err := admin.CreateResource(ctx, api.KindApp, n, api.AppSpec{Image: "nginx", Port: 80})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.ID)
	}
	for i := range 12 { // without waiting: some are being made, some stopped, some started
		state := []string{api.ProjectPaused, api.ProjectRunning, api.ProjectStopped}[i%3]
		if _, err := admin.UpdateProject(ctx, api.DefaultProject, api.UpdateProject{State: &state}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(i) * time.Millisecond)
	}
	settle(t, admin, api.DefaultProject, api.ProjectPaused)
	for _, id := range ids {
		if r, _ := admin.GetResource(ctx, id); r.Status.Phase != api.PhaseStopped || env.Fake.Running(id) {
			t.Errorf("%s is %s, running %v", r.Name, r.Status.Phase, env.Fake.Running(id))
		}
	}
	settle(t, admin, api.DefaultProject, api.ProjectRunning)
	for _, id := range ids {
		if r, _ := admin.GetResource(ctx, id); r.Status.Phase != api.PhaseReady || !env.Fake.Running(id) {
			t.Errorf("%s is %s, running %v", r.Name, r.Status.Phase, env.Fake.Running(id))
		}
	}
}

func TestProjectChangesAreCheckedAndPartial(t *testing.T) {
	env := testenv.Start(t)
	admin, _ := env.Token(t, "")
	ctx := context.Background()
	if _, err := admin.CreateProject(ctx, api.CreateProject{Name: "shop", Description: "the shop"}); err != nil {
		t.Fatal(err)
	}
	bad, empty, from, yes := "off", " ", "prod", true
	_, err := admin.UpdateProject(ctx, "shop", api.UpdateProject{State: &bad})
	mustCode(t, err, api.CodeValidationFailed, "an unknown state")
	_, err = admin.UpdateProject(ctx, "shop", api.UpdateProject{CopiedFrom: &empty})
	mustCode(t, err, api.CodeValidationFailed, "an empty source")
	p, err := admin.UpdateProject(ctx, "shop", api.UpdateProject{Live: &yes, CopiedFrom: &from})
	if err != nil || !p.Live || p.CopiedFrom != "prod" || p.CopiedAt == nil || p.Description != "the shop" || p.State != api.ProjectRunning {
		t.Errorf("%+v %v", p, err)
	}
	if list, _ := admin.ListProjects(ctx); !slices.ContainsFunc(list, func(p api.Project) bool { return p.Name == "shop" && p.Live }) {
		t.Errorf("the list doesn't say so: %+v", list)
	}
}

// A run that is going ends by itself, a VM keeps its disk, and a stack's members follow the project.
func TestRunsVMsAndStacksFollowTheProjectsState(t *testing.T) {
	env := testenv.Start(t)
	admin, _ := env.Token(t, "")
	ctx := context.Background()
	mk := func(kind api.Kind, name string, spec any) api.Resource {
		t.Helper()
		r, err := admin.CreateResource(ctx, kind, name, spec)
		if err != nil {
			t.Fatalf("create %s %s: %v", kind, name, err)
		}
		return testenv.WaitReady(t, admin, r.ID)
	}
	const key = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEXTqZbAPryM1c8TBIUjg6rtRL1Dfr2uR7E954v/Icd4 test@enclave"
	vm := mk(api.KindVM, "box", api.VMSpec{Image: api.ImageDebian12, SSHKeys: []string{key}})
	env.FakeHypervisor.WriteRoot(vm.ID, "kept")
	job := mk(api.KindJob, "slow", api.JobSpec{Image: "busybox", Schedule: "@daily", Command: []string{"sleep", "1"}})
	stack := mk(api.KindStack, "blog", api.StackSpec{Template: "wordpress", Parameters: map[string]any{"domain": "blog.localhost"}})
	run, err := admin.RunNow(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	paused := api.ProjectPaused
	p, err := admin.UpdateProject(ctx, api.DefaultProject, api.UpdateProject{State: &paused})
	if err != nil {
		t.Fatal(err)
	}
	if p.Settled || !slices.Contains(p.Waiting, "job/slow") {
		t.Errorf("a run is still going, but the project says %+v", p)
	}
	settle(t, admin, api.DefaultProject, api.ProjectPaused)
	if got, err := admin.GetRun(ctx, job.ID, run.ID); err != nil || got.Status != api.RunSucceeded {
		t.Errorf("the run was cut off: %+v %v", got, err)
	}
	if v := env.FakeHypervisor.VM(vm.ID); v == nil || v.Running || v.Root != "kept" {
		t.Errorf("the VM is %+v", v)
	}
	members := 0
	for k, ph := range phases(t, admin) {
		kind, name, _ := strings.Cut(k, "/")
		if !strings.HasPrefix(name, "blog") || k == "stack/blog" {
			continue
		}
		members++
		if want := api.Kind(kind).OffIn(api.ProjectPaused); (ph == api.PhaseStopped) != want {
			t.Errorf("%s is %s", k, ph)
		}
	}
	if members == 0 {
		t.Error("the stack has no members")
	}
	settle(t, admin, api.DefaultProject, api.ProjectRunning)
	for k, ph := range phases(t, admin) {
		if ph != api.PhaseReady {
			t.Errorf("after the start %s is %s", k, ph)
		}
	}
	if v := env.FakeHypervisor.VM(vm.ID); !v.Running || v.Root != "kept" {
		t.Errorf("started again, the VM is %+v", v)
	}
	if r, _ := admin.GetResource(ctx, stack.ID); r.Status.Phase != api.PhaseReady {
		t.Errorf("the stack is %s", r.Status.Phase)
	}
}
