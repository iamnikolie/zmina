package lean

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// mapMaxFile is the most of a file the map reads for its names.
	mapMaxFile = 64 << 10
	// mapMaxFiles is the most source files the map reads.
	mapMaxFiles = 4000
	// mapPerFolder is the most names one folder's line lists.
	mapPerFolder = 30
)

// The map's first line, and its last when folders did not fit (room for a count of up to five digits is kept).
const (
	mapHead = "Codebase map (what already exists; grep a name to find its file):\n"
	mapMore = "(%d more folders not listed: zmina map <folder>, or --max)\n"
)

// mapCode are the outline languages whose names the map lists.
var mapCode = map[string]bool{"go": true, "typescript": true, "javascript": true, "python": true, "rust": true,
	"csharp": true, "java": true, "php": true}

// mapSkip are folders the map leaves out besides those grep skips: tests, fixtures and generated migrations.
var mapSkip = map[string]bool{"out": true, "coverage": true, "migrations": true, "fixtures": true, "testdata": true,
	"test": true, "tests": true, "__tests__": true, "spec": true}

// mapShared are folder words whose names go first: the code a change most often should reuse.
var mapShared = regexp.MustCompile(`(?i)(util|helper|lib|common|shared|service|component|hook|core|model|schema|api|internal)`)

// Map is what a repository already has, in at most max characters: one line a folder, "folder/: Name, Name", the names
// its source files export (a Go file's exported funcs and types, a TypeScript or JavaScript export, a Rust pub item, a
// Python top-level def or class not starting with _, a type at the top of a C# namespace), tests, fixtures and
// generated files left out; the first three a file, one a file in a folder of more than eight, 30 a folder. Folders
// whose words say shared code (lib, util, api, internal...) come first; the folders that do not fit are counted on the
// last line. Files are git's in a git work tree (ignored ones left out), else those a walk finds outside the folders
// grep skips.
func Map(dir string, max int) (string, error) {
	files, err := mapFiles(dir)
	if err != nil {
		return "", err
	}

	var src []string

	for _, f := range files {
		if mapCode[Lang(f)] && !testFile(f) && !mapSkipped(f) {
			src = append(src, f)
		}
	}

	if len(src) > mapMaxFiles {
		src = src[:mapMaxFiles]
	}

	sort.SliceStable(src, func(i, j int) bool {
		a, b := mapShared.MatchString(filepath.Dir(src[i])), mapShared.MatchString(filepath.Dir(src[j]))
		if a != b {
			return a
		}

		return src[i] < src[j]
	})

	var order []string

	perDir := map[string][][]string{}

	for _, f := range src {
		names := fileNames(filepath.Join(dir, f))
		if len(names) == 0 {
			continue
		}

		d := filepath.ToSlash(filepath.Dir(f))
		if _, ok := perDir[d]; !ok {
			order = append(order, d)
		}

		perDir[d] = append(perDir[d], names)
	}

	if len(order) == 0 {
		return "no source files with exported names under " + dir + "\n", nil
	}

	var b strings.Builder

	b.WriteString(mapHead)

	skipped := 0

	for _, d := range order {
		line := folderLine(d, perDir[d])
		if b.Len()+len(line)+1+len(mapMore)+3 > max {
			skipped++

			continue
		}

		b.WriteString(line + "\n")
	}

	if skipped > 0 {
		fmt.Fprintf(&b, mapMore, skipped)
	}

	return b.String(), nil
}

// folderLine is "folder/: Name, Name": the first three names of each file, one each in a folder of more than eight
// files, mapPerFolder at most.
func folderLine(d string, files [][]string) string {
	take := 3
	if len(files) > 8 {
		take = 1
	}

	var names []string

	for _, n := range files {
		for _, name := range n[:min(take, len(n))] {
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
	}

	more := ""
	if len(names) > mapPerFolder {
		names, more = names[:mapPerFolder], ", ..."
	}

	return d + "/: " + strings.Join(names, ", ") + more
}

// mapSkipped: a path under a folder the map leaves out.
func mapSkipped(path string) bool {
	for _, part := range strings.Split(filepath.ToSlash(filepath.Dir(path)), "/") {
		if mapSkip[part] || skipDirs[part] {
			return true
		}
	}

	return false
}

// fileNames are the names a source file exports, in its order; none for a generated or binary file or one that
// cannot be read.
func fileNames(path string) []string {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}

	f, err := os.Open(path)
	if err != nil {
		return nil
	}

	src, err := io.ReadAll(io.LimitReader(f, mapMaxFile))
	_ = f.Close()

	if err != nil || Kind(path, src) != "" {
		return nil
	}

	src, _ = Decode(src)
	lang := Lang(path)

	var (
		out []string
		ns  []Symbol // the namespaces (a C# block namespace) around the symbol: their members count as top level
	)

	for _, s := range Outline(path, src) {
		for len(ns) > 0 && (s.Start > ns[len(ns)-1].End || s.Depth <= ns[len(ns)-1].Depth) {
			ns = ns[:len(ns)-1]
		}

		if strings.HasPrefix(strings.TrimSpace(s.Label), "namespace ") {
			ns = append(ns, s)

			continue
		}

		if s.Depth != len(ns) || s.Name == "" {
			continue
		}

		if len(ns) > 0 {
			s.Name = strings.TrimPrefix(s.Name, ns[len(ns)-1].Name+".")
		}

		// a Go const or var block is one entry named by its names joined with commas
		for _, name := range strings.Split(s.Name, ",") {
			s.Name = strings.TrimSpace(name)
			if s.Name != "" && !slices.Contains(out, s.Name) && exported(lang, s) {
				out = append(out, s.Name)
			}
		}
	}

	return out
}

// exported: a top-level item another file can use, by its language's rule.
func exported(lang string, s Symbol) bool {
	label := strings.TrimSpace(s.Label)

	switch lang {
	case "go":
		return goExported(s.Name)
	case "typescript", "javascript":
		return strings.HasPrefix(label, "export ") && !strings.HasPrefix(label, "export {") &&
			!strings.HasPrefix(label, "export *")
	case "rust":
		return strings.HasPrefix(label, "pub ")
	case "python":
		return !strings.HasPrefix(s.Name, "_") && (strings.HasPrefix(label, "def ") ||
			strings.HasPrefix(label, "async def ") || strings.HasPrefix(label, "class "))
	default:
		return !strings.HasPrefix(s.Name, "_") && !strings.Contains(s.Name, ".")
	}
}

// goExported: a Go func or type a caller outside the package can name; a method (Recv.Method) is left to its type.
func goExported(name string) bool {
	if strings.Contains(name, ".") {
		return false
	}

	r, _ := utf8.DecodeRuneInString(name)

	return unicode.IsUpper(r)
}

// testFile: a test by its name (foo_test.go, foo.test.ts, foo.spec.js, test_foo.py).
func testFile(path string) bool {
	base := strings.ToLower(filepath.Base(path))

	return strings.Contains(base, "_test.") || strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") ||
		strings.HasPrefix(base, "test_")
}

// mapFiles are the paths, relative to dir and sorted, the map covers.
func mapFiles(dir string) ([]string, error) {
	if files, ok := listGitFiles(dir); ok {
		return files, nil
	}

	var files []string

	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == dir {
				return err
			}

			return nil
		}

		if d.IsDir() {
			if path != dir && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}

			return nil
		}

		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") {
			return nil
		}

		rel, err := filepath.Rel(dir, path)
		if err == nil {
			files = append(files, rel)
		}

		return nil
	})

	return files, err
}

// listGitFiles is gitFiles; the fast tests put a stand-in here so that they run no real git.
var listGitFiles = gitFiles

// gitFiles are git's files under dir, tracked and untracked but not ignored, when dir is in a git work tree.
func gitFiles(dir string) ([]string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", "-C", dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard")

	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}

	var files []string

	for _, f := range bytes.Split(out, []byte{0}) {
		if len(f) == 0 {
			continue
		}

		path := filepath.FromSlash(string(f))
		if info, err := os.Lstat(filepath.Join(dir, path)); err != nil || !info.Mode().IsRegular() {
			continue // deleted in the work tree, a link or a submodule
		}

		files = append(files, path) // --cached and --others never name a file twice
	}

	sort.Strings(files)

	return files, true
}
