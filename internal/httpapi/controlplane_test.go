package httpapi_test

import (
	"context"
	"io"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/enclavestack/platform/internal/backup"
	"github.com/enclavestack/platform/internal/machines"
	"github.com/enclavestack/platform/internal/server"
	"github.com/enclavestack/platform/internal/store"
	"github.com/enclavestack/platform/internal/testenv"
	"github.com/enclavestack/platform/pkg/api"
	"github.com/enclavestack/platform/pkg/client"
)

const passphrase = "correct horse battery staple"

func made(t *testing.T, c *client.Client, kind api.Kind, name string, spec any) api.Resource {
	t.Helper()
	r, err := c.CreateResource(context.Background(), kind, name, spec)
	if err != nil {
		t.Fatalf("create %s %s: %v", kind, name, err)
	}
	return testenv.WaitReady(t, c, r.ID)
}

func ranOnce(t *testing.T, c *client.Client, id string) api.RunDetail {
	t.Helper()
	ctx := context.Background()
	run, err := c.RunNow(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var d api.RunDetail
	testenv.Eventually(t, 20*time.Second, "the run to end", func() bool {
		d, err = c.GetRun(ctx, id, run.ID)
		return err == nil && d.Status != api.RunRunning
	})
	return d
}

// A control plane's backup is all that is left after the machine is lost: restored on another, it knows
// everything the old one did (L2-017 CPB-01 – CPB-04).
func TestAControlPlaneComesBackFromItsBackup(t *testing.T) {
	env := testenv.Start(t)
	c, _ := env.Token(t, "")
	ctx := context.Background()
	made(t, c, api.KindSecret, "stripe-key", api.SecretSpec{Value: "sk_live_1"})
	made(t, c, api.KindSecret, "backup-pass", api.SecretSpec{Value: passphrase})
	bucket := made(t, c, api.KindBucket, "vault", api.BucketSpec{})
	made(t, c, api.KindApp, "web", api.AppSpec{Image: "nginx:1.27", Port: 80})
	bk := made(t, c, api.KindBackup, "enclave", api.BackupSpec{Source: api.BackupSource{ControlPlane: true}, Destination: api.BackupDestination{Bucket: "vault"}, EncryptionSecret: "backup-pass", Keep: 1})

	ranOnce(t, c, bk.ID)
	run := ranOnce(t, c, bk.ID)
	if run.Status != api.RunSucceeded || run.Artifact == nil || !strings.HasPrefix(run.Artifact.Key, "enclave-backups/control-plane/") || !strings.HasSuffix(run.Artifact.Key, ".tar.gz.age") ||
		!strings.Contains(run.Message, "Backed up the control plane") || !strings.Contains(run.Message, "encrypted") {
		t.Fatalf("run %+v %+v", run.Run, run.Artifact)
	}
	target := backup.Target{Endpoint: bucket.Outputs["endpoint"].(string), Bucket: "vault"}
	if left := env.Backups.Objects(target); len(left) != 1 {
		t.Errorf("keep 1 left %v", left)
	}
	if _, err := c.Restore(ctx, bk.ID, api.RestoreRequest{RunID: run.ID, Mode: api.RestoreNew, Name: "copy-of-it"}); client.Code(err) != api.CodeActionNotSupported || !strings.Contains(err.Error(), "enclave server restore") {
		t.Errorf("restoring it through the API: %v", err)
	}
	if strings.Contains(env.Logs.String(), passphrase) {
		t.Error("the passphrase is in the logs")
	}

	// The new machine: an empty data directory, the object and the passphrase.
	st, _ := env.Backups.Open(ctx, target)
	open := func(pass string) io.Reader {
		obj, err := st.Get(ctx, run.Artifact.Key)
		if err != nil {
			t.Fatal(err)
		}
		r, err := backup.Decrypt(obj, pass)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	data := filepath.Join(t.TempDir(), "new")
	got, err := machines.RestoreControlPlane(ctx, open(passphrase), data, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if old, _ := env.Running.Store.Epoch(ctx); got.Epoch != old+1 || got.Interrupted != 1 { // the run that made it was going
		t.Errorf("restored %+v, the old epoch is %d", got, old)
	}
	if _, err := machines.RestoreControlPlane(ctx, open(passphrase), data, time.Now()); err == nil || !strings.Contains(err.Error(), "already holds") {
		t.Errorf("restored over a control plane: %v", err)
	}
	next := testenv.Start(t, testenv.WithConfig(func(cfg *server.Config) { cfg.DataDir = data }))
	c2, _ := next.Token(t, "") // the same people sign in
	sec, err := c2.FindResource(ctx, api.KindSecret, "stripe-key")
	if err != nil {
		t.Fatal(err)
	}
	if v, err := c2.RevealSecret(ctx, sec.ID); err != nil || v != "sk_live_1" {
		t.Errorf("the secret came back as %q, %v", v, err)
	}
	if app, err := c2.FindResource(ctx, api.KindApp, "web"); err != nil || app.Status.Phase != api.PhaseReady {
		t.Errorf("the app: %+v %v", app.Status, err)
	}
	runs, err := c2.ListRuns(ctx, bk.ID, 10, "")
	if err != nil || len(runs.Items) < 2 || runs.Items[0].Status == api.RunRunning {
		t.Errorf("runs after the restore: %+v %v", runs.Items, err)
	}
}

func TestADamagedControlPlaneBackupChangesNothing(t *testing.T) {
	data := t.TempDir()
	if _, err := machines.RestoreControlPlane(context.Background(), strings.NewReader("not an archive"), data, time.Now()); err == nil {
		t.Fatal("restored rubbish")
	}
	if left, _ := filepath.Glob(filepath.Join(data, "*")); len(left) != 0 {
		t.Errorf("left %v", left)
	}
}

// The backup holds every project's secrets, so an editor or even an admin of its project gets neither it
// nor its passphrase, by any road (CPB-03).
func TestOnlyMachineAdminsReachAControlPlaneBackup(t *testing.T) {
	env := testenv.Start(t)
	admin, _ := env.Token(t, "")
	ctx := context.Background()
	if _, err := admin.CreateProject(ctx, api.CreateProject{Name: "ops"}); err != nil {
		t.Fatal(err)
	}
	ops := admin.InProject("ops")
	pass := made(t, ops, api.KindSecret, "backup-pass", api.SecretSpec{Value: passphrase})
	free := made(t, ops, api.KindSecret, "free", api.SecretSpec{Value: passphrase})
	made(t, ops, api.KindBucket, "vault", api.BucketSpec{})
	spec := func(secret string) api.BackupSpec {
		return api.BackupSpec{Source: api.BackupSource{ControlPlane: true}, Destination: api.BackupDestination{Bucket: "vault"}, EncryptionSecret: secret}
	}
	bk := made(t, ops, api.KindBackup, "enclave", spec("backup-pass"))
	run := ranOnce(t, ops, bk.ID)

	inv, err := admin.InviteUser(ctx, api.InviteUser{Email: "dev@example.test", ProjectRoles: map[string]string{"ops": api.RoleAdmin}})
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(inv.URL)
	guest := client.New(env.URL, "")
	if _, err := guest.AcceptInvite(ctx, u.Query().Get("code"), "guest-password-1"); err != nil {
		t.Fatal(err)
	}
	dev := guest.InProject("ops")
	for what, try := range map[string]func() error{
		"create": func() error { _, err := dev.CreateResource(ctx, api.KindBackup, "mine", spec("free")); return err },
		"read":   func() error { _, err := dev.GetResource(ctx, bk.ID); return err },
		"change": func() error { _, err := dev.UpdateResource(ctx, bk.ID, map[string]any{"keep": 3}, nil); return err },
		"swap the passphrase": func() error {
			_, err := dev.UpdateResource(ctx, bk.ID, map[string]any{"encryptionSecret": "free"}, nil)
			return err
		},
		"run":                   func() error { _, err := dev.RunNow(ctx, bk.ID); return err },
		"list runs":             func() error { _, err := dev.ListRuns(ctx, bk.ID, 5, ""); return err },
		"read a run":            func() error { _, err := dev.GetRun(ctx, bk.ID, run.ID); return err },
		"delete":                func() error { _, err := dev.DeleteResource(ctx, bk.ID, nil); return err },
		"reveal the passphrase": func() error { _, err := dev.RevealSecret(ctx, pass.ID); return err },
		"set the passphrase": func() error {
			_, err := dev.UpdateResource(ctx, pass.ID, map[string]any{"value": "one they know"}, nil)
			return err
		},
	} {
		if err := try(); client.Code(err) != api.CodeForbidden {
			t.Errorf("%s: %v", what, err)
		}
	}
	// Not through an app either, whoever makes it, and not the other way round.
	app := api.AppSpec{Image: "nginx", Port: 80, SecretEnv: map[string]string{"P": "backup-pass"}}
	for _, who := range []*client.Client{dev, ops} {
		_, err = who.CreateResource(ctx, api.KindApp, "thief", app)
		mustCode(t, err, api.CodeValidationFailed, "an app that names the passphrase")
	}
	web := made(t, dev, api.KindApp, "web", api.AppSpec{Image: "nginx", Port: 80, SecretEnv: map[string]string{"P": "free"}})
	_, err = dev.UpdateResource(ctx, web.ID, map[string]any{"secretEnv": map[string]string{"P": "backup-pass"}}, nil)
	mustCode(t, err, api.CodeValidationFailed, "an app changed to name the passphrase")
	_, err = ops.CreateResource(ctx, api.KindBackup, "second", spec("free"))
	mustCode(t, err, api.CodeValidationFailed, "a passphrase an app already has")
	// Another backup can use the same passphrase: that reveals nothing.
	made(t, ops, api.KindDatabase, "orders", api.DatabaseSpec{})
	made(t, dev, api.KindBackup, "orders", api.BackupSpec{Source: api.BackupSource{Database: "orders"}, Destination: api.BackupDestination{Bucket: "vault"}, EncryptionSecret: "backup-pass"})
	// Other secrets and the admin aren't held up.
	if _, err := dev.RevealSecret(ctx, free.ID); err != nil {
		t.Errorf("an ordinary secret: %v", err)
	}
	if _, err := ops.RevealSecret(ctx, pass.ID); err != nil {
		t.Errorf("the admin: %v", err)
	}
	made(t, ops, api.KindBackup, "weekly", spec("backup-pass")) // two of them can share one
}

func TestRunsLeftRunningAreInterrupted(t *testing.T) {
	env := testenv.Start(t)
	if err := env.Running.Store.WithTx(context.Background(), func(q *store.Queries) error {
		n, err := q.InterruptRuns(context.Background(), "x", time.Now())
		if n != 0 {
			t.Errorf("interrupted %d runs of none", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
