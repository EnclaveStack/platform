package reconciler_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/enclavestack/platform/internal/backup"
	"github.com/enclavestack/platform/internal/testenv"
	"github.com/enclavestack/platform/pkg/api"
	"github.com/enclavestack/platform/pkg/client"
)

// Encrypted backups (L2-017 CPB-05) and buckets outside EnclaveStack (EXB-01, EXB-02).

func TestEncryptedBackupsRestoreWithTheirPassphrase(t *testing.T) {
	// Opening or making an encrypted backup is slow on purpose (scrypt), and many times slower under the race
	// detector on a busy machine.
	const slow = time.Minute
	b := startBackupEnv(t)
	c, ctx := b.c, context.Background()
	pass := create(t, c, api.KindSecret, "pass", api.SecretSpec{Value: "the first passphrase"})
	bk := create(t, c, api.KindBackup, "nightly", api.BackupSpec{Source: api.BackupSource{Database: "orders"},
		Destination: api.BackupDestination{Bucket: "backups"}, EncryptionSecret: "pass"})
	run := runOnce(t, c, bk.ID)
	if run.Status != api.RunSucceeded || !strings.HasSuffix(run.Artifact.Key, ".pgdump.age") {
		t.Fatalf("run %+v %+v", run.Run, run.Artifact)
	}
	stored := b.object(t, run.Artifact.Key)
	if strings.Contains(stored, "rows=1000") {
		t.Error("stored in the clear")
	}
	if r, err := backup.Decrypt(strings.NewReader(stored), "the first passphrase"); err != nil {
		t.Error(err)
	} else if plain, _ := io.ReadAll(r); string(plain) != "FAKEDUMP\nrows=1000" {
		t.Errorf("holds %q", plain)
	}
	got, err := c.Restore(ctx, bk.ID, api.RestoreRequest{RunID: run.ID, Mode: api.RestoreNew, Name: "orders-copy"})
	if err != nil {
		t.Fatal(err)
	}
	waitReadyWithin(t, c, got.ID, slow)
	if d := b.env.Fake.Data(got.ID); d != "rows=1000" {
		t.Errorf("restored %q", d)
	}

	// A changed passphrase opens only what is made after it, and a failed replace changes nothing.
	if _, err := c.UpdateResource(ctx, pass.ID, map[string]any{"value": "the second passphrase"}, nil); err != nil {
		t.Fatal(err)
	}
	b.env.Fake.SetData(b.db.ID, "rows=5")
	if _, err := c.Restore(ctx, bk.ID, api.RestoreRequest{RunID: run.ID, Mode: api.RestoreReplace, ConfirmName: "orders"}); err != nil {
		t.Fatal(err)
	}
	if f := waitFailedWithin(t, c, b.db.ID, slow); !strings.Contains(f.Status.Message, "secret pass doesn't open") || strings.Contains(f.Status.Message, "second passphrase") {
		t.Errorf("message %q", f.Status.Message)
	}
	if d := b.env.Fake.Data(b.db.ID); d != "rows=5" {
		t.Errorf("the source now holds %q", d)
	}
	if _, err := c.DeleteResource(ctx, pass.ID, nil); apiCode(err) != api.CodeResourceInUse {
		t.Errorf("deleting the passphrase: %v", err)
	}

	// Encryption stopped: new backups are plain, and the old one says what it needs.
	if _, err := c.UpdateResource(ctx, bk.ID, map[string]any{"encryptionSecret": nil}, nil); err != nil {
		t.Fatal(err)
	}
	waitReadyWithin(t, c, bk.ID, slow)
	got, err = c.Restore(ctx, bk.ID, api.RestoreRequest{RunID: run.ID, Mode: api.RestoreNew, Name: "orders-late"})
	if err != nil {
		t.Fatal(err)
	}
	if f := waitFailedWithin(t, c, got.ID, slow); !strings.Contains(f.Status.Message, "is encrypted") {
		t.Errorf("message %q", f.Status.Message)
	}

	create(t, c, api.KindSecret, "weak", api.SecretSpec{Value: "short"})
	bad, err := c.CreateResource(ctx, api.KindBackup, "weak", api.BackupSpec{Source: api.BackupSource{Database: "orders"}, Destination: api.BackupDestination{Bucket: "backups"}, EncryptionSecret: "weak"})
	if err != nil {
		t.Fatal(err)
	}
	if f := waitFailedWithin(t, c, bad.ID, slow); !strings.Contains(f.Status.Message, "secret weak must hold a passphrase of 12") {
		t.Errorf("message %q", f.Status.Message)
	}
}

func TestVolumeBackupsAreRemovedByRetention(t *testing.T) {
	b := startBackupEnv(t)
	c := b.c
	create(t, c, api.KindVolume, "files", api.VolumeSpec{Type: api.VolumeFilesystem})
	bk := create(t, c, api.KindBackup, "files-nightly", api.BackupSpec{Source: api.BackupSource{Volume: "files"}, Destination: api.BackupDestination{Bucket: "backups"}, Keep: 2})
	for range 4 {
		if r := runOnce(t, c, bk.ID); r.Status != api.RunSucceeded {
			t.Fatalf("run %+v", r)
		}
	}
	if left := b.env.Backups.Objects(b.target()); len(left) != 2 {
		t.Errorf("keep 2 left %v", left)
	}
}

func detailsOf(err error) []api.FieldError {
	var ae *api.Error
	if errors.As(err, &ae) {
		return ae.Details
	}
	return nil
}

const awsEndpoint = "https://s3.ap-south-1.amazonaws.com"

func outside(bucket string) api.BucketSpec {
	return api.BucketSpec{External: &api.S3Destination{Endpoint: awsEndpoint, Bucket: bucket, CredentialsSecret: "aws"}}
}

func startOutside(t *testing.T) (*testenv.Env, *client.Client, backup.Target) {
	t.Helper()
	env := testenv.Start(t)
	c, _ := env.Token(t, "")
	create(t, c, api.KindSecret, "aws", api.SecretSpec{Value: `{"accessKey":"AKIA","secretKey":"outside-key"}`})
	return env, c, backup.Target{Endpoint: awsEndpoint, Bucket: "acme-media"}
}

func TestABucketOutsideIsUsedAndNeverTouched(t *testing.T) {
	env, c, target := startOutside(t)
	ctx := context.Background()
	env.Backups.Put(target, "videos/old.mov", []byte("before"))
	b := create(t, c, api.KindBucket, "media", outside("acme-media"))
	if b.Outputs["endpoint"] != awsEndpoint || b.Outputs["externalBucket"] != "acme-media" || b.Outputs["credentialsSecret"] != "aws" {
		t.Errorf("outputs %v", b.Outputs)
	}
	if raw, _ := json.Marshal(b); strings.Contains(string(raw), "outside-key") {
		t.Errorf("the keys are in the resource: %s", raw)
	}
	if _, err := c.FindResource(ctx, api.KindSecret, "objectstore-credentials"); apiCode(err) != api.CodeNotFound {
		t.Errorf("it made keys for a local object store: %v", err)
	}

	// Browsing, a trigger and backups all reach the real bucket.
	list, err := c.ListObjects(ctx, b.ID, "videos/", "")
	if err != nil || len(list.Items) != 1 {
		t.Errorf("objects %+v %v", list, err)
	}
	fn := create(t, c, api.KindFunction, "thumbs", api.FunctionSpec{Image: "acme/thumbs:1", Triggers: []api.FunctionTrigger{{Bucket: "media", Prefix: "videos/"}}})
	time.Sleep(300 * time.Millisecond) // the first listing is the baseline
	env.Backups.Put(target, "videos/new.mov", []byte("after"))
	testenv.Eventually(t, 10*time.Second, "a run for the new object", func() bool {
		runs, err := c.ListRuns(ctx, fn.ID, 5, "")
		return err == nil && len(runs.Items) == 1
	})
	create(t, c, api.KindDatabase, "orders", api.DatabaseSpec{})
	bk := create(t, c, api.KindBackup, "nightly", api.BackupSpec{Source: api.BackupSource{Database: "orders"}, Destination: api.BackupDestination{Bucket: "media"}})
	if r := runOnce(t, c, bk.ID); r.Status != api.RunSucceeded || r.Artifact.Destination != awsEndpoint+"/acme-media" {
		t.Errorf("backup %+v %+v", r.Run, r.Artifact)
	}

	// What it can't do, and what can't change.
	_, err = c.CreateResource(ctx, api.KindCDN, "assets", api.CDNSpec{Hostname: "assets.localhost", Origin: "bucket/media"})
	if apiCode(err) != api.CodeValidationFailed || !strings.Contains(fmt.Sprint(detailsOf(err)), "outside EnclaveStack") {
		t.Errorf("a CDN: %v", err)
	}
	if _, err := c.UpdateResource(ctx, b.ID, map[string]any{"external": map[string]any{"endpoint": awsEndpoint, "bucket": "other-bucket", "credentialsSecret": "aws"}}, nil); apiCode(err) != api.CodeImmutableField {
		t.Errorf("moved: %v", err)
	}
	create(t, c, api.KindSecret, "aws-2", api.SecretSpec{Value: `{"accessKey":"AKIB","secretKey":"k"}`})
	if _, err := c.UpdateResource(ctx, b.ID, map[string]any{"external": map[string]any{"endpoint": awsEndpoint, "bucket": "acme-media", "credentialsSecret": "aws-2"}}, nil); err != nil {
		t.Errorf("other keys: %v", err)
	}
	waitReadyWithin(t, c, b.ID, 10*time.Second)
	sec, _ := c.FindResource(ctx, api.KindSecret, "aws-2")
	if _, err := c.DeleteResource(ctx, sec.ID, nil); apiCode(err) != api.CodeResourceInUse {
		t.Errorf("deleting its secret: %v", err)
	}

	// Forgetting it leaves everything there, and even an unreachable one can be forgotten.
	for _, id := range []string{fn.ID, bk.ID} {
		if _, err := c.DeleteResource(ctx, id, nil); err != nil {
			t.Fatal(err)
		}
		_ = c.WaitGone(ctx, id, 50*time.Millisecond)
	}
	before := env.Backups.Objects(target)
	env.Backups.Refuse(target, "gone away")
	if _, err := c.DeleteResource(ctx, b.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.WaitGone(ctx, b.ID, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if after := env.Backups.Objects(target); len(after) != len(before) || len(after) < 3 {
		t.Errorf("objects %v, were %v", after, before)
	}
}

func TestAnOutsideBucketThatRefusesSaysWhy(t *testing.T) {
	env, c, target := startOutside(t)
	ctx := context.Background()
	env.Backups.Refuse(target, "the destination rejected the credentials (AccessDenied)")
	b, err := c.CreateResource(ctx, api.KindBucket, "media", outside("acme-media"))
	if err != nil {
		t.Fatal(err)
	}
	if f := waitFailed(t, c, b.ID); !strings.Contains(f.Status.Message, "acme-media can't be used") || !strings.Contains(f.Status.Message, "rejected the credentials") {
		t.Errorf("message %q", f.Status.Message)
	}
	env.Backups.Refuse(target, "")
	if _, err := c.Action(ctx, b.ID, api.ActionReconcile); err != nil {
		t.Fatal(err)
	}
	waitReadyWithin(t, c, b.ID, 10*time.Second)

	// The same name in two projects: each stands for its own bucket. A local one still can't share a name.
	if _, err := c.CreateProject(ctx, api.CreateProject{Name: "staging"}); err != nil {
		t.Fatal(err)
	}
	stg := c.InProject("staging")
	create(t, stg, api.KindSecret, "aws", api.SecretSpec{Value: `{"accessKey":"AKIC","secretKey":"k"}`})
	create(t, stg, api.KindBucket, "media", outside("acme-media-staging"))
	create(t, stg, api.KindBucket, "local", api.BucketSpec{})
	if _, err := c.CreateResource(ctx, api.KindBucket, "local", api.BucketSpec{}); apiCode(err) != api.CodeNameTaken {
		t.Errorf("two local buckets of one name: %v", err)
	}
}

func TestBucketAccessToOutsideBuckets(t *testing.T) {
	env, c, _ := startOutside(t)
	ctx := context.Background()
	create(t, c, api.KindBucket, "media", outside("acme-media"))
	create(t, c, api.KindBucket, "invoices", outside("acme-invoices"))
	create(t, c, api.KindBucket, "local", api.BucketSpec{})
	minio := api.BucketSpec{External: &api.S3Destination{Endpoint: "https://s3.example.com", Bucket: "acme-media", CredentialsSecret: "aws"}}
	create(t, c, api.KindBucket, "elsewhere", minio)
	rw := func(names ...string) []api.BucketGrant {
		var g []api.BucketGrant
		for _, n := range names {
			g = append(g, api.BucketGrant{Bucket: n, Access: api.BucketReadWrite})
		}
		return g
	}
	spec := func(g []api.BucketGrant) api.AppSpec {
		return api.AppSpec{Image: "acme/api:1", Port: 80, BucketAccess: g}
	}
	for name, g := range map[string][]api.BucketGrant{
		"local and outside": rw("media", "local"), "two places": rw("media", "elsewhere"),
		"read, which nobody enforces": {{Bucket: "media", Access: api.BucketRead}},
	} {
		if _, err := c.CreateResource(ctx, api.KindApp, "bad", spec(g)); apiCode(err) != api.CodeValidationFailed {
			t.Errorf("%s: %v", name, err)
		}
	}

	// From a local bucket to outside ones: its own keys and store user go, the secret's keys come.
	app := create(t, c, api.KindApp, "api", spec(rw("local")))
	if _, err := c.UpdateResource(ctx, app.ID, map[string]any{"bucketAccess": rw("media", "invoices")}, nil); err != nil {
		t.Fatal(err)
	}
	app = waitReadyWithin(t, c, app.ID, 10*time.Second)
	got := env.Fake.EnvOf(app.ID)
	for k, want := range map[string]string{"AWS_ACCESS_KEY_ID": "AKIA", "AWS_SECRET_ACCESS_KEY": "outside-key", "AWS_REGION": "ap-south-1", "AWS_ENDPOINT_URL_S3": awsEndpoint} {
		if got[k] != want {
			t.Errorf("%s = %q, want %q", k, got[k], want)
		}
	}
	if v, ok := got["AWS_ENDPOINT_URL"]; ok {
		t.Errorf("AWS_ENDPOINT_URL = %q would send every other AWS service to S3", v)
	}
	if app.Outputs[api.OutputBucketCredentialsSecret] != "aws" {
		t.Errorf("outputs %v", app.Outputs)
	}
	if _, err := c.FindResource(ctx, api.KindSecret, "api-bucket-credentials"); apiCode(err) != api.CodeNotFound {
		t.Errorf("its old keys are still there: %v", err)
	}

	// Another store, another variable; jobs that run as the app get the app's; and it goes cleanly.
	other := create(t, c, api.KindApp, "other", spec(rw("elsewhere")))
	if e := env.Fake.EnvOf(other.ID); e["AWS_ENDPOINT_URL"] != "https://s3.example.com" || e["AWS_REGION"] != api.BucketAccessRegion {
		t.Errorf("elsewhere: %v", e)
	}
	job := create(t, c, api.KindJob, "tidy", api.JobSpec{Schedule: "@daily", App: "api", Command: []string{"exit 0"}})
	run := runOnce(t, c, job.ID)
	if jr, _ := env.Fake.JobRunOf(run.ID); jr.Env["AWS_ACCESS_KEY_ID"] != "AKIA" {
		t.Errorf("the job's keys: %q", jr.Env["AWS_ACCESS_KEY_ID"])
	}
	if _, err := c.DeleteResource(ctx, other.ID, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.WaitGone(ctx, other.ID, 50*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if sec, err := c.FindResource(ctx, api.KindSecret, "aws"); err != nil || sec.Status.Phase != api.PhaseReady {
		t.Errorf("the owner's secret: %v", err)
	}
}
