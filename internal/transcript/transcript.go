// Package transcript is one Claude Code conversation as files that travel between nodes: packed from the namespace it ran
// in (the session's <id>.jsonl and its folder <id>/ of subagents and tool results, under <namespace>/projects/<project>/),
// staged on another node in checked chunks, and placed there under that node's namespace and working directory, with the
// working directory each line records rewritten, so that claude --resume <id> finds it and goes on with what was said.
package transcript

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Max is the most a packed conversation holds: a conversation larger than this is refused before it is read past it.
const Max = 64 << 20

// slugMax is the longest project folder name Claude Code uses as it is: a longer working directory gets a cut name with a hash
// of its own, which zmina does not reproduce, so such a directory is refused instead of placed where claude would not look.
const slugMax = 200

// filesMax is the most files one conversation brings: its jsonl and the files of its folder.
const filesMax = 20000

// manifestName is the first entry of a bundle: what the bundle says of itself.
const manifestName = "zmina-transcript.json"

// manifestMax is the most bytes of the manifest.
const manifestMax = 64 << 10

// plainSession is the id of a Claude conversation: a UUID as Claude Code makes it, or a name of letters, digits and dashes;
// never a path.
var plainSession = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,127}$`)

// PlainSession reports whether id can be a conversation's id.
func PlainSession(id string) bool { return plainSession.MatchString(id) }

// Manifest is what a bundle says of itself: the conversation and where it ran.
type Manifest struct {
	V       int    `json:"v"`
	Session string `json:"session"`
	// Cwd is the working directory the conversation ran in on the node it was packed on, Home that node's home directory:
	// the two prefixes the target rewrites to its own.
	Cwd  string `json:"cwd"`
	Home string `json:"home"`
}

// Bundle is a packed conversation: a tar of the manifest and the conversation's files, and its sha256 in hex.
type Bundle struct {
	Session string
	Data    []byte
	Sum     string
}

// Sum is the sha256 of data in hex.
func Sum(data []byte) string {
	s := sha256.Sum256(data)

	return hex.EncodeToString(s[:])
}

// Slug is the name Claude Code gives the folder of a project under <namespace>/projects: its path with every character but a letter
// or a digit turned into '-'.
func Slug(dir string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}

		return '-'
	}, dir)
}

// RealDir is dir as a claude started in it sees its working directory: its links resolved (on macOS /tmp is /private/tmp), so the
// project folder and the cwd of its lines are named by that path. A dir that does not resolve stays as it is.
func RealDir(dir string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}

	return filepath.Clean(dir)
}

// ProjectDir is the folder Claude Code keeps the conversations started in dir under, in namespace (Slug). dir is taken as it is: a
// caller with a path that may hold links passes RealDir of it. A path whose name would be longer than Claude Code keeps as it is is
// refused.
func ProjectDir(namespace, dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("working directory %q is not an absolute path", dir)
	}

	slug := Slug(dir)

	if len(slug) > slugMax {
		return "", fmt.Errorf("working directory %s is longer than the %d characters Claude Code names a project folder by as it is", dir, slugMax)
	}

	return filepath.Join(namespace, "projects", slug), nil
}

// Pack packs conversation session of namespace, which ran in dir, with home the home directory of this node: its jsonl and
// every regular file of its folder (links and other kinds are left out). The sizes are added up before a byte is read: a
// conversation over Max is refused then. A jsonl is cut after its last line break, so a line being written as it is read does
// not travel half. dir and home are taken as claude sees them, their links resolved (RealDir).
func Pack(namespace, dir, home, session string) (Bundle, error) {
	if !PlainSession(session) {
		return Bundle{}, fmt.Errorf("conversation %q: an id of letters, digits and dashes", session)
	}

	if !filepath.IsAbs(home) {
		return Bundle{}, fmt.Errorf("home %q is not an absolute path", home)
	}

	if filepath.IsAbs(dir) {
		dir, home = RealDir(dir), RealDir(home)
	}

	proj, err := ProjectDir(namespace, dir)
	if err != nil {
		return Bundle{}, err
	}

	files, err := listFiles(proj, session)
	if err != nil {
		return Bundle{}, err
	}

	var total int64
	for _, f := range files {
		total += f.size
	}

	if total > Max {
		return Bundle{}, fmt.Errorf("conversation %s is %d bytes: at most %d travel", session, total, Max)
	}

	man, err := json.Marshal(Manifest{V: 1, Session: session, Cwd: filepath.Clean(dir), Home: filepath.Clean(home)})
	if err != nil {
		return Bundle{}, err
	}

	var buf bytes.Buffer

	tw := tar.NewWriter(&buf)
	if err := addEntry(tw, manifestName, man); err != nil {
		return Bundle{}, err
	}

	for _, f := range files {
		data, err := readUpTo(filepath.Join(proj, filepath.FromSlash(f.name)), f.size)
		if err != nil {
			return Bundle{}, err
		}

		if strings.HasSuffix(f.name, ".jsonl") {
			data = data[:bytes.LastIndexByte(data, '\n')+1]
		}

		if err := addEntry(tw, f.name, data); err != nil {
			return Bundle{}, err
		}
	}

	if err := tw.Close(); err != nil {
		return Bundle{}, err
	}

	if buf.Len() > Max {
		return Bundle{}, fmt.Errorf("conversation %s packs to %d bytes: at most %d travel", session, buf.Len(), Max)
	}

	return Bundle{Session: session, Data: buf.Bytes(), Sum: Sum(buf.Bytes())}, nil
}

type packFile struct {
	name string // slash path under the project folder
	size int64
}

// listFiles is the conversation's jsonl, then the regular files of its folder in walk order, with their sizes.
func listFiles(proj, session string) ([]packFile, error) {
	main := filepath.Join(proj, session+".jsonl")

	st, err := os.Lstat(main)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no conversation %s under %s", session, proj)
	}

	if err != nil {
		return nil, err
	}

	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", main)
	}

	files := []packFile{{name: session + ".jsonl", size: st.Size()}}
	side := filepath.Join(proj, session)

	if st, err := os.Lstat(side); errors.Is(err, fs.ErrNotExist) || err == nil && !st.IsDir() {
		return files, nil
	} else if err != nil {
		return nil, err
	}

	err = filepath.WalkDir(side, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !d.Type().IsRegular() {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(proj, p)
		if err != nil {
			return err
		}

		if len(files) >= filesMax {
			return fmt.Errorf("conversation %s has more than %d files", session, filesMax)
		}

		files = append(files, packFile{name: filepath.ToSlash(rel), size: info.Size()})

		return nil
	})

	return files, err
}

// readUpTo reads at most size bytes of a file: one that grew since it was measured gives what it held then.
func readUpTo(p string, size int64) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}

	defer func() { _ = f.Close() }()

	return io.ReadAll(io.LimitReader(f, size))
}

func addEntry(tw *tar.Writer, name string, data []byte) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data)), Typeflag: tar.TypeReg, Format: tar.FormatPAX}); err != nil {
		return err
	}

	_, err := tw.Write(data)

	return err
}

// Read checks a bundle against its sum and reads it: the manifest and each file by its slash path under the project folder. Every
// name is the conversation's jsonl or a path in its folder, with no step up, no absolute path, no link and no name twice.
func Read(data []byte, sum string) (Manifest, map[string][]byte, error) {
	switch {
	case len(data) > Max:
		return Manifest{}, nil, fmt.Errorf("a conversation of %d bytes: at most %d travel", len(data), Max)
	case Sum(data) != sum:
		return Manifest{}, nil, errors.New("the conversation does not match its sha256")
	}

	tr := tar.NewReader(bytes.NewReader(data))

	hdr, err := tr.Next()
	if err != nil || hdr.Name != manifestName || hdr.Typeflag != tar.TypeReg || hdr.Size > manifestMax {
		return Manifest{}, nil, errors.New("the bundle does not start with its manifest")
	}

	var man Manifest
	if raw, err := io.ReadAll(tr); err != nil {
		return Manifest{}, nil, err
	} else if err := json.Unmarshal(raw, &man); err != nil {
		return Manifest{}, nil, fmt.Errorf("the manifest does not read: %w", err)
	}

	switch {
	case man.V != 1:
		return Manifest{}, nil, fmt.Errorf("a manifest of version %d: this zmina reads 1", man.V)
	case !PlainSession(man.Session):
		return Manifest{}, nil, fmt.Errorf("conversation %q: an id of letters, digits and dashes", man.Session)
	case !filepath.IsAbs(man.Cwd) || !filepath.IsAbs(man.Home):
		return Manifest{}, nil, errors.New("the manifest's working directory and home are absolute paths")
	}

	files := map[string][]byte{}

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return Manifest{}, nil, err
		}

		if err := checkName(man.Session, hdr); err != nil {
			return Manifest{}, nil, err
		}

		if _, dup := files[hdr.Name]; dup {
			return Manifest{}, nil, fmt.Errorf("%s is in the bundle twice", hdr.Name)
		}

		if len(files) >= filesMax {
			return Manifest{}, nil, fmt.Errorf("more than %d files", filesMax)
		}

		raw, err := io.ReadAll(tr)
		if err != nil {
			return Manifest{}, nil, err
		}

		files[hdr.Name] = raw
	}

	if _, ok := files[man.Session+".jsonl"]; !ok {
		return Manifest{}, nil, fmt.Errorf("the bundle holds no %s.jsonl", man.Session)
	}

	return man, files, nil
}

// checkName refuses an entry that is not a regular file of the conversation: its jsonl or a plain path in its folder.
func checkName(session string, hdr *tar.Header) error {
	name := hdr.Name

	switch {
	case hdr.Typeflag != tar.TypeReg:
		return fmt.Errorf("%q is not a regular file", name)
	case name == session+".jsonl":
		return nil
	case path.Clean(name) != name || path.IsAbs(name) || strings.Contains(name, `\`) || !strings.HasPrefix(name, session+"/"):
		return fmt.Errorf("%q is no file of conversation %s", name, session)
	}

	for part := range strings.SplitSeq(name, "/") {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("%q is no file of conversation %s", name, session)
		}
	}

	return nil
}
