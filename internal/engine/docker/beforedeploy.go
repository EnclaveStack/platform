package docker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/docker/docker/api/types/container"

	"github.com/enclavestack/platform/internal/engine"
	"github.com/enclavestack/platform/pkg/api"
)

// kindBeforeDeploy labels an app's before-deploy container, so it's never taken for a revision (ADR-063).
const kindBeforeDeploy = "before-deploy"

// beforeDeploy runs an app's before-deploy command to its end in a container of the new image, with the
// app's environment, network, volumes and memory. Nothing serving has been touched yet. A command that
// fails or runs out of time is a permanent error; an interrupted one runs again with the next attempt.
func (d *Driver) beforeDeploy(ctx context.Context, in engine.EnsureInput, spec api.AppSpec, p plan, report engine.Reporter) error {
	name := "es-before-" + in.Resource.ID
	if err := d.remove(ctx, name); err != nil { // an interrupted deploy's, even if the command is gone now
		return err
	}
	b := spec.BeforeDeploy
	if b == nil {
		return nil
	}
	image := p.image
	if b.Image != "" {
		if err := d.ensurePrivateImage(ctx, b.Image, in.Recreate, in.Registry); err != nil {
			return err
		}
		image = b.Image
	}
	cfg := &container.Config{Image: image, Env: p.env, Cmd: b.Command,
		Labels: map[string]string{LabelManaged: "true", LabelResourceID: in.Resource.ID, LabelKind: kindBeforeDeploy, LabelRun: name}}
	// As a job's run: no restart policy, no published port, never privileged, no host mounts (L3-006 §2).
	host := &container.HostConfig{Resources: d.appLimits(ctx, p.memoryMiB, p.cpus), Mounts: volumeMounts(p.mounts)}
	restrict(host, p.dockerPerms)
	netCfg, err := d.endpoint(ctx, p.placement, nil)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, stepTimeout)
	_, err = d.cli.ContainerCreate(cctx, cfg, host, netCfg, nil, name)
	cancel()
	if err != nil {
		return d.classify(fmt.Errorf("create the before-deploy container: %w", err))
	}
	engine.Event(report, "before_deploy_started", "The before-deploy command started.")
	engine.Note(report, "Running the before-deploy command.")
	if err := d.start(ctx, name); err != nil {
		_ = d.remove(context.WithoutCancel(ctx), name)
		return err
	}
	// Its own firewall rules, and those of what it connects to. A command that already ended needs none.
	if err := errors.Join(d.applyToNew(ctx, in, name), started(ctx, in)); err != nil && d.stillRunning(ctx, name) == nil {
		_ = d.remove(context.WithoutCancel(ctx), name)
		return err
	}
	timeout := time.Duration(b.TimeoutSeconds) * time.Second
	res, err := d.WaitJob(ctx, name, timeout)
	if err != nil {
		return err
	}
	var msg string
	switch {
	case res.TimedOut:
		msg = fmt.Sprintf("The before-deploy command didn't finish in %s.", timeout)
	case res.ExitCode != 0:
		msg = fmt.Sprintf("The before-deploy command exited with code %d.", res.ExitCode)
	default:
		engine.Event(report, "before_deploy_succeeded", "The before-deploy command succeeded.")
		return nil
	}
	engine.Event(report, "before_deploy_failed", msg)
	return engine.Permanent(errors.New(msg + " Last output: " + lastLines(res.Output, 5) + "."))
}

// lastLines joins the last n lines of a command's output into one.
func lastLines(out []byte, n int) string {
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return "(no output)"
	}
	return strings.Join(lines[max(0, len(lines)-n):], " | ")
}
