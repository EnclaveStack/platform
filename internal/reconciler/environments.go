package reconciler

import (
	"context"
	"log/slog"

	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/pkg/api"
)

// A project's state (L3-002 §19.6, ADR-066): resources that are off are in the phase stopped, which the
// scheduler, the watchers and the drift check pass over because they act on ready resources only.

// off reports whether res is to be off because of its project's state. Without an answer it isn't: turning
// something off by mistake is worse than being late.
func (r *Reconciler) off(ctx context.Context, res *domain.Resource) bool {
	p, err := r.Store.GetProject(ctx, res.ProjectName())
	if err != nil {
		if ctx.Err() == nil {
			r.Log.Error("read the project's state failed", "resource_id", res.ID, "error", err)
		}
		return false
	}
	return res.Kind.OffIn(p.State)
}

// runtimeKinds have containers of their own to stop.
var runtimeKinds = map[api.Kind]bool{api.KindApp: true, api.KindDatabase: true, api.KindCache: true, api.KindSearch: true, api.KindEmail: true,
	api.KindCDN: true, api.KindLoadBalancer: true}

// stop turns a resource off and keeps everything it has. A change made while it is off waits: the observed
// generation stays behind, so turning it on applies the change.
func (r *Reconciler) stop(ctx context.Context, res *domain.Resource, log *slog.Logger) error {
	switch {
	case res.Kind == api.KindVM && r.Hypervisor != nil:
		if err := r.Hypervisor.StopVM(ctx, res.ID); err != nil {
			return err
		}
	case runtimeKinds[res.Kind]:
		if err := r.Driver.StopResource(ctx, res); err != nil {
			return err
		}
	}
	now := r.Now()
	if err := res.SetPhase(api.PhaseStopped, "", now); err != nil {
		return err
	}
	res.Attempts, res.NextAttemptAt, res.RequestedAction, res.UpdatedAt = 0, nil, "", now
	ok, err := r.Store.SaveStatus(ctx, res, res.Generation)
	if err != nil {
		return err
	}
	if !ok {
		r.Enqueue(res.ID)
		return nil
	}
	r.event(ctx, res, "stopped", "Stopped with its project. Its data is kept.")
	log.Info("resource stopped with its project")
	r.recheckOff(ctx, res, false)
	return nil
}

// recheckOff sends res round again when its project's state changed while it was being worked on: the state
// was read before that work, and saving the result has just covered up the change.
func (r *Reconciler) recheckOff(ctx context.Context, res *domain.Resource, on bool) {
	if r.off(ctx, res) != on {
		return
	}
	if res.SetPhase(api.PhaseUpdating, "", r.Now()) != nil {
		return
	}
	res.UpdatedAt = r.Now()
	if ok, err := r.Store.SaveStatus(ctx, res, res.Generation); err == nil && ok {
		r.Enqueue(res.ID)
	}
}
