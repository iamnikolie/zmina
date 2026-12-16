package cli

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// module is the module path the layers are checked inside.
const module = "github.com/iamnikolie/zmina"

// The layers of docs/cli-layers.md, top to bottom.
const (
	entry   = "entry"   // main.go and cmd: the root and the composition of the areas
	area    = "area"    // internal/cli/<area>: one area of commands
	ops     = "ops"     // reusable operations shared by command areas
	run     = "run"     // internal/cli: one run's App and the area registry
	domain  = "domain"  // internal/<subject>: the logic, and the *ops siblings that do its work with effects
	base    = "base"    // small shared tools
	texts   = "texts"   // the embedded skill and role texts
	fixture = "fixture" // test helpers, for test files only
	tool    = "tool"    // tools/ and contrib/: programs of their own
)

// basePackages are the internal packages of the base layer, fixtures the test helpers; every other one is domain.
var (
	basePackages = map[string]bool{"txt": true, "fsx": true, "tmux": true, "events": true, "host": true, "cron": true}
	fixtures     = map[string]bool{"testgit": true, "testtmux": true}
)

// layerOf is the layer of a package, by its path inside the module ("" is the module's root, main.go).
func layerOf(pkg string) string {
	switch {
	case pkg == "" || pkg == "cmd":
		return entry
	case pkg == "internal/cli":
		return run
	case pkg == "internal/cli/ops" || strings.HasPrefix(pkg, "internal/cli/ops/"):
		return ops
	case pkg == "internal/cli/clitest":
		return fixture
	case strings.HasPrefix(pkg, "internal/cli/"):
		return area
	case pkg == "internal/reference":
		return texts
	case strings.HasPrefix(pkg, "tools/") || strings.HasPrefix(pkg, "contrib/"):
		return tool
	}

	name, _, _ := strings.Cut(strings.TrimPrefix(pkg, "internal/"), "/")

	switch {
	case fixtures[name]:
		return fixture
	case basePackages[name]:
		return base
	}

	return domain
}

// areaOf is the area a package of the area layer belongs to: internal/cli/<area>, its nested packages included.
func areaOf(pkg string) string {
	name, _, _ := strings.Cut(strings.TrimPrefix(pkg, "internal/cli/"), "/")

	return name
}

// allowed is what a layer may import, besides its own layer where that is allowed.
var allowed = map[string][]string{
	entry:   {entry, area, run, texts},
	area:    {area, ops, run, domain, base, texts},
	ops:     {run, domain, base, texts},
	run:     {domain, base, texts},
	domain:  {domain, base, texts},
	base:    {base},
	texts:   {},
	fixture: {ops, run, domain, base, fixture},
	tool:    {domain, base, texts},
}

// integrationEdge reports whether an import is one an area's integration tests make: its external test package
// (<area>_test) runs the whole tree through cmd and reaches the area's own code, the rest of its internals through
// its export_test.go.
func integrationEdge(from, to string) bool {
	return layerOf(from) == area && (layerOf(to) == entry || layerOf(to) == area && areaOf(to) == areaOf(from))
}

// edgeError reports forbidden imports, including dependencies between separate operations.
func edgeError(from, to string, test bool) string {
	lf, lt := layerOf(from), layerOf(to)

	if lt == fixture {
		if test || lf == fixture {
			return ""
		}

		return "production code imports a test fixture"
	}

	// The entry point resolves the crew named before a command.
	if lf == entry && to == "internal/crewname" {
		return ""
	}

	if test && lf == entry {
		return "" // the whole-tree integration tests live in cmd
	}

	if test && lt != entry && lt != area && (lt != run || lf == area) {
		return "" // a test may check its code against the layers below the commands (fsx's tests read every store)
	}

	if lf == area && lt == area && areaOf(from) != areaOf(to) {
		return "an area imports another area: what both need goes down a layer"
	}

	for _, ok := range allowed[lf] {
		if ok == lt {
			return ""
		}
	}

	return fmt.Sprintf("%s imports %s", lf, lt)
}

// An area's integration tests may run the whole tree and their own area's code; never another area's.
func TestIntegrationEdges(t *testing.T) {
	assert.True(t, integrationEdge("internal/cli/learning", "cmd"))
	assert.True(t, integrationEdge("internal/cli/learning", "internal/cli/learning"))
	assert.False(t, integrationEdge("internal/cli/learning", "internal/cli/reading"))
	assert.False(t, integrationEdge("internal/cli", "cmd"))
	assert.False(t, integrationEdge("internal/shift", "cmd"))
}

// The rule itself, on edges made up for it.
func TestEdgeRules(t *testing.T) {
	for _, c := range []struct {
		from, to string
		test     bool
		ok       bool
	}{
		{"cmd", "internal/cli/task", false, true},
		{"internal/cli/task", "internal/cli", false, true},
		{"internal/cli/task", "internal/cli/task/store", false, true},
		{"internal/cli/task", "internal/cli/ui", false, false},
		{"internal/cli/tasking", "internal/cli/ops/assign", false, true},
		{"internal/cli", "internal/cli/ops/assign", false, false},
		{"internal/cli/ops/assign", "internal/cli", false, true},
		{"internal/cli/ops/assign", "internal/cli/tasking", false, false},
		{"internal/cli/ops/assign", "internal/cli/ops/budget", false, false},
		{"internal/cli/ops/assign", "cmd", false, false},
		{"cmd", "internal/crewname", false, true},
		{"internal/cli/task", "internal/workops", false, true},
		{"internal/cli/task", "cmd", false, false},
		{"internal/cli", "internal/cli/task", false, false},
		{"internal/cli", "cmd", false, false},
		{"internal/cli", "internal/shift", false, true},
		{"internal/workops", "internal/cli", false, false},
		{"internal/board", "internal/workops", false, true},
		{"internal/fsx", "internal/shift", false, false},
		{"internal/fsx", "internal/shift", true, true},
		{"internal/shift", "internal/cli", true, false},
		{"internal/shift", "internal/cli/task", false, false},
		{"internal/shift", "internal/txt", false, true},
		{"internal/txt", "internal/shift", false, false},
		{"internal/shift", "internal/testgit", false, false},
		{"internal/shift", "internal/testgit", true, true},
		{"internal/cli/task", "internal/cli/clitest", false, false},
		{"internal/cli/task", "internal/cli/clitest", true, true},
		{"internal/cli/clitest", "cmd", false, false},
		{"internal/cli/clitest", "cmd", true, false},
		{"internal/cli/clitest", "internal/cli", false, true},
		{"internal/cli/clitest", "internal/cli/task", false, false},
		{"", "cmd", false, true},
		{"cmd", "internal/cli/ui", true, true},
		{"internal/reference", "internal/txt", false, false},
		{"tools/testshard", "cmd", false, false},
	} {
		got := edgeError(c.from, c.to, c.test)
		assert.Equal(t, c.ok, got == "", "%s -> %s (test %v): %q", c.from, c.to, c.test, got)
	}
}

// Every import inside the module keeps the layers, in every Go file (tests, slow and platform files included).
func TestLayers(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)

	var bad []string
	consumers := map[string]map[string]bool{}

	fset := token.NewFileSet()

	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata" ||
				name == "node_modules" || name == "web") {
				return filepath.SkipDir
			}

			return nil
		}

		if !strings.HasSuffix(path, ".go") {
			return nil
		}

		rel, _ := filepath.Rel(root, filepath.Dir(path))
		from := filepath.ToSlash(rel)

		if from == "." {
			from = ""
		}

		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}

		test := strings.HasSuffix(path, "_test.go")
		external := test && strings.HasSuffix(f.Name.Name, "_test")

		if !test && layerOf(from) == ops && consumers[from] == nil {
			consumers[from] = map[string]bool{}
		}

		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if p != module && !strings.HasPrefix(p, module+"/") {
				continue
			}

			to := strings.TrimPrefix(strings.TrimPrefix(p, module), "/")
			if !test && layerOf(from) == area && layerOf(to) == ops {
				if consumers[to] == nil {
					consumers[to] = map[string]bool{}
				}
				consumers[to][areaOf(from)] = true
			}
			if external && integrationEdge(from, to) {
				continue
			}

			if why := edgeError(from, to, test); why != "" {
				name, _ := filepath.Rel(root, path)
				bad = append(bad, fmt.Sprintf("%s imports %s: %s", name, to, why))
			}
		}

		return nil
	})
	require.NoError(t, err)

	// One area can keep the code private. Tests and fixtures do not create a second consumer.
	for pkg, areas := range consumers {
		if pkg == "internal/cli/ops" {
			bad = append(bad, "put each operation in its own package below internal/cli/ops")
		} else if len(areas) < 2 {
			bad = append(bad, fmt.Sprintf("%s serves %d areas, keep it in its caller", pkg, len(areas)))
		}
	}

	sort.Strings(bad)
	assert.Empty(t, bad, "imports that break the layers (docs/cli-layers.md):\n%s", strings.Join(bad, "\n"))
}

// The walk above found the module: a moved test must not pass by checking nothing.
func TestLayersSeeTheModule(t *testing.T) {
	gomod, err := os.ReadFile(filepath.Join("..", "..", "go.mod"))
	require.NoError(t, err)
	assert.Contains(t, string(gomod), "module "+module+"\n")
}
