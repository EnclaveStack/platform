package service

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/store"
	"github.com/enclavestack/platform/pkg/api"
)

// A project's state (L3-002 §19.6, ADR-066).

// applyProjectState sends every resource that the change of state turns off or on back to the reconciler,
// which reads the state itself: updating is only how it is woken. It returns the resources' IDs.
func applyProjectState(ctx context.Context, q *store.Queries, now time.Time, p Principal, project, before, after string) ([]string, error) {
	all, err := q.ResourcesInProject(ctx, project)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, r := range all {
		if r.Phase == api.PhaseDeleting || r.Kind.OffIn(before) == r.Kind.OffIn(after) {
			continue
		}
		what, typ := "Starting with the project "+project+".", "project_started"
		if r.Kind.OffIn(after) {
			what, typ = "Stopping with the project "+project+".", "project_stopped"
		}
		if err := r.SetPhase(api.PhaseUpdating, what, now); err != nil {
			return nil, err
		}
		r.Steps, r.Attempts, r.NextAttemptAt, r.UpdatedAt = domain.NewSteps(domain.StepNames[r.Kind]...), 0, nil, now
		if err := q.SaveResource(ctx, r); err != nil {
			return nil, err
		}
		if err := q.AddEvent(ctx, r.ID, typ, fmt.Sprintf("%s Asked for by %s.", what, p.Actor()), now); err != nil {
			return nil, err
		}
		ids = append(ids, r.ID)
	}
	return ids, nil
}

// claimNames sends the domains and records of a project that has become the live one round again, so names that
// another environment holds move here (ENV-07).
func claimNames(ctx context.Context, q *store.Queries, now time.Time, project string) ([]string, error) {
	all, err := q.ResourcesInProject(ctx, project)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, r := range all {
		if r.Kind != api.KindDomain && r.Kind != api.KindRecord || r.Phase != api.PhaseReady {
			continue
		}
		if err := r.SetPhase(api.PhaseUpdating, "Checking its name: the project is the live one now.", now); err != nil {
			return nil, err
		}
		r.Steps, r.Attempts, r.NextAttemptAt, r.UpdatedAt = domain.NewSteps(domain.StepNames[r.Kind]...), 0, nil, now
		if err := q.SaveResource(ctx, r); err != nil {
			return nil, err
		}
		ids = append(ids, r.ID)
	}
	return ids, nil
}

// projectOn refuses something that needs a resource to run while its project keeps it off.
func projectOn(r *domain.Resource) error {
	if r.Phase != api.PhaseStopped {
		return nil
	}
	return api.NewError(api.CodeActionNotSupported, fmt.Sprintf("The %s %s is off with its project %s. Start the project first.", kindWords(r.Kind), r.Name, r.ProjectName()))
}

// unsettled names what is still changing to the project's state: resources, and runs that are still going
// while programs are off. Never nil, so it is [] on the wire.
func unsettled(ctx context.Context, q *store.Queries, p store.Project) ([]string, error) {
	out := []string{}
	all, err := q.ResourcesInProject(ctx, p.Name)
	if err != nil {
		return nil, err
	}
	for _, r := range all {
		busy := r.Phase.InProgress()
		if !busy && r.Kind.OffIn(p.State) {
			if busy, err = q.HasRunningRun(ctx, r.ID); err != nil {
				return nil, err
			}
		}
		if busy {
			out = append(out, string(r.Kind)+"/"+r.Name)
		}
	}
	slices.Sort(out)
	return out, nil
}
