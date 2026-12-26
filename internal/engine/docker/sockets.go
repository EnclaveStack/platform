package docker

import (
	"context"
	"net"
	"path/filepath"
	"runtime"
	"strings"
)

// defaultSocket is where Docker listens on Linux, and on a Mac when Docker Desktop may put a link there.
const defaultSocket = "/var/run/docker.sock"

// engineSockets lists where a Docker Engine may listen when DOCKER_HOST doesn't say, first choice first: the
// usual place, then where Docker Desktop, Colima, OrbStack and Rancher Desktop put theirs for one user, and
// Docker without root on Linux.
func engineSockets(home string, getenv func(string) string) []string {
	s := []string{defaultSocket}
	if d := getenv("XDG_RUNTIME_DIR"); d != "" {
		s = append(s, filepath.Join(d, "docker.sock"))
	}
	if d := getenv("COLIMA_HOME"); d != "" {
		s = append(s, filepath.Join(d, "default", "docker.sock"))
	}
	if home == "" {
		return s
	}
	return append(s,
		filepath.Join(home, ".docker", "run", "docker.sock"),
		filepath.Join(home, ".colima", "default", "docker.sock"),
		filepath.Join(home, ".config", "colima", "default", "docker.sock"),
		filepath.Join(home, ".orbstack", "run", "docker.sock"),
		filepath.Join(home, ".rd", "docker.sock"))
}

// dialFirst connects to the first of sockets that answers. It looks again for every connection, because
// EnclaveStack may start before Docker does, as after a login. When none answers, the first one's error is
// the one to show.
func dialFirst(sockets []string) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		var first error
		for _, s := range sockets {
			c, err := (&net.Dialer{}).DialContext(ctx, "unix", s)
			if err == nil {
				return c, nil
			}
			if first == nil {
				first = err
			}
		}
		return nil, first
	}
}

// inVM reports whether containers reach this computer at its own loopback: Docker on a Mac always runs in a
// VM that forwards host.docker.internal there (Docker Desktop and Colima both do), and so does Docker Desktop
// on Linux.
func inVM(operatingSystem string) bool {
	return runtime.GOOS == "darwin" || strings.Contains(operatingSystem, "Docker Desktop")
}
