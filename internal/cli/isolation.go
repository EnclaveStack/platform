package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/enclavestack/platform/pkg/api"
	"github.com/enclavestack/platform/pkg/client"
)

// Limits, missing data and the memory warning (L2-018 CLI-79 – CLI-81).

// limitFlags are shared by apps, jobs and functions.
type limitFlags struct {
	cpus        float64
	dockerPerms bool
}

func (f *limitFlags) bind(cmd *cobra.Command) {
	cmd.Flags().Float64Var(&f.cpus, "cpus", 0, "most processors each container may use, 0.1–64 (0: no limit)")
	cmd.Flags().BoolVar(&f.dockerPerms, "docker-permissions", false, "keep Docker's default permissions, for an image that uses sudo")
}

func (f *limitFlags) limits() api.ContainerLimits {
	return api.ContainerLimits{CPUs: f.cpus, DockerPermissions: f.dockerPerms}
}

// patch adds the changed flags; 0 and false clear.
func (f *limitFlags) patch(changed func(string) bool, patch map[string]any) {
	if changed("cpus") {
		patch["cpus"] = f.cpus
	}
	if changed("docker-permissions") {
		patch["dockerPermissions"] = f.dockerPerms
	}
}

func (a *app) startEmptyCmd() *cobra.Command {
	var yes, wait bool
	cmd := &cobra.Command{
		Use: "start-empty KIND NAME", Short: "Make a resource again without its data, after the data was lost", Args: cobra.ExactArgs(2),
		Long: "Make a database, cache, search service, volume or bucket again without its data.\n\n" +
			"EnclaveStack never does this by itself: a resource whose data has disappeared fails and waits. If you have a\n" +
			"backup, restore it instead. All buckets of a machine share one volume, so for a bucket this covers them all.",
		RunE: func(cmd *cobra.Command, args []string) error {
			kind, err := parseKind(args[0])
			if err != nil {
				return err
			}
			what := fmt.Sprintf("the %s %s", kind, args[1])
			if kind == api.KindBucket {
				what = "every bucket on this machine"
			}
			if err := a.confirm("Start "+what+" empty? What was in there is not brought back.", yes); err != nil {
				return err
			}
			return a.action(cmd.Context(), kind, args[1], api.ActionStartEmpty, wait)
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "don't ask for confirmation")
	cmd.Flags().BoolVar(&wait, "wait", false, "wait until ready")
	return cmd
}

// placedWait is how long the memory warning waits for a new resource to get its machine.
const placedWait = 3 * time.Second

// placed waits until the server has given a new resource its machine: before that, its memory counts nowhere.
// It gives up when nothing fits (the message says so) or after placedWait; the warning is only a hint.
func (a *app) placed(ctx context.Context, c *client.Client, r api.Resource) {
	ctx, cancel := context.WithTimeout(ctx, placedWait)
	defer cancel()
	for r.Status.Phase == api.PhasePending && r.Status.Message == "" {
		select {
		case <-ctx.Done():
			return
		case <-time.After(100 * time.Millisecond):
		}
		var err error
		if r, err = c.GetResource(ctx, r.ID); err != nil {
			return
		}
	}
}

// warnMemory says which machines promise more memory than they have (LIM-06). It is a hint: what can't be
// asked isn't reported.
func (a *app) warnMemory(ctx context.Context, c *client.Client) {
	machines, err := c.ListMachines(ctx)
	if err != nil {
		return
	}
	for _, m := range machines {
		if m.MemoryTotalBytes > 0 && m.MemoryReservedBytes > m.MemoryTotalBytes {
			fmt.Fprintf(a.io.Err, "Note: %s promises %s of memory and has %s. If its apps use all of theirs at once, some will be stopped. "+
				"Lower --memory, or give Docker more.\n", m.Name, mib(m.MemoryReservedBytes), mib(m.MemoryTotalBytes))
		}
	}
}
