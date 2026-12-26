package cluster

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
)

type machines struct {
	Machines
	driver engine.Driver
	online []string
}

func (m machines) MainID() string                           { return m.online[0] }
func (m machines) OnlineMachines() []string                 { return m.online }
func (m machines) MachineOf(context.Context, string) string { return m.online[0] }
func (m machines) Engines(string) (engine.Driver, engine.Hypervisor, error) {
	return m.driver, nil, nil
}

type jobDriver struct {
	engine.Driver
	steps *[]string
}

func (d jobDriver) StartJob(_ context.Context, run engine.JobRun) error {
	step := "start"
	if run.CreateOnly {
		step = "create"
	}
	*d.steps = append(*d.steps, step)
	return nil
}

// A run is announced to the other machines before it starts. Otherwise a short command gives up before a
// resource on another machine can answer it. Found by TestTwoMachines on real Docker.
func TestAJobsRunIsAnnouncedBeforeItStarts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		online []string
		hook   error
		want   []string
	}{
		{"two machines", []string{"mch_main", "mch_2"}, nil, []string{"create", "announce", "start"}},
		{"another machine in trouble doesn't stop it", []string{"mch_main", "mch_2"}, errors.New("no answer"), []string{"create", "announce", "start"}},
		{"one machine has nobody to tell", []string{"mch_main"}, nil, []string{"start"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var steps []string
			rt := New(machines{driver: jobDriver{steps: &steps}, online: tc.online})
			rt.Hooks.Started = func(context.Context, *domain.Resource) error {
				steps = append(steps, "announce")
				return tc.hook
			}
			if err := rt.StartJob(context.Background(), engine.JobRun{RunID: "run_1", ResourceID: "job_1"}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(steps, tc.want) {
				t.Errorf("steps %v, want %v", steps, tc.want)
			}
		})
	}
}
