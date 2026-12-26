package cluster

import (
	"context"
	"testing"

	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
)

type oneMachine struct {
	Machines
	driver engine.Driver
}

func (m oneMachine) MainID() string                           { return "mch_main" }
func (m oneMachine) MachineOf(context.Context, string) string { return "mch_main" }
func (m oneMachine) Engines(string) (engine.Driver, engine.Hypervisor, error) {
	return m.driver, nil, nil
}

type jobDriver struct {
	engine.Driver
	started *bool
}

func (d jobDriver) StartJob(context.Context, engine.JobRun) error { *d.started = true; return nil }

// A run that starts is announced at once: without it, a job couldn't reach another machine until the mesh's
// next pass. Found by TestTwoMachines on real Docker.
func TestAJobsRunIsAnnouncedToTheOtherMachines(t *testing.T) {
	started, announced := false, ""
	rt := New(oneMachine{driver: jobDriver{started: &started}})
	rt.Hooks.Changed = func(r *domain.Resource) {
		if !started {
			t.Error("announced before it started")
		}
		announced = r.ID
	}
	if err := rt.StartJob(context.Background(), engine.JobRun{RunID: "run_1", ResourceID: "job_1"}); err != nil {
		t.Fatal(err)
	}
	if announced != "job_1" {
		t.Errorf("announced %q", announced)
	}
}
