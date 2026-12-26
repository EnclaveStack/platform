package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/enclavestack/platform/internal/copies"
	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/internal/store"
	"github.com/enclavestack/platform/pkg/api"
)

// Copies of data between environments (L3-002 §19.7, ADR-066).

// Copier streams a copy of a resource's data; the reconciler is one.
type Copier interface {
	Export(ctx context.Context, id string, rules api.CopyRules, w io.Writer) error
}

// copyable returns a resource that holds data a copy can be made of, and what that data is.
func (s *Resources) copyable(ctx context.Context, id string) (*domain.Resource, copies.Header, error) {
	r, err := s.Store.GetResource(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, copies.Header{}, notFound()
	}
	if err != nil {
		return nil, copies.Header{}, err
	}
	if r.Kind == api.KindBucket {
		return nil, copies.Header{}, api.NewError(api.CodeActionNotSupported, "A bucket is copied file by file, with: enclave copy.")
	}
	if !slices.Contains(api.CopyKinds, r.Kind) {
		return nil, copies.Header{}, api.NewError(api.CodeActionNotSupported, fmt.Sprintf("A %s holds no data to copy.", kindWords(r.Kind)))
	}
	spec, _, err := api.NormalizeSpec(r.Kind, r.Spec)
	if err != nil {
		return nil, copies.Header{}, err
	}
	h := copies.Header{Kind: r.Kind}
	switch sp := spec.(type) {
	case api.DatabaseSpec:
		h.Engine, h.Version = sp.Engine, sp.Version
	case api.CacheSpec:
		h.Engine, h.Version = sp.Engine, sp.Version
	case api.VolumeSpec:
		if sp.Type != api.VolumeFilesystem {
			return nil, copies.Header{}, api.NewError(api.CodeActionNotSupported, "Only filesystem volumes can be copied. Use a snapshot for a disk.")
		}
	}
	return r, h, nil
}

func readyToCopy(r *domain.Resource) error {
	if err := projectOn(r); err != nil {
		return err
	}
	if r.Phase != api.PhaseReady {
		return api.NewError(api.CodeResourceBusy, fmt.Sprintf("Wait until the %s %s is ready, or use Retry if it failed.", kindWords(r.Kind), r.Name))
	}
	return nil
}

// Export streams a copy of a resource's data into w. When it returns an error after writing, the stream has no
// end, and a reader refuses it.
func (s *Resources) Export(ctx context.Context, p Principal, id string, rules api.CopyRules, w io.Writer) error {
	r, h, err := s.copyable(ctx, id)
	if err != nil {
		return err
	}
	if errs := api.ValidateCopyRules(rules, r.Kind, h.Engine); len(errs) > 0 {
		return api.Validation(errs)
	}
	if err := readyToCopy(r); err != nil {
		return err
	}
	what := "Its data was copied out"
	if !rules.Empty() {
		what += fmt.Sprintf(" with %d tables left out and %d columns masked", len(rules.LeaveOut), len(rules.Mask))
	}
	if err := s.Store.AddEvent(ctx, r.ID, "exported", what+", for "+p.Actor()+".", s.Now()); err != nil {
		return err
	}
	s.Log.Info("export", "resource_id", r.ID, "by", p.Key(), "left_out", len(rules.LeaveOut), "masked", len(rules.Mask))
	err = s.Copier.Export(ctx, id, rules, w)
	var ae *api.Error
	switch {
	case err == nil, ctx.Err() != nil:
		return err
	case errors.As(err, &ae):
		return err
	}
	s.Log.Error("export failed", "resource_id", r.ID, "error", err)
	_ = s.Store.AddEvent(context.WithoutCancel(ctx), r.ID, "export_failed", "Copying its data out failed: "+err.Error(), s.Now())
	if engine.IsPermanent(err) {
		return api.NewError(api.CodeActionNotSupported, sentence(err.Error()))
	}
	return api.NewError(api.CodeEngineUnavailable, "Copying the data failed: "+err.Error())
}

func sentence(s string) string { return strings.ToUpper(s[:1]) + s[1:] + "." }

// intoEnvironment checks that a resource's data may be replaced: its project is off for everyone who uses it.
func intoEnvironment(ctx context.Context, q *store.Queries, r *domain.Resource) error {
	p, err := q.GetProject(ctx, r.ProjectName())
	if err != nil {
		return err
	}
	if p.Live {
		return api.NewError(api.CodeProjectLive, fmt.Sprintf("The project %s is the live one, so its data isn't replaced.", p.Name))
	}
	if p.State != api.ProjectPaused {
		return api.NewError(api.CodeActionNotSupported, fmt.Sprintf("Pause the project %s first, so nothing uses the data while it is replaced.", p.Name))
	}
	waiting, err := unsettled(ctx, q, p)
	if err != nil {
		return err
	}
	// Other data may be on its way in at the same time; what must be off is what uses it.
	for _, w := range waiting {
		if kind, _, _ := strings.Cut(w, "/"); !slices.Contains(api.CopyKinds, api.Kind(kind)) {
			return api.NewError(api.CodeResourceBusy, fmt.Sprintf("The project %s is still pausing: %s.", p.Name, w))
		}
	}
	return readyToCopy(r)
}

// Import replaces a resource's data with a copy (ENV-05). It returns once the whole copy is here and is what it
// says it is; the reconciler does the rest.
func (s *Resources) Import(ctx context.Context, p Principal, id, confirm, from string, body io.Reader) (api.Resource, error) {
	r, want, err := s.copyable(ctx, id)
	if err != nil {
		return api.Resource{}, err
	}
	var errs []api.FieldError
	if confirm != r.Name {
		errs = append(errs, api.FieldError{Field: "confirm", Code: api.FieldNotAllowed, Message: fmt.Sprintf("Give the name %s to confirm that its data will be replaced.", r.Name)})
	}
	if from = strings.TrimSpace(from); from == "" || len(from) > api.CopiedFromMaxLen {
		errs = append(errs, api.FieldError{Field: "from", Code: api.FieldRequired, Message: fmt.Sprintf("Say where the copy is from, in 1–%d characters.", api.CopiedFromMaxLen)})
	}
	if len(errs) > 0 {
		return api.Resource{}, api.Validation(errs)
	}
	if err := s.Store.WithTx(ctx, func(q *store.Queries) error { return intoEnvironment(ctx, q, r) }); err != nil {
		return api.Resource{}, err // before the upload; checked again after it
	}
	f, err := os.CreateTemp(s.CopiesDir, r.ID+".*.copy")
	if err != nil {
		return api.Resource{}, err
	}
	kept := false
	defer func() {
		f.Close()
		if !kept {
			_ = os.Remove(f.Name())
		}
	}()
	if err := receiveCopy(f, body, want); err != nil {
		return api.Resource{}, err
	}
	out, err := s.askCopy(ctx, id, map[string]any{"file": filepath.Base(f.Name()), "from": from}, "Replacing its data with a copy from "+from+".", "copy_requested", p)
	kept = err == nil
	return out, err
}

// receiveCopy keeps the stream as it came, after reading it through to its end.
func receiveCopy(f *os.File, body io.Reader, want copies.Header) error {
	refuse := func(err error) error {
		var bad *copies.Broken
		if errors.As(err, &bad) {
			return api.Validation([]api.FieldError{{Field: "body", Code: api.FieldInvalidFormat, Message: "Nothing was changed: " + bad.Error() + "."}})
		}
		return err
	}
	cr, err := copies.NewReader(io.TeeReader(body, f))
	if err != nil {
		return refuse(err)
	}
	if why := cr.Header.Fits(want); why != "" {
		return api.Validation([]api.FieldError{{Field: "body", Code: api.FieldNotAllowed, Message: "Nothing was changed: " + why + "."}})
	}
	if _, err := cr.Data(io.Discard); err != nil {
		return refuse(err)
	}
	return f.Sync()
}

// UndoCopy brings back the data from before the last copy.
func (s *Resources) UndoCopy(ctx context.Context, p Principal, id string) (api.Resource, error) {
	r, _, err := s.copyable(ctx, id)
	if err != nil {
		return api.Resource{}, err
	}
	if r.Outputs[api.OutputPreviousData] == nil {
		return api.Resource{}, api.NewError(api.CodeActionNotSupported, fmt.Sprintf("There's no copy to undo in %s.", r.Name))
	}
	return s.askCopy(ctx, id, map[string]any{"undo": true}, "Bringing back its data from before the last copy.", "undo_requested", p)
}

// askCopy hands the work to the reconciler.
func (s *Resources) askCopy(ctx context.Context, id string, marker map[string]any, what, event string, p Principal) (api.Resource, error) {
	var out *domain.Resource
	err := s.Store.WithTx(ctx, func(q *store.Queries) error {
		cur, err := q.GetResource(ctx, id)
		if err != nil {
			return err
		}
		if err := intoEnvironment(ctx, q, cur); err != nil {
			return err
		}
		now := s.Now()
		if err := cur.SetPhase(api.PhaseUpdating, what, now); err != nil {
			return err
		}
		cur.Outputs = withOutputs(cur.Outputs, map[string]any{"pendingCopy": marker})
		cur.Steps, cur.Attempts, cur.NextAttemptAt, cur.UpdatedAt = domain.NewSteps(domain.StepNames[cur.Kind]...), 0, nil, now
		if err := q.SaveResource(ctx, cur); err != nil {
			return err
		}
		out = cur
		return q.AddEvent(ctx, cur.ID, event, what+" Asked for by "+p.Actor()+".", now)
	})
	if errors.Is(err, store.ErrNotFound) {
		return api.Resource{}, notFound()
	}
	if err != nil {
		return api.Resource{}, err
	}
	s.Queue.Enqueue(id)
	s.Log.Info("copy requested", "resource_id", id, "by", p.Key())
	return out.ToAPI(), nil
}
