//go:build docker

package docker

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/image"
	dockerregistry "github.com/docker/docker/api/types/registry"
	"github.com/docker/go-connections/nat"
	"golang.org/x/crypto/bcrypt"

	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/internal/registry"
	"github.com/enclavestack/platform/pkg/api"
)

// Portable environments on real Docker (L2-017).

func TestCacheModesOnRedis(t *testing.T) {
	d := newDriver(t)
	r := resource(api.KindCache, "it-modes-"+suffix())
	cleanup(t, d, r, engine.ObjectStore{})
	redis := func(args ...string) string {
		t.Helper()
		res, err := d.exec(context.Background(), engine.ContainerName(r), append([]string{"redis-cli"}, args...), nil)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(res.Output)
	}
	spec := api.CacheSpec{Engine: "redis", Version: "7", MaxMemoryMiB: 64, Mode: api.CacheModeDurable}
	out := ensure(t, d, engine.EnsureInput{Resource: r, Spec: spec})
	redis("SET", "first", "kept")
	// Fill it past 64 MiB, 1 MiB at a time (Redis checks the limit when a script starts): writes are
	// refused and nothing already there goes.
	const mib = `for i=1,16 do redis.call('SET',ARGV[1]..i,string.rep('x',65536)) end`
	refused := ""
	for i := 0; i < 100 && refused == ""; i++ {
		if got := redis("EVAL", mib, "0", fmt.Sprintf("big:%d:", i)); strings.Contains(got, "OOM") {
			refused = got
		}
	}
	if refused == "" {
		t.Error("a full durable cache still takes writes")
	}
	if got := redis("GET", "first"); got != "kept" {
		t.Errorf("first = %q", got)
	}
	if got := redis("INFO", "stats"); !strings.Contains(got, "evicted_keys:0") {
		t.Errorf("keys were evicted: %s", got)
	}
	// The other mode, in place: the same port and data.
	r.Generation, spec.Mode = 2, api.CacheModeCache
	if again := ensure(t, d, engine.EnsureInput{Resource: r, Spec: spec}); again["port"] != out["port"] {
		t.Errorf("the port moved from %v to %v", out["port"], again["port"])
	}
	if got := redis("CONFIG", "GET", "maxmemory-policy"); !strings.Contains(got, "allkeys-lru") {
		t.Errorf("policy %q", got)
	}
	if got := redis("GET", "first"); got != "kept" {
		t.Errorf("after the change first = %q", got)
	}
}

func beforeContainers(t *testing.T, d *Driver, r *domain.Resource) int {
	t.Helper()
	list, err := d.cli.ContainerList(context.Background(), container.ListOptions{All: true, Filters: filters.NewArgs(
		filters.Arg("label", LabelResourceID+"="+r.ID), filters.Arg("label", LabelKind+"="+kindBeforeDeploy))})
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

func TestBeforeDeploy(t *testing.T) {
	d := fastDriver(t)
	ctx := context.Background()
	r := resource(api.KindApp, "it-before-"+suffix())
	cleanup(t, d, r, engine.ObjectStore{})
	spec := api.AppSpec{Image: "nginx:1.27-alpine", Port: 80, MemoryMiB: 64, Strategy: api.StrategyRolling, Replicas: 2,
		BeforeDeploy: &api.BeforeDeploy{Command: []string{"sh", "-c", "test \"$LEVEL\" = one && test -d /etc/nginx"}, TimeoutSeconds: 60}}
	run := func(rev int64) (engine.Outputs, *narrator, error) {
		n := &narrator{}
		out, err := d.Ensure(ctx, engine.EnsureInput{Resource: r, Spec: spec, Revision: rev, Env: map[string]string{"LEVEL": "one"}}, n)
		return out, n, err
	}
	out, n, err := run(1)
	if err != nil {
		t.Fatal(err)
	}
	r.ServingRevision = out[engine.OutputServingRevision].(int64)
	events := strings.Join(n.events, "\n")
	done, first := strings.Index(events, "before_deploy_succeeded"), strings.Index(events, "revision_started")
	if done < 0 || first < done || strings.Count(events, "before_deploy_started") != 1 {
		t.Errorf("once, and before the revision starts (BFD-02): %s", events)
	}
	// Repairing the same generation doesn't run it again (BFD-04).
	if _, n, err = run(2); err != nil || strings.Contains(strings.Join(n.events, ""), "before_deploy") {
		t.Errorf("repair: %v %v", n.events, err)
	}

	// A failure: exit code, output, and the old revision still answers (BFD-03).
	for _, c := range []struct {
		command string
		timeout int
		want    []string
	}{
		{"echo no such table; exit 3", 60, []string{"exited with code 3", "no such table", "Revision 1 is still serving"}},
		{"echo working; sleep 60", 2, []string{"didn't finish in 2s", "working", "Revision 1 is still serving"}},
	} {
		r.Generation++
		spec.BeforeDeploy = &api.BeforeDeploy{Command: []string{"sh", "-c", c.command}, TimeoutSeconds: c.timeout}
		_, _, err := run(r.Generation)
		if !engine.IsPermanent(err) {
			t.Fatalf("%s: %v", c.command, err)
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %q lacks %q", c.command, err, w)
			}
		}
		if got := revisionsOf(t, d, r); len(got) != 2 {
			t.Errorf("containers after a failure: %v", got)
		}
		if n := beforeContainers(t, d, r); n != 0 {
			t.Errorf("%d before-deploy containers left", n)
		}
		if _, err := probeGet(ctx, d, "http://"+engine.ContainerName(r)+"/"); err != nil {
			t.Errorf("the app stopped answering: %v", err)
		}
	}

	// Interrupted while it runs: the next attempt starts it again, and the leftover is no revision (BFD-05).
	r.Generation++
	spec.BeforeDeploy = &api.BeforeDeploy{Command: []string{"sleep", "30"}, TimeoutSeconds: 60}
	short, cancel := context.WithTimeout(ctx, 4*time.Second)
	_, err = d.Ensure(short, engine.EnsureInput{Resource: r, Spec: spec, Revision: 9, Env: map[string]string{}}, &narrator{})
	cancel()
	if err == nil || engine.IsPermanent(err) {
		t.Errorf("an interruption must be tried again: %v", err)
	}
	if n := beforeContainers(t, d, r); n != 1 {
		t.Fatalf("%d leftover containers, want the interrupted one", n)
	}
	if got := revisionsOf(t, d, r); len(got) != 2 {
		t.Errorf("the leftover counts as a revision: %v", got)
	}
	spec.BeforeDeploy.Command = []string{"true"}
	if _, _, err = run(10); err != nil {
		t.Errorf("the next attempt: %v", err)
	}
	if n := beforeContainers(t, d, r); n != 0 {
		t.Errorf("%d before-deploy containers left at the end", n)
	}
}

// Each before-deploy run or job from an image that declares a volume, as postgres does, left one behind.
func TestRemovingAContainerTakesItsUnnamedVolumesOnly(t *testing.T) {
	d := newDriver(t)
	ctx := context.Background()
	const img = "postgres:15-alpine"
	if err := d.ensureImage(ctx, img, false); err != nil {
		t.Fatal(err)
	}
	name, named := "es-it-volumes-"+suffix(), "es-it-kept-"+suffix()
	t.Cleanup(func() { _ = d.cli.VolumeRemove(context.Background(), named, true) })
	if _, err := d.cli.ContainerCreate(ctx, &container.Config{Image: img, Labels: map[string]string{LabelManaged: "true"}},
		&container.HostConfig{Binds: []string{named + ":/kept"}}, nil, nil, name); err != nil {
		t.Fatal(err)
	}
	c, err := d.cli.ContainerInspect(ctx, name)
	if err != nil || len(c.Mounts) != 2 {
		t.Fatalf("mounts %+v %v", c.Mounts, err)
	}
	if err := d.remove(ctx, name); err != nil {
		t.Fatal(err)
	}
	for _, m := range c.Mounts {
		_, err := d.cli.VolumeInspect(ctx, m.Name)
		if m.Name == named && err != nil {
			t.Errorf("the named volume is gone: %v", err)
		} else if m.Name != named && err == nil {
			t.Errorf("the unnamed volume %s stays", m.Name)
		}
	}
}

// TestPrivateRegistryPull pulls from a real registry with a password (REG-02, REG-05).
func TestPrivateRegistryPull(t *testing.T) {
	d := newDriver(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	const server, small = "registry:2", "busybox:1.37"
	for _, ref := range []string{server, small} {
		if err := d.ensureImage(ctx, ref, false); err != nil {
			t.Fatal(err)
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	hash, _ := bcrypt.GenerateFromPassword([]byte("right"), bcrypt.MinCost)
	name := "es-it-registry-" + suffix()
	cfg := &container.Config{Image: server, ExposedPorts: nat.PortSet{"5000/tcp": {}}, Labels: map[string]string{LabelManaged: "true"},
		Env: []string{"REGISTRY_AUTH=htpasswd", "REGISTRY_AUTH_HTPASSWD_REALM=it", "REGISTRY_AUTH_HTPASSWD_PATH=/htpasswd"}}
	host := &container.HostConfig{PortBindings: nat.PortMap{"5000/tcp": {{HostIP: "127.0.0.1", HostPort: fmt.Sprint(port)}}}}
	if _, err := d.cli.ContainerCreate(ctx, cfg, host, nil, nil, name); err != nil {
		t.Fatal(err)
	}
	ref := fmt.Sprintf("localhost:%d/acme/tool:1", port)
	t.Cleanup(func() {
		_ = d.remove(context.Background(), name)
		_, _ = d.cli.ImageRemove(context.Background(), ref, image.RemoveOptions{})
	})
	if err := d.copyTar(ctx, name, "/", "", map[string][]byte{"htpasswd": []byte("bot:" + string(hash) + "\n")}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := d.start(ctx, name); err != nil {
		t.Fatal(err)
	}
	auth, _ := dockerregistry.EncodeAuthConfig(dockerregistry.AuthConfig{Username: "bot", Password: "right"})
	if err := d.cli.ImageTag(ctx, small, ref); err != nil {
		t.Fatal(err)
	}
	pushed := false
	for range 40 { // the registry takes a moment to listen
		rc, err := d.cli.ImagePush(ctx, ref, image.PushOptions{RegistryAuth: auth})
		if err == nil {
			out, _ := io.ReadAll(bufio.NewReader(rc))
			rc.Close()
			if pushed = !strings.Contains(string(out), `"error"`); pushed {
				break
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !pushed {
		t.Fatal("couldn't push the test image")
	}
	if _, err := d.cli.ImageRemove(ctx, ref, image.RemoveOptions{}); err != nil {
		t.Fatal(err)
	}

	if err := d.ensurePrivateImage(ctx, ref, false, nil); !engine.IsPermanent(err) || !strings.Contains(err.Error(), "set its image credentials") {
		t.Errorf("without credentials: %v", err)
	}
	err = d.ensurePrivateImage(ctx, ref, false, &registry.Credentials{Secret: "ghcr", Username: "bot", Password: "wrong"})
	if !engine.IsPermanent(err) || !strings.Contains(err.Error(), "secret ghcr") || strings.Contains(err.Error(), "wrong") {
		t.Errorf("a wrong password: %v", err)
	}
	if err := d.ensurePrivateImage(ctx, ref, false, &registry.Credentials{Secret: "ghcr", Username: "bot", Password: "right"}); err != nil {
		t.Errorf("the right password: %v", err)
	}
	// On the machine now: nothing signs in, so an unreachable AWS can't stop a restart (ADR-062).
	d.registry = registry.Client{ECR: "http://127.0.0.1:1"}
	if err := d.ensurePrivateImage(ctx, ref, false, &registry.Credentials{Secret: "ecr", AccessKey: "a", SecretKey: "s"}); err != nil {
		t.Errorf("a cached image: %v", err)
	}
}
