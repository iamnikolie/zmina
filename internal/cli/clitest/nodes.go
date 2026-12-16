package clitest

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/stretchr/testify/require"
)

// SpreadDecl is the declaration of a crew over two nodes, appended after the roles of a test crew.
const SpreadDecl = "home: alpha\nnodes:\n  alpha: {}\n  beta: {}\n"

// AsNode makes this machine the node of that name for the test: its node.json says who it is.
func AsNode(t *testing.T, name string) {
	t.Helper()

	dir := filepath.Dir(crew.ThisNodeFile())
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(crew.ThisNodeFile(), []byte(`{"name":"`+name+`"}`), 0o600))
}

// SpreadCrew is a crew of dev (beta's), ops (home's) and the dispatcher, read on the node named.
func SpreadCrew(t *testing.T, node string) string {
	t.Helper()

	file := Crew(t, "  dev:\n    place: beta\n  ops: {}\n"+SpreadDecl)
	AsNode(t, node)

	return file
}

// ReadString is the content of file.
func ReadString(t *testing.T, file string) string {
	t.Helper()

	raw, err := os.ReadFile(file)
	require.NoError(t, err)

	return string(raw)
}

// OwnerNode gives this machine its node key under the name and the owner key, the node certified with it, as zmina node
// init --name name --owner does.
func OwnerNode(t *testing.T, name string) {
	t.Helper()

	_, err := mesh.Init(localnode.MeshDir(), name)
	require.NoError(t, err)
	require.NoError(t, mesh.MakeOwner(localnode.MeshDir(), time.Now()))
}
