package reconciler_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/enclavestack/platform/internal/testenv"
	"github.com/enclavestack/platform/pkg/api"
)

// Portable environments (L2-017 REG-*, BFD-*).

func TestImageCredentialsReachTheEngine(t *testing.T) {
	env := testenv.Start(t)
	c, _ := env.Token(t, api.ScopeWrite)
	ctx := context.Background()
	sec := create(t, c, api.KindSecret, "ghcr", api.SecretSpec{Value: `{"username":"bot","password":"pull-token"}`})
	app := create(t, c, api.KindApp, "api", api.AppSpec{Image: "ghcr.io/acme/api:1", Port: 80, ImageCredentialsSecret: "ghcr"})
	if cr := env.Fake.AppRegistry(app.ID); cr == nil || cr.Username != "bot" || cr.Password != "pull-token" || cr.Secret != "ghcr" {
		t.Errorf("the app pulls with %+v", cr)
	}
	raw, _ := json.Marshal(app)
	if strings.Contains(string(raw), "pull-token") {
		t.Errorf("the credentials are in the resource: %s", raw)
	}

	// A job that runs as the app uses the app's (REG-04); one from an image, its own; and a function.
	asApp := create(t, c, api.KindJob, "nightly", api.JobSpec{Schedule: "@daily", App: "api", Command: []string{"exit 0"}})
	own := create(t, c, api.KindJob, "weekly", api.JobSpec{Schedule: "@weekly", Image: "ghcr.io/acme/tool:1", ImageCredentialsSecret: "ghcr"})
	fn := create(t, c, api.KindFunction, "thumbs", api.FunctionSpec{Image: "ghcr.io/acme/thumbs:1", ImageCredentialsSecret: "ghcr"})
	for _, r := range []api.Resource{asApp, own, fn} {
		run, err := c.RunNow(ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		waitRun(t, c, r.ID, run.ID)
		if started, _ := env.Fake.JobRunOf(run.ID); started.Registry == nil || started.Registry.Password != "pull-token" {
			t.Errorf("%s pulls with %+v", r.Name, started.Registry)
		}
	}

	// In use, so it can't go; and a name that doesn't exist is refused.
	if _, err := c.DeleteResource(ctx, sec.ID, nil); apiCode(err) != api.CodeResourceInUse {
		t.Errorf("deleting the secret: %v", err)
	}
	if _, err := c.CreateResource(ctx, api.KindApp, "other", api.AppSpec{Image: "x", ImageCredentialsSecret: "nope"}); apiCode(err) != api.CodeValidationFailed {
		t.Errorf("a missing secret: %v", err)
	}

	// A secret of another shape fails the app and names the secret, never its value (REG-05).
	create(t, c, api.KindSecret, "plain", api.SecretSpec{Value: "just-a-token"})
	bad, err := c.CreateResource(ctx, api.KindApp, "bad", api.AppSpec{Image: "ghcr.io/acme/api:1", ImageCredentialsSecret: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	if r := waitFailed(t, c, bad.ID); !strings.Contains(r.Status.Message, "secret plain") || strings.Contains(r.Status.Message, "just-a-token") {
		t.Errorf("message %q", r.Status.Message)
	}
}

// An address with a password in it, for an app, its job, a job of its own and a function (ENV-10).
func TestVariablesHoldSecrets(t *testing.T) {
	env := testenv.Start(t)
	c, _ := env.Token(t, api.ScopeWrite)
	ctx := context.Background()
	create(t, c, api.KindSecret, "db-pw", api.SecretSpec{Value: "pull-me"})
	create(t, c, api.KindSecret, "job-pw", api.SecretSpec{Value: "of-the-job"})
	vars, secrets := map[string]string{"URL": "postgres://main:$(PW)@db/main"}, map[string]string{"PW": "db-pw"}
	const want = "postgres://main:pull-me@db/main"
	app := create(t, c, api.KindApp, "api", api.AppSpec{Image: "acme/api:1", Port: 80, Env: vars, SecretEnv: secrets})
	if got := env.Fake.EnvOf(app.ID)["URL"]; got != want {
		t.Errorf("the app gets %q", got)
	}
	raw, _ := json.Marshal(app)
	if strings.Contains(string(raw), "pull-me") || !strings.Contains(string(raw), "$(PW)") {
		t.Errorf("the resource shows %s", raw)
	}
	for id, want := range map[string]string{
		create(t, c, api.KindJob, "own", api.JobSpec{Schedule: "@weekly", Image: "acme/tool:1", Env: vars, SecretEnv: secrets}).ID: want,
		// The app's variable with the job's own secret under the same name.
		create(t, c, api.KindJob, "as-app", api.JobSpec{Schedule: "@daily", App: "api", SecretEnv: map[string]string{"PW": "job-pw"}}).ID: "postgres://main:of-the-job@db/main",
		create(t, c, api.KindFunction, "thumbs", api.FunctionSpec{Image: "acme/thumbs:1", Env: vars, SecretEnv: secrets}).ID:              want,
	} {
		run, err := c.RunNow(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		waitRun(t, c, id, run.ID)
		if started, _ := env.Fake.JobRunOf(run.ID); started.Env["URL"] != want {
			t.Errorf("%s gets %q", id, started.Env["URL"])
		}
	}
}

func TestAFailedBeforeDeployKeepsTheOldRevision(t *testing.T) {
	env := testenv.Start(t)
	c, _ := env.Token(t, api.ScopeWrite)
	ctx := context.Background()
	app := create(t, c, api.KindApp, "api", api.AppSpec{Image: "acme/api:1", Port: 80, BeforeDeploy: &api.BeforeDeploy{Command: []string{"migrate"}}})
	if _, err := c.UpdateResource(ctx, app.ID, map[string]any{"image": "acme/api:2", "beforeDeploy": map[string]any{"command": []string{"exit 3"}}}, nil); err != nil {
		t.Fatal(err)
	}
	r := waitFailed(t, c, app.ID)
	if !strings.Contains(r.Status.Message, "exited with code 3") || !strings.Contains(r.Status.Message, "Revision 1 is still serving") {
		t.Errorf("message %q", r.Status.Message)
	}
	if r.Outputs["servingRevision"] != float64(1) {
		t.Errorf("serving %v", r.Outputs["servingRevision"])
	}
	// null removes it, and the deploy goes on.
	if _, err := c.UpdateResource(ctx, app.ID, map[string]any{"beforeDeploy": nil}, nil); err != nil {
		t.Fatal(err)
	}
	if r = waitReadyWithin(t, c, app.ID, 20*time.Second); mustSpec(t, r).BeforeDeploy != nil {
		t.Errorf("still has a before-deploy step: %+v", mustSpec(t, r).BeforeDeploy)
	}
}
