// Package cockpitstate locates the running cockpit and checks its address and version.
package cockpitstate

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

func Path() string { return crew.ExpandHome("~/.zmina/ui.json") }

type Server struct {
	URL     string `json:"url"`
	PID     int    `json:"pid"`
	Handoff string `json:"handoff"`
	// Version is the cockpit's zmina version: it serves that one's code until it is started again.
	Version string `json:"version,omitempty"`
}

func Recorded() (Server, bool) {
	var r Server

	raw, err := os.ReadFile(Path())
	if err != nil || json.Unmarshal(raw, &r) != nil || r.URL == "" || r.Handoff == "" {
		return Server{}, false
	}

	// The handoff secret goes only to a cockpit still running, at an address of this machine.
	if !alive(r.PID) || !localURL(r.URL) {
		return Server{}, false
	}

	return r, true
}

// Skew is what to say of a running cockpit of another version than this zmina's (this).
func Skew(r Server, this string) string {
	was := r.Version
	if was == "" {
		was = "an earlier version"
	}

	return fmt.Sprintf("zmina ui (pid %d) runs %s, this zmina is %s: stop it and run zmina ui again to serve "+
		"this one", r.PID, was, this)
}

// InterfaceAddrs is this machine's interface addresses (a variable for tests).
var InterfaceAddrs = net.InterfaceAddrs

// localURL reports whether an address names this machine: loopback, or one of its interface addresses. A recorded
// cockpit elsewhere (a LAN address this machine no longer holds) is not asked: the handoff secret would go to
// whatever answers there now.
func localURL(raw string) bool {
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

// alive reports whether a process runs under pid.
func alive(pid int) bool {
	if pid <= 0 {
		return false
	}

	err := syscall.Kill(pid, 0)

	return err == nil || errors.Is(err, syscall.EPERM)
}
