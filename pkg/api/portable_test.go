package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// Portable environments (L2-017, L3-002 §19).

func specErrors(t *testing.T, kind Kind, spec string) string {
	t.Helper()
	_, errs, err := NormalizeSpec(kind, json.RawMessage(spec))
	if err != nil {
		t.Fatalf("%s: %v", spec, err)
	}
	fields := make([]string, len(errs))
	for i, e := range errs {
		fields[i] = e.Field + ":" + string(e.Code)
	}
	return strings.Join(fields, ",")
}

func TestCacheMode(t *testing.T) {
	s, _, _ := NormalizeSpec(KindCache, json.RawMessage(`{}`))
	if s.(CacheSpec).Mode != CacheModeCache {
		t.Errorf("a cache without a mode reads as %q", s.(CacheSpec).Mode)
	}
	if got := specErrors(t, KindCache, `{"mode":"durable"}`); got != "" {
		t.Error(got)
	}
	if got := specErrors(t, KindCache, `{"mode":"lasting"}`); got != "spec.mode:"+string(FieldNotAllowed) {
		t.Error(got)
	}
}

func TestImageCredentials(t *testing.T) {
	const git = `"source":{"git":"https://github.com/acme/web.git","ref":"main"}`
	for _, c := range []struct {
		kind       Kind
		spec, want string
	}{
		{KindApp, `{"image":"ghcr.io/acme/api:1","imageCredentialsSecret":"ghcr"}`, ""},
		{KindApp, `{"image":"ghcr.io/acme/api:1","imageCredentialsSecret":"Bad Name"}`, "spec.imageCredentialsSecret:" + string(FieldInvalidFormat)},
		{KindApp, `{` + git + `,"imageCredentialsSecret":"ghcr"}`, "spec.imageCredentialsSecret:" + string(FieldNotAllowed)},
		{KindApp, `{` + git + `,"imageCredentialsSecret":"ghcr","beforeDeploy":{"command":["migrate"],"image":"ghcr.io/acme/migrate:1"}}`, ""},
		{KindJob, `{"schedule":"@daily","image":"ghcr.io/acme/api:1","imageCredentialsSecret":"ghcr"}`, ""},
		{KindJob, `{"schedule":"@daily","app":"api","imageCredentialsSecret":"ghcr"}`, "spec.imageCredentialsSecret:" + string(FieldNotAllowed)},
		{KindFunction, `{"image":"ghcr.io/acme/fn:1","imageCredentialsSecret":"ghcr"}`, ""},
		{KindFunction, `{"image":"ghcr.io/acme/fn:1","imageCredentialsSecret":"-"}`, "spec.imageCredentialsSecret:" + string(FieldInvalidFormat)},
	} {
		if got := specErrors(t, c.kind, c.spec); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.kind, c.spec, got, c.want)
		}
	}
}

func TestBeforeDeploy(t *testing.T) {
	s, errs, err := NormalizeSpec(KindApp, json.RawMessage(`{"image":"a","beforeDeploy":{"command":["migrate"]}}`))
	if err != nil || len(errs) != 0 || s.(AppSpec).BeforeDeploy.TimeoutSeconds != BeforeDeployTimeoutDefault {
		t.Fatalf("%+v %v %v", s, errs, err)
	}
	for spec, want := range map[string]string{
		`{"command":[]}`: "spec.beforeDeploy.command:" + string(FieldRequired),
		`{"command":["m"],"timeoutSeconds":1801}`:           "spec.beforeDeploy.timeoutSeconds:" + string(FieldOutOfRange),
		`{"command":["m"],"timeoutSeconds":-1}`:             "spec.beforeDeploy.timeoutSeconds:" + string(FieldOutOfRange),
		`{"command":["m"],"image":"not an image"}`:          "spec.beforeDeploy.image:" + string(FieldInvalidFormat),
		`{"command":["` + strings.Repeat("x", 1025) + `"]}`: "spec.beforeDeploy.command[0]:" + string(FieldTooLong),
	} {
		if got := specErrors(t, KindApp, `{"image":"a","beforeDeploy":`+spec+`}`); got != want {
			t.Errorf("%.60s: %q, want %q", spec, got, want)
		}
	}
}
