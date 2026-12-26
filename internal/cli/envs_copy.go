package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/enclavestack/platform/internal/copies"
	"github.com/enclavestack/platform/pkg/api"
	"github.com/enclavestack/platform/pkg/client"
)

// Copying data between environments and moving the live one (L3-002 §19.8, CLI-72, CLI-73). The data goes
// through this machine and is never written to its disk.

// pair is one resource in both environments.
type pair struct {
	ref      ref
	from, to api.Resource
}

// copyOrder puts what can be undone first: files copied into a bucket stay when a later step fails.
var copyOrder = []api.Kind{api.KindDatabase, api.KindCache, api.KindVolume, api.KindBucket}

// pairs lists the data that both environments have, by the file. What the file skips is left out unless the copy is
// exact, as a switch's is, or names it.
func (e *envs) pairs(ctx context.Context, from, to *site, only []string, exact bool) ([]pair, error) {
	src, err := from.actual(ctx)
	if err != nil {
		return nil, err
	}
	dst, err := to.actual(ctx)
	if err != nil {
		return nil, err
	}
	want := map[ref]bool{}
	for _, o := range only {
		r, err := parseRef(o)
		if err != nil {
			return nil, usagef("--only %s", err)
		}
		if !slices.Contains(copyOrder, r.Kind) {
			return nil, usagef("--only %s: a %s holds no data to copy", r, r.Kind)
		}
		if _, ok := from.Resources[r]; !ok {
			return nil, usagef("--only %s: it isn't in %s", r, from.Name)
		}
		want[r] = true
	}
	var out []pair
	for _, r := range slices.SortedFunc(maps.Keys(from.Resources), func(a, b ref) int {
		return slices.Index(copyOrder, a.Kind)*2 - slices.Index(copyOrder, b.Kind)*2 + strings.Compare(a.String(), b.String())
	}) {
		if !slices.Contains(copyOrder, r.Kind) || len(want) > 0 && !want[r] {
			continue
		}
		if e.file.Copy[r.String()].Skip && !exact && !want[r] {
			fmt.Fprintf(e.io.Err, "%s: the file says to skip it; %s keeps its own\n", r, to.Name)
			continue
		}
		if _, ok := to.Resources[r]; !ok {
			fmt.Fprintf(e.io.Err, "%s: not in %s, so it isn't copied\n", r, to.Name)
			continue
		}
		a, ok := src[r]
		b, there := dst[r]
		if !ok || !there {
			missing := to.Name
			if !ok {
				missing = from.Name
			}
			return nil, &api.Error{Code: api.CodeNotFound, Message: fmt.Sprintf("%s isn't made in %s yet. Run enclave up %s.", r, missing, missing)}
		}
		if r.Kind == api.KindVolume {
			var v api.VolumeSpec
			if json.Unmarshal(a.Spec, &v) == nil && v.Type == api.VolumeDisk {
				fmt.Fprintf(e.io.Err, "%s: a disk isn't copied; use a snapshot\n", r)
				continue
			}
		}
		out = append(out, pair{r, a, b})
	}
	return out, nil
}

// copyData copies every pair, checked. If one fails, those before it are taken back, except files in buckets.
func (e *envs) copyData(ctx context.Context, from, to *site, list []pair, exact bool) (err error) {
	var done []pair
	defer func() {
		if err == nil || len(done) == 0 {
			return
		}
		back := context.WithoutCancel(ctx)
		for _, p := range slices.Backward(done) {
			if _, uerr := to.c.UndoCopy(back, p.to.ID); uerr == nil {
				uerr = e.copied(back, to, p, true)
				if uerr == nil {
					fmt.Fprintf(e.io.Err, "%s: taken back\n", p.ref)
					continue
				}
				err = fmt.Errorf("%w\n  %s couldn't be taken back: %w", err, p.ref, uerr)
			} else {
				err = fmt.Errorf("%w\n  %s couldn't be taken back: %w", err, p.ref, uerr)
			}
		}
	}()
	for _, p := range list {
		if p.ref.Kind == api.KindBucket {
			if err := e.copyBucket(ctx, from, to, p); err != nil {
				return fmt.Errorf("%s: %w. The files copied so far stay in %s", p.ref, err, to.Name)
			}
			continue
		}
		var rules api.CopyRules
		if !exact {
			rules = e.file.Copy[p.ref.String()].api()
		}
		foot, err := e.stream(ctx, from, to, p, rules)
		if err != nil {
			return fmt.Errorf("%s: %w", p.ref, err)
		}
		if err := e.copied(ctx, to, p, false); err != nil {
			return fmt.Errorf("%s: %w", p.ref, err)
		}
		done = append(done, p)
		note := ""
		if len(foot.Changing) > 0 {
			if exact {
				return fmt.Errorf("%s: %s still changed while it was copied, though %s is paused. Something outside it writes there", p.ref, strings.Join(foot.Changing, ", "), from.Name)
			}
			note = "; written to while it was copied: " + strings.Join(foot.Changing, ", ")
		}
		if !rules.Empty() {
			note += fmt.Sprintf("; %d tables left out, %d columns masked", len(rules.LeaveOut), len(rules.Mask))
		}
		fmt.Fprintf(e.io.Err, "%s: copied and checked (%s, %d parts%s)\n", p.ref, api.ByteSize(foot.Size), len(foot.Contents), note)
	}
	return nil
}

// stream sends one resource's data from one server to the other, and reads its end on the way.
func (e *envs) stream(ctx context.Context, from, to *site, p pair, rules api.CopyRules) (copies.Footer, error) {
	fmt.Fprintf(e.io.Err, "%s: copying\n", p.ref)
	body, err := from.c.Export(ctx, p.from.ID, rules)
	if err != nil {
		return copies.Footer{}, fmt.Errorf("reading it in %s: %w", from.Name, err)
	}
	defer body.Close()
	pr, pw := io.Pipe()
	type end struct {
		foot copies.Footer
		err  error
	}
	seen := make(chan end, 1)
	go func() {
		cr, err := copies.NewReader(pr)
		var f copies.Footer
		if err == nil {
			f, err = cr.Data(io.Discard)
		}
		_, _ = io.Copy(io.Discard, pr)
		seen <- end{f, err}
	}()
	_, err = to.c.Import(ctx, p.to.ID, p.ref.Name, from.Name, io.TeeReader(body, pw))
	_ = pw.Close()
	got := <-seen
	if got.err != nil && client.Code(err) == api.CodeValidationFailed { // the reason is on the other side
		return got.foot, fmt.Errorf("%s stopped sending it. See why with: enclave events, in %s: %w", from.Name, from.Name, got.err)
	}
	return got.foot, err
}

// copied waits for the server to finish a copy, or an undo, and says how it went. It takes as long as it takes.
func (e *envs) copied(ctx context.Context, to *site, p pair, undo bool) error {
	r, err := to.c.WaitReady(ctx, p.to.ID, pollEvery, nil)
	if err != nil {
		return err
	}
	if why, failed := r.Outputs[api.OutputCopyFailed].(string); failed && !undo {
		return errors.New(why)
	}
	return nil
}

// sameBucket reports whether both environments use one bucket outside EnclaveStack.
func sameBucket(a, b api.Resource) bool {
	var x, y api.BucketSpec
	if json.Unmarshal(a.Spec, &x) != nil || json.Unmarshal(b.Spec, &y) != nil || x.External == nil || y.External == nil {
		return false
	}
	return x.External.Endpoint == y.External.Endpoint && x.External.Bucket == y.External.Bucket
}

// copyOfTag marks a file with the ETag it had where it was copied from: stores compute ETags in different ways,
// so the same file can have another one after a copy.
const copyOfTag = "enclave-copy-of"

const bucketCopies = 8 // files at once

func (e *envs) files(ctx context.Context, s *site, id string) (map[string]api.ObjectInfo, error) {
	out := map[string]api.ObjectInfo{}
	folders := []string{""}
	for len(folders) > 0 {
		prefix := folders[0]
		folders = folders[1:]
		for cursor := ""; ; {
			page, err := s.c.ListObjects(ctx, id, prefix, cursor)
			if err != nil {
				return nil, err
			}
			folders = append(folders, page.Folders...)
			for _, o := range page.Items {
				out[o.Key] = o
			}
			if page.NextCursor == nil {
				break
			}
			cursor = *page.NextCursor
		}
	}
	return out, nil
}

func (e *envs) copyBucket(ctx context.Context, from, to *site, p pair) error {
	if sameBucket(p.from, p.to) {
		fmt.Fprintf(e.io.Err, "%s: both environments use the same bucket; nothing to copy\n", p.ref)
		return nil
	}
	src, err := e.files(ctx, from, p.from.ID)
	if err != nil {
		return err
	}
	dst, err := e.files(ctx, to, p.to.ID)
	if err != nil {
		return err
	}
	keys := slices.Sorted(maps.Keys(src))
	for _, k := range keys {
		if src[k].Size > api.ObjectUploadMax {
			return fmt.Errorf("%s is %s, and files up to %s can be copied", k, api.ByteSize(src[k].Size), api.ByteSize(api.ObjectUploadMax))
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	work := make(chan string)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var first error
	copiedFiles, size := 0, int64(0)
	for range min(bucketCopies, len(keys)) {
		wg.Go(func() {
			for k := range work {
				sent, err := copyFile(ctx, from, to, p, src[k], dst)
				mu.Lock()
				if err != nil && first == nil {
					first = fmt.Errorf("%s: %w", k, err)
					cancel()
				}
				if sent {
					copiedFiles, size = copiedFiles+1, size+src[k].Size
				}
				mu.Unlock()
			}
		})
	}
	for _, k := range keys {
		select {
		case work <- k:
			continue
		case <-ctx.Done():
		}
		break
	}
	close(work)
	wg.Wait()
	if first != nil {
		return first
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	extra := 0
	for k := range dst {
		if _, ok := src[k]; !ok {
			extra++
		}
	}
	note := ""
	if extra > 0 {
		note = fmt.Sprintf("; %d files that are only in %s are kept", extra, to.Name)
	}
	fmt.Fprintf(e.io.Err, "%s: %d files copied (%s), %d were the same%s\n", p.ref, copiedFiles, api.ByteSize(size), len(keys)-copiedFiles, note)
	return nil
}

// copyFile copies one file unless the target has it already.
func copyFile(ctx context.Context, from, to *site, p pair, f api.ObjectInfo, dst map[string]api.ObjectInfo) (bool, error) {
	if old, ok := dst[f.Key]; ok && old.Size == f.Size {
		if f.ETag != "" && old.ETag == f.ETag {
			return false, nil
		}
		// It may have been copied before, this way or the other.
		if t, err := to.c.HeadObject(ctx, p.to.ID, f.Key); err != nil {
			return false, err
		} else if f.ETag != "" && t.Tags[copyOfTag] == f.ETag {
			return false, nil
		}
		if s, err := from.c.HeadObject(ctx, p.from.ID, f.Key); err != nil {
			return false, err
		} else if old.ETag != "" && s.Tags[copyOfTag] == old.ETag {
			return false, nil
		}
	}
	info, body, err := from.c.GetObject(ctx, p.from.ID, f.Key)
	if err != nil {
		return false, err
	}
	defer body.Close()
	tags := maps.Clone(info.Tags)
	delete(tags, copyOfTag)
	if len(tags) < api.ObjectTagsMax && f.ETag != "" {
		if tags == nil {
			tags = map[string]string{}
		}
		tags[copyOfTag] = f.ETag
	}
	got, err := to.c.PutObject(ctx, p.to.ID, f.Key, body, info.Size, tags)
	if err == nil && got.Size != f.Size {
		err = fmt.Errorf("%d bytes arrived of %d", got.Size, f.Size)
	}
	return err == nil, err
}

func (e *envs) both(ctx context.Context, a, b string) (from, to *site, fp, tp *api.Project, err error) {
	if a == b {
		return nil, nil, nil, nil, usagef("name two environments")
	}
	if from, err = e.open(a, nil); err != nil {
		return
	}
	if to, err = e.open(b, nil); err != nil {
		return
	}
	if from.c.BaseURL == to.c.BaseURL && from.Project == to.Project {
		return nil, nil, nil, nil, usagef("%s and %s are the same project on the same server", a, b)
	}
	if fp, err = from.made(ctx); err != nil {
		return
	}
	tp, err = to.made(ctx)
	return
}

func (e *envs) copyCmd() *cobra.Command {
	var yes bool
	var only []string
	cmd := &cobra.Command{
		Use: "copy FROM TO", Short: "Replace an environment's data with a checked copy of another's", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			if err := e.load(); err != nil {
				return err
			}
			ctx := cmd.Context()
			from, to, fp, tp, err := e.both(ctx, args[0], args[1])
			if err != nil {
				return err
			}
			if tp.Live {
				return api.NewError(api.CodeProjectLive, to.Name+" is the live environment, so its data isn't replaced. enclave switch moves the live one.")
			}
			list, err := e.pairs(ctx, from, to, only, false)
			if err != nil {
				return err
			}
			if len(list) == 0 {
				fmt.Fprintln(e.io.Out, "There's no data to copy.")
				return nil
			}
			names := make([]string, len(list))
			for i, p := range list {
				names[i] = p.ref.String()
			}
			if err := e.confirm(fmt.Sprintf("Replace the data of %s with a copy from %s: %s?", to.Name, from.Name, strings.Join(names, ", ")), yes); err != nil {
				return err
			}
			// Both go back to the state they had, whatever happens.
			restore := func(s *site, state string) {
				if state == api.ProjectPaused {
					return
				}
				if serr := e.setState(context.WithoutCancel(ctx), s, state); serr != nil {
					err = errors.Join(err, fmt.Errorf("%s couldn't be put back to %s: %w", s.Name, state, serr))
				}
			}
			if fp.State == api.ProjectStopped { // its databases must run to be read
				defer restore(from, fp.State)
				if err := e.setState(ctx, from, api.ProjectPaused); err != nil {
					return err
				}
			}
			defer restore(to, tp.State)
			if err := e.setState(ctx, to, api.ProjectPaused); err != nil {
				return err
			}
			if err := e.copyData(ctx, from, to, list, false); err != nil {
				return err
			}
			if len(only) == 0 {
				if _, err := to.c.UpdateProject(ctx, to.Project, api.UpdateProject{CopiedFrom: &from.Name}); err != nil {
					return err
				}
			}
			fmt.Fprintf(e.io.Out, "%s has the data of %s.\n", to.Name, from.Name)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "don't ask")
	cmd.Flags().StringArrayVar(&only, "only", nil, "copy only this, like database/main (repeatable)")
	return cmd
}

func (e *envs) setLive(ctx context.Context, s *site, live bool) error {
	_, err := s.c.UpdateProject(ctx, s.Project, api.UpdateProject{Live: &live})
	return err
}

func (e *envs) switchCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use: "switch FROM TO", Short: "Make another environment the live one, with exactly the same data", Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := e.load(); err != nil {
				return err
			}
			ctx := cmd.Context()
			from, to, fp, tp, err := e.both(ctx, args[0], args[1])
			if err != nil {
				return err
			}
			for name := range e.file.Environments {
				if name == from.Name || name == to.Name {
					continue
				}
				if o, err := e.open(name, nil); err == nil {
					if p, err := o.project(ctx); err == nil && p != nil && p.Live {
						return usagef("%s is the live environment, not %s", name, from.Name)
					}
				}
			}
			if fp.Live && tp.Live {
				return usagef("%s and %s are both marked live, so it isn't clear which data is the real one. Take the mark from the wrong one in its project's page first", from.Name, to.Name)
			}
			diff, err := to.plan(ctx)
			if err != nil {
				return err
			}
			if !diff.empty() {
				e.printPlan(to, diff, false)
				return usagef("%s isn't what the file says. Run enclave up %s first", to.Name, to.Name)
			}
			moved := tp.Live // an earlier switch was cut off after the data had moved
			list, err := e.pairs(ctx, from, to, nil, true)
			if err != nil {
				return err
			}
			question := fmt.Sprintf("Make %s the live environment? %s is off while its data is copied to %s, and stopped afterwards; the data in %s is replaced.", to.Name, from.Name, to.Name, to.Name)
			if moved {
				question = fmt.Sprintf("Finish the switch to %s: start it, and stop %s?", to.Name, from.Name)
			}
			if err := e.confirm(question, yes); err != nil {
				return err
			}
			if !moved {
				if err := e.moveData(ctx, from, to, list); err != nil {
					return e.back(ctx, from, to, err)
				}
			}
			fmt.Fprintf(e.io.Err, "%s: starting\n", to.Name)
			err = e.startGivingUp(ctx, to)
			if err == nil {
				err = to.failures(ctx)
			}
			if err != nil {
				if moved {
					return fmt.Errorf("%s is the live environment and doesn't run as it should: %w", to.Name, err)
				}
				return e.back(ctx, from, to, err)
			}
			if err := e.setState(ctx, from, api.ProjectStopped); err != nil {
				return fmt.Errorf("%s is live and runs, but %s couldn't be stopped: %w", to.Name, from.Name, err)
			}
			fmt.Fprintf(e.io.Out, "%s is the live environment now. %s is stopped and keeps its data.\n", to.Name, from.Name)
			e.namesToPoint(ctx, to)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "don't ask")
	return cmd
}

// moveData is the part of a switch while nothing is live for users: everything is paused.
func (e *envs) moveData(ctx context.Context, from, to *site, list []pair) error {
	for _, s := range []*site{from, to} {
		fmt.Fprintf(e.io.Err, "%s: pausing\n", s.Name)
		if err := e.setState(ctx, s, api.ProjectPaused); err != nil {
			return err
		}
	}
	if err := e.copyData(ctx, from, to, list, true); err != nil {
		return err
	}
	if _, err := to.c.UpdateProject(ctx, to.Project, api.UpdateProject{CopiedFrom: &from.Name}); err != nil {
		return err
	}
	// Never two live ones: the old one gives the mark up first.
	if err := e.setLive(ctx, from, false); err != nil {
		return err
	}
	return e.setLive(ctx, to, true)
}

// back ends a switch that failed: the old environment is live and runs again.
func (e *envs) back(ctx context.Context, from, to *site, why error) error {
	fmt.Fprintf(e.io.Err, "The switch failed; going back to %s.\n", from.Name)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), max(e.timeout, time.Minute))
	defer cancel()
	// The new one first: it must not run, or be live, next to the old one.
	if err := e.setState(ctx, to, api.ProjectPaused); err != nil {
		return fmt.Errorf("%w\n  and %s couldn't be paused, so nothing else was changed: %w. Run enclave envs, then the same switch again", why, to.Name, err)
	}
	if err := e.setLive(ctx, to, false); err != nil {
		return fmt.Errorf("%w\n  and %s kept the live mark: %w. Run the same switch again", why, to.Name, err)
	}
	err := e.setLive(ctx, from, true)
	if err == nil {
		err = e.setState(ctx, from, api.ProjectRunning)
	}
	if err != nil {
		return fmt.Errorf("%w\n  and %s couldn't be started again: %w. Run enclave start %s", why, from.Name, err, from.Name)
	}
	return fmt.Errorf("%w\n  %s is live and runs again, with the data it had", why, from.Name)
}

// namesToPoint lists the names whose DNS EnclaveStack doesn't write.
func (e *envs) namesToPoint(ctx context.Context, s *site) {
	all, err := s.actual(ctx)
	if err != nil {
		return
	}
	address := ""
	if m, err := s.c.Machine(ctx); err == nil {
		address = deref(m.PublicAddress, "")
	}
	for _, r := range slices.SortedFunc(maps.Keys(all), byRank) {
		var d api.DomainSpec
		if r.Kind != api.KindDomain || json.Unmarshal(all[r].Spec, &d) != nil {
			continue
		}
		if rec, ok := all[r].Outputs["dnsRecord"].(map[string]any); ok {
			if rec["state"] == "manual" {
				fmt.Fprintf(e.io.Out, "Point %s at %v with a %v record.\n", d.Hostname, rec["value"], rec["type"])
			}
			continue
		}
		where := "the address of " + s.Name
		if address != "" {
			where = address
		}
		fmt.Fprintf(e.io.Out, "Point %s at %s, unless a record in EnclaveStack does.\n", d.Hostname, where)
	}
}
