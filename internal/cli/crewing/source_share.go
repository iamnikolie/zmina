package crewing

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
)

// A crew file in git goes from node to node by git, and zmina carries it the whole way when that loses nothing: the node that
// changed it pushes the commit (crew.ShareSource), a node that hears from a peer of the crew that the peer holds another file
// fetches at once rather than at its next quarter hour, and its beat fast-forwards a clean clone (shift's selfFix). A commit that
// asks a node to start a role's copy (crew.UpTrailer, zmina seat place add --up) is read by that node once it has the commit.

const (
	// sourceShareEvery is how long the beat waits after a push it tried before it tries again.
	sourceShareEvery = 2 * time.Minute
	// sourcePeerRefetch is how often a peer's other crew file is fetched for, for sourcePeerWindow after it was first heard.
	sourcePeerRefetch = 2 * time.Minute
	sourcePeerWindow  = 30 * time.Minute
	// upRequestLife is how old an ask to start a role may be and still be done: an older one was for another day.
	upRequestLife = 3 * 24 * time.Hour
)

// Where the beat keeps what it needs between beats, beside the crew file's other marks.
func sourceShareMark(path string) string { return filepath.Join(filepath.Dir(path), "source-share") }
func sourcePeerSums(path string) string {
	return filepath.Join(filepath.Dir(path), "source-peer-sums.json")
}
func sourceSeenHead(path string) string { return filepath.Join(filepath.Dir(path), "source-seen-head") }

// shareCrewEdit pushes the commit a seat command just made of the crew file, and says what came of it: the line that tells the
// owner what is left to do, if anything. It runs after the state lock is let go: a push goes to the network.
func (a *area) shareCrewEdit() {
	path := a.CrewPath()
	src := crew.ReadSource(path)

	if !src.Pending() {
		return
	}

	res := crew.ShareSource(src)
	_ = fsx.WriteFile(sourceShareMark(path), []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o600)

	switch {
	case res.Pushed || res.Rebased:
		fmt.Fprintf(a.Err, "zmina: %s; the other nodes of the crew take it by themselves within a few minutes\n", res.Line())
	case res.Unsure != "":
		fmt.Fprintf(a.Err, "zmina: committed, %s; the ticker tries again in a few minutes\n", res.Line())
	case res.Refused != "":
		fmt.Fprintf(a.Err, "zmina: committed, %s; then git pull takes it on the other nodes (they do it by themselves when "+
			"their clone is clean)\n", res.Line())
	}
}

// sourceShareBeat is the beat's part of carrying the crew file: a push of commits not pushed yet, a fetch when a peer of the crew
// holds another file, and the starts asked of this node by the commits it took. Each is cheap when there is nothing to do: a
// look at the clone and a small file or two.
func (a *area) sourceShareBeat(now time.Time) []string {
	if cli.SourceOf == nil {
		return nil
	}

	path := a.CrewPath()
	src := crew.ReadSource(path)

	if src.Repo == "" {
		return nil
	}

	var lines []string

	if markOlder(sourceShareMark(path), now, sourceShareEvery) {
		_ = fsx.WriteFile(sourceShareMark(path), []byte(now.UTC().Format(time.RFC3339)+"\n"), 0o600)

		lines = append(lines, a.shareRepos(path, src, now)...)
	}

	if a.peerHoldsOther(path, src, now) {
		if err := crew.FetchSource(src, sourceFetchTimeout); err != nil {
			lines = append(lines, "source fetch: "+err.Error())
		} else {
			// The quarter-hour fetch need not come again so soon.
			_ = fsx.WriteFile(crew.Layout{Dir: filepath.Dir(path)}.SourceFetch(), []byte(now.UTC().Format(time.RFC3339)+"\n"), 0o600)
		}
	}

	return append(lines, a.upRequestBeat(path, now)...)
}

// shareRepos commits the work left uncommitted in each clone the crew's settings come from (the crew file's, its agents and kit
// folders'), once it has lain untouched for crew.LeftoverIdle, and pushes what each has committed that its remote has not. A line
// for each that did something or was refused.
func (a *area) shareRepos(path string, src crew.Source, now time.Time) []string {
	node := ""

	repos := []string{src.Repo}

	if cr, err := crew.LoadFile(path); err == nil {
		node = cr.Here

		for _, f := range crew.ReadCrewSource(cr).Folders {
			if f.Repo != "" && !slices.Contains(repos, f.Repo) {
				repos = append(repos, f.Repo)
			}
		}
	}

	if node == "" {
		node = thisNodeName()
	}

	var lines []string

	for _, repo := range repos {
		lock := ""
		if repo == src.Repo {
			lock = path
		}

		if l := crew.CommitLeftovers(repo, lock, node, crew.LeftoverIdle, now); l.Line() != "" {
			lines = append(lines, crew.Tilde(repo)+": "+l.Line())
		}

		if !crew.RepoPending(repo) {
			continue
		}

		if res := crew.ShareRepo(repo, lock); res.Line() != "" {
			lines = append(lines, crew.Tilde(repo)+": "+res.Line())
		}
	}

	return lines
}

// thisNodeName is how a commit names this machine: its node name in the mesh, else "this machine". Never the host's own name,
// which may carry its owner's name into a repository others read.
func thisNodeName() string {
	if me, err := localnode.Open(); err == nil && me.Name != "" {
		return me.Name
	}

	return "this machine"
}

// markOlder reports a mark file older than every, or missing.
func markOlder(mark string, now time.Time, every time.Duration) bool {
	fi, err := os.Stat(mark)

	return err != nil || now.Sub(fi.ModTime()) >= every
}

// peerHoldsOther reports a node of the crew that tells a crew file that is not this one's: one of them changed it, and a fetch here
// sees whether it is this clone that is behind. The file a peer tells need not change when its commit is pushed (a push after the
// edit), so a fetch is made again every sourcePeerRefetch while the peer tells the same other file, for sourcePeerWindow after it
// was first heard; past that the quarter-hour fetch is left to find it.
func (a *area) peerHoldsOther(path string, src crew.Source, now time.Time) bool {
	if src.Upstream == "" {
		return false
	}

	cr, err := crew.LoadFile(path)
	if err != nil || !cr.Spread() {
		return false
	}

	me, err := localnode.Open()
	if err != nil {
		return false
	}

	peers, err := me.Peers()
	if err != nil {
		return false
	}

	key := a.CrewKey()

	// A file of an older build (peer to sum alone) does not read as this one: it is begun again, which costs one fetch.
	seen := map[string]peerFetch{}

	if raw, err := os.ReadFile(sourcePeerSums(path)); err == nil {
		_ = json.Unmarshal(raw, &seen)
	}

	fetch := false

	for _, p := range peers {
		if !cr.HasNode(p.Name) || p.Name == cr.Here {
			continue
		}

		i := slices.IndexFunc(p.Crews, func(h mesh.CrewHealth) bool { return h.Crew == key })
		if i < 0 {
			continue
		}

		sum := p.Crews[i].Sum
		if sum == "" || sum == cr.Sum() {
			continue
		}

		f, ok := seen[p.Name]

		switch {
		case !ok || f.Sum != sum:
			f = peerFetch{Sum: sum, First: now}
		case now.Sub(f.First) >= sourcePeerWindow || now.Sub(f.Last) < sourcePeerRefetch:
			continue
		}

		f.Last = now
		seen[p.Name] = f
		fetch = true
	}

	if fetch {
		if raw, err := json.Marshal(seen); err == nil {
			_ = fsx.WriteFile(sourcePeerSums(path), raw, 0o600)
		}
	}

	return fetch
}

// peerFetch is what the beat keeps of a peer's other crew file: its hash, when it was first heard, when it was last fetched for.
type peerFetch struct {
	Sum   string    `json:"sum"`
	First time.Time `json:"first"`
	Last  time.Time `json:"last"`
}

// upRequestBeat starts the copies of roles that the crew file's commits this node took since the last beat ask of it
// (crew.UpTrailer). The first beat that runs it only notes where the clone is: nothing asked before is started.
func (a *area) upRequestBeat(path string, now time.Time) []string {
	src := crew.ReadSource(path)
	if src.Head == "" {
		return nil
	}

	mark := sourceSeenHead(path)

	raw, err := os.ReadFile(mark)
	from := strings.TrimSpace(string(raw))

	if err != nil || from == "" || from == src.Head {
		if from != src.Head {
			_ = fsx.WriteFile(mark, []byte(src.Head+"\n"), 0o600)
		}

		return nil
	}

	reqs, err := crew.UpRequests(src.Repo, src.Rel, from, src.Head)
	if err != nil {
		return []string{"crew file: the asks to start a role were not read: " + err.Error()}
	}

	// Noted before the starts: an ask is done once, a start that fails is told and not tried at every beat.
	_ = fsx.WriteFile(mark, []byte(src.Head+"\n"), 0o600)

	var lines []string

	for _, r := range reqs {
		if now.Sub(r.At) > upRequestLife {
			continue
		}

		if line := a.startAsked(r); line != "" {
			lines = append(lines, line)
		}
	}

	return lines
}

// startAsked starts this node's copy of the role a commit asked for, handing it its first line: where it is and how to get the
// work from a copy on another node. "" when the ask is not this node's.
func (a *area) startAsked(r crew.UpRequest) string {
	var line string

	err := a.WithState(func(s *shift.Shift) error {
		cr := s.Crew
		if !cr.Spread() || r.Node != cr.Here {
			return nil
		}

		role, err := s.Role(r.Role)
		if err != nil {
			line = fmt.Sprintf("crew file: commit %s asks to start %s here, and the crew has no such role", shortSHA(r.Commit), r.Role)

			return nil //nolint:nilerr // told as a line
		}

		if !cr.PlacedHere(role) {
			line = fmt.Sprintf("crew file: commit %s asks to start %s here, and the file does not place it here (it is on %s)",
				shortSHA(r.Commit), role.Name, cr.WhereIs(role))

			return nil
		}

		if s.IsUp(role.Name) {
			return nil
		}

		if err := s.QueueFrom(role.Name, newCopyLine(cr, role), shift.Facts{From: "zmina"}); err != nil {
			line = fmt.Sprintf("crew file: %s was asked to start here; its first line was not queued: %v", role.Name, err)

			return nil
		}

		if why := s.StartForLine(role.Name); why != "" {
			line = fmt.Sprintf("crew file: %s was asked to start here (commit %s) and did not: %s", role.Name, shortSHA(r.Commit), why)

			return nil
		}

		s.Log(role.Name, "placed-up", "", "started as commit "+shortSHA(r.Commit)+" asked")
		line = fmt.Sprintf("crew file: %s started here, as commit %s asked", role.Name, shortSHA(r.Commit))

		return nil
	})
	if err != nil {
		return fmt.Sprintf("crew file: %s was asked to start here: %v", r.Role, err)
	}

	return line
}

// newCopyLine is the first line of a role's copy started on a node it was just placed on: its files here start empty, and the
// copies on the other nodes hold the work so far.
func newCopyLine(cr *crew.Crew, role *crew.Role) string {
	var others []string

	for _, n := range cr.PlacesOf(role) {
		if n != cr.Here {
			others = append(others, n)
		}
	}

	line := fmt.Sprintf("You are the new copy of %s on node %s: it was just placed here too. Your folders on this machine start "+
		"empty; paths in your instructions are relative to this node's directory.", role.Name, cr.Here)
	if len(others) == 0 {
		return line
	}

	return line + fmt.Sprintf(" The work so far is with your copy on %s. Ask it for a handover first: zmina send %s@%s "+
		"\"handover please: what you are working on, where the files are, what is open; answer with zmina send %s@%s\". "+
		"Its answer comes to you as a line; until then tell the owner you are waiting for it.", strings.Join(others, ", "),
		role.Name, others[0], role.Name, cr.Here)
}

func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}

	return sha
}
