package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/pkg/api"
)

// The app file (L3-002 §19.8, L2-017 ENV-01, ENV-02): one description of an app, and what is different in each
// of its environments.

// AppFileName is looked for in the current folder.
const AppFileName = "enclave.yaml"

type appFile struct {
	Name         string                    `yaml:"name"`
	Vars         map[string]any            `yaml:"vars"`
	Secrets      []string                  `yaml:"secrets"`
	Resources    map[string]map[string]any `yaml:"resources"`
	First        []string                  `yaml:"first"` // ready before the others of their kind
	Environments map[string]envDef         `yaml:"environments"`
	Copy         map[string]copyRules      `yaml:"copy"`
}

type envDef struct {
	Server    string                    `yaml:"server"`
	Project   string                    `yaml:"project"`
	Secrets   []string                  `yaml:"secrets"` // needed here besides the common ones
	Vars      map[string]any            `yaml:"vars"`
	Resources map[string]map[string]any `yaml:"resources"`
}

type copyRules struct {
	Skip     bool              `yaml:"skip"` // copy leaves it alone; a switch still copies it
	LeaveOut []string          `yaml:"leaveOut"`
	Mask     map[string]string `yaml:"mask"`
}

func (r copyRules) api() api.CopyRules { return api.CopyRules{LeaveOut: r.LeaveOut, Mask: r.Mask} }

// ref names a resource as the file does: kind/name.
type ref struct {
	Kind api.Kind
	Name string
}

func (r ref) String() string { return string(r.Kind) + "/" + r.Name }

func parseRef(s string) (ref, error) {
	kind, name, ok := strings.Cut(s, "/")
	r := ref{Kind: api.Kind(kind), Name: name}
	switch {
	case !ok:
		return r, fmt.Errorf("%s: name a resource as kind/name, like database/main", s)
	case !r.Kind.Valid():
		return r, fmt.Errorf("%s: there's no kind %s", s, kind)
	case api.ValidateName(name) != nil:
		return r, fmt.Errorf("%s: %s isn't a resource name: use lowercase letters, digits and hyphens", s, name)
	}
	return r, nil
}

// environment is the file resolved for one environment.
type environment struct {
	Name, Server, Project string
	Secrets               []string
	Resources             map[ref]json.RawMessage
	First                 map[ref]bool
}

// loadAppFile reads and checks the file, for every environment: a mistake in one that isn't used now shows now.
func loadAppFile(path string) (*appFile, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, usagef("there's no %s here. Write one, or name it with --file", path)
	}
	if err != nil {
		return nil, err
	}
	var f appFile
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return nil, usagef("%s: %s", path, strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	if api.ValidateName(f.Name) != nil {
		add("name: give the app a name of lowercase letters, digits and hyphens")
	}
	if len(f.Environments) == 0 {
		add("environments: name at least one, like: stage: { server: home }")
	}
	secrets := slices.Clone(f.Secrets)
	for _, env := range slices.Sorted(maps.Keys(f.Environments)) {
		secrets = append(secrets, f.Environments[env].Secrets...)
	}
	for _, s := range secrets {
		if api.ValidateName(s) != nil {
			add("secrets: %q isn't a secret's name. The file names secrets and never holds a value", s)
		}
	}
	for _, name := range f.First {
		if _, err := parseRef(name); err != nil {
			add("first: %s", err)
		} else if !f.has(name) {
			add("first: %s isn't in resources", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.Copy)) {
		r, err := parseRef(name)
		if err != nil {
			add("copy: %s", err)
			continue
		}
		engine := ""
		if spec, ok := f.Resources[name]; ok {
			engine, _ = spec["engine"].(string)
			if engine == "" {
				engine = api.EnginePostgres
			}
		} else {
			add("copy: %s isn't in resources", name)
		}
		if f.Copy[name].Skip && !slices.Contains(copyOrder, r.Kind) {
			add("copy: %s: %s %s holds no data to copy", name, article(string(r.Kind)), r.Kind)
		}
		for _, e := range api.ValidateCopyRules(f.Copy[name].api(), r.Kind, engine) {
			add("copy: %s: %s: %s", name, e.Field, e.Message)
		}
	}
	if len(problems) == 0 {
		for _, env := range slices.Sorted(maps.Keys(f.Environments)) {
			if api.ValidateName(env) != nil {
				add("environments: %q isn't a name of lowercase letters, digits and hyphens", env)
			} else if _, err := f.resolve(env, nil); err != nil {
				problems = append(problems, strings.Split(err.Error(), "\n")...)
			}
		}
	}
	if len(problems) > 0 {
		slices.Sort(problems)
		return nil, usagef("%s has mistakes:\n  %s", path, strings.Join(slices.Compact(problems), "\n  "))
	}
	return &f, nil
}

// resolve gives an environment's resources: its own fields over the common ones, with variables filled in. set
// are values from the command line.
func (f *appFile) resolve(name string, set map[string]string) (*environment, error) {
	def, ok := f.Environments[name]
	if !ok {
		return nil, fmt.Errorf("there's no environment %s; the file has %s", name, strings.Join(slices.Sorted(maps.Keys(f.Environments)), ", "))
	}
	out := &environment{Name: name, Server: def.Server, Project: def.Project, Secrets: ownSecrets(f.Secrets, def.Secrets), Resources: map[ref]json.RawMessage{}, First: map[ref]bool{}}
	for _, k := range f.First {
		if r, err := parseRef(k); err == nil {
			out.First[r] = true
		}
	}
	if out.Project == "" {
		out.Project = f.Name
	}
	vars := maps.Clone(f.Vars)
	if vars == nil {
		vars = map[string]any{}
	}
	maps.Copy(vars, def.Vars)
	for k, v := range set {
		old, ok := vars[k]
		if !ok {
			return nil, fmt.Errorf("--set %s: the file has no variable %s", k, k)
		}
		vars[k] = v
		if _, text := old.(string); !text { // keep a number a number
			var typed any
			if yaml.Unmarshal([]byte(v), &typed) == nil {
				vars[k] = typed
			}
		}
	}
	var problems []string
	names := map[string]bool{}
	for k := range f.Resources {
		names[k] = true
	}
	for k := range def.Resources {
		names[k] = true
	}
	for _, k := range slices.Sorted(maps.Keys(names)) {
		fail := func(format string, args ...any) {
			problems = append(problems, fmt.Sprintf("%s in %s: %s", k, name, fmt.Sprintf(format, args...)))
		}
		r, err := parseRef(k)
		if err != nil {
			problems = append(problems, "resources: "+err.Error())
			continue
		}
		over, has := def.Resources[k]
		if has && over == nil { // null: not in this environment
			continue
		}
		spec := maps.Clone(f.Resources[k])
		if spec == nil {
			spec = map[string]any{}
		}
		for field, v := range over {
			if v == nil {
				delete(spec, field)
			} else {
				spec[field] = overlay(field, spec[field], v)
			}
		}
		if r.Kind == api.KindSecret && spec["source"] == nil {
			fail("the file never holds a secret's value. List %s under secrets", r.Name)
			continue
		}
		if r.Kind == api.KindSecret && spec["value"] != nil {
			fail("the file never holds a secret's value")
			continue
		}
		filled, err := fill(spec, vars, func(target string) (string, error) { return hostOf(target, out.Project, names, def.Resources) })
		if err != nil {
			fail("%s", err)
			continue
		}
		raw, err := json.Marshal(filled)
		if err != nil {
			fail("%s", err)
			continue
		}
		norm, errs, err := api.NormalizeSpec(r.Kind, raw)
		if err != nil {
			fail("%s", strings.TrimPrefix(err.Error(), "json: "))
			continue
		}
		for _, e := range errs {
			fail("%s: %s", strings.TrimPrefix(e.Field, "spec."), e.Message)
		}
		if out.Resources[r], err = json.Marshal(norm); err != nil {
			fail("%s", err)
		}
	}
	if len(problems) > 0 {
		return nil, errors.New(strings.Join(problems, "\n"))
	}
	return out, nil
}

// overlay puts an environment's value of a field over the common one. Variables go one by one (ENV-15), so an
// environment names only those that differ, and null leaves one out; any other field is replaced whole.
func overlay(field string, common, own any) any {
	base, ok := common.(map[string]any)
	add, ok2 := own.(map[string]any)
	if !ok || !ok2 || field != "env" && field != "secretEnv" {
		return own
	}
	out := maps.Clone(base)
	for k, v := range add {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

// has reports whether a resource is in the file, for every environment or for one.
func (f *appFile) has(name string) bool {
	if _, ok := f.Resources[name]; ok {
		return true
	}
	for _, e := range f.Environments {
		if e.Resources[name] != nil {
			return true
		}
	}
	return false
}

// before orders a rollout: by what others need, and within a kind the ones the file puts first.
func (e *environment) before(a, b ref) int {
	return cmp.Or(cmp.Compare(rankOf(a.Kind), rankOf(b.Kind)), cmp.Compare(e.turn(a), e.turn(b)), cmp.Compare(a.String(), b.String()))
}

func (e *environment) turn(r ref) int {
	if e.First[r] {
		return 0
	}
	return 1
}

// ownSecrets joins the common secrets and an environment's own, each once.
func ownSecrets(common, own []string) []string {
	out := slices.Clone(common)
	for _, s := range own {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// hostKinds answer at their internal host, which has the project's name in it.
var hostKinds = []api.Kind{api.KindApp, api.KindDatabase, api.KindCache, api.KindSearch, api.KindEmail, api.KindLoadBalancer, api.KindCDN}

// hostOf gives ${host:kind/name}: the name other resources of the environment reach it by (ENV-09).
func hostOf(target, project string, names map[string]bool, own map[string]map[string]any) (string, error) {
	r, err := parseRef(target)
	if err != nil {
		return "", err
	}
	if over, has := own[target]; !names[target] || has && over == nil {
		return "", fmt.Errorf("${host:%s}: it isn't in this environment's resources", target)
	}
	if !slices.Contains(hostKinds, r.Kind) {
		return "", fmt.Errorf("${host:%s}: a %s has no host", target, r.Kind)
	}
	return domain.InternalHost(r.Kind, project, r.Name), nil
}

var variable = regexp.MustCompile(`\$?\$\{[^}]*\}`)

// fill replaces ${name} in every text of a value. A text that is one variable and nothing else takes its type,
// so replicas: ${n} is a number. $${name} is written as ${name}.
func fill(v any, vars map[string]any, host func(string) (string, error)) (any, error) {
	switch v := v.(type) {
	case string:
		if variable.FindString(v) == v && strings.HasPrefix(v, "${") {
			return lookup(v, vars, host)
		}
		var failed error
		out := variable.ReplaceAllStringFunc(v, func(m string) string {
			if strings.HasPrefix(m, "$$") {
				return m[1:]
			}
			got, err := lookup(m, vars, host)
			if err != nil && failed == nil {
				failed = err
			}
			return fmt.Sprint(got)
		})
		return out, failed
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, e := range v {
			got, err := fill(e, vars, host)
			if err != nil {
				return nil, err
			}
			out[k] = got
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			got, err := fill(e, vars, host)
			if err != nil {
				return nil, err
			}
			out[i] = got
		}
		return out, nil
	}
	return v, nil
}

func lookup(m string, vars map[string]any, host func(string) (string, error)) (any, error) {
	name := m[2 : len(m)-1]
	if target, ok := strings.CutPrefix(name, "host:"); ok {
		return host(target)
	}
	v, ok := vars[name]
	if !ok {
		return "", fmt.Errorf("there's no variable %s. Add it to vars, or write $%s for the text itself", name, m)
	}
	return v, nil
}
