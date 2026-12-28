package api

import (
	"slices"
	"strings"
	"testing"
)

func TestSecretColumn(t *testing.T) {
	for _, n := range []string{"password", "password_hash", "PasswordHash", "passwordHash", "PASSWORD", "api_key", "apiKey", "APIKEY", "refresh_token", "fcmToken", "client_secret", "otp", "otp_code", "totpSeed", "salt", "private key", "cvv", "recovery_codes", "user_pwd"} {
		if !SecretColumn(n) {
			t.Errorf("%q isn't seen as a secret", n)
		}
	}
	for _, n := range []string{"id", "email", "result", "saltwater", "keyboard", "primary_key", "option", "passenger", "key", "asphalt", "", "नाम"} {
		if SecretColumn(n) {
			t.Errorf("%q is seen as a secret", n)
		}
	}
}

func TestNormalizeRowQuery(t *testing.T) {
	q, errs := NormalizeRowQuery(RowQuery{Table: "users"})
	if len(errs) != 0 || q.Schema != "public" || q.Limit != RowsDefault {
		t.Errorf("defaults: %+v %v", q, errs)
	}
	for field, q := range map[string]RowQuery{
		"table":         {},
		"limit":         {Table: "t", Limit: RowsMax + 1},
		"offset":        {Table: "t", Offset: -1},
		"schema":        {Table: "t", Schema: strings.Repeat("s", 300)},
		"sort":          {Table: "t", Sort: "a\x00b"},
		"show[1]":       {Table: "t", Show: []string{"a", "\xff"}},
		"show":          {Table: "t", Show: make([]string, 101)},
		"filter.column": {Table: "t", Filter: &RowFilter{Op: FilterEmpty}},
		"filter.op":     {Table: "t", Filter: &RowFilter{Column: "a", Op: "like"}},
		"filter.value":  {Table: "t", Filter: &RowFilter{Column: "a", Op: FilterContains}},
	} {
		if _, errs := NormalizeRowQuery(q); !slices.ContainsFunc(errs, func(e FieldError) bool { return e.Field == field }) {
			t.Errorf("%s: %v", field, errs)
		}
	}
	if _, errs := NormalizeRowQuery(RowQuery{Table: "t", Filter: &RowFilter{Column: "a", Op: FilterEquals}}); len(errs) != 0 {
		t.Errorf("equal to an empty text is a fair question: %v", errs)
	}
}

func TestServiceState(t *testing.T) {
	r := func(k Kind, p Phase, power string) Resource {
		out := Resource{Kind: k, Outputs: map[string]any{}}
		out.Status.Phase = p
		if power != "" {
			out.Outputs["power"] = power
		}
		return out
	}
	for _, c := range []struct {
		r    Resource
		want string
	}{
		{r(KindApp, PhaseReady, ""), ServiceRunning}, {r(KindApp, PhaseStopped, ""), ServiceStopped}, {r(KindApp, PhaseFailed, ""), ServiceFailed},
		{r(KindApp, PhasePending, ""), ServiceChanging}, {r(KindVM, PhaseReady, "running"), ServiceRunning}, {r(KindVM, PhaseReady, "stopped"), ServiceStopped},
	} {
		if got := ServiceState(c.r); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.r.Kind, c.r.Status.Phase, got, c.want)
		}
	}
	// What a stop leaves ready must not be counted, or a stopped project looks as if it runs.
	for _, k := range ServiceKinds {
		if !k.OffIn(ProjectStopped) {
			t.Errorf("%s stays on in a stopped project", k)
		}
	}
	for _, k := range []Kind{KindSecret, KindBucket, KindNetwork, KindTunnel, KindJob} {
		if k.IsService() {
			t.Errorf("%s counts as a service", k)
		}
	}
}
