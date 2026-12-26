package docker

import (
	"context"
	"net"
	"testing"
)

func TestListeningSeesOtherPrograms(t *testing.T) {
	for _, bind := range []string{"127.0.0.1", "0.0.0.0"} {
		l, err := net.Listen("tcp", net.JoinHostPort(bind, "0"))
		if err != nil {
			t.Fatal(err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		for _, ask := range []string{"127.0.0.1", "0.0.0.0"} {
			if !listening(context.Background(), ask, port) {
				t.Errorf("a program on %s:%d isn't seen from %s", bind, port, ask)
			}
		}
		l.Close()
		if listening(context.Background(), "127.0.0.1", port) {
			t.Errorf("port %d is free and reads as taken", port)
		}
	}
}
