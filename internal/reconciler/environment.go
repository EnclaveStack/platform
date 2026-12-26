package reconciler

import (
	"context"
	"regexp"
	"strings"
)

// environment is a container's variables: env and the values of secretEnv. A value in env can hold a secret:
// $(NAME) stands for the variable NAME of secretEnv, so an address with a password in it needs no secret of its
// own (ADR-067). Only the container gets the result; the spec keeps the text.
func (r *Reconciler) environment(ctx context.Context, project string, env, secretEnv map[string]string) (map[string]string, error) {
	secrets := make(map[string]string, len(secretEnv))
	for k, name := range secretEnv {
		v, err := r.secretValue(ctx, project, name)
		if err != nil {
			return nil, err
		}
		secrets[k] = v
	}
	out := make(map[string]string, len(env)+len(secrets))
	for k, v := range env {
		out[k] = withSecrets(v, secrets)
	}
	for k, v := range secrets {
		out[k] = v
	}
	return out, nil
}

var secretInText = regexp.MustCompile(`\$?\$\([A-Za-z_][A-Za-z0-9_]*\)`)

// withSecrets fills $(NAME) in once: what a secret itself holds is never read as a variable. Names that aren't
// in secretEnv stay as they are, since a shell may mean them, and $$(NAME) is written as $(NAME).
func withSecrets(text string, secrets map[string]string) string {
	return secretInText.ReplaceAllStringFunc(text, func(m string) string {
		v, ok := secrets[m[strings.Index(m, "(")+1:len(m)-1]]
		switch {
		case !ok:
			return m
		case strings.HasPrefix(m, "$$"):
			return m[1:]
		}
		return v
	})
}
