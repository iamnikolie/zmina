package space

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// The history of a space is a bare Git repository its home alone writes, through plumbing only: no hooks (core.hooksPath
// is an empty folder), no attributes and so no filters (none is read, and objects are hashed with --no-filters), no
// transport (protocol.allow never), no configuration but the repository's own, no template. Nobody pushes to it and
// nothing is fetched from it as Git: clients get the revisions it builds.

// ref is the one branch of the history.
const ref = "refs/heads/main"

// zeroOID is the object a removal names in update-index --index-info.
const zeroOID = "0000000000000000000000000000000000000000"

// gitRun runs git on the history repository of h. stdin may be nil; env adds to the environment it builds from nothing.
func (h Home) gitRun(ctx context.Context, stdin io.Reader, env []string, args ...string) ([]byte, error) {
	cmd := h.gitCmd(ctx, stdin, env, args...)

	var out, errb bytes.Buffer

	cmd.Stdout, cmd.Stderr = &out, &errb

	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}

	return out.Bytes(), nil
}

// gitCmd is git on the history repository of h, made safe as gitRun says, not started.
func (h Home) gitCmd(ctx context.Context, stdin io.Reader, env []string, args ...string) *exec.Cmd {
	empty := filepath.Join(h.Dir, "empty")

	full := append([]string{
		"--git-dir=" + h.repo(),
		"-c", "core.hooksPath=" + empty,
		"-c", "core.attributesFile=" + os.DevNull,
		"-c", "core.excludesFile=" + os.DevNull,
		"-c", "core.fsmonitor=false",
		"-c", "core.autocrlf=false",
		"-c", "gc.auto=0",
		"-c", "maintenance.auto=false",
		"-c", "protocol.allow=never",
		"-c", "commit.gpgSign=false",
	}, args...)

	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + empty,
		"XDG_CONFIG_HOME=" + empty,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_ALLOW_PROTOCOL=",
		"LC_ALL=C",
	}, env...)
	cmd.Stdin = stdin

	return cmd
}

// initRepo makes the history repository when it is not there yet: bare, from an empty template, so it holds no hook.
func (h Home) initRepo(ctx context.Context) error {
	empty := filepath.Join(h.Dir, "empty")
	if err := fsx.MkdirAll(empty, 0o700); err != nil {
		return err
	}

	if _, err := os.Stat(filepath.Join(h.repo(), "objects")); err == nil {
		return nil
	}

	tmp := h.repo() + ".init"
	_ = os.RemoveAll(tmp)

	cmd := exec.CommandContext(ctx, "git", "-c", "init.defaultBranch=main", "init", "-q", "--bare", "--template="+empty, tmp)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + empty, "XDG_CONFIG_HOME=" + empty, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "LC_ALL=C"}

	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git init: %w: %s", err, strings.TrimSpace(string(out)))
	}

	if err := os.Rename(tmp, h.repo()); err != nil {
		return err
	}

	return fsx.SyncDir(h.Dir)
}

// head is the revision the history's branch points to, empty when it has none yet.
func (h Home) head(ctx context.Context) (string, error) {
	out, err := h.gitRun(ctx, nil, nil, "for-each-ref", "--format=%(objectname)", ref)
	if err != nil {
		return "", err
	}

	rev := strings.TrimSpace(string(out))
	if rev != "" && !revRe.MatchString(rev) {
		return "", fmt.Errorf("history %s: %q is not a revision", h.repo(), rev)
	}

	return rev, nil
}

// treeEntry is one file of a revision: its Git object and size.
type treeEntry struct {
	oid  string
	size int64
}

// lsTree is every file of rev, path to object. An empty rev is the empty space.
func (h Home) lsTree(ctx context.Context, rev string) (map[string]treeEntry, error) {
	out := map[string]treeEntry{}
	if rev == "" {
		return out, nil
	}

	raw, err := h.gitRun(ctx, nil, nil, "ls-tree", "-r", "-z", "-l", "--full-tree", rev)
	if err != nil {
		return nil, err
	}

	for rec := range bytes.SplitSeq(raw, []byte{0}) {
		if len(rec) == 0 {
			continue
		}

		meta, path, ok := bytes.Cut(rec, []byte{'\t'})
		if !ok {
			return nil, fmt.Errorf("git ls-tree: %q does not read", rec)
		}

		f := strings.Fields(string(meta))
		if len(f) != 4 || f[1] != "blob" || f[0] != "100644" {
			return nil, fmt.Errorf("git ls-tree: %s holds %q at %s, and the space holds regular files only", rev, meta, path)
		}

		n, err := strconv.ParseInt(f[3], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("git ls-tree: size %q", f[3])
		}

		out[string(path)] = treeEntry{oid: f[2], size: n}
	}

	return out, nil
}

// hashObjects writes the files at paths into the history as blobs, with no filter, and returns their objects in order.
func (h Home) hashObjects(ctx context.Context, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}

	raw, err := h.gitRun(ctx, strings.NewReader(strings.Join(paths, "\n")+"\n"), nil, "hash-object", "-w", "--no-filters", "--stdin-paths")
	if err != nil {
		return nil, err
	}

	oids := strings.Fields(string(raw))
	if len(oids) != len(paths) {
		return nil, fmt.Errorf("git hash-object: %d objects for %d files", len(oids), len(paths))
	}

	return oids, nil
}

// writeTree builds the tree of base with changes made (path to object; an empty object removes the path) and returns it.
// It goes through an index of its own that it removes after.
func (h Home) writeTree(ctx context.Context, base string, changes map[string]string) (string, error) {
	tmp := filepath.Join(h.Dir, "tmp")
	if err := fsx.MkdirAll(tmp, 0o700); err != nil {
		return "", err
	}

	f, err := os.CreateTemp(tmp, "index-")
	if err != nil {
		return "", err
	}

	index := f.Name()
	_ = f.Close()
	_ = os.Remove(index)

	defer func() { _ = os.Remove(index); _ = os.Remove(index + ".lock") }()

	env := []string{"GIT_INDEX_FILE=" + index}

	readArgs := []string{"read-tree", "--empty"}
	if base != "" {
		readArgs = []string{"read-tree", base}
	}

	if _, err := h.gitRun(ctx, nil, env, readArgs...); err != nil {
		return "", err
	}

	var info bytes.Buffer

	for p, oid := range changes {
		if oid == "" {
			fmt.Fprintf(&info, "0 %s\t%s\x00", zeroOID, p)
		} else {
			fmt.Fprintf(&info, "100644 %s\t%s\x00", oid, p)
		}
	}

	if _, err := h.gitRun(ctx, &info, env, "update-index", "-z", "--index-info"); err != nil {
		return "", err
	}

	out, err := h.gitRun(ctx, nil, env, "write-tree")
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(out)), nil
}

// commitTree makes the commit of tree over parent (none for the first), its author text who (not an identity), at at.
func (h Home) commitTree(ctx context.Context, tree, parent, who string, at time.Time, msg string) (string, error) {
	date := fmt.Sprintf("@%d +0000", at.Unix())
	env := []string{"GIT_AUTHOR_NAME=" + who, "GIT_AUTHOR_EMAIL=", "GIT_AUTHOR_DATE=" + date,
		"GIT_COMMITTER_NAME=zmina", "GIT_COMMITTER_EMAIL=", "GIT_COMMITTER_DATE=" + date}

	args := []string{"commit-tree", tree, "-F", "-"}
	if parent != "" {
		args = []string{"commit-tree", tree, "-p", parent, "-F", "-"}
	}

	out, err := h.gitRun(ctx, strings.NewReader(msg), env, args...)
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(string(out)), nil
}

// moveRef points the branch at rev when it still points at was (empty: it has none): the accepted head is published in
// this one step, after every object it needs.
func (h Home) moveRef(ctx context.Context, rev, was string) error {
	_, err := h.gitRun(ctx, nil, nil, "update-ref", "-m", "space", ref, rev, was)

	return err
}

// catFile reads the objects oids with git cat-file --batch: their content, in order.
func (h Home) catFile(ctx context.Context, oids []string) ([][]byte, error) {
	if len(oids) == 0 {
		return nil, nil
	}

	raw, err := h.gitRun(ctx, strings.NewReader(strings.Join(oids, "\n")+"\n"), nil, "cat-file", "--batch")
	if err != nil {
		return nil, err
	}

	out := make([][]byte, 0, len(oids))

	for range oids {
		head, rest, ok := bytes.Cut(raw, []byte{'\n'})
		if !ok {
			return nil, errors.New("git cat-file: cut short")
		}

		f := strings.Fields(string(head))
		if len(f) != 3 {
			return nil, fmt.Errorf("git cat-file: %q", head)
		}

		n, err := strconv.Atoi(f[2])
		if err != nil || n < 0 || n+1 > len(rest) {
			return nil, fmt.Errorf("git cat-file: %q", head)
		}

		out = append(out, rest[:n])
		raw = rest[n+1:]
	}

	return out, nil
}

// sumObjects reads the blobs oids with git cat-file --batch and gives each one's size and SHA-256, in order. It streams:
// one object at a time passes through, never the whole of them in memory.
func (h Home) sumObjects(ctx context.Context, oids []string) ([]manifestEntry, error) {
	if len(oids) == 0 {
		return nil, nil
	}

	var errb bytes.Buffer

	cmd := h.gitCmd(ctx, strings.NewReader(strings.Join(oids, "\n")+"\n"), nil, "cat-file", "--batch")
	cmd.Stderr = &errb

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	out, rerr := readSums(bufio.NewReader(stdout), oids)
	if rerr != nil {
		_, _ = io.Copy(io.Discard, stdout)
	}

	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("git cat-file: %w: %s", err, strings.TrimSpace(errb.String()))
	}

	return out, rerr
}

// readSums reads cat-file --batch output for oids, hashing each object as it passes.
func readSums(r *bufio.Reader, oids []string) ([]manifestEntry, error) {
	out := make([]manifestEntry, 0, len(oids))

	for _, oid := range oids {
		head, err := r.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("git cat-file: cut short: %w", err)
		}

		f := strings.Fields(head)
		if len(f) != 3 || f[0] != oid || f[1] != "blob" {
			return nil, fmt.Errorf("git cat-file: %q for %s", strings.TrimSpace(head), oid)
		}

		n, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("git cat-file: %q", strings.TrimSpace(head))
		}

		sum := sha256.New()
		if _, err := io.CopyN(sum, r, n); err != nil {
			return nil, fmt.Errorf("git cat-file: cut short: %w", err)
		}

		if b, err := r.ReadByte(); err != nil || b != '\n' {
			return nil, errors.New("git cat-file: an object not followed by its newline")
		}

		out = append(out, manifestEntry{Size: n, SHA256: hex.EncodeToString(sum.Sum(nil)), OID: oid})
	}

	return out, nil
}

// revList is the revisions after since up to head, oldest first; an empty since is all of them.
func (h Home) revList(ctx context.Context, since, head string) ([]string, error) {
	if head == "" {
		return nil, nil
	}

	args := []string{"rev-list", "--reverse", head}
	if since != "" {
		args = append(args, "^"+since)
	}

	out, err := h.gitRun(ctx, nil, nil, args...)
	if err != nil {
		return nil, err
	}

	return strings.Fields(string(out)), nil
}

// isAncestor reports whether rev is head or a revision before it.
func (h Home) isAncestor(ctx context.Context, rev, head string) bool {
	if rev == "" || head == "" {
		return rev == ""
	}

	_, err := h.gitRun(ctx, nil, nil, "merge-base", "--is-ancestor", rev, head)

	return err == nil
}
