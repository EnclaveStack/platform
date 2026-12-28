package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A service installed from Homebrew names the opt link, which survives `brew upgrade` (ADR-054).
func TestStableExecutable(t *testing.T) {
	prefix := t.TempDir()
	cellar := filepath.Join(prefix, "Cellar", "enclave", "0.9.0", "bin", "enclave")
	opt := filepath.Join(prefix, "opt", "enclave", "bin", "enclave")
	for _, p := range []string{cellar, opt} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := StableExecutable(cellar); got != opt {
		t.Errorf("StableExecutable(%s) = %s, want %s", cellar, got, opt)
	}
	u, err := Unit("darwin", t.TempDir(), StableExecutable(cellar), "/state")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(u.Content, "Cellar") || !strings.Contains(u.Content, opt) {
		t.Errorf("the launchd agent names a versioned folder:\n%s", u.Content)
	}

	// Anything that isn't a Homebrew Cellar path, or has no opt link, is kept as it is.
	for _, exe := range []string{
		"/usr/local/bin/enclave",
		filepath.Join(prefix, "build", "enclave"),
		filepath.Join(t.TempDir(), "Cellar", "enclave", "0.9.0", "bin", "enclave"), // no opt link beside it
		filepath.Join(prefix, "Cellar", "enclave", "0.9.0", "libexec", "enclave"),
	} {
		if got := StableExecutable(exe); got != exe {
			t.Errorf("StableExecutable(%s) = %s, want it unchanged", exe, got)
		}
	}
}

// The server's service gets its flags and Docker's address, whatever is in them (HOM-01).
func TestServerService(t *testing.T) {
	s := Service{Name: "server", Args: []string{"server", "--data-dir=/a b/100%", "--console-url=https://x.test/?a=1&b=2"},
		Env: map[string]string{"DOCKER_HOST": "unix:///Users/me/.colima/docker.sock"}, Log: "/a b/server.log"}
	mac, err := s.Unit("darwin", "/home/me", "/opt/enclave")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<array><string>/opt/enclave</string><string>server</string><string>--data-dir=/a b/100%</string><string>--console-url=https://x.test/?a=1&amp;b=2</string></array>",
		"<key>EnvironmentVariables</key>\n  <dict><key>DOCKER_HOST</key><string>unix:///Users/me/.colima/docker.sock</string></dict>",
		"<string>com.enclavestack.server</string>", "<string>/a b/server.log</string>",
	} {
		if !strings.Contains(mac.Content, want) {
			t.Errorf("launchd: no %s in\n%s", want, mac.Content)
		}
	}
	if path := "/home/me/Library/LaunchAgents/com.enclavestack.server.plist"; mac.Path != path || mac.Disable[len(mac.Disable)-1] != path {
		t.Errorf("launchd: %s %v", mac.Path, mac.Disable)
	}
	linux, err := s.Unit("linux", "/home/me", "/opt/enclave")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`ExecStart=/opt/enclave server "--data-dir=/a b/100%%" --console-url=https://x.test/?a=1&b=2` + "\n", "Environment=DOCKER_HOST=unix:///Users/me/.colima/docker.sock\n"} {
		if !strings.Contains(linux.Content, want) {
			t.Errorf("systemd: no %s in\n%s", want, linux.Content)
		}
	}
	if _, err := s.Unit("windows", "/", "/x"); err == nil {
		t.Error("windows has neither")
	}
}
