package lean

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// noGit has the map walk dir instead of asking git, so that a fast test runs no real git (the git path is tested in
// repomap_slow_test.go).
func noGit(t *testing.T) {
	t.Helper()

	prev := listGitFiles
	listGitFiles = func(string) ([]string, bool) { return nil, false }

	t.Cleanup(func() { listGitFiles = prev })
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()

	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	}
}

// The map lists each folder's exported names by its language's rule, shared folders first, and leaves out tests,
// fixtures, skipped folders and unexported names.
func TestMapListsExportedNamesByFolder(t *testing.T) {
	noGit(t)

	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"cmd/root.go":                   "package cmd\n\nfunc Run() {}\n\nfunc helper() {}\n",
		"internal/store/db.go":          "package store\n\nconst (\n\tMaxRows = 10\n\tminRows = 1\n)\n\ntype DB struct{}\n\nfunc (d *DB) Get() {}\n",
		"internal/store/x_test.go":      "package store\n\nfunc TestX() {}\n",
		"web/src/lib/date.ts":           "export function formatDate() {}\nfunction local() {}\nexport const DAY = 1;\n",
		"web/src/lib/date.test.ts":      "export const fixture = 1;\n",
		"web/node_modules/dep/index.js": "export function Dep() {}\n",
		"tools/gen.py":                  "def build():\n    pass\n\ndef _private():\n    pass\n\nclass Spec:\n    pass\n",
		"testdata/case.go":              "package testdata\n\nfunc Fixture() {}\n",
		"README.md":                     "# Title\n",
	})

	out, err := Map(dir, 2000)
	require.NoError(t, err)

	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.Len(t, lines, 5, out)
	assert.Equal(t, strings.TrimSpace(mapHead), lines[0])
	assert.Equal(t, "internal/store/: MaxRows, DB", lines[1], "a shared folder first; a const block split, the lower-case name and the method left out")
	assert.Equal(t, "web/src/lib/: formatDate, DAY", lines[2])
	assert.Equal(t, "cmd/: Run", lines[3])
	assert.Equal(t, "tools/: build, Spec", lines[4])
}

// A folder that does not fit the cap is counted, not cut in the middle; a folder of many files gives one name a file.
func TestMapCountsTheFoldersPastTheCap(t *testing.T) {
	noGit(t)

	dir := t.TempDir()
	files := map[string]string{}

	for _, d := range []string{"a", "b", "c"} {
		for i := range 9 {
			name := strings.ToUpper(d) + string(rune('A'+i))
			files[d+"/"+name+".go"] = "package " + d + "\n\nfunc " + name + "() {}\n\nfunc " + name + "Too() {}\n"
		}
	}

	writeTree(t, dir, files)

	line := "a/: AA, AB, AC, AD, AE, AF, AG, AH, AI\n"
	note := "(2 more folders not listed: zmina map <folder>, or --max)\n"
	max := len(mapHead) + len(line) + len(note) + 4 // room kept for a five-digit count

	out, err := Map(dir, max)
	require.NoError(t, err)
	assert.Equal(t, mapHead+line+note, out, "one name a file in a folder of nine; the rest counted")
	assert.LessOrEqual(t, len(out), max)
}

// A directory with no source names says so.
func TestMapOfNoSource(t *testing.T) {
	noGit(t)

	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"notes.md": "# x\n"})

	out, err := Map(dir, 2000)
	require.NoError(t, err)
	assert.Equal(t, "no source files with exported names under "+dir+"\n", out)
}

// The types in a C# namespace, a block one or a file-scoped one, are listed by their own names; methods are not.
func TestMapListsTheTypesOfACSharpNamespace(t *testing.T) {
	noGit(t)

	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"Billing/Service.cs": "using System;\n\nnamespace Acme.Billing\n{\n    public class Service\n    {\n" +
			"        public void Run()\n        {\n        }\n    }\n\n    public interface IStore\n    {\n    }\n}\n",
		"Billing/Invoice.cs": "namespace Acme.Billing;\n\npublic class Invoice\n{\n    public int Total() { return 0; }\n}\n",
	})

	out, err := Map(dir, 2000)
	require.NoError(t, err)
	assert.Equal(t, mapHead+"Billing/: Invoice, Service, IStore\n", out)
}
