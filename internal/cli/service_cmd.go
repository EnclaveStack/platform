package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/enclavestack/platform/internal/agent"
	"github.com/enclavestack/platform/internal/server"
)

// A server that stays on: installed as a service, and keeping the computer awake (HOM-01, HOM-02).

func (a *app) serverInstallCmd() *cobra.Command {
	var cfg server.Config
	var logFormat, setupCodeFile string
	cmd := &cobra.Command{
		Use: "install", Short: "Run the server as a service that starts when you log in", Args: cobra.NoArgs,
		Long: "Installs `enclave server` as a service (launchd or systemd) that starts now and at every login, and again if it\n" +
			"stops. It takes the flags of `enclave server` and runs with them. Run `enclave server` once first and finish the\n" +
			"setup in the console, then stop it. Running install again replaces the flags.\n\n" +
			"  enclave server install --keep-awake",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := os.Stat(filepath.Join(cfg.DataDir, "enclave.db")); err != nil {
				return usagef("%s holds no EnclaveStack yet. Run `enclave server` once, finish the setup in the console, stop it, and install it then", cfg.DataDir)
			}
			s, err := serverService(cmd.LocalFlags(), cfg.DataDir, a.io.Getenv("DOCKER_HOST"))
			if err != nil {
				return err
			}
			return a.installService(s)
		},
	}
	a.serverFlags(cmd, &cfg, &logFormat, &setupCodeFile)
	return cmd
}

func (a *app) serverUninstallCmd() *cobra.Command {
	return &cobra.Command{
		Use: "uninstall", Short: "Stop the server's service and don't start it again; its data stays", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			u, err := a.unit(agent.Service{Name: "server"})
			if err != nil {
				return err
			}
			if _, err := os.Stat(u.Path); errors.Is(err, os.ErrNotExist) {
				return usagef("the server isn't installed as a service")
			}
			if err := a.runTool(u.Disable); err != nil {
				return err
			}
			if err := os.Remove(u.Path); err != nil {
				return err
			}
			fmt.Fprintf(a.io.Out, "Removed the server's service (%s). Its data and containers are untouched.\n", u.Path)
			return nil
		},
	}
}

// serverService is `enclave server` with the flags that were given. Folders become absolute, because a service
// starts in another one, and DOCKER_HOST goes along: a service doesn't see the shell's.
func serverService(flags *pflag.FlagSet, dataDir, dockerHost string) (agent.Service, error) {
	dir, err := filepath.Abs(dataDir)
	if err != nil {
		return agent.Service{}, err
	}
	s := agent.Service{Name: "server", Args: []string{"server"}, Log: filepath.Join(dir, "server.log")}
	flags.VisitAll(func(f *pflag.Flag) {
		if !f.Changed {
			return
		}
		v := f.Value.String()
		if slices.Contains([]string{"data-dir", "console-dir", "qemu", "acme-root", "setup-code-file"}, f.Name) && v != "" {
			if abs, aerr := filepath.Abs(v); aerr != nil {
				err = aerr
			} else {
				v = abs
			}
		}
		s.Args = append(s.Args, "--"+f.Name+"="+v)
	})
	if dockerHost != "" {
		s.Env = map[string]string{"DOCKER_HOST": dockerHost}
	}
	return s, err
}

func (a *app) unit(s agent.Service) (agent.ServiceUnit, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return agent.ServiceUnit{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return agent.ServiceUnit{}, err
	}
	return s.Unit(runtime.GOOS, home, agent.StableExecutable(exe))
}

// installService writes a service, replacing an earlier one, and starts it.
func (a *app) installService(s agent.Service) error {
	u, err := a.unit(s)
	if err != nil {
		return err
	}
	if _, err := os.Stat(u.Path); err == nil {
		if err := a.runTool(u.Disable); err != nil { // it runs with the old flags until it is stopped
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(u.Path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(u.Path, []byte(u.Content), 0o600); err != nil {
		return err
	}
	if err := a.runTool(u.Enable); err != nil {
		return fmt.Errorf("wrote %s, but %w", u.Path, err)
	}
	fmt.Fprintf(a.io.Out, "Installed the %s as a service (%s); it starts now and whenever you log in.\n", s.Name, u.Path)
	if runtime.GOOS == "linux" {
		fmt.Fprintln(a.io.Out, "To start it with the computer, before anyone logs in: loginctl enable-linger")
	}
	return nil
}

// runCommand runs launchctl or systemctl.
func runCommand(args []string) error {
	out, err := exec.Command(args[0], args[1:]...).CombinedOutput() //nolint:gosec // our own service's commands
	if err != nil {
		return fmt.Errorf("`%s` failed: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// keepAwakeCommand is what keeps goos from sleeping while the process pid runs. The screen may still go dark.
func keepAwakeCommand(goos string, pid int) ([]string, error) {
	switch goos {
	case "darwin":
		return []string{"/usr/bin/caffeinate", "-i", "-s", "-w", strconv.Itoa(pid)}, nil
	case "linux":
		return []string{"systemd-inhibit", "--what=idle:sleep", "--who=EnclaveStack", "--why=It serves apps", "tail", "--pid=" + strconv.Itoa(pid), "-f", "/dev/null"}, nil
	}
	return nil, usagef("--keep-awake works on macOS and Linux, not %s", goos)
}

// keepAwake holds the computer awake until ctx ends.
func keepAwake(ctx context.Context) error {
	args, err := keepAwakeCommand(runtime.GOOS, os.Getpid())
	if err != nil {
		return err
	}
	c := exec.CommandContext(ctx, args[0], args[1:]...) //nolint:gosec // fixed above
	if err := c.Start(); err != nil {
		return fmt.Errorf("keeping the computer awake: %w", err)
	}
	go func() { _ = c.Wait() }()
	return nil
}
