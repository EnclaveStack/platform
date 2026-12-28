package httpapi_test

import (
	"context"
	"testing"

	"github.com/enclavestack/platform/internal/testenv"
	"github.com/enclavestack/platform/pkg/api"
)

// The outside providers in use, through the API (L2-019 OUT-*).
func TestConnectionsThroughTheAPI(t *testing.T) {
	env := testenv.Start(t)
	admin := env.Setup(t)
	ctx := context.Background()
	if l, err := admin.Connections(ctx, ""); err != nil || l == nil || len(l) != 0 {
		t.Errorf("nothing yet: %v %v", l, err)
	}
	if _, err := admin.CreateProject(ctx, api.CreateProject{Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{"default", "shop"} {
		c := admin.InProject(project)
		if _, err := c.CreateResource(ctx, api.KindSecret, "hook", api.SecretSpec{Value: "https://hooks.slack.com/services/T/B/x"}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.CreateResource(ctx, api.KindChannel, "ops", api.ChannelSpec{Type: api.ChannelSlack, Secret: "hook"}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := admin.Connections(ctx, "")
	if err != nil || len(all) != 2 || all[0].Provider != "slack" || all[0].CredentialsSecret != "hook" || all[0].Resources[0].Name != "ops" {
		t.Errorf("all: %+v %v", all, err)
	}
	if one, err := admin.Connections(ctx, "shop"); err != nil || len(one) != 1 || one[0].Project != "shop" {
		t.Errorf("one project: %+v %v", one, err)
	}
	if _, err := admin.Connections(ctx, "nope"); apiErr(err).Code != api.CodeNotFound {
		t.Errorf("a project that isn't there: %v", err)
	}
}
