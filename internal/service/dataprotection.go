package service

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/enclavestack/platform/internal/buckets"
	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/store"
	"github.com/enclavestack/platform/pkg/api"
)

// holdsData reports whether deleting r deletes data: a bucket outside EnclaveStack is only forgotten.
func holdsData(r *domain.Resource) bool { return r.Kind.KeepsData() && buckets.Outside(r) == nil }

// keepLiveData refuses to delete what holds data in a live project (DAT-04, ADR-071). A preview's own data
// is made and removed with it.
func keepLiveData(ctx context.Context, q *store.Queries, r *domain.Resource) error {
	if isPreview(r) {
		return nil
	}
	victim := r
	if r.Kind == api.KindStack {
		victim = nil
		members, err := q.StackMembers(ctx, r.ID)
		if err != nil {
			return err
		}
		for _, m := range members {
			if holdsData(m) {
				victim = m
				break
			}
		}
	}
	if victim == nil || !holdsData(victim) {
		return nil
	}
	p, err := q.GetProject(ctx, r.ProjectName())
	if err != nil || !p.Live {
		return err
	}
	what := fmt.Sprintf("the %s %s", victim.Kind, victim.Name)
	return &api.Error{Code: api.CodeProjectLive, Message: fmt.Sprintf("The project %s is live, so %s and its data can't be deleted. "+
		"If you really want to, take the live mark away first: enclave project update %s --live=false", p.Name, what, p.Name)}
}

// startEmpty lets a resource whose data is gone be made again without it (DAT-03).
func startEmpty(ctx context.Context, q *store.Queries, r *domain.Resource) error {
	if !holdsData(r) || (r.Kind == api.KindVolume && isDisk(r)) {
		return api.NewError(api.CodeActionNotSupported, fmt.Sprintf("A %s can't be started empty.", r.Kind))
	}
	had, err := q.HasData(ctx, r.ID)
	if err != nil {
		return err
	}
	if r.Phase != api.PhaseFailed || !had {
		return api.NewError(api.CodeActionNotSupported, "This is only for a resource that failed because its data is gone.")
	}
	if r.Kind == api.KindBucket {
		return q.ForgetBucketData(ctx) // they share one volume
	}
	return q.ForgetData(ctx, r.ID)
}

func isDisk(r *domain.Resource) bool {
	var s api.VolumeSpec
	return json.Unmarshal(r.Spec, &s) == nil && s.Type == api.VolumeDisk
}
