package docker

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// shortDir is a folder whose sockets fit in macOS's 104 characters.
func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "es")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d) })
	return d
}

// engineAt answers Docker's ping on a socket and says which engine it is.
func engineAt(t *testing.T, socket, name string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(socket), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Api-Version", "1.47")
		w.Header().Set("Ostype", name)
	})}
	go func() { _ = s.Serve(l) }()
	t.Cleanup(func() { _ = s.Close() })
}

func TestEngineSockets(t *testing.T) {
	env := map[string]string{"XDG_RUNTIME_DIR": "/run/user/1000", "COLIMA_HOME": "/c"}
	got := engineSockets("/h", func(k string) string { return env[k] })
	if got[0] != defaultSocket {
		t.Errorf("the usual socket isn't first: %v", got)
	}
	for _, want := range []string{"/run/user/1000/docker.sock", "/c/default/docker.sock", "/h/.docker/run/docker.sock", "/h/.colima/default/docker.sock", "/h/.config/colima/default/docker.sock"} {
		if !slices.Contains(got, want) {
			t.Errorf("%s is missing from %v", want, got)
		}
	}
	if got := engineSockets("", func(string) string { return "" }); !slices.Equal(got, []string{defaultSocket}) {
		t.Errorf("without a home folder: %v", got)
	}
}

// Colima's engine is found without DOCKER_HOST, also when it starts after EnclaveStack, and a socket file
// that nobody listens on is passed over.
func TestFindsColimaOnceItRuns(t *testing.T) {
	if _, err := net.Dial("unix", defaultSocket); err == nil {
		t.Skip("a Docker Engine answers at the usual socket of this computer")
	}
	home := shortDir(t)
	t.Setenv("HOME", home)
	for _, k := range []string{"DOCKER_HOST", "XDG_RUNTIME_DIR", "COLIMA_HOME"} {
		t.Setenv(k, "")
	}
	stale := filepath.Join(home, ".docker", "run", "docker.sock")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close()

	d, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Ping(context.Background()); err == nil {
		t.Fatal("an engine answered before one ran")
	}
	engineAt(t, filepath.Join(home, ".colima", "default", "docker.sock"), "colima")
	p, err := d.cli.Ping(context.Background())
	if err != nil || p.OSType != "colima" {
		t.Fatalf("Colima's engine: %+v %v", p, err)
	}
}

func TestDockerHostWins(t *testing.T) {
	home := shortDir(t)
	t.Setenv("HOME", home)
	engineAt(t, filepath.Join(home, ".colima", "default", "docker.sock"), "colima")
	engineAt(t, filepath.Join(home, "chosen.sock"), "chosen")
	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(home, "chosen.sock"))
	d, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	if p, err := d.cli.Ping(context.Background()); err != nil || p.OSType != "chosen" {
		t.Fatalf("DOCKER_HOST's engine: %+v %v", p, err)
	}
}

func TestInVM(t *testing.T) {
	if !inVM("Docker Desktop") {
		t.Error("Docker Desktop runs in a VM")
	}
	if got := inVM("Ubuntu 24.04.4 LTS"); got != (runtime.GOOS == "darwin") { // Colima says this on a Mac
		t.Errorf("an engine that calls itself Ubuntu, on %s: %v", runtime.GOOS, got)
	}
}
