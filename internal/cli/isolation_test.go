package cli_test

import (
	"context"
	"strings"
	"testing"

	"github.com/enclavestack/platform/internal/cli"
	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/testenv"
	"github.com/enclavestack/platform/pkg/api"
)

// Limits, lost data, the live mark and the memory warning from the CLI (L2-018 CLI-79 – CLI-81).

func TestLimitsFromTheCLI(t *testing.T) {
	h := newHarness(t)
	h.login()
	for _, tc := range []struct {
		kind   string
		create []string
	}{
		{"app", []string{"app", "create", "web", "--image", "nginx:1.27-alpine"}},
		{"job", []string{"job", "create", "web", "--image", "alpine:3.22", "--schedule", "@daily"}},
		{"function", []string{"function", "create", "web", "--image", "alpine:3.22"}},
	} {
		h.mustRun(append(tc.create, "--cpus", "0.5", "--docker-permissions", "--wait")...)
		var got api.ContainerLimits
		if h.spec(tc.kind, "web", &got); got != (api.ContainerLimits{CPUs: 0.5, DockerPermissions: true}) {
			t.Errorf("%s: %+v", tc.kind, got)
		}
		h.mustRun(tc.kind, "update", "web", "--cpus", "2", "--wait")
		got = api.ContainerLimits{}
		if h.spec(tc.kind, "web", &got); got != (api.ContainerLimits{CPUs: 2, DockerPermissions: true}) {
			t.Errorf("%s, other limit: %+v", tc.kind, got)
		}
		h.mustRun(tc.kind, "update", "web", "--cpus", "0", "--docker-permissions=false", "--wait")
		got = api.ContainerLimits{}
		if h.spec(tc.kind, "web", &got); got != (api.ContainerLimits{}) {
			t.Errorf("%s, cleared: %+v", tc.kind, got)
		}
	}
	if r := h.run("app", "create", "big", "--image", "nginx:1.27-alpine", "--cpus", "65"); r.code == 0 || !strings.Contains(r.err, "0.1") {
		t.Errorf("65 processors: %d %s", r.code, r.err)
	}
}

func TestStartEmptyFromTheCLI(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mustRun("db", "create", "orders", "--wait")
	id := h.resourceID("database", "orders")
	h.env.Fake.LoseData(&domain.Resource{ID: id, Kind: api.KindDatabase, Name: "orders"})
	if r := h.run("retry", "database", "orders", "--wait"); r.code == 0 || !strings.Contains(r.err, "It wasn't started empty") {
		t.Errorf("retry: %d %s", r.code, r.err)
	}
	if r := h.run("start-empty", "database", "orders"); r.code != cli.ExitUsage {
		t.Errorf("without a confirmation: %d %s", r.code, r.err)
	}
	h.mustRun("start-empty", "database", "orders", "--yes", "--wait")
}

func (h *harness) resourceID(kind api.Kind, name string) string {
	h.t.Helper()
	c, _ := h.env.Token(h.t, "")
	r, err := c.FindResource(context.Background(), kind, name)
	if err != nil {
		h.t.Fatal(err)
	}
	return r.ID
}

func TestTheLiveMarkFromTheCLI(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.mustRun("project", "create", "shop")
	if r := h.mustRun("project", "get", "shop"); !strings.Contains(r.out, "its own") {
		t.Errorf("get: %s", r.out)
	}
	if r := h.mustRun("project", "get", "default"); !strings.Contains(r.out, "shared with other projects") {
		t.Errorf("get default: %s", r.out)
	}
	if r := h.run("project", "update", "shop"); r.code != cli.ExitUsage {
		t.Errorf("nothing to change: %d", r.code)
	}
	h.mustRun("project", "update", "shop", "--live")
	h.mustRun("--project", "shop", "db", "create", "orders", "--wait")
	r := h.run("--project", "shop", "db", "delete", "orders", "--yes")
	if r.code == 0 || !strings.Contains(r.err, "enclave project update shop --live=false") {
		t.Errorf("delete in the live project: %d %s", r.code, r.err)
	}
	h.mustRun("project", "update", "shop", "--live=false")
	h.mustRun("--project", "shop", "db", "delete", "orders", "--yes", "--wait")
}

func TestAMachineThatPromisesTooMuchMemoryIsNamed(t *testing.T) {
	h := newHarness(t)
	h.login()
	h.env.Fake.SetMemory(1 << 30)
	if r := h.mustRun("app", "create", "small", "--image", "nginx:1.27-alpine", "--wait"); strings.Contains(r.err, "promises") {
		t.Errorf("there is room: %s", r.err)
	}
	r := h.mustRun("app", "create", "large", "--image", "nginx:1.27-alpine", "--memory", "2048", "--wait")
	if !strings.Contains(r.err, testenv.MainName()+" promises") {
		t.Errorf("no warning: %s", r.err)
	}
	if r := h.mustRun("app", "update", "large", "--memory", "256", "--wait"); strings.Contains(r.err, "promises") {
		t.Errorf("there is room again: %s", r.err)
	}
}
