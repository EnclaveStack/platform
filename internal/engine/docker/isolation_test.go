//go:build docker

package docker

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/image"

	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/internal/firewall"
	"github.com/enclavestack/platform/internal/vmlink"
	"github.com/enclavestack/platform/pkg/api"
)

// Limits, permissions, the keeper of volumes and lost data on real Docker (L2-018, ADR-069 – ADR-071).

// pruneOnly runs Docker's clean-up of stopped containers and of every unused volume, limited to what belongs
// to one resource: these tests may run beside other people's containers.
func pruneOnly(t *testing.T, d *Driver, resourceID string) (containers, volumes []string) {
	t.Helper()
	ctx := context.Background()
	mine := filters.Arg("label", LabelResourceID+"="+resourceID)
	cs, err := d.cli.ContainersPrune(ctx, filters.NewArgs(mine))
	if err != nil {
		t.Fatal(err)
	}
	vs, err := d.cli.VolumesPrune(ctx, filters.NewArgs(mine, filters.Arg("all", "true")))
	if err != nil {
		t.Fatal(err)
	}
	return cs.ContainersDeleted, vs.VolumesDeleted
}

func TestCleaningUpDockerKeepsAStoppedDatabase(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	r := resource(api.KindDatabase, "it-keep-"+suffix())
	cleanup(t, d, r, engine.ObjectStore{})
	in := engine.EnsureInput{Resource: r, Spec: api.DatabaseSpec{Engine: "postgres", Version: "16"}, Password: "pw-" + suffix()}
	ensure(t, d, in)
	engineSQL(t, d, r, in.Spec.(api.DatabaseSpec), in.Password, "CREATE TABLE kept (v text); INSERT INTO kept VALUES ('survives')")
	if err := d.StopResource(ctx, r); err != nil {
		t.Fatal(err)
	}
	cs, vs := pruneOnly(t, d, r.ID)
	if len(cs) != 1 || len(vs) != 0 {
		t.Fatalf("pruned containers %v, volumes %v", cs, vs)
	}
	in.HasData = true
	ensure(t, d, in)
	if got := strings.TrimSpace(engineSQL(t, d, r, in.Spec.(api.DatabaseSpec), in.Password, "SELECT v FROM kept")); got != "survives" {
		t.Errorf("after the clean-up: %q", got)
	}
	// Without the keeper the same clean-up takes the volume: the test tests something.
	if err := d.StopResource(ctx, r); err != nil {
		t.Fatal(err)
	}
	for _, name := range keepers(t, d) {
		if err := d.remove(ctx, name); err != nil {
			t.Fatal(err)
		}
	}
	if _, vs := pruneOnly(t, d, r.ID); len(vs) != 1 {
		t.Fatalf("without the keeper: %v", vs)
	}
	// And then nothing is made in its place, until someone says so.
	if _, err := d.Ensure(ctx, in, &steps{}); !engine.IsDataGone(err) || !engine.IsPermanent(err) {
		t.Fatalf("lost data: %v", err)
	}
	if ok, _ := d.volumeExists(ctx, engine.VolumeName(r)); ok {
		t.Error("an empty volume was made")
	}
	in.HasData = false
	ensure(t, d, in)
}

func keepers(t *testing.T, d *Driver) []string {
	t.Helper()
	cs, err := d.cli.ContainerList(context.Background(), container.ListOptions{All: true, Filters: filters.NewArgs(filters.Arg("name", "^/"+keeperPrefix))})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range cs {
		out = append(out, strings.TrimPrefix(firstName(c.Names), "/"))
	}
	return out
}

func TestTheKeeperFollowsTheVolumes(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	a, b := newVolume(t, d), newVolume(t, d)
	holds := func() map[string]bool {
		if err := d.keepVolumes(ctx); err != nil {
			t.Fatal(err)
		}
		ks := keepers(t, d)
		if len(ks) != 1 {
			t.Fatalf("keepers %v", ks)
		}
		c, err := d.cli.ContainerInspect(ctx, ks[0])
		if err != nil || !c.State.Running {
			t.Fatalf("%+v %v", c.State, err)
		}
		if h := c.HostConfig; h.NetworkMode != "none" || !h.ReadonlyRootfs || len(h.CapDrop) == 0 || h.CapDrop[0] != "ALL" {
			t.Errorf("the keeper can do more than nothing: %+v", h)
		}
		out := map[string]bool{}
		for _, m := range c.Mounts {
			if m.RW {
				t.Errorf("%s is writable", m.Name)
			}
			out[m.Name] = true
		}
		return out
	}
	if h := holds(); !h[engine.FilesystemVolume(a.ID)] || !h[engine.FilesystemVolume(b.ID)] {
		t.Errorf("holds %v", h)
	}
	before := keepers(t, d)[0]
	if holds(); keepers(t, d)[0] != before {
		t.Error("the keeper was replaced for nothing")
	}
	// Someone stopped it: it runs again.
	if err := d.cli.ContainerKill(ctx, before, "KILL"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		c, err := d.cli.ContainerInspect(ctx, before)
		return err == nil && !c.State.Running
	})
	holds()
	// It never stands in the way of a delete.
	if err := d.Delete(ctx, a, engine.ObjectStore{}); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.volumeExists(ctx, engine.FilesystemVolume(a.ID)); ok || err != nil {
		t.Errorf("still there: %v %v", ok, err)
	}
	if h := holds(); h[engine.FilesystemVolume(a.ID)] || !h[engine.FilesystemVolume(b.ID)] {
		t.Errorf("holds %v", h)
	}
}

func TestLimitsAndPermissionsOfContainers(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	app := resource(api.KindApp, "it-limits-"+suffix())
	cleanup(t, d, app, engine.ObjectStore{})
	spec := api.AppSpec{Image: "nginx:1.27-alpine", Port: 80, MemoryMiB: 64, Replicas: 1, Strategy: api.StrategyRolling, ContainerLimits: api.ContainerLimits{CPUs: 0.5}}
	inspect := func(revision int64) container.InspectResponse {
		if _, _, err := deploy(t, d, app, spec, revision); err != nil {
			t.Fatal(err)
		}
		c, err := d.cli.ContainerInspect(ctx, replicaName(app, revision, 1))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := inspect(1)
	if h := c.HostConfig; h.NanoCPUs != 5e8 || h.PidsLimit == nil || *h.PidsLimit != appPidsLimit || h.CPUShares != appCPUWeight || len(h.CapDrop) != len(droppedCapabilities) || len(h.SecurityOpt) != 1 {
		t.Errorf("limits %+v %v %v", h.Resources, h.CapDrop, h.SecurityOpt)
	}
	// Above what the engine has: all of it, not a refusal. And Docker's own permissions on request.
	spec.CPUs, spec.DockerPermissions = 64, true
	app.Generation = 2
	info, err := d.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if h := inspect(2).HostConfig; h.NanoCPUs != int64(info.CPUs)*1e9 || len(h.CapDrop) != 0 || len(h.SecurityOpt) != 0 || *h.PidsLimit != appPidsLimit {
		t.Errorf("limits %+v %v %v", h.Resources, h.CapDrop, h.SecurityOpt)
	}

	// In effect, not only configured.
	job := resource(api.KindJob, "it-limits-job-"+suffix())
	cleanup(t, d, job, engine.ObjectStore{})
	status := func(docker bool) string {
		run := jobRun(job, "sh", "-c", "grep -E 'CapBnd|NoNewPrivs' /proc/self/status; cat /sys/fs/cgroup/pids.max /sys/fs/cgroup/cpu.max; ping -c 1 -W 1 127.0.0.1 >/dev/null 2>&1; echo ping=$?")
		run.CPUs, run.DockerPermissions = 0.25, docker
		if err := d.StartJob(ctx, run); err != nil {
			t.Fatal(err)
		}
		res, err := d.WaitJob(ctx, run.RunID, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		return string(res.Output)
	}
	if s := status(false); !strings.Contains(s, "NoNewPrivs:\t1") || !strings.Contains(s, "\n2048\n") || !strings.Contains(s, "25000 100000") || strings.Contains(s, "00000000a80425fb") {
		t.Errorf("restricted: %s", s)
	}
	if s := status(true); !strings.Contains(s, "NoNewPrivs:\t0") || !strings.Contains(s, "00000000a80425fb") {
		t.Errorf("with Docker's permissions: %s", s)
	}
	stuck := jobRun(job, "sh", "-c", "i=0; while [ $i -lt 3000 ]; do sleep 20 & i=$((i+1)); done; echo made-them-all")
	stuck.MemoryMiB = 1024
	if err := d.StartJob(ctx, stuck); err != nil {
		t.Fatal(err)
	}
	if res, err := d.WaitJob(ctx, stuck.RunID, time.Minute); err != nil || strings.Contains(string(res.Output), "made-them-all") {
		t.Errorf("3,000 processes were allowed: %+v %v", res.ExitCode, err)
	}
}

// The networks of two projects: names and addresses of one lead nowhere from the other (ISO-02).
func TestProjectsCannotReachEachOther(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	where := map[string]engine.Placement{}
	for _, project := range []string{"it-a-" + suffix(), "it-b-" + suffix()} {
		cidr, _, _ := randomCIDR()
		n := &domain.Resource{ID: "project-network-" + project, Kind: api.KindNetwork, Project: project, Name: engine.ProjectNetworkName}
		if _, err := d.EnsureNetwork(ctx, engine.NetworkInput{Resource: n, Spec: api.NetworkSpec{CIDR: cidr}}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := d.DeleteNetwork(context.Background(), n); err != nil {
				t.Error(err)
			}
		})
		where[project] = engine.Placement{Network: engine.DockerNetwork(project, engine.ProjectNetworkName)}
	}
	var cache *domain.Resource
	var home string
	var ip string
	for project, p := range where {
		cache, home = resource(api.KindCache, "it-iso-"+suffix()), project
		cache.Project = project
		cleanup(t, d, cache, engine.ObjectStore{})
		out := ensure(t, d, engine.EnsureInput{Resource: cache, Spec: api.CacheSpec{Version: "7", MaxMemoryMiB: 64}, Placement: p})
		ip, _ = out[engine.OutputPrivateIP].(string)
		break
	}
	if ip == "" {
		t.Fatal("no private address")
	}
	for project, p := range where {
		byName, _ := runIn(t, d, p, "sh", "-c", "echo PING | nc -w 3 "+engine.ContainerName(cache)+" 6379 | grep -q PONG")
		byIP, _ := runIn(t, d, p, "sh", "-c", "echo PING | nc -w 3 "+ip+" 6379 | grep -q PONG")
		if inside := project == home; (byName == 0) != inside || (byIP == 0) != inside {
			t.Errorf("from %s (home %v): by name %d, by address %d", project, inside, byName, byIP)
		}
	}
	if code, out := runIn(t, d, engine.Placement{}, "sh", "-c", "echo PING | nc -w 3 "+ip+" 6379 | grep -q PONG"); code == 0 {
		t.Errorf("reached from the shared network: %s", out)
	}
}

func TestARangeSomethingElseUsesIsRecognised(t *testing.T) {
	d := newDriver(t)
	cidr, _, _ := randomCIDR()
	newNetwork(t, d, api.NetworkSpec{CIDR: cidr})
	r := resource(api.KindNetwork, "it-net-"+suffix())
	_, err := d.EnsureNetwork(context.Background(), engine.NetworkInput{Resource: r, Spec: api.NetworkSpec{CIDR: cidr}})
	if !engine.IsRangeTaken(err) {
		t.Errorf("want a taken range, got %v", err)
	}
}

// Docker's clean-up also takes EnclaveStack's own helper images while nothing uses them. Found by running the
// real commands: a stopped project couldn't start again, because the driver remembered the image as there.
func TestHelperImagesAreBuiltAgainAfterACleanUp(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	for name, h := range map[string]struct {
		tag    string
		ensure func(context.Context) error
	}{
		"firewall": {firewall.ImageTag(), d.ensureNetfilterImage},
		"vm link":  {vmlink.ImageTag(), d.ensureVMLinkImage},
	} {
		if err := h.ensure(ctx); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := d.cli.ImageRemove(ctx, h.tag, image.RemoveOptions{Force: true}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := h.ensure(ctx); err != nil {
			t.Fatalf("%s again: %v", name, err)
		}
		if ok, err := d.ImageExists(ctx, h.tag); err != nil || !ok {
			t.Errorf("%s: %v %v", name, ok, err)
		}
	}
}

// A run's address is known to the other machines before it starts (XNET-07).
func TestARunThatWaitsIsListedWithItsAddress(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	n := &domain.Resource{ID: "net_" + suffix(), Kind: api.KindNetwork, Name: "it-wait-" + suffix(), Generation: 1}
	if _, err := d.EnsureNetwork(ctx, engine.NetworkInput{Resource: n, Spec: api.NetworkSpec{CIDR: "10.211.44.0/24"}}); err != nil {
		t.Fatal(err)
	}
	net := engine.DockerNetwork(n.Project, n.Name)
	run := engine.JobRun{RunID: "run_" + suffix(), ResourceID: "job_" + suffix(), Name: "wait", Image: "busybox:1.37", Command: []string{"sleep", "3"},
		MemoryMiB: 64, Placement: engine.Placement{Network: net, Subnet: "10.211.44.0/24"}, CreateOnly: true}
	t.Cleanup(func() {
		_ = d.remove(ctx, jobContainerName(run))
		_ = d.DeleteNetwork(ctx, n)
	})
	if err := d.StartJob(ctx, run); err != nil {
		t.Fatal(err)
	}
	c, err := d.inspect(ctx, jobContainerName(run))
	if err != nil || c == nil || c.State.Status != "created" {
		t.Fatalf("the run already started: %+v %v", c, err)
	}
	member := func() (out engine.NetworkMember) {
		t.Helper()
		infos, err := d.NetworkEndpoints(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range infos {
			for _, m := range i.Members {
				if i.Name == net && m.Container == jobContainerName(run) {
					out = m
				}
			}
		}
		return out
	}
	waiting := member()
	if !strings.HasPrefix(waiting.Address, "10.211.44.") {
		t.Fatalf("the waiting run isn't listed: %+v", waiting)
	}
	run.CreateOnly = false
	if err := d.StartJob(ctx, run); err != nil {
		t.Fatal(err)
	}
	// Nothing about it changes when it starts, or the other machines would replace its stand-ins.
	if running := member(); !reflect.DeepEqual(running, waiting) {
		t.Errorf("waiting %+v, running %+v", waiting, running)
	}
	if res, err := d.WaitJob(ctx, run.RunID, time.Minute); err != nil || res.ExitCode != 0 {
		t.Errorf("%+v %v", res, err)
	}
}
