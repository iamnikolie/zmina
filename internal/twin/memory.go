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
// carries the file in its entry, and the node that takes the entry writes it into its own folder. Each node keeps, for each file,
// the sum of the version it and its twins last agreed on: a file here that changed since then, and differs from what comes, is a
// write of this node's own the twin did not see, so both are kept, the twin's beside it as name.conflict-<node>-<time>.md.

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

// agreeMemory records the files this node's copy wrote as the versions its twins will hold: a twin's later write of one of them
// is then based on it, not a conflict. The caller holds the lock.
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

// takeMemory writes the memory files the role's copy on node sent into this node's folder. A file that changed here since the
// version last agreed on, and differs from what came, is kept, and what came is written beside it (name.conflict-<node>-<time>.md).
// Nothing is written through a link or out of the folder. The caller holds the lock.
func takeMemory(l crew.Layout, role, node string, files []MemoryFile, now time.Time) error {
	dir := l.TwinMemory(role)
	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}

	s := readSums(l, role)

	for _, f := range files {
		if !PlainMemoryPath(f.Path) || len(f.Content) > MemoryFileMax {
			return fmt.Errorf("memory file %q is not a plain path of at most %d bytes", f.Path, MemoryFileMax)
		}

		path := filepath.Join(root, filepath.FromSlash(f.Path))
		if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}

		// A folder of the path that is a link out of the memory folder is refused: the write would land elsewhere.
		if parent, err := filepath.EvalSymlinks(filepath.Dir(path)); err != nil || !within(root, parent) {
			return fmt.Errorf("memory file %s: its folder leads out of the memory folder", f.Path)
		}

		came := sum([]byte(f.Content))

		fi, err := os.Lstat(path)

		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return err
		case !fi.Mode().IsRegular():
			return fmt.Errorf("memory file %s is not a plain file here", f.Path)
		default:
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}

			if here := sum(raw); here != came && here != s.Files[f.Path] {
				// Changed here since the version agreed on: both are kept, and neither is the agreed one until a write settles it.
				if err := fsx.WriteFile(conflictPath(path, node, now), []byte(f.Content), 0o600); err != nil {
					return err
				}

				continue
			}
		}

		if err := fsx.WriteFile(path, []byte(f.Content), 0o600); err != nil {
			return err
		}

		s.Files[f.Path] = came
	}

	return writeSums(l, role, s)
}

// conflictPath is where a twin's version of a memory file that changed here too is kept: beside it, name.conflict-<node>-<time>.ext.
func conflictPath(path, node string, now time.Time) string {
	ext := filepath.Ext(path)

	return strings.TrimSuffix(path, ext) + ".conflict-" + node + "-" + now.UTC().Format("20060102-150405") + ext
}

// within reports whether path is root or below it.
func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)

	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
