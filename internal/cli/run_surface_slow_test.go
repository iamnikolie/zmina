//go:build slow

package cli

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Imports alone cannot tell when one area parks its private helpers on App.
// Resolve actual uses, including promoted methods on an embedded *App and
// function values passed to callbacks. Test helpers do not count as clients.
func TestRunHelpersHaveMultipleConsumers(t *testing.T) {
	const runPath = module + "/internal/cli"
	type pkg struct {
		ImportPath, Dir, Export string
		GoFiles                 []string
	}

	// Ask Go for the active build's files and export data once. Only the CLI
	// packages need source-level analysis.
	cmd := exec.Command("go", "list", "-deps", "-export", "-json=ImportPath,Dir,Export,GoFiles", "./internal/cli/...", "./cmd")
	cmd.Dir = filepath.Join("..", "..")
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	require.NoError(t, err)
	packages := map[string]pkg{}
	dec := json.NewDecoder(bytes.NewReader(data))
	for dec.More() {
		var p pkg
		require.NoError(t, dec.Decode(&p))
		packages[p.ImportPath] = p
	}
	require.Contains(t, packages, runPath)
	require.Contains(t, packages, module+"/cmd")

	fs := token.NewFileSet()
	config := types.Config{Importer: importer.ForCompiler(fs, "gc", func(path string) (io.ReadCloser, error) {
		return os.Open(packages[path].Export)
	})}
	clients := map[string]map[string]bool{}
	for path, p := range packages {
		layer := layerOf(strings.TrimPrefix(path, module+"/"))
		if layer != run && layer != area && layer != ops && layer != entry {
			continue
		}

		var files []*ast.File
		for _, name := range p.GoFiles {
			file, err := parser.ParseFile(fs, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
			require.NoError(t, err)
			files = append(files, file)
		}
		info := types.Info{Uses: map[*ast.Ident]types.Object{}}
		_, err := config.Check(path, fs, files, &info)
		require.NoError(t, err)
		for _, obj := range info.Uses {
			fn, ok := obj.(*types.Func)
			if !ok || fn.Pkg() == nil || fn.Pkg().Path() != runPath || !fn.Exported() {
				continue
			}
			name := fn.Name()
			if recv := fn.Signature().Recv(); recv != nil {
				if recv.Type().String() != "*"+runPath+".App" {
					continue
				}
				name = "App." + name
			}
			if clients[name] == nil {
				clients[name] = map[string]bool{}
			}
			clients[name][path] = true
		}
	}

	require.Contains(t, clients, "App.Copy", "the scan must see promoted App methods")
	for name, uses := range clients {
		// The ticker and doctor each dispatch callbacks from multiple areas.
		if name == "App.Beat" || name == "App.Check" || uses[runPath] || uses[module+"/cmd"] || len(uses) != 1 {
			continue
		}
		for path := range uses {
			t.Errorf("cli.%s belongs in its only consumer %s", name, path)
		}
	}
}
