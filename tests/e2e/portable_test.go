//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	dockerengine "github.com/enclavestack/platform/internal/engine/docker"
	"github.com/enclavestack/platform/pkg/api"
)

const (
	outsideKey    = "outside-access"
	outsideSecret = "outside-secret-123"
)

// outsideS3 is an S3 service that isn't EnclaveStack's, with the given buckets.
func outsideS3(t *testing.T, id string, buckets ...string) (string, *minio.Client) {
	t.Helper()
	name, port := "e2e-outside-"+id, freePort(t)
	if out, err := exec.Command("docker", "run", "-d", "--name", name, "-p", fmt.Sprintf("127.0.0.1:%d:9000", port), "-e", "MINIO_ROOT_USER="+outsideKey, "-e", "MINIO_ROOT_PASSWORD="+outsideSecret,
		"--tmpfs", "/data:mode=1777", dockerengine.DefaultObjectStoreImage, "server", "/data").CombinedOutput(); err != nil {
		t.Fatalf("start the outside S3: %v %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", "-v", name).Run() })
	mc, err := minio.New(fmt.Sprintf("127.0.0.1:%d", port), &minio.Options{Creds: credentials.NewStaticV4(outsideKey, outsideSecret, "")})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range buckets {
		var last error
		waitUntil(t, time.Minute, func() bool {
			last = mc.MakeBucket(context.Background(), b, minio.MakeBucketOptions{})
			return last == nil
		}, "make the outside bucket "+b)
	}
	return fmt.Sprintf("http://127.0.0.1:%d", port), mc
}

// queryDB runs fn on a database of the server, signed in with its managed password.
func queryDB(t *testing.T, s *server, token, name string, fn func(context.Context, *pgx.Conn)) {
	t.Helper()
	ctx := context.Background()
	r := getJSON(t, s, token, "database", name)
	pw := strings.TrimSpace(mustCLI(t, s, token, "", "secret", "get", name+"-password", "--reveal"))
	conn, err := pgx.Connect(ctx, fmt.Sprintf("postgres://%v:%s@127.0.0.1:%d/%v?sslmode=disable", r.Outputs["username"], pw, outInt(r, "port"), r.Outputs["database"]))
	if err != nil {
		t.Fatalf("connect to %s: %v", name, err)
	}
	defer conn.Close(ctx)
	fn(ctx, conn)
}

// TestALostMachineComesBackFromItsBackups is L2-017 CPB-* and EXB-* for real: a machine whose files and backups
// are in S3 outside it is lost with all its volumes, and a new one takes over from what is left in S3.
func TestALostMachineComesBackFromItsBackups(t *testing.T) {
	requireTools(t, "docker")
	id := suffix()
	ctx := context.Background()
	endpoint, mc := outsideS3(t, id, "acme-media", "acme-backups")
	db, app, media := "e2e-pdb-"+id, "e2e-papp-"+id, "e2e-pmedia-"+id
	volume := "" // the database's files: named by its id, which the restored control plane keeps
	lose := func() {
		_ = exec.Command("docker", "rm", "-f", "-v", "es-database-"+db).Run()
		out, _ := exec.Command("docker", "ps", "-aq", "--filter", "name=es-app-"+app).Output()
		for _, c := range strings.Fields(string(out)) {
			_ = exec.Command("docker", "rm", "-f", "-v", c).Run()
		}
		if volume != "" {
			if out, err := exec.Command("docker", "volume", "rm", "-f", volume).CombinedOutput(); err != nil {
				t.Errorf("remove the lost database's volume: %v %s", err, out)
			}
		}
	}
	t.Cleanup(lose)

	const pass = "correct horse battery staple"
	s := startServer(t, t.TempDir(), freePort(t))
	token, _ := setupAndToken(t, s)
	mustCLI(t, s, token, fmt.Sprintf(`{"accessKey":%q,"secretKey":%q}`, outsideKey, outsideSecret), "secret", "create", "outside", "--from-stdin", "--wait")
	mustCLI(t, s, token, pass, "secret", "create", "passphrase", "--from-stdin", "--wait")
	mustCLI(t, s, token, "injected-"+id, "secret", "create", "payload", "--from-stdin", "--wait")
	mustCLI(t, s, token, "", "bucket", "create", media, "--external-endpoint", endpoint, "--external-bucket", "acme-media", "--external-credentials", "outside", "--wait", "--timeout", "1m")
	mustCLI(t, s, token, "", "db", "create", db, "--wait", "--timeout", "5m")
	mustCLI(t, s, token, "", "app", "create", app, "--image", "busybox:1.36", "--port", "8080", "--publish", "--memory", "64", "--secret-env", "PAYLOAD=payload",
		"--command", "sh", "--command", "-c", "--command", `mkdir -p /www && echo "$PAYLOAD" > /www/index.html && exec httpd -f -p 8080 -h /www`, "--wait", "--timeout", "5m")

	// A file put through EnclaveStack is in the outside bucket, and one put there is seen here.
	photo := filepath.Join(t.TempDir(), "photo.txt")
	if err := os.WriteFile(photo, []byte("a photo"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustCLI(t, s, token, "", "bucket", "upload", media, photo, "in/photo.txt")
	if _, err := mc.StatObject(ctx, "acme-media", "in/photo.txt", minio.StatObjectOptions{}); err != nil {
		t.Fatalf("the uploaded file isn't in the outside bucket: %v", err)
	}
	if _, err := mc.PutObject(ctx, "acme-media", "in/other.txt", strings.NewReader("x"), 1, minio.PutObjectOptions{}); err != nil {
		t.Fatal(err)
	}
	if out := mustCLI(t, s, token, "", "bucket", "objects", media, "--recursive"); !strings.Contains(out, "in/other.txt") {
		t.Errorf("objects of the outside bucket:\n%s", out)
	}

	out, err := exec.Command("docker", "inspect", "-f", `{{range .Mounts}}{{if eq .Type "volume"}}{{.Name}}{{end}}{{end}}`, "es-database-"+db).Output()
	if volume = strings.TrimSpace(string(out)); err != nil || volume == "" {
		t.Fatalf("the database's volume: %q %v", out, err)
	}
	queryDB(t, s, token, db, func(ctx context.Context, c *pgx.Conn) {
		if _, err := c.Exec(ctx, `CREATE TABLE orders (id int PRIMARY KEY); INSERT INTO orders SELECT generate_series(1, 500)`); err != nil {
			t.Fatal(err)
		}
	})
	to := []string{"--s3-endpoint", endpoint, "--s3-bucket", "acme-backups", "--s3-credentials", "outside", "--encryption-secret", "passphrase", "--wait", "--timeout", "1m"}
	mustCLI(t, s, token, "", append([]string{"backup", "create", "e2e-data", "--source", "database/" + db}, to...)...)
	mustCLI(t, s, token, "", append([]string{"backup", "create", "e2e-self", "--control-plane"}, to...)...)
	mustCLI(t, s, token, "", "backup", "run", "e2e-data", "--wait", "--timeout", "5m")
	mustCLI(t, s, token, "", "backup", "run", "e2e-self", "--wait", "--timeout", "5m")

	n := 0
	for o := range mc.ListObjects(ctx, "acme-backups", minio.ListObjectsOptions{Recursive: true}) {
		n++
		r, err := mc.GetObject(ctx, "acme-backups", o.Key, minio.GetObjectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		head := make([]byte, 21)
		_, _ = io.ReadFull(r, head)
		r.Close()
		if !strings.HasSuffix(o.Key, ".age") || string(head) != "age-encryption.org/v1" {
			t.Errorf("%s isn't encrypted: %q", o.Key, head)
		}
	}
	if n != 2 {
		t.Errorf("%d backups stored, want 2", n)
	}

	s.stop(syscall.SIGTERM)
	lose()

	// Only S3 and the passphrase are left.
	dataDir := filepath.Join(t.TempDir(), "new")
	restore := func(pass string) (string, error) {
		cmd := exec.Command(filepath.Join(build(t), "enclave"), "server", "restore", "--data-dir", dataDir, "--s3-endpoint", endpoint, "--s3-bucket", "acme-backups")
		cmd.Env = append(os.Environ(), "AWS_ACCESS_KEY_ID="+outsideKey, "AWS_SECRET_ACCESS_KEY="+outsideSecret, "ENCLAVE_BACKUP_PASSPHRASE="+pass)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		return out.String(), err
	}
	if out, err := restore("not the passphrase"); err == nil || !strings.Contains(out, "passphrase") {
		t.Errorf("a wrong passphrase: %v\n%s", err, out)
	}
	if out, err := restore(pass); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	if out, err := restore(pass); err == nil {
		t.Errorf("a second restore replaced a control plane:\n%s", out)
	}

	s = startServer(t, dataDir, freePort(t))
	if s.code != "" {
		t.Error("the restored control plane asks for setup")
	}
	ready := func(kind, name string) func() bool {
		return func() bool { r := getJSON(t, s, token, kind, name); return r.Status.Phase == api.PhaseReady }
	}
	waitUntil(t, 5*time.Minute, func() bool { // the drift check has started both again
		return exec.Command("docker", "inspect", "es-database-"+db).Run() == nil && ready("database", db)() && ready("app", app)()
	}, "the database and app back on the new machine")
	waitUntil(t, time.Minute, func() bool {
		r := getJSON(t, s, token, "app", app)
		return strings.TrimSpace(httpGetQuiet(fmt.Sprintf("http://127.0.0.1:%d/", outInt(r, "port")))) == "injected-"+id
	}, "the app to serve its secret again")
	if out := mustCLI(t, s, token, "", "bucket", "objects", media, "--recursive"); !strings.Contains(out, "in/photo.txt") {
		t.Errorf("the media isn't there after the move:\n%s", out)
	}

	queryDB(t, s, token, db, func(ctx context.Context, c *pgx.Conn) {
		var there bool
		if err := c.QueryRow(ctx, "SELECT to_regclass('orders') IS NOT NULL").Scan(&there); err != nil || there {
			t.Errorf("the database didn't start empty (%v), so this proves nothing about the backup", err)
		}
	})
	var runs api.RunList
	if err := json.Unmarshal([]byte(mustCLI(t, s, token, "", "backup", "runs", "e2e-data", "-o", "json")), &runs); err != nil || len(runs.Items) == 0 {
		t.Fatalf("runs after the restore: %+v %v", runs, err)
	}
	mustCLI(t, s, token, "", "backup", "restore", "e2e-data", "--run", runs.Items[0].ID, "--replace", "--yes", "--wait", "--timeout", "5m")
	queryDB(t, s, token, db, func(ctx context.Context, c *pgx.Conn) {
		var rows int
		if err := c.QueryRow(ctx, "SELECT count(*) FROM orders").Scan(&rows); err != nil || rows != 500 {
			t.Errorf("%d rows after the restore (%v), want 500", rows, err)
		}
	})

	// Deleting the resource leaves the outside bucket and its files alone (EXB-01).
	mustCLI(t, s, token, "", "bucket", "delete", media, "--yes", "--wait", "--timeout", "1m")
	if _, err := mc.StatObject(ctx, "acme-media", "in/photo.txt", minio.StatObjectOptions{}); err != nil {
		t.Errorf("deleting the bucket resource touched the outside bucket: %v", err)
	}
	for _, secret := range []string{pass, outsideSecret} {
		if strings.Contains(s.logs.String(), secret) {
			t.Error("a secret appears in the server log")
		}
	}
}
