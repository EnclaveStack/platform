package cli_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/enclavestack/platform/internal/backup"
	"github.com/enclavestack/platform/internal/cli"
	"github.com/enclavestack/platform/internal/testenv"
	"github.com/enclavestack/platform/pkg/api"
)

// Portable environments from the CLI (L2-017 CLI-65 – CLI-67).
func TestPortableOptionsFromTheCLI(t *testing.T) {
	h := newHarness(t)
	h.login()

	h.mustRun("cache", "create", "events", "--mode", "durable", "--wait")
	var cs api.CacheSpec
	if h.spec("cache", "events", &cs); cs.Mode != api.CacheModeDurable {
		t.Errorf("created as %q", cs.Mode)
	}
	h.mustRun("cache", "update", "events", "--mode", "cache", "--wait")
	if h.spec("cache", "events", &cs); cs.Mode != api.CacheModeCache || cs.MaxMemoryMiB != api.CacheMemoryDefault {
		t.Errorf("updated to %+v", cs)
	}

	h.stdin = `{"username":"bot","password":"token"}`
	h.mustRun("secret", "create", "ghcr", "--from-stdin")
	h.mustRun("app", "create", "api", "--image", "ghcr.io/acme/api:1", "--image-credentials", "ghcr",
		"--before-deploy", "node", "--before-deploy", "migrate.js", "--before-deploy-timeout", "2m", "--wait")
	var as api.AppSpec
	h.spec("app", "api", &as)
	if as.ImageCredentialsSecret != "ghcr" || as.BeforeDeploy == nil || !slices.Equal(as.BeforeDeploy.Command, []string{"node", "migrate.js"}) || as.BeforeDeploy.TimeoutSeconds != 120 {
		t.Errorf("app %+v %+v", as, as.BeforeDeploy)
	}
	// One flag changes one thing and keeps the rest.
	h.mustRun("app", "update", "api", "--before-deploy-image", "ghcr.io/acme/migrate:1", "--wait")
	as = api.AppSpec{}
	h.spec("app", "api", &as)
	if b := as.BeforeDeploy; b == nil || b.Image != "ghcr.io/acme/migrate:1" || b.TimeoutSeconds != 120 || len(b.Command) != 2 {
		t.Errorf("after one flag: %+v", as.BeforeDeploy)
	}
	h.mustRun("app", "update", "api", "--before-deploy", "", "--image-credentials", "", "--wait")
	as = api.AppSpec{}
	if h.spec("app", "api", &as); as.BeforeDeploy != nil || as.ImageCredentialsSecret != "" {
		t.Errorf("not removed: %+v %q", as.BeforeDeploy, as.ImageCredentialsSecret)
	}
	if r := h.run("app", "create", "web", "--image", "x", "--before-deploy-timeout", "1m"); r.code != cli.ExitUsage {
		t.Errorf("a timeout without a command: %d", r.code)
	}

	h.mustRun("job", "create", "tidy", "--schedule", "@daily", "--image", "ghcr.io/acme/tool:1", "--image-credentials", "ghcr", "--wait")
	var js api.JobSpec
	if h.spec("job", "tidy", &js); js.ImageCredentialsSecret != "ghcr" {
		t.Errorf("job %+v", js)
	}
	h.mustRun("job", "update", "tidy", "--image-credentials", "", "--wait")
	js = api.JobSpec{}
	if h.spec("job", "tidy", &js); js.ImageCredentialsSecret != "" {
		t.Errorf("job kept %q", js.ImageCredentialsSecret)
	}
	h.mustRun("function", "create", "thumbs", "--image", "ghcr.io/acme/thumbs:1", "--image-credentials", "ghcr", "--wait")
	var fs api.FunctionSpec
	if h.spec("function", "thumbs", &fs); fs.ImageCredentialsSecret != "ghcr" {
		t.Errorf("function %+v", fs)
	}
}

// Control-plane backups and outside buckets from the CLI (CLI-68, CLI-69), and back on a new machine.
func TestControlPlaneBackupAndRestoreFromTheCLI(t *testing.T) {
	h := newHarness(t)
	h.login()
	const pass = "correct horse battery"
	h.stdin = pass
	h.mustRun("secret", "create", "pass", "--from-stdin")
	h.mustRun("bucket", "create", "vault", "--wait")
	if r := h.run("backup", "create", "enclave", "--control-plane", "--bucket", "vault"); r.code == 0 || !strings.Contains(r.err, "passphrase") {
		t.Errorf("without a passphrase: %d %s", r.code, r.err)
	}
	if r := h.run("backup", "create", "enclave", "--control-plane", "--source", "database/x", "--bucket", "vault"); r.code != cli.ExitUsage {
		t.Errorf("two sources: %d %s", r.code, r.err)
	}
	h.mustRun("backup", "create", "enclave", "--control-plane", "--encryption-secret", "pass", "--bucket", "vault", "--wait")
	var bs api.BackupSpec
	if h.spec("backup", "enclave", &bs); !bs.Source.ControlPlane || bs.EncryptionSecret != "pass" {
		t.Errorf("spec %+v", bs)
	}
	h.mustRun("backup", "run", "enclave")
	ctx := context.Background()
	c, _ := h.env.Token(t, "")
	bucket, _ := c.FindResource(ctx, api.KindBucket, "vault")
	target := backup.Target{Endpoint: bucket.Outputs["endpoint"].(string), Bucket: "vault"}
	testenv.Eventually(t, 20*time.Second, "a backup", func() bool { return len(h.env.Backups.Objects(target)) == 1 })
	st, _ := h.env.Backups.Open(ctx, target)
	obj, err := st.Get(ctx, h.env.Backups.Objects(target)[0])
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(obj)
	dir := t.TempDir()
	file, data := filepath.Join(dir, "copy.tar.gz.age"), filepath.Join(dir, "data")
	if err := os.WriteFile(file, body, 0o600); err != nil {
		t.Fatal(err)
	}

	for name, args := range map[string][]string{"nothing to restore": {}, "two places": {"--file", file, "--s3-bucket", "b"}, "half an S3": {"--s3-bucket", "b"}} {
		if r := h.run(append([]string{"server", "restore", "--data-dir", data}, args...)...); r.code != cli.ExitUsage {
			t.Errorf("%s: %d %s", name, r.code, r.err)
		}
	}
	if r := h.run("server", "restore", "--data-dir", data, "--s3-endpoint", "https://s3.example.com", "--s3-bucket", "bbb"); r.code == 0 || !strings.Contains(r.err, "AWS_ACCESS_KEY_ID") {
		t.Errorf("S3 without keys: %d %s", r.code, r.err)
	}
	h.vars[cli.PassphraseEnv] = "not the passphrase"
	if r := h.run("server", "restore", "--data-dir", data, "--file", file); r.code == 0 || !strings.Contains(r.err, "doesn't open this backup") {
		t.Errorf("a wrong passphrase: %d %s", r.code, r.err)
	}
	if _, err := os.Stat(filepath.Join(data, "enclave.db")); err == nil {
		t.Error("a wrong passphrase left a control plane")
	}
	h.vars[cli.PassphraseEnv] = pass
	r := h.mustRun("server", "restore", "--data-dir", data, "--file", file)
	if !strings.Contains(r.out, "Restored the control plane") || !strings.Contains(r.out, "enclave server --data-dir "+data) || strings.Contains(r.out+r.err, pass) {
		t.Errorf("said %q %q", r.out, r.err)
	}
	delete(h.vars, cli.PassphraseEnv)
	if r := h.run("server", "restore", "--data-dir", data, "--file", file); r.code == 0 || !strings.Contains(r.err, "already holds a control plane") {
		t.Errorf("over a control plane: %d %s", r.code, r.err)
	}
	h.stdin = pass + "\n" // asked for, when nothing else gives it
	h.mustRun("server", "restore", "--data-dir", filepath.Join(dir, "asked"), "--file", file)

	// An outside bucket: made, and given other keys without moving.
	h.stdin = `{"accessKey":"AKIA","secretKey":"k"}`
	h.mustRun("secret", "create", "aws", "--from-stdin")
	h.stdin = `{"accessKey":"AKIB","secretKey":"k"}`
	h.mustRun("secret", "create", "aws-2", "--from-stdin")
	h.mustRun("bucket", "create", "media", "--external-endpoint", "https://s3.eu-west-1.amazonaws.com", "--external-bucket", "acme-media", "--external-credentials", "aws", "--wait")
	h.mustRun("bucket", "update", "media", "--external-credentials", "aws-2", "--wait")
	var b api.BucketSpec
	if h.spec("bucket", "media", &b); b.External == nil || b.External.Bucket != "acme-media" || b.External.CredentialsSecret != "aws-2" {
		t.Errorf("bucket %+v", b.External)
	}
	if r := h.run("bucket", "update", "vault", "--external-credentials", "aws"); r.code != cli.ExitUsage {
		t.Errorf("keys for a local bucket: %d %s", r.code, r.err)
	}
	h.mustRun("backup", "create", "db-copy", "--control-plane", "--encryption-secret", "pass", "--bucket", "media", "--wait")
	if r := h.run("backup", "update", "db-copy", "--encryption-secret", ""); r.code == 0 {
		t.Error("a control plane's backup lost its encryption")
	}
}
