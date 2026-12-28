package reconciler

import "testing"

func TestSecretsInsideVariables(t *testing.T) {
	secrets := map[string]string{"PW": "p$(OTHER)$1", "OTHER": "never"}
	for in, want := range map[string]string{
		"postgres://main:$(PW)@db:5432/main": "postgres://main:p$(OTHER)$1@db:5432/main", // filled in once, as it is
		"$(PW)$(PW)":                         "p$(OTHER)$1p$(OTHER)$1",
		"$$(PW)":                             "$(PW)",
		"$(date) $$(date) $(NOT_ONE) $PW":    "$(date) $$(date) $(NOT_ONE) $PW",
		"":                                   "",
	} {
		if got := withSecrets(in, secrets); got != want {
			t.Errorf("%q gives %q, want %q", in, got, want)
		}
	}
}
