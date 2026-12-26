package reconciler_test

import (
	"context"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/internal/server"
	"github.com/enclavestack/platform/internal/testenv"
	"github.com/enclavestack/platform/pkg/api"
	"github.com/enclavestack/platform/pkg/client"
)

// A network per project, limits and missing data (L2-018) through the real API on the fake engine.

func adminOf(t *testing.T, env *testenv.Env) *client.Client {
	t.Helper()
	c, _ := env.Token(t, "")
	return c
}

func in(c *client.Client, project string) *client.Client {
	copied := *c
	copied.Project = project
	return &copied
}

func newProject(t *testing.T, c *client.Client, name string) api.Project {
	t.Helper()
	p, err := c.CreateProject(context.Background(), api.CreateProject{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestANewProjectHasANetworkOfItsOwn(t *testing.T) {
	env := testenv.Start(t, testenv.WithConfig(func(c *server.Config) { c.DriftEvery = 100 * time.Millisecond }))
	c, ctx := adminOf(t, env), context.Background()
	env.Fake.TakeRange("10.200.0.0/22") // of another program
	if _, err := c.CreateResource(ctx, api.KindNetwork, "mine", api.NetworkSpec{CIDR: "10.200.4.0/24"}); err != nil {
		t.Fatal(err)
	}
	def, err := c.GetProject(ctx, api.DefaultProject)
	if err != nil || def.Isolated {
		t.Errorf("default keeps the shared network: %+v %v", def, err)
	}
	place := func(project string) (api.Resource, engine.Placement) {
		r, err := in(c, project).CreateResource(ctx, api.KindApp, "api", api.AppSpec{Image: "nginx:1.27-alpine", Port: 80})
		if err != nil {
			t.Fatal(err)
		}
		r = waitReadyWithin(t, c, r.ID, 10*time.Second)
		return r, env.Fake.PlacementOf(r.ID)
	}
	if _, p := place(api.DefaultProject); p.Network != "" {
		t.Errorf("default: %+v", p)
	}
	ranges := map[string]string{"shop": "10.200.8.0/22", "blog": "10.200.12.0/22"} // the first two are in use
	apps := map[string]api.Resource{}
	for _, name := range []string{"shop", "blog"} {
		if p := newProject(t, c, name); !p.Isolated {
			t.Errorf("%s isn't isolated", name)
		}
		r, p := place(name)
		apps[name] = r
		if p.Network != engine.DockerNetwork(name, engine.ProjectNetworkName) || !inRange(t, r.Outputs[engine.OutputPrivateIP], ranges[name]) {
			t.Errorf("%s: %+v %v", name, p, r.Outputs[engine.OutputPrivateIP])
		}
	}
	if _, err := c.CreateResource(ctx, api.KindNetwork, "clash", api.NetworkSpec{CIDR: "10.200.8.0/24"}); apiCode(err) != api.CodeValidationFailed {
		t.Errorf("a network over a project's range: %v", err)
	}

	// Removed outside EnclaveStack, it comes back with the same range.
	net := strings.TrimPrefix(engine.DockerNetwork("shop", engine.ProjectNetworkName), "es-net-") // the fake adds it
	if !env.Fake.HasNetwork(net) {
		t.Fatal("the project has no network")
	}
	env.Fake.KillNetwork(net)
	waitFor(t, 10*time.Second, func() bool { return env.Fake.HasNetwork(net) })
	if n, err := env.Running.Store.GetProjectNetwork(ctx, "shop"); err != nil || n.CIDR != ranges["shop"] {
		t.Errorf("%+v %v", n, err)
	}

	// It goes with the project, and its range is free again.
	if _, err := c.DeleteResource(ctx, apps["shop"].ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.WaitGone(ctx, apps["shop"].ID, 20*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteProject(ctx, "shop"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		left, _ := env.Running.Store.ProjectNetworks(ctx, true)
		return !env.Fake.HasNetwork(net) && len(left) == 0
	})
	newProject(t, c, "again")
	if r, _ := place("again"); !inRange(t, r.Outputs[engine.OutputPrivateIP], ranges["shop"]) {
		t.Errorf("the range isn't used again: %v", r.Outputs[engine.OutputPrivateIP])
	}
}

func TestProjectNetworksSurviveARestart(t *testing.T) {
	env := testenv.Start(t)
	c, ctx := adminOf(t, env), context.Background()
	newProject(t, c, "shop")
	r, err := in(c, "shop").CreateResource(ctx, api.KindCache, "jobs", api.CacheSpec{})
	if err != nil {
		t.Fatal(err)
	}
	waitReadyWithin(t, c, r.ID, 10*time.Second)
	before, _ := env.Running.Store.GetProjectNetwork(ctx, "shop")
	env = env.Restart(t)
	after, err := env.Running.Store.GetProjectNetwork(ctx, "shop")
	if err != nil || before != after || !netip.MustParsePrefix("10.200.0.0/14").Overlaps(netip.MustParsePrefix(after.CIDR)) {
		t.Errorf("%+v, then %+v %v", before, after, err)
	}
}

func TestLostDataIsNeverReplacedByNothing(t *testing.T) {
	env := testenv.Start(t, testenv.WithConfig(func(c *server.Config) { c.DriftEvery = 100 * time.Millisecond }))
	c, ctx := adminOf(t, env), context.Background()
	for _, tc := range []struct {
		kind api.Kind
		name string
		spec any
	}{
		{api.KindDatabase, "orders", api.DatabaseSpec{}},
		{api.KindCache, "sessions", api.CacheSpec{}},
		{api.KindSearch, "docs", api.SearchSpec{}},
		{api.KindBucket, "files", api.BucketSpec{}},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			r, err := c.CreateResource(ctx, tc.kind, tc.name, tc.spec)
			if err != nil {
				t.Fatal(err)
			}
			r = waitReadyWithin(t, c, r.ID, 10*time.Second)
			if _, err := c.Action(ctx, r.ID, api.ActionStartEmpty); apiCode(err) != api.CodeActionNotSupported {
				t.Errorf("starting a healthy one empty: %v", err)
			}
			env.Fake.LoseData(&domain.Resource{ID: r.ID, Kind: tc.kind, Name: tc.name})
			waitFor(t, 10*time.Second, func() bool { r, _ = c.GetResource(ctx, r.ID); return r.Status.Phase == api.PhaseFailed })
			if r.Outputs[engine.OutputDataGone] != true || !strings.Contains(r.Status.Message, "enclave start-empty "+string(tc.kind)+" "+tc.name) {
				t.Errorf("%v %q", r.Outputs, r.Status.Message)
			}
			// A retry doesn't help it over that.
			if _, err := c.Action(ctx, r.ID, api.ActionReconcile); err != nil {
				t.Fatal(err)
			}
			if f := waitFailed(t, c, r.ID); f.Outputs[engine.OutputDataGone] != true {
				t.Errorf("after a retry: %+v", f)
			}
			if _, err := c.Action(ctx, r.ID, api.ActionStartEmpty); err != nil {
				t.Fatal(err)
			}
			if r = waitReadyWithin(t, c, r.ID, 10*time.Second); r.Outputs[engine.OutputDataGone] != nil {
				t.Errorf("still marked: %v", r.Outputs)
			}
			// From now on it has data again.
			env.Fake.LoseData(&domain.Resource{ID: r.ID, Kind: tc.kind, Name: tc.name})
			waitFor(t, 10*time.Second, func() bool { r, _ = c.GetResource(ctx, r.ID); return r.Status.Phase == api.PhaseFailed })
			if _, err := c.Action(ctx, r.ID, api.ActionStartEmpty); err != nil {
				t.Fatal(err)
			}
			waitReadyWithin(t, c, r.ID, 10*time.Second)
		})
	}
	app, err := c.CreateResource(ctx, api.KindApp, "api", api.AppSpec{Image: "nginx:1.27-alpine"})
	if err != nil {
		t.Fatal(err)
	}
	waitReadyWithin(t, c, app.ID, 10*time.Second)
	if _, err := c.Action(ctx, app.ID, api.ActionStartEmpty); apiCode(err) != api.CodeActionNotSupported {
		t.Errorf("an app has no data: %v", err)
	}
}

func TestLiveDataCannotBeDeleted(t *testing.T) {
	env := testenv.Start(t)
	c, ctx := adminOf(t, env), context.Background()
	newProject(t, c, "shop")
	shop := in(c, "shop")
	make := func(kind api.Kind, name string, spec any) api.Resource {
		r, err := shop.CreateResource(ctx, kind, name, spec)
		if err != nil {
			t.Fatal(err)
		}
		return waitReadyWithin(t, c, r.ID, 10*time.Second)
	}
	db, vol := make(api.KindDatabase, "orders", api.DatabaseSpec{}), make(api.KindVolume, "uploads", api.VolumeSpec{Type: api.VolumeFilesystem})
	app := make(api.KindApp, "api", api.AppSpec{Image: "nginx:1.27-alpine"})
	mark := func(live bool) {
		if _, err := c.UpdateProject(ctx, "shop", api.UpdateProject{Live: &live}); err != nil {
			t.Fatal(err)
		}
	}
	mark(true)
	for _, r := range []api.Resource{db, vol} {
		if _, err := c.DeleteResource(ctx, r.ID, nil); apiCode(err) != api.CodeProjectLive || !strings.Contains(err.Error(), "enclave project update shop --live=false") {
			t.Errorf("%s: %v", r.Name, err)
		}
	}
	if _, err := c.DeleteResource(ctx, app.ID, nil); err != nil {
		t.Errorf("an app holds no data: %v", err)
	}
	mark(false)
	for _, r := range []api.Resource{db, vol} {
		if _, err := c.DeleteResource(ctx, r.ID, nil); err != nil {
			t.Errorf("%s without the mark: %v", r.Name, err)
		}
	}
}

func TestLimitsReachTheEngine(t *testing.T) {
	env := testenv.Start(t)
	c, ctx := adminOf(t, env), context.Background()
	limits := api.ContainerLimits{CPUs: 0.5, DockerPermissions: true}
	job := newJob(t, c, "report", api.JobSpec{Schedule: "@daily", Image: "alpine:3.22", ContainerLimits: limits})
	run, err := c.RunNow(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, c, job.ID, run.ID)
	if jr, ok := env.Fake.JobRunOf(run.ID); !ok || jr.CPUs != 0.5 || !jr.DockerPermissions {
		t.Errorf("the run started without its limits: %+v", jr)
	}
	for _, cpus := range []float64{-1, 0.05, 65} {
		_, err := c.CreateResource(ctx, api.KindApp, "api", api.AppSpec{Image: "nginx:1.27-alpine", ContainerLimits: api.ContainerLimits{CPUs: cpus}})
		if apiCode(err) != api.CodeValidationFailed {
			t.Errorf("%v processors: %v", cpus, err)
		}
	}
}
