package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func specCodes(t *testing.T, kind Kind, spec string) map[string]FieldCode {
	t.Helper()
	_, errs, err := NormalizeSpec(kind, json.RawMessage(spec))
	if err != nil {
		t.Fatalf("%s: %v", spec, err)
	}
	out := map[string]FieldCode{}
	for _, e := range errs {
		out[e.Field] = e.Code
	}
	return out
}

// Control-plane and encrypted backups, and buckets outside EnclaveStack (L3-002 §19.4, §19.5).
func TestPhaseTwoValidation(t *testing.T) {
	for _, c := range []struct {
		name  string
		kind  Kind
		spec  string
		field string
		code  FieldCode
	}{
		{"control plane", KindBackup, `{"source":{"controlPlane":true},"destination":{"bucket":"vault"},"encryptionSecret":"pass"}`, "", ""},
		{"never in the clear", KindBackup, `{"source":{"controlPlane":true},"destination":{"bucket":"vault"}}`, "spec.encryptionSecret", FieldRequired},
		{"one source", KindBackup, `{"source":{"controlPlane":true,"database":"orders"},"destination":{"bucket":"vault"},"encryptionSecret":"pass"}`, "spec.source", FieldExactlyOne},
		{"no source", KindBackup, `{"source":{},"destination":{"bucket":"vault"}}`, "spec.source", FieldExactlyOne},
		{"encrypted database", KindBackup, `{"source":{"database":"orders"},"destination":{"bucket":"vault"},"encryptionSecret":"pass"}`, "", ""},
		{"a bad name", KindBackup, `{"source":{"database":"orders"},"destination":{"bucket":"vault"},"encryptionSecret":"Not A Name"}`, "spec.encryptionSecret", FieldInvalidFormat},
		{"outside", KindBucket, `{"external":{"endpoint":"https://s3.eu-west-1.amazonaws.com","bucket":"acme-media","credentialsSecret":"aws"}}`, "", ""},
		{"plain http", KindBucket, `{"external":{"endpoint":"http://s3.example.com","bucket":"acme-media","credentialsSecret":"aws"}}`, "spec.external.endpoint", FieldInvalidFormat},
		{"no keys", KindBucket, `{"external":{"endpoint":"https://s3.example.com","bucket":"acme-media"}}`, "spec.external.credentialsSecret", FieldRequired},
		{"versioning is set there", KindBucket, `{"versioning":true,"external":{"endpoint":"https://s3.example.com","bucket":"acme-media","credentialsSecret":"aws"}}`, "spec.versioning", FieldNotAllowed},
	} {
		got := specCodes(t, c.kind, c.spec)
		if c.field == "" && len(got) != 0 || c.field != "" && got[c.field] != c.code {
			t.Errorf("%s: %v, want %s %s", c.name, got, c.field, c.code)
		}
	}
}

func TestWhereABucketLivesIsFixed(t *testing.T) {
	d := S3Destination{Endpoint: "https://s3.example.com", Bucket: "acme", CredentialsSecret: "a"}
	other, moved := d, d
	other.CredentialsSecret, moved.Bucket = "b", "elsewhere"
	for _, c := range []struct {
		name          string
		before, after *S3Destination
		refused       bool
	}{{"same", &d, &d, false}, {"other keys", &d, &other, false}, {"another bucket", &d, &moved, true}, {"moved out", nil, &d, true}, {"moved in", &d, nil, true}} {
		if v := ImmutableViolations(KindBucket, BucketSpec{External: c.before}, BucketSpec{External: c.after}); (len(v) > 0) != c.refused {
			t.Errorf("%s: %v", c.name, v)
		}
	}
	if SameStore(&d, &other) || !SameStore(&d, &moved) || SameStore(nil, &d) || !SameStore(nil, nil) {
		t.Error("SameStore: one endpoint, region and secret, whatever the bucket")
	}
}

func TestEndpointRegion(t *testing.T) {
	for _, c := range []struct {
		endpoint, region, want string
		amazon                 bool
	}{
		{"https://s3.ap-south-1.amazonaws.com", "", "ap-south-1", true},
		{"https://s3.dualstack.eu-west-1.amazonaws.com", "", "eu-west-1", true},
		{"https://s3.cn-north-1.amazonaws.com.cn", "", "cn-north-1", true},
		{"https://s3.amazonaws.com", "", "", true},
		{"https://s3.ap-south-1.amazonaws.com", "us-west-2", "us-west-2", true},
		{"https://s3.eu.backblazeb2.com", "", "", false},
		{"https://amazonaws.com.example.com", "", "", false},
	} {
		d := S3Destination{Endpoint: c.endpoint, Region: c.region}
		if got := d.EndpointRegion(); got != c.want || d.Amazon() != c.amazon {
			t.Errorf("%s: region %q amazon %v", c.endpoint, got, d.Amazon())
		}
	}
}

func TestCopyRulesAndProjectChangesAreChecked(t *testing.T) {
	ok := CopyRules{LeaveOut: []string{"audit", "billing.log"}, Mask: map[string]string{"users.email": "email", "billing.users.name": "text:Someone", "users.phone": "null", "users.ip": "hash"}}
	if errs := ValidateCopyRules(ok, KindDatabase, EnginePostgres); len(errs) != 0 {
		t.Errorf("good rules: %+v", errs)
	}
	if errs := ValidateCopyRules(CopyRules{}, KindCache, ""); len(errs) != 0 {
		t.Errorf("no rules on a cache: %+v", errs)
	}
	for name, c := range map[string]struct {
		rules  CopyRules
		kind   Kind
		engine string
		field  string
	}{
		"another engine": {ok, KindDatabase, "mysql", "leaveOut"},
		"another kind":   {ok, KindVolume, "", "leaveOut"},
		"a bad table":    {CopyRules{LeaveOut: []string{"a.b.c"}}, KindDatabase, EnginePostgres, "leaveOut[0]"},
		"a bad column":   {CopyRules{Mask: map[string]string{"email": "null"}}, KindDatabase, EnginePostgres, "mask.email"},
		"a bad mask":     {CopyRules{Mask: map[string]string{"users.email": "md5"}}, KindDatabase, EnginePostgres, "mask.users.email"},
	} {
		if errs := ValidateCopyRules(c.rules, c.kind, c.engine); len(errs) != 1 || errs[0].Field != c.field {
			t.Errorf("%s: %+v", name, errs)
		}
	}
	bad, blank, long := "off", " ", strings.Repeat("x", CopiedFromMaxLen+1)
	for field, u := range map[string]UpdateProject{"state": {State: &bad}, "copiedFrom": {CopiedFrom: &blank}} {
		if errs := ValidateUpdateProject(u); len(errs) != 1 || errs[0].Field != field {
			t.Errorf("%s: %+v", field, errs)
		}
	}
	if errs := ValidateUpdateProject(UpdateProject{CopiedFrom: &long}); len(errs) != 1 {
		t.Errorf("a long name: %+v", errs)
	}
	if errs := ValidateUpdateProject(UpdateProject{}); len(errs) != 0 {
		t.Errorf("nothing to change: %+v", errs)
	}
}
