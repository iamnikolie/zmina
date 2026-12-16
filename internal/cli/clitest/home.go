package clitest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/stretchr/testify/require"
)

// CrewsHome makes a home with two crews: the default one and ~/.zmina/ops, each with its own tmux server name.
func CrewsHome(t *testing.T) string {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZMINA_CREW", "")
	t.Setenv("ZMINA_ROLE", "")

	n := time.Now().UnixNano() % 1_000_000_000
	for _, c := range []struct{ dir, name string }{{".zmina", fmt.Sprintf("uid%d", n)}, {".zmina/ops", fmt.Sprintf("uio%d", n)}} {
		t.Cleanup(func() { tmux.KillServer("zmina-" + c.name) }) // a test that starts the crew's tmux leaves no socket
		dir := filepath.Join(home, c.dir)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "crew.yaml"), []byte(fmt.Sprintf(
			"name: %s\nnamespace: %s\ndir: %s\nroles:\n  dispatcher:\n  dev:\n", c.name, filepath.Join(dir, "ns"), home)),
			0o600))
	}

	return home
}

func CrewPathOf(t *testing.T, key string) string {
	t.Helper()

	for _, c := range localnode.LocalCrews("") {
		if c.Key == key {
			return c.Path
		}
	}

	t.Fatalf("no crew %s", key)

	return ""
}

// CrewUnderHome writes the crew file of a crew of this machine (~/.zmina/<name>/crew.yaml) that runs under the namespace.
func CrewUnderHome(t *testing.T, name, namespace, claude string) string {
	t.Helper()

	file := filepath.Join(os.Getenv("HOME"), ".zmina", name, "crew.yaml")
	require.NoError(t, os.MkdirAll(filepath.Dir(file), 0o700))
	require.NoError(t, os.WriteFile(file, []byte("name: "+name+"\nnamespace: "+namespace+"\ndir: "+filepath.Dir(file)+
		"\nclaude: "+claude+"\nremote_control: false\nroles:\n  dispatcher:\n    boot: hello\n"), 0o600))

	return file
}

// HousekeepingAsks is the open items zmina made for the owner.
func HousekeepingAsks(t *testing.T, file string) []asks.Ask {
	t.Helper()

	var out []asks.Ask

	for _, it := range cli.AskStore(MustCrew(t, file)).Pending() {
		if it.By == "zmina housekeeping" {
			out = append(out, it)
		}
	}

	return out
}

// GetItems asks a page at base for the cards of ids in the crew on node: the cards by id, and the status it answered.
func GetItems(t *testing.T, base, node, crew, ids string) (map[string]board.ItemCard, int) {
	t.Helper()

	resp, err := http.Get(base + "/api/items?" + url.Values{"node": {node}, "crew": {crew}, "ids": {ids}}.Encode())
	require.NoError(t, err)

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode
	}

	var out struct {
		Items map[string]board.ItemCard `json:"items"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))

	return out.Items, resp.StatusCode
}
