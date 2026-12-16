package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"syscall"

	"github.com/iamnikolie/zmina/internal/crew"
)

// The cockpit (zmina ui) this node runs: its record, its version, the addresses it serves.

func CockpitStatePath() string { return crew.ExpandHome("~/.zmina/ui.json") }

type Cockpit struct {
	URL     string `json:"url"`
	PID     int    `json:"pid"`
	Handoff string `json:"handoff"`
	// Version is the cockpit's zmina version: it serves that one's code until it is started again.
	Version string `json:"version,omitempty"`
}

func RecordedCockpit() (Cockpit, bool) {
	var r Cockpit

	raw, err := os.ReadFile(CockpitStatePath())
	if err != nil || json.Unmarshal(raw, &r) != nil || r.URL == "" || r.Handoff == "" {
		return Cockpit{}, false
	}

	// The handoff secret goes only to a cockpit still running, at an address of this machine.
	if !Alive(r.PID) || !LocalURL(r.URL) {
		return Cockpit{}, false
	}

	return r, true
}

// CockpitSkew is what to say of a running cockpit of another version than this zmina's (this).
func CockpitSkew(r Cockpit, this string) string {
	was := r.Version
	if was == "" {
		was = "an earlier version"
	}

	return fmt.Sprintf("zmina ui (pid %d) runs %s, this zmina is %s: stop it and run zmina ui again to serve "+
		"this one", r.PID, was, this)
}

// NoteCockpitSkew tells a zmina ui that found the cockpit running when that one is of another version.
func (a *App) NoteCockpitSkew() {
	if r, ok := RecordedCockpit(); ok && r.Version != a.Version {
		fmt.Fprintln(a.Err, "zmina:", CockpitSkew(r, a.Version))
	}
}

// InterfaceAddrs is this machine's interface addresses (a variable for tests).
var InterfaceAddrs = net.InterfaceAddrs

// LocalURL reports whether an address names this machine: loopback, or one of its interface addresses. A recorded
// cockpit elsewhere (a LAN address this machine no longer holds) is not asked: the handoff secret would go to
// whatever answers there now.
func LocalURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return false
	}

	host := u.Hostname()
	if host == "localhost" {
		return true
	}

	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}

	if ip.IsLoopback() {
		return true
	}

	addrs, _ := InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}

	return false
}

// Alive reports whether a process runs under pid.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}

	err := syscall.Kill(pid, 0)

	return err == nil || errors.Is(err, syscall.EPERM)
}
