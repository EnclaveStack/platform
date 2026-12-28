package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/mount"
	"github.com/docker/docker/api/types/volume"

	"github.com/enclavestack/platform/internal/engine"
)

// The keeper (ADR-070) is an idle container that mounts every EnclaveStack volume here, so that no clean-up
// command of Docker's sees one as unused, also while nothing else of EnclaveStack runs.

const (
	keeperPrefix = "es-system-keeper-"
	// keeperEvery bounds how often a drift check looks at the keeper.
	keeperEvery = time.Minute
)

// createVolume makes a volume with EnclaveStack's label, or leaves the one that is there.
func (d *Driver) createVolume(ctx context.Context, name string, labels map[string]string) error {
	all := map[string]string{LabelManaged: "true"}
	for k, v := range labels {
		all[k] = v
	}
	vctx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	if _, err := d.cli.VolumeCreate(vctx, volume.CreateOptions{Name: name, Labels: all}); err != nil {
		return d.classify(fmt.Errorf("create volume %s: %w", name, err))
	}
	return nil
}

// volumeExists reports whether an engine volume is there.
func (d *Driver) volumeExists(ctx context.Context, name string) (bool, error) {
	vctx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	_, err := d.cli.VolumeInspect(vctx, name)
	if cerrdefs.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, d.classify(fmt.Errorf("inspect volume %s: %w", name, err))
	}
	return true, nil
}

// removeVolume deletes a volume, which the keeper lets go of first.
func (d *Driver) removeVolume(ctx context.Context, name string) error {
	if ok, err := d.volumeExists(ctx, name); err != nil || !ok {
		return err
	}
	d.keeperMu.Lock()
	defer d.keeperMu.Unlock()
	if err := d.syncKeeper(ctx, name); err != nil {
		return err
	}
	vctx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	if err := d.cli.VolumeRemove(vctx, name, true); err != nil && !cerrdefs.IsNotFound(err) {
		return d.classify(fmt.Errorf("remove volume %s: %w", name, err))
	}
	return nil
}

// keepVolumes makes the keeper hold every volume there is now.
func (d *Driver) keepVolumes(ctx context.Context) error {
	d.keeperMu.Lock()
	defer d.keeperMu.Unlock()
	return d.syncKeeper(ctx, "")
}

// checkKeeper is keepVolumes for the drift check, which must not fail or repeat for each resource.
func (d *Driver) checkKeeper(ctx context.Context) {
	d.keeperMu.Lock()
	defer d.keeperMu.Unlock()
	if time.Since(d.keeperChecked) < keeperEvery {
		return
	}
	d.keeperChecked = time.Now()
	if err := d.syncKeeper(ctx, ""); err != nil && ctx.Err() == nil {
		d.log.Warn("the keeper of volumes couldn't be updated; volumes nothing uses aren't protected from docker volume prune", "error", err)
	}
}

// syncKeeper makes the keeper mount every managed volume but without. The new one runs before the old one
// goes, so every volume stays held.
func (d *Driver) syncKeeper(ctx context.Context, without string) error {
	lctx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	list, err := d.cli.VolumeList(lctx, volume.ListOptions{Filters: filters.NewArgs(filters.Arg("label", LabelManaged+"=true"))})
	if err != nil {
		return d.classify(fmt.Errorf("list volumes: %w", err))
	}
	var names []string
	for _, v := range list.Volumes {
		if v.Name != without {
			names = append(names, v.Name)
		}
	}
	slices.Sort(names)
	sum := sha256.Sum256([]byte(d.opts.ProbeImage + "\n" + strings.Join(names, "\n")))
	want := keeperPrefix + hex.EncodeToString(sum[:6])
	cs, err := d.cli.ContainerList(lctx, container.ListOptions{All: true, Filters: filters.NewArgs(filters.Arg("name", "^/"+keeperPrefix))})
	if err != nil {
		return d.classify(fmt.Errorf("list the keeper: %w", err))
	}
	running := false
	for _, c := range cs {
		running = running || strings.TrimPrefix(firstName(c.Names), "/") == want && c.State == "running"
	}
	if len(names) > 0 && !running {
		if err := d.remove(ctx, want); err != nil { // one that stopped
			return err
		}
		if err := d.startKeeper(ctx, want, names); err != nil {
			return err
		}
	}
	for _, c := range cs {
		if name := strings.TrimPrefix(firstName(c.Names), "/"); name != want || len(names) == 0 {
			if err := d.remove(ctx, c.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *Driver) startKeeper(ctx context.Context, name string, volumes []string) error {
	if err := d.ensureImage(ctx, d.opts.ProbeImage, false); err != nil {
		return err
	}
	cfg := &container.Config{Image: d.opts.ProbeImage, Cmd: []string{"sleep", "2147483647"}, User: "65534:65534",
		Labels: map[string]string{LabelManaged: "true", LabelKind: "system"}}
	pids := int64(16)
	host := &container.HostConfig{RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyUnlessStopped}, NetworkMode: "none",
		CapDrop: []string{"ALL"}, SecurityOpt: []string{noNewPrivileges}, ReadonlyRootfs: true,
		Resources: container.Resources{Memory: 16 << 20, PidsLimit: &pids}}
	for _, v := range volumes {
		host.Mounts = append(host.Mounts, mount.Mount{Type: mount.TypeVolume, Source: v, Target: "/volumes/" + v, ReadOnly: true,
			VolumeOptions: &mount.VolumeOptions{NoCopy: true}})
	}
	cctx, cancel := context.WithTimeout(ctx, stepTimeout)
	defer cancel()
	if _, err := d.cli.ContainerCreate(cctx, cfg, host, nil, nil, name); err != nil && !strings.Contains(err.Error(), "already in use") {
		return d.classify(fmt.Errorf("create the keeper of volumes: %w", err))
	}
	if err := d.cli.ContainerStart(cctx, name, container.StartOptions{}); err != nil {
		return d.classify(fmt.Errorf("start the keeper of volumes: %w", err))
	}
	return nil
}

// dataVolume makes a resource's data volume, or refuses when it had data and is gone (ADR-071).
func (d *Driver) dataVolume(ctx context.Context, in engine.EnsureInput, name string) error {
	if in.HasData {
		if ok, err := d.volumeExists(ctx, name); err != nil {
			return err
		} else if !ok {
			return engine.DataGone(in.Resource)
		}
	}
	return d.createVolume(ctx, name, map[string]string{LabelResourceID: in.Resource.ID})
}
