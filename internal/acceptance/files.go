package acceptance

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"unicode"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/work"
)

// A staged artifact is deliberately small. The work beat never walks the
// operator's repository or follows links from an author-controlled tree.
const maxBytes = 8 << 20
const maxEntries = 256

func local(name string) bool {
	if !fs.ValidPath(name) || len(name) > 512 || strings.ContainsAny(name, "\\:") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	for _, s := range strings.Split(name, "/") {
		if strings.HasPrefix(s, ".") {
			return false
		}
	}
	return true
}

// Snapshot keeps bytes only for one command. Saved observations contain
// hashes, expected outcomes and measured values rather than response bodies.
type Snapshot struct {
	Files    map[string][]byte
	Manifest map[string]string
}

func (s Snapshot) Digest() string { return digest(s.Manifest) }

func Capture(dir string, p Plan) (Snapshot, error) {
	out := Snapshot{Files: map[string][]byte{}, Manifest: map[string]string{}}
	if !local(p.Root) {
		return out, errors.New("invalid acceptance root")
	}
	base, err := os.OpenRoot(dir)
	if err != nil {
		return out, err
	}
	defer func() { _ = base.Close() }()
	prefix := ""
	for _, part := range strings.Split(p.Root, "/") {
		prefix = filepath.Join(prefix, part)
		info, err := base.Lstat(prefix)
		if err != nil {
			return out, err
		}
		if !info.IsDir() {
			return out, fmt.Errorf("%s must be a real directory", prefix)
		}
	}
	root, err := base.OpenRoot(p.Root)
	if err != nil {
		return out, err
	}
	defer func() { _ = root.Close() }()
	left, entries := int64(maxBytes), 0
	var walk func(string) error
	walk = func(folder string) error {
		f, err := root.Open(folder)
		if err != nil {
			return err
		}
		names, readErr := f.Readdirnames(maxEntries + 1)
		_ = f.Close()
		if readErr != nil && readErr != io.EOF {
			return readErr
		}
		entries += len(names)
		if entries > maxEntries {
			return errors.New("stage exceeds 256 entries")
		}
		for _, name := range names {
			path := filepath.Join(folder, name)
			if !local(path) {
				return fmt.Errorf("unsafe or hidden entry %q in stage", path)
			}
			info, err := root.Lstat(path)
			if err != nil {
				return err
			}
			if info.IsDir() {
				if err = walk(path); err != nil {
					return err
				}
				continue
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("%s must be a regular file", path)
			}
			b, err := readRegular(root, path, info, left)
			if err != nil {
				return err
			}
			left -= int64(len(b))
			out.Files[path] = b
			out.Manifest[path] = Hash(b)
		}
		return nil
	}
	err = walk(".")
	return out, err
}

func readRegular(root *os.Root, path string, info os.FileInfo, left int64) ([]byte, error) {
	f, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	got, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !got.Mode().IsRegular() || !os.SameFile(info, got) {
		return nil, fmt.Errorf("file changed while reading %s", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, left+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > left {
		return nil, errors.New("stage exceeds 8 MiB")
	}
	return data, nil
}

type Change struct {
	File    string `json:"file"`
	Kind    string `json:"kind"`
	Outside bool   `json:"outside_scope"`
}

func changes(before, after map[string]string, areas []string) []Change {
	var out []Change
	add := func(name, kind string) {
		allowed := false
		for _, a := range areas {
			if name == a || strings.HasPrefix(name, a+"/") {
				allowed = true
				break
			}
		}
		out = append(out, Change{File: name, Kind: kind, Outside: !allowed})
	}
	for name, hash := range before {
		if after[name] == "" {
			add(name, "removed")
		} else if after[name] != hash {
			add(name, "changed")
		}
	}
	for name := range after {
		if before[name] == "" {
			add(name, "added")
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })
	return out
}

// Packet exports only approved requirements and the exact observed files.
// No repository metadata, task notes, verdicts or implementation discussion.
func Packet(r Record, s Snapshot) (string, error) {
	if r.Run == nil || s.Digest() != r.Run.After.Digest {
		return "", errors.New("run acceptance again before exporting")
	}
	brief := struct {
		Run      string            `json:"run"`
		Brief    Brief             `json:"brief"`
		Criteria []Criterion       `json:"criteria"`
		Journeys []Journey         `json:"journeys,omitempty"`
		Manifest map[string]string `json:"sha256"`
	}{r.Run.ID, r.Brief, r.Plan.Criteria, r.Plan.Journeys, s.Manifest}
	body, err := json.MarshalIndent(brief, "", "  ")
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp("", "zmina-acceptance-")
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(dir)
		}
	}()
	for name, content := range s.Files {
		if !local(name) || s.Manifest[name] != Hash(content) {
			return "", errors.New("invalid packet file")
		}
		path := filepath.Join(dir, "delivery", name)
		if err = fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return "", err
		}
		if err = fsx.CreateFile(path, content, 0o600); err != nil {
			return "", err
		}
	}
	if err = fsx.CreateFile(filepath.Join(dir, "brief.json"), body, 0o600); err != nil {
		return "", err
	}
	ok = true
	return dir, nil
}

type Availability struct {
	Source Source `json:"source"`
	File   string `json:"file"`
	Digest string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

func AvailabilityOf(dir, stage string, w work.Work, steps []task.Task, r Record, name string) (Availability, error) {
	if name == "" && r.Plan.Artifact != "" {
		name = filepath.Join(r.Plan.Root, r.Plan.Artifact)
	}
	if !local(name) {
		return Availability{}, errors.New("use --artifact with a local relative path from the handoff")
	}
	proof := work.Proof(steps)
	if w.Closed != nil && len(w.Closed.Proof) > 0 {
		proof = w.Closed.Proof
	}
	src, err := sourceOf(dir, name, proof)
	if err != nil {
		return Availability{}, err
	}
	base, err := os.OpenRoot(stage)
	if err != nil {
		return Availability{}, err
	}
	defer func() { _ = base.Close() }()
	prefix := ""
	for _, part := range strings.Split(name, "/") {
		prefix = filepath.Join(prefix, part)
		info, err := base.Lstat(prefix)
		if err != nil {
			return Availability{}, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return Availability{}, errors.New("artifact cannot traverse a link")
		}
		if prefix != name {
			continue
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return Availability{}, errors.New("artifact must be a nonempty regular file")
		}
		b, err := readRegular(base, prefix, info, maxBytes)
		if err != nil {
			return Availability{}, err
		}
		if len(b) == 0 {
			return Availability{}, errors.New("empty artifact")
		}
		got := Availability{File: name, Source: src, Digest: Hash(b), Bytes: len(b)}
		if r.Run != nil && r.Run.Turn == w.AcceptanceTurn && name == filepath.Join(r.Plan.Root, r.Plan.Artifact) && r.Run.After.Files[r.Plan.Artifact] != got.Digest {
			return got, errors.New("artifact bytes differ from the recorded run")
		}
		return got, nil
	}
	return Availability{}, errors.New("artifact missing")
}

type Scope struct {
	Approved Brief    `json:"approved"`
	Current  Brief    `json:"current"`
	Changes  []Change `json:"changes"`
	Material bool     `json:"material"`
}

func ScopeOf(w work.Work, r Record, s Snapshot) Scope {
	c := Scope{Approved: r.Brief, Current: Intent(w), Changes: changes(r.Before.Files, s.Manifest, r.Plan.Areas)}
	c.Material = c.Approved != c.Current
	for _, f := range c.Changes {
		if f.Outside {
			c.Material = true
		}
	}
	return c
}
