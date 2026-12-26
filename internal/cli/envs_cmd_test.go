package cli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/enclavestack/platform/internal/backup"
	"github.com/enclavestack/platform/internal/cli"
	"github.com/enclavestack/platform/internal/engine/fake"
	"github.com/enclavestack/platform/internal/testenv"
	"github.com/enclavestack/platform/pkg/api"
	"github.com/enclavestack/platform/pkg/client"
)

// Environments of an app file on two servers (L2-017 ENV-01 – ENV-08, CLI-70 – CLI-74).

type twoServers struct {
	*harness
	home, cloud *testenv.Env
	hc, cc      *client.Client
	dir         string
}

const shopFile = `name: shop
vars: { tag: "1.4", copies: 1 }
secrets: [jwt]
resources:
  database/main: { version: "16" }
  cache/jobs: {}
  bucket/shop-media: {}
  app/api:
    image: ghcr.io/acme/api:${tag}
    port: 3000
    replicas: ${copies}
    env: { SHELL_VAR: "$${HOME}" }
    secretEnv: { JWT: jwt }
    bucketAccess: [{ bucket: shop-media, access: readwrite }]
  job/tidy: { app: api, schedule: "@daily", command: [node, tidy.js] }
environments:
  stage: { server: home }
  prod:
    server: cloud
    vars: { copies: 2 }
    resources:
      job/tidy: { schedule: "@hourly" }
copy:
  database/main: { leaveOut: [audit], mask: { users.email: email } }
`

func newTwoServers(t *testing.T) *twoServers {
	h := newHarness(t)
	w := &twoServers{harness: h, home: h.env, cloud: testenv.Start(t), dir: t.TempDir()}
	delete(h.vars, "ENCLAVE_SERVER")
	var tok string
	w.hc, tok = w.home.Token(t, "")
	h.mustRun("login", "--name", "home", "--server", w.home.URL, "--token", tok)
	w.cc, tok = w.cloud.Token(t, "")
	h.mustRun("login", "--name", "cloud", "--server", w.cloud.URL, "--token", tok)
	w.hc.Project, w.cc.Project = "shop", "shop"
	w.write(shopFile)
	w.writeFile("secrets", "# made for the test\njwt=s3cret=with=signs\n")
	return w
}

func (w *twoServers) writeFile(name, body string) string {
	w.t.Helper()
	p := filepath.Join(w.dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		w.t.Fatal(err)
	}
	return p
}
func (w *twoServers) write(body string) { w.writeFile("enclave.yaml", body) }
func (w *twoServers) env2(args ...string) result {
	w.t.Helper()
	return w.run(append(args, "-f", filepath.Join(w.dir, "enclave.yaml"))...)
}
func (w *twoServers) must(args ...string) result {
	w.t.Helper()
	r := w.env2(args...)
	if r.code != 0 {
		w.t.Fatalf("enclave %v: %d\n%s%s", args, r.code, r.out, r.err)
	}
	return r
}
func (w *twoServers) upBoth() {
	w.t.Helper()
	w.must("up", "prod", "--yes", "--secrets", filepath.Join(w.dir, "secrets"))
	w.must("up", "stage", "--yes", "--secrets-from", "prod")
}
func (w *twoServers) id(c *client.Client, kind api.Kind, name string) string {
	w.t.Helper()
	r, err := c.FindResource(context.Background(), kind, name)
	if err != nil {
		w.t.Fatal(err)
	}
	return r.ID
}
func (w *twoServers) project(c *client.Client) api.Project {
	w.t.Helper()
	p, err := c.GetProject(context.Background(), "shop")
	if err != nil {
		w.t.Fatal(err)
	}
	return p
}

func TestUpMakesAnEnvironmentWhatTheFileSays(t *testing.T) {
	w := newTwoServers(t)
	ctx := context.Background()
	if r := w.env2("up", "prod", "--dry-run"); r.code != 0 || !strings.Contains(r.err, "+ project shop") || !strings.Contains(r.err, "+ secret/jwt") || !strings.Contains(r.err, "+ app/api") {
		t.Errorf("dry run: %d %s", r.code, r.err)
	}
	if r := w.env2("up", "prod", "--yes"); r.code != cli.ExitUsage || !strings.Contains(r.err, "no value yet: jwt") {
		t.Errorf("without the secret: %d %s", r.code, r.err)
	}
	if _, err := w.cc.GetProject(ctx, "shop"); client.Code(err) != api.CodeNotFound {
		t.Errorf("something was made without the secret: %v", err)
	}
	r := w.must("up", "prod", "--yes", "--secrets", filepath.Join(w.dir, "secrets"))
	if !strings.Contains(r.out, "prod is the live environment now") || strings.Contains(r.out+r.err, "s3cret") {
		t.Errorf("up: %s%s", r.out, r.err)
	}
	var app api.AppSpec
	got, err := w.cc.FindResource(ctx, api.KindApp, "api")
	if err != nil || got.Status.Phase != api.PhaseReady {
		t.Fatalf("%+v %v", got.Status, err)
	}
	_ = json.Unmarshal(got.Spec, &app)
	if app.Image != "ghcr.io/acme/api:1.4" || app.Replicas != 2 || app.Env["SHELL_VAR"] != "${HOME}" {
		t.Errorf("app %+v", app)
	}
	if v, err := w.cc.RevealSecret(ctx, w.id(w.cc, api.KindSecret, "jwt")); err != nil || v != "s3cret=with=signs" {
		t.Errorf("secret %q %v", v, err)
	}
	// Nothing to do the second time; one field when one variable changes.
	if r := w.must("up", "prod", "--yes"); r.err != "" {
		t.Errorf("a second up did something: %s", r.err)
	}
	r = w.must("up", "prod", "--yes", "--set", "tag=1.5")
	if !strings.Contains(r.err, "~ app/api: image\n") {
		t.Errorf("one variable: %s", r.err)
	}
	// Taking a field and a resource out of the file.
	w.write(strings.Replace(strings.Replace(shopFile, "    secretEnv: { JWT: jwt }\n", "", 1), "  cache/jobs: {}\n", "", 1))
	r = w.must("up", "prod", "--yes", "--set", "tag=1.5")
	if !strings.Contains(r.err, "~ app/api: secretEnv\n") || !strings.Contains(r.err, "cache/jobs isn't in the file; kept") {
		t.Errorf("taken out: %s", r.err)
	}
	// prod is live: what holds data stays until the mark is taken away (L2-018 DAT-04).
	if r := w.env2("up", "prod", "--yes", "--prune", "--set", "tag=1.5"); r.code == 0 || !strings.Contains(r.err, "enclave project update shop --live=false") {
		t.Errorf("prune in the live environment: %d %s", r.code, r.err)
	}
	off := false
	if _, err := w.cc.UpdateProject(ctx, "shop", api.UpdateProject{Live: &off}); err != nil {
		t.Fatal(err)
	}
	if r := w.must("up", "prod", "--yes", "--prune", "--set", "tag=1.5"); !strings.Contains(r.err, "- cache/jobs") {
		t.Errorf("prune: %s", r.err)
	}
	if _, err := w.cc.FindResource(ctx, api.KindCache, "jobs"); client.Code(err) != api.CodeNotFound {
		t.Errorf("still there: %v", err)
	}
	// The other environment has its own values, the secret of the first one, and isn't live.
	w.write(shopFile)
	w.must("up", "stage", "--yes", "--secrets-from", "prod")
	if v, _ := w.hc.RevealSecret(ctx, w.id(w.hc, api.KindSecret, "jwt")); v != "s3cret=with=signs" {
		t.Errorf("stage's secret %q", v)
	}
	if w.project(w.hc).Live || !w.project(w.cc).Live {
		t.Error("the wrong one is live")
	}
	if r := w.must("envs"); !strings.Contains(r.out, "live") || strings.Count(r.out, "running") != 2 {
		t.Errorf("envs: %s", r.out)
	}
}

// ${host:kind/name} is the internal host the server gives that resource, whatever the project (ENV-09).
// The app that runs the migration is ready before the others change, and nothing else changes if it fails (ENV-12).
func TestFirstIsReadyBeforeTheOthers(t *testing.T) {
	w := newTwoServers(t)
	const file = `name: shop
vars: { tag: "1" }
first: [app/zeta]
resources:
  app/alpha: { image: "acme/alpha:${tag}", port: 3000 }
  app/zeta: { image: "acme/zeta:${tag}", port: 3000, beforeDeploy: { command: [migrate] } }
environments:
  prod: { server: cloud }
`
	w.write(file)
	r := w.must("up", "prod", "--yes")
	if a, z := strings.Index(r.err, "+ app/alpha"), strings.Index(r.err, "+ app/zeta"); z < 0 || a < z {
		t.Errorf("the order shown: %s", r.err)
	}
	zeta, alpha := w.id(w.cc, api.KindApp, "zeta"), w.id(w.cc, api.KindApp, "alpha")
	w.cloud.Fake.SetFault("zeta", fake.Fault{Permanent: true, Message: "the migration failed"})
	if r := w.env2("up", "prod", "--yes", "--set", "tag=2"); r.code == 0 || !strings.Contains(r.out+r.err, "the migration failed") {
		t.Errorf("a failed first: %d %s%s", r.code, r.out, r.err)
	}
	image := func(id string) string {
		r, err := w.cc.GetResource(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		var s api.AppSpec
		_ = json.Unmarshal(r.Spec, &s)
		return s.Image
	}
	if image(zeta) != "acme/zeta:2" || image(alpha) != "acme/alpha:1" {
		t.Errorf("after the failure: %s %s", image(zeta), image(alpha))
	}
	w.write(strings.Replace(file, "app/zeta]", "app/nope, zeta]", 1))
	if r := w.env2("up", "prod", "--dry-run"); r.code != cli.ExitUsage || !strings.Contains(r.err, "first: app/nope isn't in resources") || !strings.Contains(r.err, "first: zeta: name a resource") {
		t.Errorf("mistakes: %d %s", r.code, r.err)
	}
}

// Masking a database is worth little if a queue with the same people in it is copied as it is (ENV-13).
func TestCopySkipsWhatTheFileSays(t *testing.T) {
	w := newTwoServers(t)
	w.upBoth()
	w.cloud.Fake.SetData(w.id(w.cc, api.KindDatabase, "main"), "users=3\naudit=50")
	w.write(strings.Replace(shopFile, "copy:\n", "copy:\n  cache/jobs: { skip: true }\n", 1))
	r := w.must("copy", "prod", "stage", "--yes")
	if !strings.Contains(r.err, "cache/jobs: the file says to skip it; stage keeps its own") || strings.Contains(r.err, "cache/jobs: copied") || !strings.Contains(r.err, "database/main: copied") {
		t.Errorf("copy: %s", r.err)
	}
	if r := w.must("copy", "prod", "stage", "--yes", "--only", "cache/jobs"); !strings.Contains(r.err, "cache/jobs: copied") {
		t.Errorf("asked for by name: %s", r.err)
	}
	if r := w.must("switch", "prod", "stage", "--yes"); !strings.Contains(r.err, "cache/jobs: copied") {
		t.Errorf("a switch must take everything: %s", r.err)
	}
	w.write(strings.Replace(shopFile, "copy:\n", "copy:\n  app/api: { skip: true }\n", 1))
	if r := w.env2("copy", "prod", "stage", "--yes"); r.code != cli.ExitUsage || !strings.Contains(r.err, "copy: app/api: an app holds no data") {
		t.Errorf("an app: %d %s", r.code, r.err)
	}
}

// A database EnclaveStack doesn't run, like one on Amazon RDS, exchanges plain dumps with one it does (ENV-14).
func TestDumpAndLoad(t *testing.T) {
	w := newTwoServers(t)
	w.upBoth()
	db := w.id(w.hc, api.KindDatabase, "main")
	w.home.Fake.SetData(db, "users=3")
	stage := func(args ...string) result { return w.run(append(args, "--server", "home", "--project", "shop")...) }
	file := filepath.Join(w.dir, "main.dump")
	if r := stage("db", "dump", "main", "-f", file); r.code != 0 {
		t.Fatal(r.err)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "FAKEDUMP\nusers=3" {
		t.Errorf("the dump must be the engine's own format, nothing around it: %q %v", b, err)
	}
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("others can read it: %v %v", st, err)
	}
	if r := stage("db", "dump", "main", "-f", "-"); r.out != "FAKEDUMP\nusers=3" {
		t.Errorf("standard output: %q", r.out)
	}

	other := w.writeFile("rds.dump", "FAKEDUMP\nusers=9\norders=4")
	if r := stage("db", "load", "main", other, "--yes"); r.code == 0 || !strings.Contains(r.err, "Pause the project") || w.home.Fake.Data(db) != "users=3" {
		t.Errorf("into a running project: %d %s", r.code, r.err)
	}
	w.must("stop", "stage", "--yes")
	if r := stage("db", "load", "main", other); r.code != cli.ExitUsage {
		t.Errorf("without --yes: %d", r.code)
	}
	if r := stage("db", "load", "main", other, "--yes"); r.code != 0 || w.home.Fake.Data(db) != "users=9\norders=4" {
		t.Errorf("load: %d %s %q", r.code, r.err, w.home.Fake.Data(db))
	}
	if p := w.project(w.hc); p.State != api.ProjectStopped {
		t.Errorf("it was stopped and is now %s", p.State)
	}
	for name, body := range map[string]string{"plain.sql": "--\n-- PostgreSQL database dump\n", "empty": "", "broken.dump": "not a dump"} {
		if r := stage("db", "load", "main", w.writeFile(name, body), "--yes"); r.code == 0 || w.home.Fake.Data(db) != "users=9\norders=4" {
			t.Errorf("%s: %d %s %q", name, r.code, r.err, w.home.Fake.Data(db))
		}
	}
	if left, _ := filepath.Glob(filepath.Join(w.dir, "*.partial")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// The first environment gets data from elsewhere before it is live: nothing is loaded into a live one (ENV-16).
func TestLoadBeforeGoingLive(t *testing.T) {
	w := newTwoServers(t)
	w.write("name: shop\nresources:\n  database/main: {}\nenvironments:\n  prod: { server: cloud }\n")
	dump := w.writeFile("old.dump", "FAKEDUMP\nusers=44")
	load := func() result {
		return w.run("db", "load", "main", dump, "--yes", "--server", "cloud", "--project", "shop")
	}
	w.must("up", "prod", "--yes", "--not-live")
	if w.project(w.cc).Live {
		t.Fatal("it is live already")
	}
	w.must("stop", "prod", "--yes")
	if r := load(); r.code != 0 || w.cloud.Fake.Data(w.id(w.cc, api.KindDatabase, "main")) != "users=44" {
		t.Fatalf("load: %d %s", r.code, r.err)
	}
	w.must("start", "prod")
	if r := w.must("up", "prod", "--yes"); !w.project(w.cc).Live || !strings.Contains(r.out, "is the live environment now") {
		t.Errorf("the next up must make it live: %s", r.out)
	}
	w.must("stop", "prod", "--yes")
	if r := load(); r.code == 0 || !strings.Contains(r.err, "live") {
		t.Errorf("into the live one: %d %s", r.code, r.err)
	}
	// Taking the last data out, to move back: nothing may be written any more, so it is off.
	out := filepath.Join(w.dir, "last.dump")
	r := w.run("db", "dump", "main", "-f", out, "--server", "cloud", "--project", "shop")
	if b, _ := os.ReadFile(out); r.code != 0 || string(b) != "FAKEDUMP\nusers=44" {
		t.Errorf("a dump of a stopped environment: %d %s %q", r.code, r.err, b)
	}
	if p := w.project(w.cc); p.State != api.ProjectStopped || !p.Live {
		t.Errorf("after the dump: %s, live %v", p.State, p.Live)
	}
}

// A run that was interrupted leaves work behind: the next one has nothing to change, and waits for it or says what failed.
func TestUpWaitsForAnEarlierRun(t *testing.T) {
	w := newTwoServers(t)
	w.write("name: shop\nvars: { tag: \"1\" }\nresources:\n  app/api: { image: \"acme/api:${tag}\", port: 3000 }\nenvironments:\n  prod: { server: cloud }\n")
	w.must("up", "prod", "--yes")
	id := w.id(w.cc, api.KindApp, "api")
	change := func(image string) {
		if _, err := w.cc.UpdateResource(context.Background(), id, map[string]any{"image": image}, nil); err != nil {
			t.Fatal(err)
		}
	}
	w.cloud.Fake.SetFault("api", fake.Fault{TransientFailures: 1})
	change("acme/api:2")
	r := w.must("up", "prod", "--yes", "--set", "tag=2")
	if got, _ := w.cc.GetResource(context.Background(), id); got.Status.Phase != api.PhaseReady || !strings.Contains(r.err, "app api: ready") {
		t.Errorf("it didn't wait: %+v %s", got.Status, r.err)
	}
	w.cloud.Fake.SetFault("api", fake.Fault{Permanent: true, Message: "no such image"})
	change("acme/api:3")
	if r := w.env2("up", "prod", "--yes", "--set", "tag=3"); r.code == 0 || !strings.Contains(r.err, "no such image") || strings.Contains(r.out, "is what the file says") {
		t.Errorf("a failed app: %d %s%s", r.code, r.out, r.err)
	}
}

// An environment can need secrets the others don't, such as live payment keys.
func TestSecretsOfOneEnvironment(t *testing.T) {
	w := newTwoServers(t)
	const file = `name: shop
secrets: [jwt]
resources:
  app/api: { image: "acme/api:1", port: 3000, secretEnv: { JWT: jwt } }
environments:
  prod:
    server: cloud
    secrets: [pay-key, jwt]
    resources:
      app/api: { secretEnv: { JWT: jwt, PAY: pay-key } }
  stage: { server: home }
`
	w.write(file)
	if r := w.env2("up", "prod", "--yes", "--secrets", filepath.Join(w.dir, "secrets")); r.code != cli.ExitUsage || !strings.Contains(r.err, "no value yet: pay-key.") {
		t.Errorf("without prod's own secret: %d %s", r.code, r.err)
	}
	w.must("up", "prod", "--yes", "--secrets", w.writeFile("prod-secrets", "jwt=a\npay-key=live\n"))
	r := w.must("up", "stage", "--yes", "--secrets", filepath.Join(w.dir, "secrets"))
	if strings.Contains(r.err, "pay-key") || strings.Count(r.err, "+ secret/") != 1 {
		t.Errorf("stage was asked for %s", r.err)
	}
	if got := w.cloud.Fake.EnvOf(w.id(w.cc, api.KindApp, "api")); got["PAY"] != "live" || got["JWT"] != "a" {
		t.Errorf("prod's app gets %v", got)
	}
	w.write(strings.Replace(file, "[pay-key, jwt]", "[Pay_Key]", 1))
	if r := w.env2("up", "stage", "--dry-run"); r.code != cli.ExitUsage || !strings.Contains(r.err, `"Pay_Key" isn't a secret's name`) {
		t.Errorf("a bad name: %d %s", r.code, r.err)
	}
}

// An environment names only the variables that differ from the common ones (ENV-15).
func TestVariablesOfOneEnvironment(t *testing.T) {
	w := newTwoServers(t)
	w.write(`name: shop
secrets: [jwt, mail]
resources:
  app/api: { image: "acme/api:1", port: 3000, env: { MODE: test, SAME: "1", CATCH: "yes" }, secretEnv: { JWT: jwt, MAIL: mail }, command: [run, all] }
environments:
  prod:
    server: cloud
    resources:
      app/api: { env: { MODE: live, CATCH: null, CDN: cdn.test }, secretEnv: { MAIL: null }, command: [serve] }
  stage: { server: home }
`)
	secrets := w.writeFile("two-secrets", "jwt=a\nmail=b\n")
	w.must("up", "prod", "--yes", "--secrets", secrets)
	w.must("up", "stage", "--yes", "--secrets", secrets)
	want := map[string]string{"MODE": "live", "SAME": "1", "CDN": "cdn.test", "JWT": "a"}
	got := w.cloud.Fake.EnvOf(w.id(w.cc, api.KindApp, "api"))
	for _, k := range []string{"MODE", "SAME", "CDN", "JWT", "CATCH", "MAIL"} {
		if got[k] != want[k] {
			t.Errorf("prod's %s is %q, want %q", k, got[k], want[k])
		}
	}
	if stage := w.home.Fake.EnvOf(w.id(w.hc, api.KindApp, "api")); stage["MODE"] != "test" || stage["CATCH"] != "yes" || stage["MAIL"] != "b" || stage["CDN"] != "" {
		t.Errorf("prod's values reached stage: %v", stage)
	}
	res, err := w.cc.GetResource(context.Background(), w.id(w.cc, api.KindApp, "api"))
	if err != nil || strings.Contains(string(res.Spec), `"all"`) {
		t.Errorf("a list is replaced whole: %s %v", res.Spec, err)
	}
}

func TestTheFileKnowsWhereResourcesAnswer(t *testing.T) {
	w := newTwoServers(t)
	const file = `name: %s
resources:
  database/main: {}
  cache/jobs: {}
  volume/files: { type: filesystem }
  app/api:
    image: acme/api:1
    port: 3000
    env: { URL: "postgres://main:$(PW)@${host:database/main}:5432/main", REDIS: "${host:cache/jobs}", SELF: "http://${host:app/api}:3000" }
    secretEnv: { PW: main-password }
environments:
  prod: { server: cloud }
`
	for _, project := range []string{"shop", "default"} {
		w.write(fmt.Sprintf(file, project))
		w.must("up", "prod", "--yes")
		w.cc.Project = project
		host := func(kind api.Kind, name string) string {
			r, err := w.cc.FindResource(context.Background(), kind, name)
			if err != nil {
				t.Fatal(err)
			}
			h, _ := r.Outputs["internalHost"].(string)
			return h
		}
		env := w.cloud.Fake.EnvOf(w.id(w.cc, api.KindApp, "api"))
		pw, err := w.cc.RevealSecret(context.Background(), w.id(w.cc, api.KindSecret, "main-password"))
		if err != nil || host(api.KindDatabase, "main") == "" {
			t.Fatal(err)
		}
		if env["URL"] != "postgres://main:"+pw+"@"+host(api.KindDatabase, "main")+":5432/main" || env["REDIS"] != host(api.KindCache, "jobs") || env["SELF"] != "http://"+host(api.KindApp, "api")+":3000" {
			t.Errorf("in %s the app gets %v", project, env)
		}
	}
	for host, want := range map[string]string{"cache/other": "isn't in this environment's resources", "volume/files": "a volume has no host", "nonsense": "name a resource as kind/name"} {
		w.write(strings.Replace(fmt.Sprintf(file, "shop"), "host:cache/jobs", "host:"+host, 1))
		if r := w.env2("up", "prod", "--dry-run"); r.code != cli.ExitUsage || !strings.Contains(r.err, want) {
			t.Errorf("%s: %d %s", host, r.code, r.err)
		}
	}
}

func TestTheAppFileIsCheckedBeforeAnythingIsAsked(t *testing.T) {
	w := newTwoServers(t)
	for what, c := range map[string]struct{ from, to, want string }{
		"an unknown key":            {"name: shop", "name: shop\nresource: {}", "resource"},
		"an unknown field":          {"port: 3000", "prot: 3000", "app/api in prod"},
		"an unknown kind":           {"cache/jobs", "redis/jobs", "no kind redis"},
		"an unknown variable":       {"api:${tag}", "api:${tga}", "no variable tga"},
		"a secret's value":          {"cache/jobs: {}", "secret/key: { value: abc }", "never holds a secret's value"},
		"a bad value":               {`version: "16"`, `version: "1"`, "database/main in stage"},
		"a mask that means nothing": {"users.email: email", "users.email: rot13", "null, hash, email"},
		"a copy of nothing":         {"copy:\n  database/main", "copy:\n  database/other", "isn't in resources"},
	} {
		w.write(strings.Replace(shopFile, c.from, c.to, 1))
		if r := w.env2("up", "stage", "--dry-run"); r.code != cli.ExitUsage || !strings.Contains(r.err, c.want) {
			t.Errorf("%s: %d %s", what, r.code, r.err)
		}
	}
	w.write(shopFile)
	for _, args := range [][]string{{"up", "test", "--dry-run"}, {"up", "stage", "--dry-run", "--set", "nope=1"}, {"copy", "prod", "prod"}, {"copy", "prod", "stage", "--only", "app/api"}} {
		if r := w.env2(args...); r.code == 0 {
			t.Errorf("%v worked", args)
		}
	}
	if r := w.run("up", "stage", "-f", filepath.Join(w.dir, "none.yaml")); r.code != cli.ExitUsage {
		t.Errorf("no file: %d", r.code)
	}
	if r := w.mustRun("servers"); !strings.Contains(r.out, "cloud") || strings.Contains(r.out, api.TokenPrefix) {
		t.Errorf("servers: %s", r.out)
	}
	w.mustRun("servers", "rm", "cloud")
	if _, err := w.cc.ListProjects(context.Background()); client.Code(err) != api.CodeUnauthenticated {
		t.Errorf("the token still works: %v", err)
	}
	if r := w.env2("up", "prod", "--dry-run"); r.code != cli.ExitAuth || !strings.Contains(r.err, "enclave login --name cloud") {
		t.Errorf("after rm: %d %s", r.code, r.err)
	}
}

func TestCopyReplacesAnEnvironmentsData(t *testing.T) {
	w := newTwoServers(t)
	w.upBoth()
	ctx := context.Background()
	prodDB, stageDB := w.id(w.cc, api.KindDatabase, "main"), w.id(w.hc, api.KindDatabase, "main")
	prodMedia, stageMedia := w.id(w.cc, api.KindBucket, "shop-media"), w.id(w.hc, api.KindBucket, "shop-media")
	w.cloud.Fake.SetData(prodDB, "users=3\naudit=50")
	w.home.Fake.SetData(stageDB, "users=1")
	put := func(c *client.Client, id, key, body string, tags map[string]string) {
		t.Helper()
		if _, err := c.PutObject(ctx, id, key, strings.NewReader(body), int64(len(body)), tags); err != nil {
			t.Fatal(err)
		}
	}
	put(w.cc, prodMedia, "a/one.txt", "one", map[string]string{"video-id": "v1"})
	put(w.cc, prodMedia, "two.txt", "two", nil)
	put(w.hc, stageMedia, "two.txt", "old", nil) // the same size, other contents
	put(w.hc, stageMedia, "mine.txt", "kept", nil)

	if r := w.env2("copy", "stage", "prod", "--yes"); r.code != cli.ExitConflict || !strings.Contains(r.err, "live environment") {
		t.Errorf("over the live one: %d %s", r.code, r.err)
	}
	if r := w.env2("copy", "prod", "stage"); r.code != cli.ExitUsage {
		t.Errorf("without --yes: %d", r.code)
	}
	r := w.must("copy", "prod", "stage", "--yes")
	if d := w.home.Fake.Data(stageDB); d != "users=3 email\naudit=0" {
		t.Errorf("the rules weren't applied: %q", d)
	}
	if !strings.Contains(r.err, "2 files copied") || !strings.Contains(r.err, "1 files that are only in stage are kept") {
		t.Errorf("bucket: %s", r.err)
	}
	if o, err := w.hc.HeadObject(ctx, stageMedia, "a/one.txt"); err != nil || o.Tags["video-id"] != "v1" {
		t.Errorf("tags %+v %v", o, err)
	}
	p := w.project(w.hc)
	if p.State != api.ProjectRunning || p.CopiedFrom != "prod" || !p.Settled || w.project(w.cc).State != api.ProjectRunning {
		t.Errorf("after: %+v", p)
	}
	if r = w.must("copy", "prod", "stage", "--yes"); !strings.Contains(r.err, "0 files copied") {
		t.Errorf("a second copy: %s", r.err)
	}

	// One that fails takes the others back. The cache is copied after the database.
	w.cloud.Fake.SetData(prodDB, "users=9\naudit=1")
	w.home.Fake.FailRestores(w.id(w.hc, api.KindCache, "jobs"), 1)
	r = w.env2("copy", "prod", "stage", "--yes")
	if r.code == 0 || !strings.Contains(r.err, "cache/jobs") || !strings.Contains(r.err, "database/main: taken back") {
		t.Errorf("a failed copy: %d %s", r.code, r.err)
	}
	if d := w.home.Fake.Data(stageDB); d != "users=3 email\naudit=0" || w.project(w.hc).State != api.ProjectRunning {
		t.Errorf("not as it was: %q %+v", d, w.project(w.hc))
	}

	// Stopped environments are read and put back.
	w.must("stop", "prod", "--yes")
	w.must("stop", "stage")
	w.must("copy", "prod", "stage", "--yes", "--only", "database/main")
	if d := w.home.Fake.Data(stageDB); !strings.HasPrefix(d, "users=9") || w.project(w.hc).State != api.ProjectStopped || w.project(w.cc).State != api.ProjectStopped {
		t.Errorf("%q %s %s", d, w.project(w.hc).State, w.project(w.cc).State)
	}
	w.must("start", "prod")
	if r := w.env2("stop", "prod"); r.code != cli.ExitUsage || w.project(w.cc).State != api.ProjectRunning {
		t.Errorf("the live one stopped without a question: %d", r.code)
	}
}

func TestSwitchMovesTheLiveEnvironmentAndBack(t *testing.T) {
	w := newTwoServers(t)
	w.upBoth()
	prodDB, stageDB := w.id(w.cc, api.KindDatabase, "main"), w.id(w.hc, api.KindDatabase, "main")
	w.cloud.Fake.SetData(prodDB, "users=3\naudit=50")
	live := func(what string, home, cloud bool, hs, cs string) {
		t.Helper()
		h, c := w.project(w.hc), w.project(w.cc)
		if h.Live != home || c.Live != cloud || h.State != hs || c.State != cs {
			t.Errorf("%s: stage %v %s, prod %v %s", what, h.Live, h.State, c.Live, c.State)
		}
	}
	if r := w.env2("switch", "prod", "stage", "--yes"); r.code != 0 || !strings.Contains(r.out, "stage is the live environment now") {
		t.Fatalf("switch: %d %s%s", r.code, r.out, r.err)
	}
	live("moved", true, false, api.ProjectRunning, api.ProjectStopped)
	if d := w.home.Fake.Data(stageDB); d != "users=3\naudit=50" {
		t.Errorf("a switch must not mask or leave out: %q", d)
	}
	// Used there, and back again.
	w.home.Fake.SetData(stageDB, "users=4\naudit=60")
	w.must("switch", "stage", "prod", "--yes")
	live("back", false, true, api.ProjectStopped, api.ProjectRunning)
	if d := w.cloud.Fake.Data(prodDB); d != "users=4\naudit=60" {
		t.Errorf("prod has %q", d)
	}
	// A target that isn't what the file says is refused before anything is paused.
	w.write(strings.Replace(shopFile, "3000", "3001", 1))
	if r := w.env2("switch", "prod", "stage", "--yes"); r.code != cli.ExitUsage || !strings.Contains(r.err, "enclave up stage first") {
		t.Errorf("out of date: %d %s", r.code, r.err)
	}
	w.write(shopFile)
	live("refused", false, true, api.ProjectStopped, api.ProjectRunning)
	if r := w.env2("switch", "stage", "prod", "--yes"); r.code == 0 && !strings.Contains(r.out, "prod is the live") {
		t.Errorf("finishing a finished switch: %d %s", r.code, r.err)
	}
}

func TestAFailedSwitchGoesBack(t *testing.T) {
	w := newTwoServers(t)
	w.upBoth()
	stageDB, prodDB := w.id(w.hc, api.KindDatabase, "main"), w.id(w.cc, api.KindDatabase, "main")
	w.cloud.Fake.SetData(prodDB, "users=3")
	w.home.Fake.SetData(stageDB, "users=1")
	check := func(what, stage string) {
		t.Helper()
		h, c := w.project(w.hc), w.project(w.cc)
		if h.Live || !c.Live || c.State != api.ProjectRunning || !c.Settled || h.State != api.ProjectPaused {
			t.Errorf("%s: stage %+v\nprod %+v", what, h, c)
		}
		if d := w.home.Fake.Data(stageDB); d != stage {
			t.Errorf("%s: stage has %q", what, d)
		}
		if d := w.cloud.Fake.Data(prodDB); d != "users=3" {
			t.Errorf("%s: prod has %q", what, d)
		}
	}
	// The data doesn't arrive.
	w.home.Fake.FailRestores(stageDB, 1)
	if r := w.env2("switch", "prod", "stage", "--yes"); r.code == 0 || !strings.Contains(r.err, "prod is live and runs again") {
		t.Errorf("%d %s", r.code, r.err)
	}
	check("a failed copy", "users=1")

	// The new environment doesn't start.
	w.home.Fake.SetFault("api", fake.Fault{Permanent: true, Message: "it exits at once"})
	if r := w.env2("switch", "prod", "stage", "--yes"); r.code == 0 || !strings.Contains(r.err, "app/api failed: it exits at once") || !strings.Contains(r.err, "prod is live and runs again") {
		t.Errorf("%d %s", r.code, r.err)
	}
	check("a failed start", "users=3")

	// It keeps crashing: the switch goes back long before the server stops trying, because nobody is served meanwhile.
	w.home.Fake.SetFault("api", fake.Fault{TransientFailures: 100})
	start := time.Now()
	if r := w.env2("switch", "prod", "stage", "--yes"); r.code == 0 || !strings.Contains(r.err, "app/api doesn't start: Attempt 4 of 8") || !strings.Contains(r.err, "prod is live and runs again") {
		t.Errorf("%d %s", r.code, r.err)
	}
	if took := time.Since(start); took > time.Minute {
		t.Errorf("going back took %s", took)
	}
	check("a crash loop", "users=3")
	w.home.Fake.SetFault("api", fake.Fault{})

	// Cut off after the data and the mark moved: the same command finishes it, and copies nothing over.
	yes, no := true, false
	ctx := context.Background()
	if _, err := w.cc.UpdateProject(ctx, "shop", api.UpdateProject{Live: &no}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.hc.UpdateProject(ctx, "shop", api.UpdateProject{Live: &yes}); err != nil {
		t.Fatal(err)
	}
	w.home.Fake.SetData(stageDB, "users=8")
	w.must("switch", "prod", "stage", "--yes")
	if h, c := w.project(w.hc), w.project(w.cc); !h.Live || h.State != api.ProjectRunning || c.State != api.ProjectStopped || w.home.Fake.Data(stageDB) != "users=8" {
		t.Errorf("finished: %+v %+v %q", h, c, w.home.Fake.Data(stageDB))
	}
}

// Two environments on one bucket outside EnclaveStack: there's nothing to copy.
func TestOneOutsideBucketIsNotCopiedOntoItself(t *testing.T) {
	w := newTwoServers(t)
	w.write(strings.Replace(strings.Replace(shopFile, "secrets: [jwt]", "secrets: [jwt, store]", 1), "bucket/shop-media: {}",
		"bucket/shop-media: { external: { endpoint: \"https://s3.example.com\", bucket: acme, credentialsSecret: store } }", 1))
	w.writeFile("secrets", "jwt=x\nstore={\"accessKey\":\"a\",\"secretKey\":\"b\"}\n")
	for _, e := range []*testenv.Env{w.home, w.cloud} {
		e.Backups.Put(backup.Target{Endpoint: "https://s3.example.com", Bucket: "acme"}, "f", []byte("x"))
	}
	w.upBoth()
	if r := w.env2("copy", "prod", "stage", "--yes"); r.code == 0 || !strings.Contains(r.err, "database/main: reading it in prod: There's no table audit") {
		t.Errorf("a rule that names nothing: %d %s", r.code, r.err)
	}
	w.cloud.Fake.SetData(w.id(w.cc, api.KindDatabase, "main"), "users=1\naudit=2")
	if r := w.must("copy", "prod", "stage", "--yes"); !strings.Contains(r.err, "use the same bucket") {
		t.Errorf("%s", r.err)
	}
}

// The example in the repository works as its comments say.
func TestTheExampleAppFileWorks(t *testing.T) {
	w := newTwoServers(t)
	_, tok := w.home.Token(t, "")
	w.mustRun("login", "--name", "here", "--server", w.home.URL, "--token", tok)
	file := filepath.Join("..", "..", "examples", "environments", "enclave.yaml")
	secrets := w.writeFile("example-secrets", "session-key=abc\n")
	for _, args := range [][]string{{"up", "prod", "--yes", "--secrets", secrets}, {"up", "stage", "--yes", "--secrets-from", "prod"}, {"copy", "prod", "stage", "--yes"}, {"switch", "prod", "stage", "--yes"}, {"envs"}} {
		if r := w.run(append(args, "-f", file)...); r.code != 0 {
			t.Fatalf("enclave %v: %d\n%s%s", args, r.code, r.out, r.err)
		}
	}
	p, err := w.hc.GetProject(context.Background(), "shop-stage")
	if err != nil || !p.Live || p.State != api.ProjectRunning {
		t.Errorf("%+v %v", p, err)
	}
}
