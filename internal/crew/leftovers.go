package crew

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Work left in a clone of the crew's settings and never committed stays on one machine: no other node sees it, and the crew file
// itself starts nothing while it is changed. CommitLeftovers commits it for the owner once nobody has touched it for a while, so
// that ShareRepo pushes it with the rest. It never commits what looks like a secret or a large file, and never while git is in the
// middle of something.

// LeftoverIdle is how long every changed file of a clone must have been left alone before zmina commits them.
const LeftoverIdle = time.Hour

// leftoverMaxSize is the largest new or changed file zmina commits: anything bigger is a hand's to commit or to ignore.
const leftoverMaxSize = 1 << 20

// secretRe matches what a key or a token looks like; secretNameRe the names of files that hold them.
var (
	secretRe = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----|AKIA[0-9A-Z]{16}|xox[abprs]-[0-9A-Za-z-]{10,}|` +
		`gh[pousr]_[0-9A-Za-z]{30,}|glpat-[0-9A-Za-z_-]{20,}|sk-ant-[0-9A-Za-z_-]{20,}|sk-[0-9A-Za-z]{32,}|AIza[0-9A-Za-z_-]{35}`)
	secretNameRe = regexp.MustCompile(`(^|/)(\.env(\..*)?|.*\.pem|.*\.key|id_(rsa|ed25519|ecdsa)|.*credentials.*\.json)$`)
)

// Left is how a look at a clone's uncommitted work came out.
type Left struct {
	// Committed is the commit zmina made of Files ("" for none).
	Committed string
	Files     []string
	// Waiting is why nothing was committed yet, for a reason that passes: a file changed lately, git busy.
	Waiting string
	// Refused is why nothing is committed until a hand acts: a file that looks like a secret, one too large.
	Refused string
}

// Line is what was done or why not, in one line, "" for nothing to say.
func (l Left) Line() string {
	switch {
	case l.Refused != "":
		return "left uncommitted: " + l.Refused
	case l.Committed != "":
		return fmt.Sprintf("committed %d file%s left uncommitted for over %s (%s): %s", len(l.Files), plural(len(l.Files)),
			LeftoverIdle, short(l.Committed), listSome(l.Files, 3))
	}

	return ""
}

// CommitLeftovers commits every change of the clone at repo (changed, new and deleted files git does not ignore) when each of them
// was last written over idle ago, as of now, as one commit that names node. lockPath is a crew file whose history lock the commit
// holds ("" for none).
func CommitLeftovers(repo, lockPath, node string, idle time.Duration, now time.Time) Left {
	if what := gitBusy(repo); what != "" {
		return Left{Waiting: "git is in the middle of " + what}
	}

	files, err := leftoverFiles(repo)
	if err != nil {
		return Left{Waiting: oneLineErr(err)}
	}

	if len(files) == 0 {
		return Left{}
	}

	for _, f := range files {
		full := filepath.Join(repo, filepath.FromSlash(f))

		fi, err := os.Lstat(full)
		if err != nil {
			continue // deleted: nothing to read
		}

		if age := now.Sub(fi.ModTime()); age < idle {
			return Left{Waiting: fmt.Sprintf("%s changed %s ago", f, age.Round(time.Minute))}
		}

		if why := leftoverRefusal(f, full, fi); why != "" {
			return Left{Refused: why}
		}
	}

	if lockPath != "" {
		unlock, err := HistoryOf(lockPath).lock()
		if err != nil {
			return Left{Waiting: oneLineErr(err)}
		}
		defer unlock()
	}

	if err := gitLocked(repo, "add", "-A", "--", "."); err != nil {
		return Left{Waiting: oneLineErr(err)}
	}

	msg := fmt.Sprintf("chore: work left uncommitted on %s, committed by zmina\n\nNothing touched these files for over %s:\n- %s",
		node, idle, strings.Join(files, "\n- "))

	if err := gitLocked(repo, "commit", "--quiet", "--no-verify", "-m", msg); err != nil {
		return Left{Waiting: oneLineErr(err)}
	}

	head, err := gitRun(SourceTimeout, repo, "rev-parse", "HEAD")
	if err != nil {
		return Left{Committed: "?", Files: files}
	}

	return Left{Committed: strings.TrimSpace(string(head)), Files: files}
}

// leftoverRefusal says why a file is not zmina's to commit ("" when it is): a name or a content that looks like a secret, a size
// over leftoverMaxSize, a thing that is not a plain file or a link.
func leftoverRefusal(name, full string, fi os.FileInfo) string {
	switch {
	case secretNameRe.MatchString(name):
		return name + " is named like a file of secrets: a hand commits it or ignores it"
	case fi.Mode()&os.ModeSymlink != 0:
		return ""
	case !fi.Mode().IsRegular():
		return ""
	case fi.Size() > leftoverMaxSize:
		return fmt.Sprintf("%s is %d KB: a hand commits it or ignores it", name, fi.Size()>>10)
	}

	raw, err := os.ReadFile(full)
	if err != nil {
		return name + " could not be read: " + oneLineErr(err)
	}

	if secretRe.Match(raw) {
		return name + " looks like it holds a key or a token: a hand looks at it"
	}

	return ""
}

// leftoverFiles are the clone's changes git does not ignore, each once, by its path in the clone.
func leftoverFiles(repo string) ([]string, error) {
	out, err := gitRun(SourceTimeout, repo, "status", "--porcelain=v1", "-z", "--untracked-files=all")
	if err != nil {
		return nil, err
	}

	var files []string

	recs := strings.Split(string(out), "\x00")
	for i := 0; i < len(recs); i++ {
		rec := recs[i]
		if len(rec) < 4 {
			continue
		}

		files = append(files, rec[3:])

		// A rename or a copy is followed by its old name.
		if rec[0] == 'R' || rec[0] == 'C' {
			i++
		}
	}

	return files, nil
}
