package docker

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// portWait is how long a taken port may stay taken: what forwards ports into Docker's VM on a Mac lets go
// of a removed container's a moment later.
const portWait = 5 * time.Second

// takenPort returns the first of ports that another program on this machine listens on at addr, or 0. Docker
// on a Mac runs in a VM: Colima's can't see the Mac's own programs, starts the container anyway, and the
// port never reaches it. Only ports whose container isn't running may be asked about.
func (d *Driver) takenPort(ctx context.Context, addr string, ports ...int) int {
	if h := d.cli.DaemonHost(); !strings.HasPrefix(h, "unix:") && !strings.HasPrefix(h, "npipe:") {
		return 0 // another computer's ports
	}
	deadline := time.Now().Add(portWait)
	for {
		i := slices.IndexFunc(ports, func(p int) bool { return listening(ctx, addr, p) })
		if i < 0 {
			return 0
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return ports[i]
		}
		select {
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// listening asks both ways: macOS lets a program take 127.0.0.1:80 while another has *:80, and a program
// that isn't answering yet still holds its port. No permission to listen says nothing about the port.
func listening(ctx context.Context, addr string, port int) bool {
	p, to := strconv.Itoa(port), addr
	if ip := net.ParseIP(addr); ip == nil || ip.IsUnspecified() {
		to = "127.0.0.1"
	}
	if c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(to, p)); err == nil {
		c.Close()
		return true
	}
	l, err := net.Listen("tcp", net.JoinHostPort(addr, p))
	if err != nil {
		return errors.Is(err, syscall.EADDRINUSE)
	}
	l.Close()
	return false
}
