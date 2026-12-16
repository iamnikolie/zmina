package cmd

import (
	"io"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/cockpit"
)

// uiServer serves zmina ui's page over a run of its own for a test, its sessions in a file of the test's.
func uiServer(t *testing.T, loopback bool, token string) (*httptest.Server, *app) {
	t.Helper()

	a := &app{App: &cli.App{Out: io.Discard, Err: io.Discard}}
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = cockpit.Handler(a.wired(), srv.Listener.Addr().String(), loopback, token,
		filepath.Join(t.TempDir(), "ui-sessions.json"), nil)
	srv.Start()
	t.Cleanup(srv.Close)

	return srv, a
}
