package agent

import (
	"fmt"
	"html"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ServiceUnit is what installs the agent (MCH-12) or the server (HOM-01) as a service that starts with the
// computer: a systemd user unit on Linux, a launchd agent on macOS. Path is where it goes under home, Enable
// the command that starts it now and at every login.
type ServiceUnit struct {
	Path    string
	Content string
	Enable  []string
	Disable []string // stops it, now and for later
}

// StableExecutable is the path a service should start for the program at exe. Homebrew runs a formula from
// a versioned folder (<prefix>/Cellar/enclave/X.Y.Z/bin/enclave) that the next upgrade deletes, so a service
// naming it would stop starting; Homebrew's <prefix>/opt/enclave link always points at the installed version
// (ADR-054). Any other path is returned as it is.
func StableExecutable(exe string) string {
	bin := filepath.Dir(exe)
	version := filepath.Dir(bin)
	formula := filepath.Dir(version)
	cellar := filepath.Dir(formula)
	if filepath.Base(bin) != "bin" || filepath.Base(cellar) != "Cellar" {
		return exe
	}
	opt := filepath.Join(filepath.Dir(cellar), "opt", filepath.Base(formula), "bin", filepath.Base(exe))
	if _, err := os.Stat(opt); err != nil {
		return exe
	}
	return opt
}

// Service is a part of EnclaveStack that starts with the computer.
type Service struct {
	Name string            // agent or server
	Args []string          // of the enclave program
	Env  map[string]string // what the program needs from the shell it was installed from
	Log  string            // where launchd writes its log; systemd keeps its own
}

// Unit renders the agent's service for goos, running exe with the agent's state directory.
func Unit(goos, home, exe, stateDir string) (ServiceUnit, error) {
	return Service{Name: "agent", Args: []string{"agent", "run", "--state-dir", stateDir}, Log: filepath.Join(stateDir, "agent.log")}.Unit(goos, home, exe)
}

// Unit renders the service for goos, running exe.
func (s Service) Unit(goos, home, exe string) (ServiceUnit, error) {
	switch goos {
	case "linux":
		unit := "enclave-" + s.Name + ".service"
		quoted := []string{systemdQuote(exe)}
		for _, a := range s.Args {
			quoted = append(quoted, systemdQuote(a))
		}
		var env strings.Builder
		for _, k := range slices.Sorted(maps.Keys(s.Env)) {
			fmt.Fprintf(&env, "Environment=%s\n", systemdQuote(k+"="+s.Env[k]))
		}
		return ServiceUnit{
			Path: filepath.Join(home, ".config", "systemd", "user", unit),
			Content: fmt.Sprintf(`[Unit]
Description=EnclaveStack %s
After=network-online.target docker.service

[Service]
%sExecStart=%s
Restart=always
RestartSec=5
# QEMU runs in its own session; stopping EnclaveStack mustn't stop the VMs (L4-001 v0.5).
KillMode=process

[Install]
WantedBy=default.target
`, s.Name, env.String(), strings.Join(quoted, " ")),
			Enable:  []string{"systemctl", "--user", "enable", "--now", unit},
			Disable: []string{"systemctl", "--user", "disable", "--now", unit},
		}, nil
	case "darwin":
		label := "com.enclavestack." + s.Name
		path := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
		var args, env strings.Builder
		for _, a := range append([]string{exe}, s.Args...) {
			fmt.Fprintf(&args, "<string>%s</string>", html.EscapeString(a))
		}
		if len(s.Env) > 0 {
			env.WriteString("  <key>EnvironmentVariables</key>\n  <dict>")
			for _, k := range slices.Sorted(maps.Keys(s.Env)) {
				fmt.Fprintf(&env, "<key>%s</key><string>%s</string>", html.EscapeString(k), html.EscapeString(s.Env[k]))
			}
			env.WriteString("</dict>\n")
		}
		return ServiceUnit{
			Path: path,
			Content: fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key>
  <array>%s</array>
%s  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>AbandonProcessGroup</key><true/>
  <key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`, label, args.String(), env.String(), html.EscapeString(s.Log)),
			Enable:  []string{"launchctl", "load", "-w", path},
			Disable: []string{"launchctl", "unload", "-w", path},
		}, nil
	}
	return ServiceUnit{}, fmt.Errorf("installing the %s as a service works on Linux and macOS, not %s; run it under your own service manager", s.Name, goos)
}

// systemdQuote writes one word of a unit file: % and $ mean something to systemd, and so do spaces and quotes.
func systemdQuote(w string) string {
	w = strings.NewReplacer("%", "%%", "$", "$$").Replace(w)
	if !strings.ContainsAny(w, " \t\"'\\;") {
		return w
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(w) + `"`
}
