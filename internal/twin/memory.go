package twin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
)

// A twin role's auto memory folder (autoMemoryDirectory) is one per node, shared file by file: a turn that wrote a file of it
// carries the file in its entry, with the sum of the version the write was based on (Base: the version this node and its twins last
// agreed on, "" for a file they never shared), and the node that takes the entry writes it into its own folder only when its own file
// is that base. Any other file here, this node's own write its twin has not seen included, is kept, and the twin's is written beside
// it as name.conflict-<node>-<time>.md: two copies that change one file at once both keep both versions, neither is lost.

// memorySums is the role's record of its memory files: for each path in the folder, the sum of the version last agreed on.
type memorySums struct {
	Files map[string]string `json:"files"`
}

func readSums(l crew.Layout, role string) memorySums {
	var s memorySums

	if raw, err := os.ReadFile(l.TwinMemorySums(role)); err == nil {
		_ = json.Unmarshal(raw, &s)
	}

	if s.Files == nil {
		s.Files = map[string]string{}
	}

	return s
}

func writeSums(l crew.Layout, role string, s memorySums) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}

	return fsx.WriteFile(l.TwinMemorySums(role), append(raw, '\n'), 0o600)
}

func sum(b []byte) string {
	h := sha256.Sum256(b)

	return hex.EncodeToString(h[:])
}

// InMemory reports whether path is in the memory folder dir, by its path or the folder's real one.
func InMemory(dir, path string) bool {
	return memoryPath(dir, path) != ""
}

// memoryPath is path's plain path in the memory folder dir, "" when it is none.
func memoryPath(dir, path string) string {
	roots := []string{filepath.Clean(dir)}
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != roots[0] {
		roots = append(roots, real)
	}

	for _, root := range roots {
		if r, err := filepath.Rel(root, filepath.Clean(path)); err == nil && PlainMemoryPath(filepath.ToSlash(r)) {
			return filepath.ToSlash(r)
		}
	}

	return ""
}

// MemoryWrites are the files of the role's memory folder dir among the paths a turn wrote, each with what it holds now: a file over
// MemoryFileMax, one that is gone or a link, and one whose path is not plain are left out, as is any past MemoryFilesMax.
func MemoryWrites(dir string, wrote []string) []MemoryFile {
	var out []MemoryFile

	for _, p := range wrote {
		if len(out) == MemoryFilesMax {
			break
		}

		rel := memoryPath(dir, p)
		if rel == "" {
			continue
		}

		path := filepath.Join(filepath.Clean(dir), filepath.FromSlash(rel))

		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > MemoryFileMax {
			continue
		}

		raw, err := os.ReadFile(path)
		if err != nil || len(raw) > MemoryFileMax {
			continue
		}

		out = append(out, MemoryFile{Path: rel, Content: string(raw)})
	}

	return out
}

// baseMemory sets each file's Base to the version this node last agreed on: what this copy's write of it was based on. The caller
// holds the lock.
func baseMemory(l crew.Layout, role string, files []MemoryFile) {
	s := readSums(l, role)
	for i := range files {
		files[i].Base = s.Files[files[i].Path]
	}
}

// agreeMemory records the files this node's copy wrote as the versions its twins will hold: its own next write of one of them is
// based on it. The caller holds the lock.
func agreeMemory(l crew.Layout, role string, files []MemoryFile) error {
	if len(files) == 0 {
		return nil
	}

	s := readSums(l, role)
	for _, f := range files {
		s.Files[f.Path] = sum([]byte(f.Content))
	}

	return writeSums(l, role, s)
}

// takeMemory writes the memory files the role's copy on node sent into this node's folder, and says, for each, where what came is
// now. A file here that is neither the version the twin's write was based on nor what came (changed here meanwhile, by this node's
// own write too) is kept, and what came is written beside it (name.conflict-<node>-<time>.md, its path in Conflict). Nothing is
// written through a link or out of the folder. The caller holds the lock.
func takeMemory(l crew.Layout, role, node string, files []MemoryFile, now time.Time) ([]MemoryFile, error) {
	dir := l.TwinMemory(role)
	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}

	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}

	s := readSums(l, role)
	kept := make([]MemoryFile, 0, len(files))

	for _, f := range files {
		if !PlainMemoryPath(f.Path) || len(f.Content) > MemoryFileMax {
			return nil, fmt.Errorf("memory file %q is not a plain path of at most %d bytes", f.Path, MemoryFileMax)
		}

		path := filepath.Join(root, filepath.FromSlash(f.Path))
		if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}

		// A folder of the path that is a link out of the memory folder is refused: the write would land elsewhere.
		if parent, err := filepath.EvalSymlinks(filepath.Dir(path)); err != nil || !within(root, parent) {
			return nil, fmt.Errorf("memory file %s: its folder leads out of the memory folder", f.Path)
		}

		came := sum([]byte(f.Content))
		got := MemoryFile{Path: f.Path}

		fi, err := os.Lstat(path)

		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return nil, err
		case !fi.Mode().IsRegular():
			return nil, fmt.Errorf("memory file %s is not a plain file here", f.Path)
		default:
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}

			here := sum(raw)

			if here == came {
				s.Files[f.Path] = came
				kept = append(kept, got)

				continue
			}

			if here != f.Base {
				// Not the version the twin's write was based on: a write here it has not seen. Both are kept, and neither is the
				// agreed one until a later write settles it.
				conflict, err := conflictPath(root, path, node, now)
				if err != nil {
					return nil, err
				}

				if err := fsx.WriteFile(conflict, []byte(f.Content), 0o600); err != nil {
					return nil, err
				}

				rel, _ := filepath.Rel(root, conflict)
				got.Conflict = filepath.ToSlash(rel)
				kept = append(kept, got)

				continue
			}
		}

		if err := fsx.WriteFile(path, []byte(f.Content), 0o600); err != nil {
			return nil, err
		}

		s.Files[f.Path] = came
		kept = append(kept, got)
	}

	return kept, writeSums(l, role, s)
}

// conflictPath is where a twin's version of a memory file that changed here too is kept: beside it, name.conflict-<node>-<time>.ext,
// with -2, -3, … when that name is taken (two versions of one file in one batch, or within a second).
func conflictPath(root, path, node string, now time.Time) (string, error) {
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext) + ".conflict-" + node + "-" + now.UTC().Format("20060102-150405")

	for n := 1; n < 1000; n++ {
		p := stem + ext
		if n > 1 {
			p = fmt.Sprintf("%s-%d%s", stem, n, ext)
		}

		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p, nil
		}
	}

	return "", fmt.Errorf("no free name for a conflict copy of %s", path)
}

// within reports whether path is root or below it.
func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)

	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
