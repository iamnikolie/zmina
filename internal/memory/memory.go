// Package memory is zmina's memory pass on disk: a Claude auto memory directory (MEMORY.md, the index every session
// loads whole, and the memory files it links) read as a snapshot, a model's plan for it checked, applied with the
// directory archived first, and taken back from that archive. No crew, no state, no clock, no model.
package memory

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// Index is the memory directory's index file.
const Index = "MEMORY.md"

// charsPerToken turns characters into tokens, as the fresh start's parts are (registry.StartIn).
const charsPerToken = 2.6

// Tokens is a text's size in tokens, an estimate.
func Tokens(text string) int { return int(float64(len([]rune(text))) / charsPerToken) }

// File is one memory file: its name in the directory, its text and when it was last written.
type File struct {
	Name     string
	Text     string
	Modified time.Time
}

// Snapshot is a memory directory as read at one moment: its index and its memory files (the .md files beside it).
type Snapshot struct {
	Dir   string
	Index string
	Files map[string]File
}

// Read reads a memory directory; a directory without an index has none (empty Index, no error).
func Read(dir string) (Snapshot, error) {
	s := Snapshot{Dir: dir, Files: map[string]File{}}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return s, err
	}

	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasSuffix(name, ".md") || strings.HasPrefix(name, ".") {
			continue
		}

		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return s, err
		}

		if name == Index {
			s.Index = string(raw)

			continue
		}

		info, err := e.Info()
		if err != nil {
			return s, err
		}

		s.Files[name] = File{Name: name, Text: string(raw), Modified: info.ModTime()}
	}

	return s, nil
}

// Names are the memory files, sorted.
func (s Snapshot) Names() []string {
	out := make([]string, 0, len(s.Files))
	for n := range s.Files {
		out = append(out, n)
	}

	sort.Strings(out)

	return out
}

// Plan is what the model proposes for a memory directory: the whole new index, the files to write (new, merged or
// rewritten) and the files to drop, each with why, and a summary of a few lines.
type Plan struct {
	Index   string  `json:"index"`
	Write   []Write `json:"write"`
	Drop    []Drop  `json:"drop"`
	Summary string  `json:"summary"`
}

// Write is a memory file the plan writes whole.
type Write struct {
	File string `json:"file"`
	Text string `json:"text"`
}

// Drop is a memory file the plan takes out (it stays in the run's archive), and why.
type Drop struct {
	File string `json:"file"`
	Why  string `json:"why"`
}

// link reads the memory files an index links: [title](name.md).
var link = regexp.MustCompile(`\]\(([^)\s]+\.md)\)`)

// Linked are the files an index links, in their order, once each.
func Linked(index string) []string {
	var out []string

	for _, m := range link.FindAllStringSubmatch(index, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}

	return out
}

// minKept is the share of the memory files a plan must keep (or merge into what it writes): below it the plan is taken
// as a model that lost the thread, not a tidy.
const minKept = 0.2

// Check refuses a plan that would not leave a sound directory: a file name that is not a plain .md name in it, a drop of
// a file that is not there or that the plan also writes, an index link to a file that would not be there, a kept file
// the index does not link, an empty index for files that stay, or a plan that keeps less than a fifth of the files.
func Check(before Snapshot, p Plan) error {
	writes := map[string]bool{}

	for _, w := range p.Write {
		if err := plainName(w.File); err != nil {
			return err
		}

		if strings.TrimSpace(w.Text) == "" {
			return fmt.Errorf("%s: written empty; drop it instead", w.File)
		}

		writes[w.File] = true
	}

	drops := map[string]bool{}

	for _, d := range p.Drop {
		if err := plainName(d.File); err != nil {
			return err
		}

		if _, ok := before.Files[d.File]; !ok {
			return fmt.Errorf("%s: dropped, and there is no such file", d.File)
		}

		if writes[d.File] {
			return fmt.Errorf("%s: both written and dropped", d.File)
		}

		if strings.TrimSpace(d.Why) == "" {
			return fmt.Errorf("%s: dropped without a reason", d.File)
		}

		drops[d.File] = true
	}

	after := map[string]bool{}

	for n := range before.Files {
		if !drops[n] {
			after[n] = true
		}
	}

	for n := range writes {
		after[n] = true
	}

	if len(after) > 0 && strings.TrimSpace(p.Index) == "" {
		return errors.New("the index is empty and memory files stay")
	}

	linked := map[string]bool{}

	for _, n := range Linked(p.Index) {
		if !after[n] {
			return fmt.Errorf("the index links %s, which would not be there", n)
		}

		linked[n] = true
	}

	for n := range after {
		if !linked[n] {
			return fmt.Errorf("%s stays and the index does not link it: link it or drop it", n)
		}
	}

	if n := len(before.Files); n >= 10 && float64(len(after)) < minKept*float64(n) {
		return fmt.Errorf("it keeps %d of %d memory files, less than a fifth", len(after), n)
	}

	return nil
}

// plainName refuses a name that is not a plain .md file name of the directory, or that is the index.
func plainName(name string) error {
	switch {
	case name == "" || name != filepath.Base(name) || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, "."):
		return fmt.Errorf("%q: not a file name of the memory directory", name)
	case !strings.HasSuffix(name, ".md"):
		return fmt.Errorf("%q: a memory file ends in .md", name)
	case name == Index:
		return fmt.Errorf("%s is written from the plan's index", Index)
	}

	return nil
}

// Result is what an applied plan did.
type Result struct {
	FilesBefore, FilesAfter int
	// IndexBefore and IndexAfter are the index's size in tokens.
	IndexBefore, IndexAfter int
	Written, Dropped        []string
	// Kept are files the plan wrote or dropped that changed on disk while the model worked: they are left as they are
	// now. Added are files that appeared meanwhile: kept, with their index lines.
	Kept, Added []string
}

// Before is the archive's folder for the directory as it was.
const Before = "before"

// Apply archives the directory into archive/before, then applies the plan over what is on disk now: a file the plan
// writes or drops that changed since the snapshot is left as it is (Kept), a file that appeared since is kept with the
// lines of the index that link it (Added). Each file is written to a temporary name and renamed over the old.
func Apply(before Snapshot, p Plan, archive string) (Result, error) {
	now, err := Read(before.Dir)
	if err != nil {
		return Result{}, err
	}

	if err := copyDir(before.Dir, filepath.Join(archive, Before)); err != nil {
		return Result{}, fmt.Errorf("archive: %w", err)
	}

	res := Result{FilesBefore: len(now.Files), IndexBefore: Tokens(now.Index)}
	changed := func(name string) bool {
		was, ok := before.Files[name]
		is, still := now.Files[name]

		return ok && still && (is.Text != was.Text || !is.Modified.Equal(was.Modified))
	}

	index := strings.TrimRight(p.Index, "\n") + "\n"
	kept := map[string]bool{}

	for _, w := range p.Write {
		if changed(w.File) {
			res.Kept = append(res.Kept, w.File)

			continue
		}

		if err := writeFile(filepath.Join(before.Dir, w.File), w.Text); err != nil {
			return res, err
		}

		res.Written = append(res.Written, w.File)
	}

	for _, d := range p.Drop {
		if changed(d.File) {
			res.Kept = append(res.Kept, d.File)
			kept[d.File] = true

			continue
		}

		if err := os.Remove(filepath.Join(before.Dir, d.File)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return res, err
		}

		res.Dropped = append(res.Dropped, d.File)
	}

	for _, n := range now.Names() {
		if _, was := before.Files[n]; !was {
			res.Added = append(res.Added, n)
			kept[n] = true
		}
	}

	// A file kept against the plan, or new, keeps the line the index had for it.
	for _, line := range strings.Split(now.Index, "\n") {
		for _, n := range Linked(line) {
			if kept[n] && !slices.Contains(Linked(index), n) {
				index += line + "\n"
			}
		}
	}

	if err := writeFile(filepath.Join(before.Dir, Index), index); err != nil {
		return res, err
	}

	after, err := Read(before.Dir)
	if err != nil {
		return res, err
	}

	res.FilesAfter, res.IndexAfter = len(after.Files), Tokens(after.Index)

	return res, nil
}

// Revert puts the directory back as the archive holds it: what is there now goes to archive/reverted first, every
// .md file the archive does not hold is taken out, and the archive's files are written back.
func Revert(dir, archive string) error {
	src := filepath.Join(archive, Before)
	if _, err := os.Stat(filepath.Join(src, Index)); err != nil {
		return fmt.Errorf("the archive holds no %s: %w", Index, err)
	}

	if err := copyDir(dir, filepath.Join(archive, "reverted")); err != nil {
		return fmt.Errorf("archive what is there now: %w", err)
	}

	was, err := Read(src)
	if err != nil {
		return err
	}

	now, err := Read(dir)
	if err != nil {
		return err
	}

	for n := range now.Files {
		if _, ok := was.Files[n]; !ok {
			if err := os.Remove(filepath.Join(dir, n)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}

	for n, f := range was.Files {
		if err := writeFile(filepath.Join(dir, n), f.Text); err != nil {
			return err
		}
	}

	return writeFile(filepath.Join(dir, Index), was.Index)
}

// copyDir copies the directory's regular files (not its subdirectories) into a new folder.
func copyDir(dir, to string) error {
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}

	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}

		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return err
		}

		if err := os.WriteFile(filepath.Join(to, e.Name()), raw, 0o600); err != nil {
			return err
		}
	}

	return nil
}

// writeFile writes a file whole: to a temporary name beside it, renamed over it.
func writeFile(path, text string) error {
	tmp := path + ".zmina-tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o600); err != nil {
		return err
	}

	return os.Rename(tmp, path)
}
