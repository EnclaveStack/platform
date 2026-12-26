package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"

	"github.com/enclavestack/platform/internal/domain"
	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/internal/store"
	"github.com/enclavestack/platform/pkg/api"
)

// A project's own network (ADR-068): an ordinary managed network the control plane makes, names and gives a
// range, so the drivers and the mesh treat it like any other.

// projectRanges is where the ranges come from, and projectRangeBits how large each is (1,022 addresses).
var projectRanges = netip.MustParsePrefix("10.200.0.0/14")

const projectRangeBits = 22

// projectNetworkInput is the network as the drivers see it: a network resource that has no row.
func projectNetworkInput(n store.ProjectNetwork) engine.NetworkInput {
	spec := api.NetworkSpec{CIDR: n.CIDR}
	raw, _ := json.Marshal(spec)
	return engine.NetworkInput{Spec: spec, Resource: &domain.Resource{ID: "project-network-" + n.Project, Kind: api.KindNetwork,
		Project: n.Project, Name: engine.ProjectNetworkName, Spec: raw}}
}

// projectPlacement is where a resource that names no network goes: its project's own network, which is made
// on first use, or the shared one.
func (r *Reconciler) projectPlacement(ctx context.Context, project string) (engine.Placement, error) {
	n, err := r.Store.GetProjectNetwork(ctx, domain.ProjectOr(project))
	if errors.Is(err, store.ErrNotFound) {
		return engine.Placement{}, nil
	}
	if err != nil {
		return engine.Placement{}, err
	}
	r.projectNetMu.Lock()
	made := r.projectNets[n.Project]
	r.projectNetMu.Unlock()
	if !made {
		if err := r.ensureProjectNetwork(ctx, n.Project); err != nil {
			return engine.Placement{}, fmt.Errorf("the network of the project %s: %w", n.Project, err)
		}
	}
	return engine.Placement{Network: engine.DockerNetwork(n.Project, engine.ProjectNetworkName)}, nil
}

// ensureProjectNetwork makes a project's network, and chooses its range the first time.
func (r *Reconciler) ensureProjectNetwork(ctx context.Context, project string) error {
	r.projectNetMu.Lock()
	defer r.projectNetMu.Unlock()
	n, err := r.Store.GetProjectNetwork(ctx, project)
	if err != nil {
		return err
	}
	if n.CIDR != "" {
		return r.makeProjectNetwork(ctx, n)
	}
	var refused []netip.Prefix
	for {
		cidr, err := r.freeProjectRange(ctx, refused)
		if err != nil {
			return err
		}
		n.CIDR = cidr.String()
		// Saved first: with several machines, the mesh gives each its addresses before the network is made.
		if err := r.Store.SetProjectNetwork(ctx, n); err != nil {
			return err
		}
		err = r.makeProjectNetwork(ctx, n)
		if err == nil || !engine.IsRangeTaken(err) {
			return err
		}
		// Something outside EnclaveStack uses the range on one of the machines: take the network away from the
		// others and try the next.
		r.Log.Info("a project's range is in use; trying the next", "project", project, "range", n.CIDR)
		if err := r.dropProjectNetwork(ctx, n); err != nil {
			return err
		}
		refused = append(refused, cidr)
	}
}

func (r *Reconciler) makeProjectNetwork(ctx context.Context, n store.ProjectNetwork) error {
	if err := r.SyncMesh(ctx); err != nil {
		return err
	}
	if _, err := r.Driver.EnsureNetwork(ctx, projectNetworkInput(n)); err != nil {
		return err
	}
	r.projectNets[n.Project] = true
	r.MeshChanged()
	return nil
}

// dropProjectNetwork removes the engine's network and its addresses, and forgets the range.
func (r *Reconciler) dropProjectNetwork(ctx context.Context, n store.ProjectNetwork) error {
	in := projectNetworkInput(n)
	if err := r.Driver.DeleteNetwork(ctx, in.Resource); err != nil {
		return err
	}
	delete(r.projectNets, n.Project)
	if err := r.Store.DropNetworkPool(ctx, engine.DockerNetwork(n.Project, engine.ProjectNetworkName)); err != nil {
		return err
	}
	n.CIDR = ""
	return r.Store.SetProjectNetwork(ctx, n)
}

// freeProjectRange is the first range no EnclaveStack network overlaps and the engine hasn't refused.
func (r *Reconciler) freeProjectRange(ctx context.Context, refused []netip.Prefix) (netip.Prefix, error) {
	taken := refused
	add := func(cidr string) {
		if p, ok := api.ParseCIDR(cidr); ok {
			taken = append(taken, p)
		}
	}
	own, err := r.Store.ProjectNetworks(ctx, false)
	if err != nil {
		return netip.Prefix{}, err
	}
	for _, n := range own {
		add(n.CIDR)
	}
	rows, err := r.Store.ResourcesOfKind(ctx, api.KindNetwork)
	if err != nil {
		return netip.Prefix{}, err
	}
	for _, res := range rows {
		var s api.NetworkSpec
		if json.Unmarshal(res.Spec, &s) == nil {
			add(s.CIDR)
		}
	}
	base := projectRanges.Addr().As4()
	first := uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])
	for i := uint32(0); i < 1<<(projectRangeBits-projectRanges.Bits()); i++ {
		v := first + i<<(32-projectRangeBits)
		p := netip.PrefixFrom(netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}), projectRangeBits)
		free := true
		for _, t := range taken {
			free = free && !p.Overlaps(t)
		}
		if free {
			return p, nil
		}
	}
	return netip.Prefix{}, engine.Permanent(fmt.Errorf("no range in %s is free", projectRanges))
}

// checkProjectNetworks repairs the networks projects use, and removes those of projects that are gone.
func (r *Reconciler) checkProjectNetworks(ctx context.Context) {
	all, err := r.Store.ProjectNetworks(ctx, false)
	if err != nil {
		r.Log.Error("list project networks failed", "error", err)
		return
	}
	for _, n := range all {
		if n.CIDR == "" {
			continue
		}
		h, err := r.Driver.Health(ctx, projectNetworkInput(n).Resource, engine.ObjectStore{})
		if err != nil || h == engine.Healthy {
			continue
		}
		if err := r.ensureProjectNetwork(ctx, n.Project); err != nil {
			r.Log.Warn("restore a project's network", "project", n.Project, "error", err)
		}
	}
	gone, err := r.Store.ProjectNetworks(ctx, true)
	if err != nil {
		r.Log.Error("list networks of deleted projects failed", "error", err)
		return
	}
	for _, n := range gone {
		r.projectNetMu.Lock()
		err := error(nil)
		if n.CIDR != "" {
			err = r.dropProjectNetwork(ctx, n)
		}
		if err == nil {
			err = r.Store.DropProjectNetwork(ctx, n.Project)
		}
		r.projectNetMu.Unlock()
		if err != nil {
			r.Log.Warn("remove a deleted project's network", "project", n.Project, "error", err)
		}
	}
}
