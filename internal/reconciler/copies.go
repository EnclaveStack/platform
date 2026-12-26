package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/enclavestack/platform/internal/copies"
	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/internal/store"
	"github.com/enclavestack/platform/pkg/api"
)

// Copies of data between environments (L3-002 §19.7, ADR-066). A copy into a resource either ends with exactly
// the data that was sent or leaves the data that was there: that is kept in a file until the next copy.

// OutputPendingCopy marks a resource whose data is to be replaced; set by the service, cleared here.
const OutputPendingCopy = "pendingCopy"

// SafetyExt ends the name of the file with a resource's data from before its last copy.
const SafetyExt = ".before"

// PendingCopy is the marker's shape.
type PendingCopy struct {
	File string `json:"file,omitempty"` // in CopiesDir; empty for an undo
	From string `json:"from,omitempty"`
	// SafetyDone: the current data is set aside, so replacing it may have begun.
	SafetyDone bool `json:"safetyDone,omitempty"`
	// Undo brings the data back that was set aside; Failed says why, when a copy went wrong.
	Undo   bool   `json:"undo,omitempty"`
	Failed string `json:"failed,omitempty"`
}

func pendingCopyOf(outputs map[string]any) *PendingCopy {
	raw, ok := outputs[OutputPendingCopy]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var pc PendingCopy
	if json.Unmarshal(b, &pc) != nil || pc.File == "" && !pc.Undo {
		return nil
	}
	return &pc
}

// copyOutputs outlive the outputs that a reconcile replaces.
var copyOutputs = []string{api.OutputCopiedFrom, api.OutputCopiedAt, api.OutputCopyFailed, api.OutputPreviousData}

// CopyHeader says what a resource's data is.
func CopyHeader(kind api.Kind, spec any) copies.Header {
	h := copies.Header{Kind: kind}
	switch s := spec.(type) {
	case api.DatabaseSpec:
		h.Engine, h.Version = s.Engine, s.Version
	case api.CacheSpec:
		h.Engine, h.Version = s.Engine, s.Version
	}
	return h
}

// Export streams a copy of a resource's data into w, with rules applied on its own machine. The service has
// checked that it may (ENV-05, ENV-08).
func (r *Reconciler) Export(ctx context.Context, id string, rules api.CopyRules, w io.Writer) error {
	res, err := r.Store.GetResource(ctx, id)
	if err != nil {
		return err
	}
	if !r.claimSlot("export:" + id) {
		return api.NewError(api.CodeResourceBusy, res.Name+" is being copied already. Try again once that is done.")
	}
	defer r.release("export:" + id)
	in, err := r.inputs(ctx, res)
	if err != nil {
		return err
	}
	return r.writeCopy(ctx, res, in, rules, w)
}

func (r *Reconciler) writeCopy(ctx context.Context, res *domain.Resource, in engine.EnsureInput, rules api.CopyRules, w io.Writer) error {
	return copies.Write(w, CopyHeader(res.Kind, in.Spec), func(w io.Writer) ([]api.CopyPart, []string, error) {
		if !rules.Empty() {
			parts, err := r.Driver.DumpMasked(ctx, in, rules, w)
			return parts, nil, err
		}
		before, err := r.Driver.Contents(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		if res.Kind == api.KindVolume {
			err = r.Driver.SnapshotVolume(ctx, res, w)
		} else {
			_, err = r.Driver.Dump(ctx, in, w)
		}
		if err != nil {
			return nil, nil, err
		}
		after, err := r.Driver.Contents(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		return after, api.ChangedParts(before, after), nil
	})
}

// copyInto does what the marker asks and returns the outputs that say so. An error means the resource can't be
// left as it is: the copy goes on after a restart, and failing to bring the old data back needs a person.
func (r *Reconciler) copyInto(ctx context.Context, res *domain.Resource, in engine.EnsureInput, pc *PendingCopy, rep engine.Reporter) (map[string]any, error) {
	safety := filepath.Join(r.CopiesDir, res.ID+SafetyExt)
	out := map[string]any{}
	for _, k := range copyOutputs {
		if v, ok := res.Outputs[k]; ok {
			out[k] = v
		}
	}
	if !pc.Undo {
		delete(out, api.OutputCopyFailed)
		file := filepath.Join(r.CopiesDir, filepath.Base(pc.File))
		defer func() {
			if ctx.Err() == nil { // stopping the server isn't the end of the copy
				_ = os.Remove(file)
			}
		}()
		if !pc.SafetyDone {
			engine.Note(rep, "Setting the current data aside first.")
			if err := r.setAside(ctx, res, in, safety); err != nil {
				if ctx.Err() != nil {
					return nil, err
				}
				out[api.OutputCopyFailed] = truncate("The current data couldn't be set aside, so nothing was changed: " + err.Error())
				r.event(ctx, res, "copy_failed", out[api.OutputCopyFailed].(string))
				return out, nil
			}
			pc.SafetyDone = true
			r.markCopy(ctx, res, pc)
		}
		out[api.OutputPreviousData] = r.Now().UTC().Format(time.RFC3339)
		engine.Note(rep, "Replacing the data with the copy from "+pc.From+".")
		compared, err := r.replaceData(ctx, res, in, file)
		if err == nil {
			out[api.OutputCopiedFrom], out[api.OutputCopiedAt] = pc.From, r.Now().UTC().Format(time.RFC3339)
			what := "Its data is a checked copy from " + pc.From + "."
			if !compared {
				what = "Its data is from " + pc.From + ". It was filled without an error; there was nothing to compare it with."
			}
			r.event(ctx, res, "copied", what)
			return out, nil
		}
		if ctx.Err() != nil {
			return nil, err
		}
		pc.Undo, pc.File, pc.Failed = true, "", truncate(err.Error())
		r.markCopy(ctx, res, pc)
	}
	engine.Note(rep, "Bringing back the data from before the copy.")
	if _, err := r.replaceData(ctx, res, in, safety); err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, engine.Permanent(fmt.Errorf("the data from before the copy couldn't be brought back: %w. It is kept in %s on the main machine; use Retry to try again", err, safety))
	}
	_ = os.Remove(safety)
	delete(out, api.OutputPreviousData)
	if pc.Failed != "" {
		out[api.OutputCopyFailed] = truncate("The copy was taken back, and the data is as it was: " + pc.Failed)
		r.event(ctx, res, "copy_failed", out[api.OutputCopyFailed].(string))
		return out, nil
	}
	delete(out, api.OutputCopiedFrom)
	delete(out, api.OutputCopiedAt)
	delete(out, api.OutputCopyFailed)
	r.event(ctx, res, "copy_undone", "Its data from before the last copy is back.")
	return out, nil
}

// keepCopies carries what is known about a resource's copies over to its new outputs, and does a copy that is
// asked for.
func (r *Reconciler) keepCopies(ctx context.Context, res *domain.Resource, in engine.EnsureInput, outputs map[string]any, rep engine.Reporter) error {
	from := res.Outputs
	if pc := pendingCopyOf(res.Outputs); pc != nil {
		var err error
		if from, err = r.copyInto(ctx, res, in, pc, rep); err != nil {
			return err
		}
	}
	for _, k := range copyOutputs {
		if v, ok := from[k]; ok {
			outputs[k] = v
		}
	}
	return nil
}

func (r *Reconciler) markCopy(ctx context.Context, res *domain.Resource, pc *PendingCopy) {
	res.Outputs = withOutput(res.Outputs, OutputPendingCopy, pc)
	if err := r.Store.MergeOutputs(ctx, res.ID, map[string]any{OutputPendingCopy: pc}); err != nil {
		r.Log.Error("save the copy's progress failed", "resource_id", res.ID, "error", err)
	}
}

// setAside writes the current data to a file, whole or not at all.
func (r *Reconciler) setAside(ctx context.Context, res *domain.Resource, in engine.EnsureInput, safety string) error {
	f, err := os.CreateTemp(r.CopiesDir, res.ID+".*.partial")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) //nolint:errcheck // renamed when it is whole
	defer f.Close()
	if err := r.writeCopy(ctx, res, in, api.CopyRules{}, f); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	return os.Rename(f.Name(), safety)
}

// replaceData empties a resource, fills it from a copy's file and compares what it then holds, when the copy says
// what that should be.
func (r *Reconciler) replaceData(ctx context.Context, res *domain.Resource, in engine.EnsureInput, file string) (compared bool, err error) {
	f, err := os.Open(file)
	if err != nil {
		return false, err
	}
	defer f.Close()
	cr, err := copies.NewReader(f)
	if err != nil {
		return false, err
	}
	if err := r.Driver.Empty(ctx, in); err != nil {
		return false, fmt.Errorf("emptying it failed: %w", err)
	}
	pr, pw := io.Pipe()
	type read struct {
		foot copies.Footer
		err  error
	}
	done := make(chan read, 1)
	go func() {
		foot, err := cr.Data(pw)
		_ = pw.CloseWithError(err)
		done <- read{foot, err}
	}()
	src := struct{ io.Reader }{pr} // not a Closer: sending it to another machine would close it before it is read to its end
	if res.Kind == api.KindVolume {
		err = r.Driver.RestoreVolume(ctx, res, src)
	} else {
		err = r.Driver.Restore(ctx, in, src)
	}
	if err == nil {
		_, err = io.Copy(io.Discard, pr) // an engine may stop at the end of its own format
	}
	_ = pr.CloseWithError(errors.New("the engine stopped reading"))
	sent := <-done
	if err != nil {
		return false, fmt.Errorf("filling it failed: %w", err)
	}
	if sent.err != nil {
		return false, sent.err
	}
	if sent.foot.Contents == nil {
		return false, nil
	}
	got, err := r.Driver.Contents(ctx, in)
	if err != nil {
		return false, fmt.Errorf("reading it back failed: %w", err)
	}
	if diff := api.CompareParts(sent.foot.Contents, got, sent.foot.Changing); len(diff) > 0 {
		const shown = 5
		more := ""
		if len(diff) > shown {
			more, diff = fmt.Sprintf(" and %d more", len(diff)-shown), diff[:shown]
		}
		return false, fmt.Errorf("the data doesn't match its source: %s%s", strings.Join(diff, ", "), more)
	}
	return true, nil
}

// SweepCopies removes files that no resource needs: uploads that were cut off by a restart, and what deleted
// resources left. It runs before the first request: an upload has no marker until it is whole.
func (r *Reconciler) SweepCopies(ctx context.Context) error {
	entries, err := os.ReadDir(r.CopiesDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		id, rest, _ := strings.Cut(e.Name(), ".")
		res, err := r.Store.GetResource(ctx, id)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err == nil {
			if pc := pendingCopyOf(res.Outputs); "."+rest == SafetyExt || pc != nil && pc.File == e.Name() {
				continue
			}
		}
		_ = os.Remove(filepath.Join(r.CopiesDir, e.Name()))
	}
	return nil
}

// removeCopies removes a deleted resource's files.
func (r *Reconciler) removeCopies(res *domain.Resource) {
	if r.CopiesDir == "" || !slices.Contains(api.CopyKinds, res.Kind) {
		return
	}
	files, _ := filepath.Glob(filepath.Join(r.CopiesDir, res.ID+".*"))
	for _, f := range files {
		_ = os.Remove(f)
	}
}
