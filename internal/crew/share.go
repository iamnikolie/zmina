package crew

import (
	"fmt"
	"strings"
	"time"
)

// The crew file is one file for every node of a crew, and git carries it: a change committed on one node reaches the others
// when it is pushed and they fast-forward (FastForward). ShareSource is the push: zmina sends what the clone has committed that its
// remote branch has not, the crew's settings and the work beside them. A branch that follows no remote, a rebase that stops and a
// merge to put on top are left to a hand.

// ShareTimeout bounds one call of ShareSource that goes to the network: the fetch before it, and the push.
const ShareTimeout = 60 * time.Second

// Shared is how an attempt to push the crew file's commits came out.
type Shared struct {
	// Pushed is that the commits went to the remote branch: N of them, to To (origin/main).
	Pushed bool
	N      int
	To     string
	// Rebased is that the clone was behind the remote branch and its commits were put on top of it first. A commit whose change
	// the remote branch already had (the same edit made on two nodes, as a move does) went in it; nothing may be left to push.
	Rebased bool
	// Refused is why nothing was pushed, for a reason that holds until a hand acts: a commit of another file, a change in the
	// tree, two changes of one place in the file.
	Refused string
	// Unsure is why nothing can be said: no network, git busy, the remote moved meanwhile. A later try may push.
	Unsure string
}

// Line is what was done, in one line, "" for nothing to do.
func (s Shared) Line() string {
	switch {
	case s.Refused != "":
		return "not pushed: " + s.Refused
	case s.Unsure != "":
		return "not pushed yet: " + s.Unsure
	case s.Pushed:
		return fmt.Sprintf("pushed %d commit%s to %s", s.N, plural(s.N), s.To)
	case s.Rebased:
		return "the remote branch held the change already: level with " + s.To
	}

	return ""
}

// Pending reports a clone with commits of its own that ShareSource would push: the cheap look, from the source read.
func (s Source) Pending() bool { return s.Repo != "" && s.Upstream != "" && s.Ahead > 0 }

// ShareSource pushes what the clone of the crew file holds that the remote branch it follows does not: every commit of the branch,
// of the crew file or of anything else, as the owner would push it. A clone that is also behind has them put on top of the remote's
// first (git rebase), only when its tracked files hold no change, git is in the middle of nothing and no commit of its own is a
// merge; a rebase that stops is undone whole. It never pushes another branch and never forces.
func ShareSource(s Source) Shared {
	switch {
	case s.Repo == "" || s.State == SourceNoRepo || s.State == SourceUnread:
		return Shared{}
	case s.State != SourceClean:
		return Shared{Refused: "the crew file has a change not committed"}
	}

	return ShareRepo(s.Repo, s.Path)
}

// ShareRepo is ShareSource for any clone the crew's settings come from: repo its top; lockPath a crew file whose history lock the
// rebase holds ("" for none: a clone that holds no crew file).
func ShareRepo(repo, lockPath string) Shared {
	st, err := treeState(repo)

	switch {
	case err != nil:
		return Shared{Unsure: oneLineErr(err)}
	case st.branch == "":
		return Shared{Refused: "the clone is on no branch"}
	case !st.upstream:
		return Shared{Refused: "its branch follows no remote branch"}
	}

	remote, ref, err := pushTarget(repo, st.branch)
	if err != nil {
		return Shared{Refused: oneLineErr(err)}
	}

	to := remote + "/" + strings.TrimPrefix(ref, "refs/heads/")

	if _, err := gitRunEnv(ShareTimeout, repo, []string{"GIT_SSH_COMMAND=" + sshBatch(repo)},
		"fetch", "--quiet", "--no-tags", "--no-recurse-submodules"); err != nil {
		return Shared{Unsure: oneLineErr(err)}
	}

	branch := st.branch

	if st, err = treeState(repo); err != nil {
		return Shared{Unsure: oneLineErr(err)}
	}

	switch {
	case st.branch != branch || !st.upstream:
		return Shared{Unsure: "its branch changed since it was read"}
	case st.ahead == 0:
		return Shared{}
	}

	out := Shared{To: to}

	if st.behind > 0 {
		if merge, err := ownMerge(repo); err != nil {
			return Shared{Unsure: oneLineErr(err)}
		} else if merge != "" {
			return Shared{Refused: fmt.Sprintf("the clone is behind its remote and commit %s of its own is a merge: a hand puts it on top", merge)}
		}

		moved, why := rebaseOnto(repo, lockPath)
		if why.Refused != "" || why.Unsure != "" {
			return why
		}

		out.Rebased = moved

		if st, err = treeState(repo); err != nil {
			return Shared{Unsure: oneLineErr(err)}
		}

		if st.ahead == 0 {
			return out
		}
	}

	res, perr := gitRunEnv(ShareTimeout, repo, []string{"GIT_SSH_COMMAND=" + sshBatch(repo)},
		"push", "--porcelain", remote, "HEAD:"+ref)
	if perr != nil {
		text := string(res) + " " + perr.Error()

		switch {
		case strings.Contains(text, "fetch first"), strings.Contains(text, "non-fast-forward"), strings.Contains(text, "no answer in"):
			// Another node pushed between the fetch and the push, or the network was slow: the next try fetches again.
			return Shared{Unsure: "the remote branch moved meanwhile, or did not answer"}
		}

		return Shared{Refused: "the remote refused it: " + oneLineErr(perr)}
	}

	out.Pushed, out.N = true, st.ahead

	return out
}

// RepoPending reports a clone with commits its remote branch does not have, as of its last fetch: the cheap look before ShareRepo.
func RepoPending(repo string) bool {
	st, err := treeState(repo)

	return err == nil && st.upstream && st.ahead > 0
}

// tree is how a clone stands as a whole: its branch, against its remote, and how many tracked files hold a change.
type tree struct {
	branch         string
	upstream       bool
	ahead, behind  int
	changedTracked int
}

func treeState(repo string) (tree, error) {
	out, err := gitRun(SourceTimeout, repo, "status", "--porcelain=v2", "--branch", "--untracked-files=no")
	if err != nil {
		return tree{}, err
	}

	var t tree

	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case line == "":
		case strings.HasPrefix(line, "# branch.head "):
			if b := strings.TrimPrefix(line, "# branch.head "); b != "(detached)" {
				t.branch = b
			}
		case strings.HasPrefix(line, "# branch.upstream "):
			t.upstream = true
		case strings.HasPrefix(line, "# branch.ab "):
			for _, f := range strings.Fields(strings.TrimPrefix(line, "# branch.ab ")) {
				var n int

				_, _ = fmt.Sscanf(f[1:], "%d", &n)

				if f[0] == '+' {
					t.ahead = n
				} else {
					t.behind = n
				}
			}
		case strings.HasPrefix(line, "#"):
		default:
			t.changedTracked++
		}
	}

	return t, nil
}

// ownMerge is the first commit of the clone's own (not on its remote branch) that is a merge, "" for none: a rebase would flatten it.
func ownMerge(repo string) (string, error) {
	out, err := gitRun(SourceTimeout, repo, "rev-list", "--merges", "@{upstream}..HEAD")
	if err != nil {
		return "", err
	}

	if line := strings.TrimSpace(firstLine(string(out))); line != "" {
		return short(line), nil
	}

	return "", nil
}

// rebaseOnto puts the clone's commits on top of the remote branch, with the crew file's history lock held so that no zmina
// command commits in the middle of it. moved is that it ran; a refusal or an unsure answer comes back as a Shared.
func rebaseOnto(repo, lockPath string) (moved bool, why Shared) {
	if lockPath != "" {
		unlock, err := HistoryOf(lockPath).lock()
		if err != nil {
			return false, Shared{Unsure: oneLineErr(err)}
		}
		defer unlock()
	}

	st, err := treeState(repo)

	switch {
	case err != nil:
		return false, Shared{Unsure: oneLineErr(err)}
	case st.changedTracked > 0:
		return false, Shared{Refused: fmt.Sprintf("the clone is behind its remote and has %d changed file%s, so its commits are not put "+
			"on top of the remote's: a hand does it", st.changedTracked, plural(st.changedTracked))}
	}

	if what := gitBusy(repo); what != "" {
		return false, Shared{Refused: "git is in the middle of " + what + " there"}
	}

	env := []string{"GIT_EDITOR=true", "GIT_SEQUENCE_EDITOR=true"}
	if _, err := gitRunEnv(FastForwardTimeout, repo, env, "-c", "rebase.autoStash=false", "rebase", "--quiet", "@{upstream}"); err != nil {
		_, _ = gitRunEnv(FastForwardTimeout, repo, env, "rebase", "--abort")

		return false, Shared{Refused: "its commits and the remote's change one place of a file: a hand merges them " +
			"(" + oneLineErr(err) + ")"}
	}

	return true, Shared{}
}

// pushTarget is where the branch pushes: the remote it follows and the branch there.
func pushTarget(repo, branch string) (remote, ref string, err error) {
	r, err := gitRun(SourceTimeout, repo, "config", "--get", "branch."+branch+".remote")
	if err != nil {
		return "", "", fmt.Errorf("branch %s names no remote", branch)
	}

	m, err := gitRun(SourceTimeout, repo, "config", "--get", "branch."+branch+".merge")
	if err != nil {
		return "", "", fmt.Errorf("branch %s names no remote branch", branch)
	}

	remote, ref = strings.TrimSpace(string(r)), strings.TrimSpace(string(m))
	if remote == "" || remote == "." || ref == "" {
		return "", "", fmt.Errorf("branch %s follows a local branch, not a remote one", branch)
	}

	return remote, ref, nil
}

// UpTrailer is the key of the trailer of a crew file commit that asks the node it names to start its copy of a role, once that
// node has the commit: "Zmina-Up: analyst@beta". zmina seat place add --up writes it; the beat of the node it names reads it
// (UpRequests) from the commits it took, by its own fast-forward or a hand's pull.
const UpTrailer = "Zmina-Up"

// UpLine is the trailer that asks node to start role.
func UpLine(role, node string) string { return UpTrailer + ": " + role + "@" + node }

// UpRequest is one ask to start a role's copy, read from a commit of the crew file.
type UpRequest struct {
	Commit, Role, Node string
	At                 time.Time
}

// UpRequests reads the asks to start a role (UpTrailer) in the commits of the crew file after from, up to and with to. A from
// that is not in to's history (a rewritten branch, a commit gone) gives none: what was asked before it is not known, and
// nothing old is started on a guess. Oldest first.
func UpRequests(repo, rel, from, to string) ([]UpRequest, error) {
	if repo == "" || from == "" || to == "" || from == to {
		return nil, nil
	}

	if _, err := gitRun(SourceTimeout, repo, "merge-base", "--is-ancestor", from, to); err != nil {
		return nil, nil //nolint:nilerr // not an ancestor, or not known: nothing is read, as the doc says
	}

	out, err := gitRun(SourceTimeout, repo, "log", "--reverse", "--format=%x00%H%x1f%ct%x1f%B", from+".."+to, "--", ":(literal)"+rel)
	if err != nil {
		return nil, err
	}

	var reqs []UpRequest

	for _, rec := range strings.Split(string(out), "\x00") {
		parts := strings.SplitN(rec, "\x1f", 3)
		if len(parts) != 3 {
			continue
		}

		var secs int64

		_, _ = fmt.Sscanf(parts[1], "%d", &secs)

		for _, line := range strings.Split(parts[2], "\n") {
			key, val, ok := strings.Cut(strings.TrimSpace(line), ":")
			if !ok || !strings.EqualFold(strings.TrimSpace(key), UpTrailer) {
				continue
			}

			role, node, ok := strings.Cut(strings.TrimSpace(val), "@")
			if !ok || role == "" || node == "" || strings.ContainsAny(role+node, " \t/") {
				continue
			}

			reqs = append(reqs, UpRequest{Commit: strings.TrimSpace(parts[0]), Role: role, Node: node, At: time.Unix(secs, 0).UTC()})
		}
	}

	return reqs, nil
}
