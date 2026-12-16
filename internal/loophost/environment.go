// Package loophost runs the merge loop’s Git and verification steps on this machine.
package loophost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/loop"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/turn"
)

// Env is the loop's world on this machine: git and make; tmp is the machine's temp dir, where its checks write ("": os.TempDir)
// and a gate that cannot have its own directory builds; cache is the user's cache dir, where the gates' worktrees are kept between
// runs ("": none, they are kept under tmp); turnWait is how long a gate waits for the machine's test turn (0:
// donecheck.DefaultWait).
type Env struct {
	C        *crew.Crew
	Env      []string
	Tmp      string
	Cache    string
	TurnWait time.Duration
}

// New is the loop's world with env, its checks' TMPDIR in the machine's temp dir and the gate's worktrees in the user's
// cache dir (none: in the temp dir), both with their links resolved. macOS's temp dir is under /var, a link to /private/var, and
// git and the code under test give paths with links resolved: a test that compares one with a path under the unresolved TMPDIR
// fails in the gate and passes in a check run elsewhere. The worktrees are not in the temp dir because macOS clears what it holds
// that was not touched for about 3 days, and a gate whose worktree went in an idle weekend builds cold.
func New(c *crew.Crew, env []string) *Env {
	tmp := ResolvedDir(os.TempDir())

	var cache string

	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		cache = ResolvedDir(dir)
	}

	return &Env{C: c, Env: append(tmux.WithoutEnv(env, []string{"TMPDIR"}), "TMPDIR="+tmp), Tmp: tmp, Cache: cache}
}

// ResolvedDir is dir with its links resolved, or as it is when they cannot be.
func ResolvedDir(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}

	return dir
}

func (e *Env) Git(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, LoopGitTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = e.Env
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()

	return string(out), err
}

// Make runs make target in dir (the gate's worktree) in the machine's test turn, for the whole of it: lint and vet run in the
// queue as the tests do, not beside other checks. A turn not got is the machine's fault (loop.ErrEnv), not a failed gate.
func (e *Env) Make(ctx context.Context, dir, target string) (string, error) {
	spec := donecheck.Spec{Run: "make " + target, Timeout: LoopVerifyTimeout}

	wait := e.TurnWait
	if wait <= 0 {
		wait = donecheck.DefaultWait
	}

	env, release, err := e.TakeTurn(ctx, dir, spec.Run+" (merge gate)", wait)
	if err != nil {
		return "", err
	}

	defer release()

	r := donecheck.Run(ctx, spec, dir, env)

	switch {
	case r.Passed():
		return r.Tail(), nil
	case r.Environment():
		return r.Tail(), fmt.Errorf("%w: %s", loop.ErrEnv, r.Fault())
	}

	return r.Tail(), &loop.Failed{Err: errors.New(r.Failure(spec.Limit())), Lines: r.Failing()}
}

// DoneCheck runs the crew's done_check s in dir, as closing a task runs it: in the machine's test turn when s asks for one (and
// this run does not hold it already), passed down in ZMINA_TEST_TURN. A turn not got, or a check that could not run, is the
// machine's fault (loop.ErrEnv), not a failed check.
func (e *Env) DoneCheck(ctx context.Context, dir string, s donecheck.Spec) (string, error) {
	env := e.Env

	if s.Turn {
		var (
			release func()
			err     error
		)

		if env, release, err = e.TakeTurn(ctx, dir, donecheck.Line(s.Run), s.WaitLimit()); err != nil {
			return "", err
		}

		defer release()
	}

	r := donecheck.Run(ctx, s, dir, env)

	switch {
	case r.Passed():
		return r.Tail(), nil
	case r.Environment():
		return r.Tail(), fmt.Errorf("%w: %s", loop.ErrEnv, r.Fault())
	}

	return r.Tail(), &loop.Failed{Err: errors.New(r.Failure(s.Limit())), Lines: r.Failing()}
}

// TakeTurn takes the machine's test turn (internal/turn) for cmd, run in dir, waiting up to wait for it in order of arrival: the
// env to run it in, with the turn passed down in ZMINA_TEST_TURN, and release, which gives the turn back. A run that holds a turn
// already (the process's env names it) takes none, and runs in e.env. A turn not got is the machine's fault (loop.ErrEnv), not
// a failed check. Who.Cmd is what a waiting run shows of the one that holds it.
func (e *Env) TakeTurn(ctx context.Context, dir, cmd string, wait time.Duration) (env []string, release func(), err error) {
	if held := os.Getenv(turn.EnvTurn); held != "" && turn.Held(held) {
		return e.Env, func() {}, nil
	}

	m, err := turn.FromEnv(os.Getenv)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: the machine's test turn: %w", loop.ErrEnv, err)
	}

	var crewPath string
	if e.C != nil {
		crewPath = e.C.Path
	}

	t, err := m.Take(ctx, turn.Who{Crew: crewPath, Dir: dir, Cmd: cmd}, wait, func(turn.Status) {})
	if err != nil {
		return nil, nil, fmt.Errorf("%w: the machine's test turn: %w", loop.ErrEnv, err)
	}

	return turn.Env(e.Env, t.Path), func() { _ = t.Release() }, nil
}

// GateDir is the gate's directory for repo: one for each repository, loop.GateDirName/<the repository's last name>-<the first 8 hex
// of the sha256 of its path with links resolved> under the user's cache dir (<cache>/zmina/gate; under the temp dir, as
// loop.TempGateDirName/<name>, when there is no cache dir or the folder cannot be made), kept between runs (Go's build and test
// cache is keyed by the package directory, so a gate in a new one builds and tests cold, and macOS clears an old temp dir). The
// run holds an exclusive lock on <dir>.lock until release. When the lock is held (another gate of the repository, in this process
// or another), or cannot be taken, the gate gets a new empty directory of its own under the temp dir, which release takes away
// with its worktree: two gates never share one.
func (e *Env) GateDir(repo string) (string, func(), error) {
	root := e.Tmp
	if root == "" {
		root = os.TempDir()
	}

	root = ResolvedDir(root)

	folder := filepath.Join(root, loop.TempGateDirName)

	if e.Cache != "" {
		if cached := filepath.Join(ResolvedDir(e.Cache), loop.GateDirName); os.MkdirAll(cached, 0o700) == nil {
			folder = cached
		}
	}

	dir := filepath.Join(folder, GateName(repo))

	if unlock, ok := lockGateDir(dir); ok {
		return dir, unlock, nil
	}

	fresh, err := os.MkdirTemp(root, "zmina-loop-")
	if err != nil {
		return "", nil, err
	}

	return fresh, func() {
		_, _ = e.Git(context.Background(), repo, "worktree", "remove", "--force", fresh)
		_ = os.RemoveAll(fresh)
	}, nil
}

func (e *Env) Remove(dir string) error { return os.RemoveAll(dir) }

func (e *Env) Now() time.Time { return time.Now() }

// How long the loop's commands may run: make verify on the merge (the Makefile keeps it within 25m), and the git calls.
const (
	LoopVerifyTimeout = "30m"
	LoopGitTimeout    = 5 * time.Minute
)

// GateName is the name of repo's gate directory: the repository's last name and 8 hex of the hash of its path as it resolves, so
// that one path gives one directory, and two repositories of one name two.
func GateName(repo string) string {
	path := repo
	if real, err := filepath.EvalSymlinks(repo); err == nil {
		path = real
	}

	path = filepath.Clean(path)
	sum := sha256.Sum256([]byte(path))

	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}

		return '_'
	}, filepath.Base(path))

	if name = strings.Trim(name, "._"); name == "" {
		name = "repo"
	}

	return name + "-" + hex.EncodeToString(sum[:])[:8]
}

// lockGateDir takes dir's lock, <dir>.lock, exclusively and without waiting: unlock lets go of it; ok is false when it is held or
// cannot be taken. The lock file stays where it is: taking a lock off a file that is removed races with the one who opens it.
func lockGateDir(dir string) (unlock func(), ok bool) {
	if os.MkdirAll(filepath.Dir(dir), 0o700) != nil {
		return nil, false
	}

	f, err := os.OpenFile(dir+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}

	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		_ = f.Close()

		return nil, false
	}

	return func() { _ = f.Close() }, true
}
