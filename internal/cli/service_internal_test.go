package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/enclavestack/platform/internal/agent"
)

// Installing the server writes a service with its flags, again replaces it, and uninstalling leaves the data (HOM-01).
func TestServerInstall(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("launchd or systemd")
	}
	home, data := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	var ran [][]string
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		a := &app{io: IO{In: strings.NewReader(""), Out: &out, Err: &out, Getenv: func(k string) string {
			return map[string]string{"DOCKER_HOST": "unix:///x/docker.sock"}[k]
		}}, runTool: func(args []string) error { ran = append(ran, args); return nil }}
		cmd := a.serverCmd()
		cmd.SetArgs(args)
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		err := cmd.ExecuteContext(context.Background())
		return out.String(), err
	}
	if _, err := run("uninstall"); err == nil {
		t.Error("nothing is installed yet")
	}
	if _, err := run("install", "--data-dir", data); err == nil || !strings.Contains(err.Error(), "finish the setup") || len(ran) != 0 {
		t.Errorf("before setup: %v %v", err, ran)
	}
	db := filepath.Join(data, "enclave.db")
	if err := os.WriteFile(db, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := run("install", "--data-dir", data, "--keep-awake"); err != nil {
		t.Fatal(err, out)
	}
	u, err := (&app{}).unit(agent.Service{Name: "server"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(u.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--data-dir=" + data, "--keep-awake=true", "unix:///x/docker.sock"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %s in\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "--listen") {
		t.Error("flags that weren't given keep following the defaults")
	}
	if out, err := run("install", "--data-dir", data); err != nil {
		t.Fatal(err, out)
	}
	if b, _ := os.ReadFile(u.Path); strings.Contains(string(b), "keep-awake") {
		t.Error("the second install didn't replace the flags")
	}
	if out, err := run("uninstall"); err != nil {
		t.Fatal(err, out)
	}
	if want := [][]string{u.Enable, u.Disable, u.Enable, u.Disable}; !slices.EqualFunc(ran, want, slices.Equal) {
		t.Errorf("ran %v, want %v", ran, want)
	}
	if _, err := os.Stat(u.Path); err == nil {
		t.Error("the service is still there")
	}
	if _, err := os.Stat(db); err != nil {
		t.Error("uninstall took the data")
	}
}

// The helper that keeps the computer awake ends with the process it is for (HOM-02).
func TestKeepAwake(t *testing.T) {
	if _, err := keepAwakeCommand("windows", 1); err == nil {
		t.Error("windows")
	}
	if args, err := keepAwakeCommand("linux", 7); err != nil || args[0] != "systemd-inhibit" || !slices.Contains(args, "--pid=7") {
		t.Errorf("linux: %v %v", args, err)
	}
	if runtime.GOOS != "darwin" {
		t.Skip("caffeinate is macOS's")
	}
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	held := exec.CommandContext(ctx, "sleep", "19")
	if err := held.Start(); err != nil {
		t.Fatal(err)
	}
	args, err := keepAwakeCommand("darwin", held.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	awake := exec.CommandContext(ctx, args[0], args[1:]...)
	if err := awake.Start(); err != nil {
		t.Fatal(err)
	}
	_ = held.Process.Kill()
	_ = held.Wait()
	if err := awake.Wait(); err != nil || ctx.Err() != nil {
		t.Errorf("caffeinate outlived the server: %v %v", err, ctx.Err())
	}
}
