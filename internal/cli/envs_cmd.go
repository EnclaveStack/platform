package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/enclavestack/platform/pkg/api"
	"github.com/enclavestack/platform/pkg/client"
)

// Environments (L2-017 CLI-70 – CLI-74): the app file applied to servers.

// envs holds what the environment commands share.
type envs struct {
	*app
	path string
	file *appFile
}

func (a *app) environmentCmds() []*cobra.Command {
	e := &envs{app: a}
	cmds := []*cobra.Command{e.upCmd(), e.stateCmd("stop", api.ProjectStopped, "Stop an environment: everything is off, and its data is kept"),
		e.stateCmd("start", api.ProjectRunning, "Start an environment"), e.copyCmd(), e.switchCmd(), e.envsCmd()}
	for _, c := range cmds {
		c.Flags().StringVarP(&e.path, "file", "f", AppFileName, "the app file")
	}
	return cmds
}

func (e *envs) load() error {
	var err error
	e.file, err = loadAppFile(e.path)
	return err
}

// site is an environment and the server it is on.
type site struct {
	*environment
	c *client.Client
}

func (e *envs) open(name string, set map[string]string) (*site, error) {
	env, err := e.file.resolve(name, set)
	if err != nil {
		return nil, usagef("%s", err)
	}
	c, err := e.serverClient(env.Server)
	if err != nil {
		return nil, err
	}
	c.Project = env.Project
	return &site{environment: env, c: c}, nil
}

// serverClient signs in to a saved server; "" is the one that enclave login without a name saved.
func (a *app) serverClient(name string) (*client.Client, error) {
	if name == "" {
		return a.client()
	}
	s, ok := a.loadConfig().Servers[name]
	if !ok {
		return nil, &api.Error{Code: api.CodeUnauthenticated, Message: fmt.Sprintf("You're not signed in to a server named %s. Run enclave login --name %s --server URL.", name, name)}
	}
	c := a.newClient(s.Server, s.Token)
	c.UserAgent = "enclave-cli"
	return c, nil
}

// kindRank orders a rollout: what others name comes first. What the order can't know is tried again later.
var kindRank = map[api.Kind]int{
	api.KindSecret: 0, api.KindSecretStore: 1, api.KindNetwork: 1, api.KindZone: 1, api.KindChannel: 1,
	api.KindVolume: 2, api.KindBucket: 2, api.KindTunnel: 2, api.KindQueue: 2,
	api.KindDatabase: 3, api.KindCache: 3, api.KindSearch: 3, api.KindEmail: 3,
	api.KindApp: 4, api.KindFunction: 4, api.KindVM: 4,
	api.KindJob: 5, api.KindTopic: 5, api.KindTranscoder: 5,
	api.KindFirewall: 6, api.KindLoadBalancer: 6, api.KindCDN: 6, api.KindBackup: 6,
	api.KindRecord: 7, api.KindDomain: 7,
}

func rankOf(k api.Kind) int {
	if n, ok := kindRank[k]; ok {
		return n
	}
	return 8
}

func byRank(a, b ref) int {
	return cmp.Or(cmp.Compare(rankOf(a.Kind), rankOf(b.Kind)), cmp.Compare(a.String(), b.String()))
}

// step is one difference between the file and an environment.
type step struct {
	ref    ref
	have   *api.Resource // nil: it is made
	spec   json.RawMessage
	patch  map[string]json.RawMessage
	fields []string
}

type plan struct {
	newProject bool
	steps      []step
	secrets    []string // named in the file and not there yet
	extra      []api.Resource
}

func (p plan) empty() bool { return !p.newProject && len(p.steps) == 0 && len(p.secrets) == 0 }

// actual lists what a project has of its own: not what a stack or another resource made.
func (s *site) actual(ctx context.Context) (map[ref]api.Resource, error) {
	all, err := s.c.ListAll(ctx, client.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := map[ref]api.Resource{}
	for _, r := range all {
		if r.OwnerID == nil && r.Stack == nil && r.Status.Phase != api.PhaseDeleting {
			out[ref{r.Kind, r.Name}] = r
		}
	}
	return out, nil
}

// project returns the environment's project, or nil when it isn't made yet.
func (s *site) project(ctx context.Context) (*api.Project, error) {
	p, err := s.c.GetProject(ctx, s.Project)
	if client.Code(err) == api.CodeNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *site) plan(ctx context.Context) (plan, error) {
	var out plan
	p, err := s.project(ctx)
	if err != nil {
		return out, err
	}
	have := map[ref]api.Resource{}
	if p == nil {
		out.newProject = true
	} else if have, err = s.actual(ctx); err != nil {
		return out, err
	}
	for _, name := range s.Secrets {
		r := ref{api.KindSecret, name}
		if _, ok := have[r]; !ok {
			out.secrets = append(out.secrets, name)
		}
		delete(have, r)
	}
	for _, r := range slices.SortedFunc(maps.Keys(s.Resources), s.before) {
		want := s.Resources[r]
		cur, ok := have[r]
		delete(have, r)
		if !ok {
			out.steps = append(out.steps, step{ref: r, spec: want})
			continue
		}
		patch, fields, err := difference(r.Kind, cur.Spec, want)
		if err != nil {
			return out, fmt.Errorf("%s: %w", r, err)
		}
		if len(fields) > 0 {
			out.steps = append(out.steps, step{ref: r, have: &cur, patch: patch, fields: fields})
		}
	}
	for _, r := range slices.SortedFunc(maps.Keys(have), byRank) {
		out.extra = append(out.extra, have[r])
	}
	return out, nil
}

// difference gives the fields to send so that a stored spec becomes want; null takes one away.
func difference(kind api.Kind, stored, want json.RawMessage) (map[string]json.RawMessage, []string, error) {
	norm, _, err := api.NormalizeSpec(kind, stored)
	if err != nil {
		return nil, nil, err
	}
	b, err := json.Marshal(norm)
	if err != nil {
		return nil, nil, err
	}
	var is, should map[string]json.RawMessage
	if err := json.Unmarshal(b, &is); err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(want, &should); err != nil {
		return nil, nil, err
	}
	patch := map[string]json.RawMessage{}
	for k, v := range should {
		if !bytes.Equal(is[k], v) {
			patch[k] = v
		}
	}
	for k := range is {
		if _, ok := should[k]; !ok {
			patch[k] = json.RawMessage("null")
		}
	}
	return patch, slices.Sorted(maps.Keys(patch)), nil
}

func (e *envs) printPlan(s *site, p plan, prune bool) {
	w := e.io.Err
	if p.newProject {
		fmt.Fprintf(w, "  + project %s\n", s.Project)
	}
	for _, n := range p.secrets {
		fmt.Fprintf(w, "  + secret/%s\n", n)
	}
	for _, st := range p.steps {
		if st.have == nil {
			fmt.Fprintf(w, "  + %s\n", st.ref)
		} else {
			fmt.Fprintf(w, "  ~ %s: %s\n", st.ref, strings.Join(st.fields, ", "))
		}
	}
	for _, r := range p.extra {
		if prune {
			fmt.Fprintf(w, "  - %s/%s\n", r.Kind, r.Name)
		} else {
			fmt.Fprintf(w, "    %s/%s isn't in the file; kept\n", r.Kind, r.Name)
		}
	}
}

func (e *envs) upCmd() *cobra.Command {
	var set []string
	var yes, dryRun, prune, notLive bool
	var secretsFile, secretsFrom string
	cmd := &cobra.Command{
		Use: "up ENV", Short: "Make an environment what the app file says", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := e.load(); err != nil {
				return err
			}
			vars, err := keyValues(set, "--set")
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			s, err := e.open(args[0], vars)
			if err != nil {
				return err
			}
			p, err := s.plan(ctx)
			if err != nil {
				return err
			}
			work := !p.empty() || prune && len(p.extra) > 0
			if work {
				fmt.Fprintf(e.io.Err, "%s (project %s on %s):\n", s.Name, s.Project, s.c.BaseURL)
			}
			e.printPlan(s, p, prune)
			if dryRun {
				if !work {
					fmt.Fprintf(e.io.Out, "%s is what the file says.\n", s.Name)
				}
				return nil
			}
			if work {
				if prune && len(p.extra) > 0 {
					err = e.confirm(fmt.Sprintf("Change %s, and delete %d resources with their data?", s.Name, len(p.extra)), yes)
				} else {
					err = e.ask("Change "+s.Name+"?", yes)
				}
				if err != nil {
					return err
				}
				values, err := e.secretValues(ctx, p.secrets, secretsFile, secretsFrom)
				if err != nil {
					return err
				}
				if err := e.apply(ctx, s, p, values, prune); err != nil {
					return err
				}
			}
			if err := e.finished(ctx, s); err != nil {
				return err
			}
			if !notLive {
				if err := e.firstLive(ctx, s); err != nil {
					return err
				}
			}
			if pr, err := s.project(ctx); err == nil && pr != nil && pr.State != api.ProjectRunning {
				fmt.Fprintf(e.io.Out, "%s is what the file says, and %s. Turn it on with: enclave start %s\n", s.Name, pr.State, s.Name)
				return nil
			}
			fmt.Fprintf(e.io.Out, "%s is what the file says.\n", s.Name)
			e.warnMemory(cmd.Context(), s.c)
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&set, "set", nil, "a variable for this run, like tag=1.4 (repeatable)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "don't ask")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "only show what would change")
	cmd.Flags().BoolVar(&prune, "prune", false, "delete resources that aren't in the file")
	cmd.Flags().BoolVar(&notLive, "not-live", false, "don't make the first environment the live one yet, so data can be loaded into it; a later up does")
	cmd.Flags().StringVar(&secretsFile, "secrets", "", "a file with missing secrets, one name=value in each line")
	cmd.Flags().StringVar(&secretsFrom, "secrets-from", "", "copy missing secrets from another environment")
	return cmd
}

// ask confirms a change that deletes nothing.
func (a *app) ask(question string, yes bool) error {
	if !yes && !a.io.Interactive {
		return usagef("re-run with --yes to confirm when not on a terminal")
	}
	return a.confirm(question, yes)
}

func keyValues(list []string, flag string) (map[string]string, error) {
	out := map[string]string{}
	for _, kv := range list {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return nil, usagef("%s takes name=value, not %q", flag, kv)
		}
		out[k] = v
	}
	return out, nil
}

// secretValues finds the value of every missing secret before anything changes.
func (e *envs) secretValues(ctx context.Context, missing []string, file, from string) (map[string]string, error) {
	out := map[string]string{}
	if len(missing) == 0 {
		return out, nil
	}
	if file != "" {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		for i, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSuffix(line, "\r")
			if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				return nil, usagef("%s, line %d: write name=value", file, i+1) // never the line: it may be a secret
			}
			out[strings.TrimSpace(k)] = v
		}
	}
	if from != "" {
		src, err := e.open(from, nil)
		if err != nil {
			return nil, err
		}
		for _, name := range missing {
			if out[name] != "" {
				continue
			}
			r, err := src.c.FindResource(ctx, api.KindSecret, name)
			if client.Code(err) == api.CodeNotFound {
				continue
			}
			if err != nil {
				return nil, err
			}
			if out[name], err = src.c.RevealSecret(ctx, r.ID); err != nil {
				return nil, err
			}
		}
	}
	var none []string
	for _, name := range missing {
		if out[name] != "" {
			continue
		}
		if !e.io.Interactive {
			none = append(none, name)
			continue
		}
		v, err := e.promptSecret("Value of the secret " + name + ": ")
		if err != nil {
			return nil, err
		}
		if v == "" {
			none = append(none, name)
		}
		out[name] = v
	}
	if len(none) > 0 {
		return nil, usagef("these secrets have no value yet: %s. Nothing was changed. Use --secrets FILE or --secrets-from ENV", strings.Join(none, ", "))
	}
	return out, nil
}

// apply carries a plan out: one kind after the other, and each group ready before the next.
func (e *envs) apply(ctx context.Context, s *site, p plan, values map[string]string, prune bool) error {
	if p.newProject {
		if _, err := s.c.CreateProject(ctx, api.CreateProject{Name: s.Project, Description: "The " + s.Name + " environment of " + e.file.Name}); err != nil {
			return err
		}
	}
	var wait []api.Resource
	for _, name := range p.secrets {
		r, err := s.c.CreateResource(ctx, api.KindSecret, name, api.SecretSpec{Value: values[name]})
		if err != nil {
			return fmt.Errorf("secret/%s: %w", name, err)
		}
		wait = append(wait, r)
	}
	ready := func() error {
		for _, r := range wait {
			if _, err := e.wait(ctx, s.c, r); err != nil {
				return err
			}
		}
		wait = nil
		return nil
	}
	todo := p.steps
	for len(todo) > 0 {
		var later []step
		var why error
		for i, st := range todo {
			if i == 0 || rankOf(todo[i-1].ref.Kind) != rankOf(st.ref.Kind) || s.turn(todo[i-1].ref) != s.turn(st.ref) {
				if err := ready(); err != nil {
					return err
				}
			}
			var r api.Resource
			var err error
			if st.have == nil {
				r, err = s.c.CreateResource(ctx, st.ref.Kind, st.ref.Name, st.spec)
			} else {
				r, err = s.c.UpdateResource(ctx, st.have.ID, st.patch, nil)
			}
			if namesMissing(err) { // something the order couldn't know: after the rest
				later, why = append(later, st), fmt.Errorf("%s: %w", st.ref, err)
				continue
			}
			if err != nil {
				return fmt.Errorf("%s: %w", st.ref, err)
			}
			wait = append(wait, r)
		}
		if err := ready(); err != nil {
			return err
		}
		if len(later) == len(todo) {
			return why
		}
		todo = later
	}
	if err := ready(); err != nil {
		return err
	}
	if !prune {
		return nil
	}
	for _, r := range slices.Backward(p.extra) {
		if _, err := s.c.DeleteResource(ctx, r.ID, nil); err != nil {
			return fmt.Errorf("%s/%s: %w", r.Kind, r.Name, err)
		}
		if err := e.waitGone(ctx, s.c, r); err != nil {
			return err
		}
	}
	return nil
}

// finished waits for what an earlier run left in progress, such as one that was interrupted: nothing is left to
// change then, and it still isn't what the file says until everything in it is ready.
func (e *envs) finished(ctx context.Context, s *site) error {
	p, err := s.project(ctx)
	if err != nil || p == nil || p.State != api.ProjectRunning {
		return err
	}
	all, err := s.actual(ctx)
	if err != nil {
		return err
	}
	for _, r := range slices.SortedFunc(maps.Keys(s.Resources), s.before) {
		if got, ok := all[r]; ok && got.Status.Phase != api.PhaseReady {
			if _, err := e.wait(ctx, s.c, got); err != nil {
				return err
			}
		}
	}
	return nil
}

// namesMissing reports whether a change was refused only because of a resource that isn't there yet.
func namesMissing(err error) bool {
	var ae *api.Error
	if !errors.As(err, &ae) || ae.Code != api.CodeValidationFailed || len(ae.Details) == 0 {
		return false
	}
	return !slices.ContainsFunc(ae.Details, func(d api.FieldError) bool { return d.Code != api.FieldNotFound })
}

// firstLive marks an environment live when the file has no live one. If one can't be asked, nothing is marked.
func (e *envs) firstLive(ctx context.Context, s *site) error {
	for name := range e.file.Environments {
		o, err := e.open(name, nil)
		if err != nil {
			return nil
		}
		p, err := o.project(ctx)
		if err != nil || p != nil && p.Live {
			return nil //nolint:nilerr // it may be the live one
		}
	}
	yes := true
	if _, err := s.c.UpdateProject(ctx, s.Project, api.UpdateProject{Live: &yes}); err != nil {
		return err
	}
	fmt.Fprintf(e.io.Out, "%s is the live environment now. enclave switch moves that.\n", s.Name)
	return nil
}

// setState changes the project's state and waits until everything in it has followed.
func (e *envs) setState(ctx context.Context, s *site, state string) error {
	return e.settle(ctx, s, state, nil)
}

// startGivingUp starts an environment, and stops waiting when all that is left has failed switchAttempts times.
// The server tries on for minutes, which is right for an app that runs, and too long while nobody is served.
// A database that is only slow to start hasn't failed, so what needs it is still waited for.
func (e *envs) startGivingUp(ctx context.Context, s *site) error {
	return e.settle(ctx, s, api.ProjectRunning, func(waiting []string) error {
		all, err := s.actual(ctx)
		if err != nil {
			return err
		}
		var bad []string
		for r, res := range all {
			name := string(r.Kind) + "/" + r.Name
			if !slices.Contains(waiting, name) {
				continue
			}
			if res.Status.Attempts < switchAttempts {
				return nil
			}
			bad = append(bad, name+" doesn't start: "+res.Status.Message)
		}
		if len(bad) == 0 {
			return nil
		}
		slices.Sort(bad)
		return errors.New(strings.Join(bad, "\n  "))
	})
}

// switchAttempts take about 15 seconds together, besides the time each one runs.
const switchAttempts = 4

func (e *envs) settle(ctx context.Context, s *site, state string, stuck func(waiting []string) error) error {
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()
	p, err := s.c.UpdateProject(ctx, s.Project, api.UpdateProject{State: &state})
	last := ""
	for err == nil && !p.Settled {
		if line := strings.Join(p.Waiting, ", "); line != last {
			fmt.Fprintf(e.io.Err, "%s: waiting for %s\n", s.Name, line)
			last = line
		}
		if stuck != nil {
			if err = stuck(p.Waiting); err != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-time.After(pollEvery):
			p, err = s.c.GetProject(ctx, s.Project)
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &waitTimeout{what: s.Name + " to be " + state}
	}
	return err
}

// failures names what isn't working in an environment.
func (s *site) failures(ctx context.Context) error {
	all, err := s.c.ListAll(ctx, client.ListOptions{})
	if err != nil {
		return err
	}
	var bad []string
	for _, r := range all {
		if r.Status.Phase == api.PhaseFailed {
			bad = append(bad, fmt.Sprintf("%s/%s failed: %s", r.Kind, r.Name, r.Status.Message))
		}
	}
	if len(bad) > 0 {
		return errors.New(strings.Join(bad, "\n  "))
	}
	return nil
}

func (e *envs) stateCmd(verb, state, short string) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use: verb + " ENV", Short: short, Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := e.load(); err != nil {
				return err
			}
			s, err := e.open(args[0], nil)
			if err != nil {
				return err
			}
			p, err := s.made(cmd.Context())
			if err != nil {
				return err
			}
			if state == api.ProjectStopped && p.Live {
				if err := e.ask(s.Name+" is the live environment. Stop it?", yes); err != nil {
					return err
				}
			}
			if err := e.setState(cmd.Context(), s, state); err != nil {
				return err
			}
			if err := s.failures(cmd.Context()); err != nil {
				return err
			}
			fmt.Fprintf(e.io.Out, "%s is %s.\n", s.Name, state)
			if state == api.ProjectRunning {
				e.warnMemory(cmd.Context(), s.c)
			}
			return nil
		},
	}
	if state == api.ProjectStopped {
		cmd.Flags().BoolVarP(&yes, "yes", "y", false, "don't ask, even for the live environment")
	}
	return cmd
}

// made returns the environment's project, which must be there.
func (s *site) made(ctx context.Context) (*api.Project, error) {
	p, err := s.project(ctx)
	if err == nil && p == nil {
		err = &api.Error{Code: api.CodeNotFound, Message: fmt.Sprintf("%s isn't made yet. Run enclave up %s.", s.Name, s.Name)}
	}
	return p, err
}

func (e *envs) envsCmd() *cobra.Command {
	return &cobra.Command{
		Use: "envs", Short: "List the app's environments: where they are, their state and which is live", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := e.load(); err != nil {
				return err
			}
			type row struct {
				Name    string       `json:"name"`
				Server  string       `json:"server"`
				Project string       `json:"project"`
				Status  *api.Project `json:"status"`
				Error   string       `json:"error,omitempty"`
			}
			list := []row{}
			for _, name := range slices.Sorted(maps.Keys(e.file.Environments)) {
				env, err := e.file.resolve(name, nil)
				if err != nil {
					return err
				}
				r := row{Name: name, Server: env.Server, Project: env.Project}
				s, err := e.open(name, nil)
				if err == nil {
					r.Status, err = s.project(cmd.Context())
				}
				if err != nil {
					r.Error = err.Error()
				}
				list = append(list, r)
			}
			if e.output == "json" {
				return e.json(map[string]any{"items": list})
			}
			rows := [][]string{}
			for _, r := range list {
				state, live, copied := "not made yet", "", ""
				if p := r.Status; p != nil {
					state = p.State
					if !p.Settled {
						state += ", waiting for " + strings.Join(p.Waiting, ", ")
					}
					if p.Live {
						live = "live"
					}
					if p.CopiedAt != nil {
						copied = "from " + p.CopiedFrom + ", " + ago(p.CopiedAt)
					}
				} else if r.Error != "" {
					state = "can't be asked: " + r.Error
				}
				rows = append(rows, []string{r.Name, cmp.Or(r.Server, "(default)"), r.Project, live, state, copied})
			}
			e.table([]string{"ENVIRONMENT", "SERVER", "PROJECT", "LIVE", "STATE", "LAST COPY"}, rows)
			return nil
		},
	}
}
