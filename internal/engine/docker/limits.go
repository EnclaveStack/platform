package docker

import (
	"context"

	"github.com/docker/docker/api/types/container"
)

// What a container may use and do (ADR-069).

const (
	noNewPrivileges = "no-new-privileges:true"
	// CPU weights matter only while the processor is full: a database gets twice an app's share.
	appCPUWeight  = 1024
	dataCPUWeight = 2048
	// Processes and threads together, as the kernel counts them.
	appPidsLimit  = 2048
	dataPidsLimit = 8192
)

// droppedCapabilities are Docker's defaults that no ordinary app needs: forging packets, making device files,
// and changing capabilities.
var droppedCapabilities = []string{"NET_RAW", "MKNOD", "SETFCAP", "SETPCAP"}

// restrict takes permissions away from a container. With docker, it keeps those Docker gives by default.
func restrict(host *container.HostConfig, docker bool) {
	if docker {
		return
	}
	host.SecurityOpt = append(host.SecurityOpt, noNewPrivileges)
	host.CapDrop = append(host.CapDrop, droppedCapabilities...)
}

// appLimits are the limits of an app's, job's or function's container. cpus 0 is no limit.
func (d *Driver) appLimits(ctx context.Context, memoryMiB int, cpus float64) container.Resources {
	pids := int64(appPidsLimit)
	return container.Resources{Memory: int64(memoryMiB) << 20, CPUShares: appCPUWeight, PidsLimit: &pids, NanoCPUs: d.nanoCPUs(ctx, cpus)}
}

// dataLimits are those of a data service or one of EnclaveStack's own.
func dataLimits(memoryMiB int) container.Resources {
	pids := int64(dataPidsLimit)
	return container.Resources{Memory: int64(memoryMiB) << 20, CPUShares: dataCPUWeight, PidsLimit: &pids}
}

// nanoCPUs is a CPU limit as Docker takes it. Docker refuses one above the processors it has, so a limit
// written for a larger machine becomes all of this one.
func (d *Driver) nanoCPUs(ctx context.Context, cpus float64) int64 {
	if cpus <= 0 {
		return 0
	}
	if info, err := d.Info(ctx); err == nil && info.CPUs > 0 {
		cpus = min(cpus, float64(info.CPUs))
	}
	return int64(cpus*1000+0.5) * 1e6
}
