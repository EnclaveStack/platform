//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"

	"github.com/enclavestack/platform/pkg/api"
	"github.com/enclavestack/platform/pkg/client"
)

// L2-017 ENV-* for real: one app file, two environments with real engines, a masked copy, a switch of the live
// environment, a switch that fails and goes back, and one that works again. Both environments are projects of one
// server, because two servers can't share a Docker engine; the CLI treats them as it treats two servers.
func TestEnvironmentsAreCopiedAndSwitched(t *testing.T) {
	requireTools(t, "docker")
	id := suffix()
	ctx := context.Background()
	s := startServer(t, t.TempDir(), freePort(t))
	token, admin := setupAndToken(t, s)
	endpoint, mc := outsideS3(t, id, "media-prod", "media-stage")
	dir := t.TempDir()
	names := map[string]string{"prod": "eprod-" + id, "stage": "estage-" + id}
	t.Cleanup(func() {
		for _, p := range names {
			deleteProject(t, admin, p)
		}
	})
	appFile := fmt.Sprintf(`name: shop
secrets: [jwt, outside]
vars: { where: none }
resources:
  database/main: { version: "17" }
  cache/jobs: { mode: durable }
  bucket/media: { external: { endpoint: "%[1]s", bucket: "media-${where}", credentialsSecret: outside } }
  volume/files: { type: filesystem }
  app/web:
    image: busybox:1.36
    port: 8080
    memoryMiB: 64
    strategy: recreate
    volumes: [{ volume: files, path: /files }]
    env: { WHERE: "${where}" }
    secretEnv: { JWT: jwt }
    command: [sh, -c, 'grep -qs "broken in $${WHERE}" /files/state && exit 3; mkdir -p /www && echo "$${WHERE} $${JWT}" > /www/index.html && trap "exit 0" TERM && { httpd -f -p 8080 -h /www & wait; }']
environments:
  prod: { server: here, project: %[2]s, vars: { where: prod } }
  stage: { server: here, project: %[3]s, vars: { where: stage } }
copy:
  database/main: { leaveOut: [audit], mask: { users.email: email } }
`, endpoint, names["prod"], names["stage"])
	for path, body := range map[string]string{filepath.Join(dir, "enclave.yaml"): appFile, filepath.Join(dir, "secrets"): "jwt=token-" + id + "\noutside={\"accessKey\":\"" + outsideKey + "\",\"secretKey\":\"" + outsideSecret + "\"}\n"} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) (string, error) {
		cmd := exec.Command(filepath.Join(build(t), "enclave"), args...)
		cmd.Env, cmd.Dir = append(os.Environ(), "ENCLAVE_CONFIG="+filepath.Join(dir, "cli.json")), dir
		start := time.Now()
		out, err := cmd.CombinedOutput()
		if args[0] != "login" { // its arguments hold the token
			t.Logf("enclave %s (%s)\n%s", strings.Join(args, " "), time.Since(start).Round(time.Second), out)
		}
		return string(out), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := run(args...)
		if err != nil {
			t.Fatalf("enclave %s: %v\n%s\nserver log:\n%s", args[0], err, out, tail(s.logs.String(), 30))
		}
		return out
	}
	docker := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command("docker", args...)
		cmd.Stdin = strings.NewReader(stdin)
		var errb bytes.Buffer
		cmd.Stderr = &errb
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("docker %s: %v %s", args[0], err, errb.String())
		}
		return strings.TrimSpace(string(out))
	}
	sql := func(env, q string) string {
		t.Helper()
		return docker(q, "exec", "-i", "es-database-main."+names[env], "psql", "-qtAX", "-v", "ON_ERROR_STOP=1", "-U", "main", "-d", "main")
	}
	valkey := func(env string, args ...string) string {
		t.Helper()
		return docker("", append([]string{"exec", "es-cache-jobs." + names[env], "redis-cli"}, args...)...)
	}
	web := func(env string) string { // the app's running container, or ""
		t.Helper()
		return docker("", "ps", "-q", "--filter", "name=es-app-web."+names[env]+"-r")
	}
	page := func(env string) string {
		t.Helper()
		return docker("", "exec", web(env), "wget", "-qO-", "http://127.0.0.1:8080/")
	}
	write := func(env, name, body string) {
		t.Helper()
		docker(body, "exec", "-i", web(env), "sh", "-c", "cat > /files/"+name)
	}
	project := func(env string) api.Project {
		t.Helper()
		p, err := admin.GetProject(ctx, names[env])
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	state := func(what, live, other, otherState string) {
		t.Helper()
		a, b := project(live), project(other)
		if !a.Live || a.State != api.ProjectRunning || !a.Settled || b.Live || b.State != otherState || !b.Settled {
			t.Errorf("%s: %s %+v\n%s %+v", what, live, a, other, b)
		}
	}

	must("login", "--name", "here", "--server", s.url, "--token", token)
	must("up", "prod", "--yes", "--secrets", "secrets")
	must("up", "stage", "--yes", "--secrets-from", "prod")
	if p := page("stage"); p != "stage token-"+id {
		t.Errorf("the stage app says %q", p)
	}
	sql("prod", `CREATE TABLE users (id serial PRIMARY KEY, email text NOT NULL UNIQUE); CREATE TABLE audit (what text);
INSERT INTO users (email) VALUES ('ada@example.com'), ('bob@example.com'); INSERT INTO audit VALUES ('signed in');`)
	valkey("prod", "SET", "job:1", "send mail")
	write("prod", "note.txt", "hello")
	if _, err := mc.PutObject(ctx, "media-prod", "in/photo.txt", strings.NewReader("a photo"), 7, minio.PutObjectOptions{}); err != nil {
		t.Fatal(err)
	}

	// A copy masks and leaves out, and both environments run afterwards.
	must("copy", "prod", "stage", "--yes")
	state("copied", "prod", "stage", api.ProjectRunning)
	if got := sql("stage", "SELECT count(*) || ' ' || count(*) FILTER (WHERE email IN ('ada@example.com', 'bob@example.com')) || ' ' || (SELECT count(*) FROM audit) FROM users;"); got != "2 0 0" {
		t.Errorf("stage holds %q", got)
	}
	if got := valkey("stage", "GET", "job:1"); got != "send mail" {
		t.Errorf("the cache holds %q", got)
	}
	if got := docker("", "exec", web("stage"), "cat", "/files/note.txt"); got != "hello" {
		t.Errorf("the volume holds %q", got)
	}

	if _, err := mc.StatObject(ctx, "media-stage", "in/photo.txt", minio.StatObjectOptions{}); err != nil {
		t.Errorf("the photo isn't in stage's bucket: %v", err)
	}

	// A switch takes everything, as it is, and stops the environment that was live.
	must("switch", "prod", "stage", "--yes")
	state("switched", "stage", "prod", api.ProjectStopped)
	if got := sql("stage", "SELECT string_agg(email, ' ' ORDER BY id) || ' ' || (SELECT count(*) FROM audit) FROM users;"); got != "ada@example.com bob@example.com 1" {
		t.Errorf("stage holds %q", got)
	}
	if left := docker("", "ps", "-q", "--filter", "name="+names["prod"]); left != "" {
		t.Errorf("prod is stopped, but containers run: %s", left)
	}

	// Data made there goes back; an app that doesn't start in prod means stage stays the live one.
	sql("stage", "INSERT INTO users (email) VALUES ('eve@example.com');")
	write("stage", "state", "broken in prod")
	failing := time.Now()
	if out, err := run("switch", "stage", "prod", "--yes"); err == nil || !strings.Contains(out, "stage is live and runs again") {
		t.Fatalf("a switch to an app that doesn't start: %v\n%s", err, out)
	}
	if took := time.Since(failing); took > 2*time.Minute {
		t.Errorf("nobody was served for %s", took)
	}
	state("went back", "stage", "prod", api.ProjectPaused)
	if p := page("stage"); p != "stage token-"+id {
		t.Errorf("the stage app says %q", p)
	}
	write("stage", "state", "fine")
	must("switch", "stage", "prod", "--yes")
	state("switched back", "prod", "stage", api.ProjectStopped)
	if got := sql("prod", "SELECT string_agg(email, ' ' ORDER BY id) FROM users;"); got != "ada@example.com bob@example.com eve@example.com" {
		t.Errorf("prod holds %q", got)
	}
	if p := page("prod"); p != "prod token-"+id {
		t.Errorf("the prod app says %q", p)
	}

	// A database EnclaveStack doesn't run, such as one on Amazon RDS: its data comes in, goes out, and a dump that
	// doesn't load whole changes nothing (ENV-14).
	outside := "e2e-postgres-" + id
	docker("", "run", "-d", "--name", outside, "-e", "POSTGRES_PASSWORD=outside", "-e", "POSTGRES_USER=rds", "-e", "POSTGRES_DB=rds", "postgres:17-alpine")
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-fv", outside).Run() })
	waitUntil(t, time.Minute, func() bool {
		return exec.Command("docker", "exec", outside, "pg_isready", "-h", "127.0.0.1", "-U", "rds").Run() == nil
	}, "the outside database didn't start")
	rds := func(q string) string {
		t.Helper()
		return docker(q, "exec", "-i", outside, "psql", "-qtAX", "-v", "ON_ERROR_STOP=1", "-U", "rds", "-d", "rds")
	}
	file := func(name string, args ...string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		out, err := exec.Command("docker", append([]string{"exec", outside, "pg_dump", "-U", "rds", "-d", "rds"}, args...)...).Output()
		if err == nil {
			err = os.WriteFile(p, out, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	rds(`CREATE TABLE users (id serial PRIMARY KEY, email text); INSERT INTO users (email) VALUES ('zoe@example.com'); CREATE ROLE reporting; GRANT SELECT ON users TO reporting;`)
	granted := file("granted.dump", "--format=custom", "--no-owner")
	dump := file("rds.dump", "--format=custom", "--no-owner", "--no-acl")
	at := []string{"--server", "here", "--project", names["stage"]}
	if out, err := run(append([]string{"db", "load", "main", granted, "--yes"}, at...)...); err == nil || !strings.Contains(out, "taken back") {
		t.Errorf("a dump that names a missing role: %v %s", err, out)
	}
	must(append([]string{"db", "load", "main", dump, "--yes"}, at...)...)
	if p := project("stage"); p.State != api.ProjectStopped {
		t.Errorf("stage was stopped and is %s", p.State)
	}
	must("start", "stage")
	if got := sql("stage", "INSERT INTO users (email) VALUES ('new@example.com'); SELECT string_agg(email, ' ' ORDER BY id) FROM users;"); got != "zoe@example.com new@example.com" {
		t.Errorf("stage holds %q", got)
	}
	back := filepath.Join(dir, "back.dump")
	must(append([]string{"db", "dump", "main", "--file", back}, at...)...)
	b, err := os.ReadFile(back)
	if err != nil {
		t.Fatal(err)
	}
	docker(string(b), "exec", "-i", outside, "pg_restore", "--clean", "--if-exists", "--no-owner", "--no-acl", "--exit-on-error", "-U", "rds", "-d", "rds")
	if got := rds("SELECT string_agg(email, ' ' ORDER BY id) FROM users;"); got != "zoe@example.com new@example.com" {
		t.Errorf("outside holds %q", got)
	}
}

// deleteProject deletes everything in a project the test made, dependents first, and then the project. Nothing
// that holds data can be deleted in a live project (DAT-04), so the mark goes first.
func deleteProject(t *testing.T, c *client.Client, project string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	live := false
	if _, err := c.UpdateProject(ctx, project, api.UpdateProject{Live: &live}); err != nil && !client.IsNotFound(err) {
		t.Errorf("take the live mark off %s: %v", project, err)
	}
	in := c.InProject(project)
	for ctx.Err() == nil {
		all, err := in.ListAll(ctx, client.ListOptions{})
		if err != nil {
			t.Errorf("list %s: %v", project, err)
			return
		}
		if len(all) == 0 {
			if err := c.DeleteProject(ctx, project); err != nil && !client.IsNotFound(err) {
				t.Errorf("delete %s: %v", project, err)
			}
			return
		}
		for _, r := range all {
			if r.OwnerID == nil && r.Status.Phase != api.PhaseDeleting {
				_, _ = in.DeleteResource(ctx, r.ID, nil) // one still in use goes in a later round
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Errorf("%s wasn't emptied: containers and volumes may be left", project)
}
