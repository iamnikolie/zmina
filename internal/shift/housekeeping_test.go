package shift

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/testgit"
)

// withTodo gives the shift an owner's todo, as a crew has, and returns it.
func withTodo(f fix) *asks.Store {
	store := &asks.Store{Dir: f.s.Crew.Layout().Asks()}
	f.s.Asks = store

	return store
}

// housekeeping is the items zmina made for the owner, open or not, oldest first.
func housekeeping(t *testing.T, store *asks.Store) []asks.Ask {
	t.Helper()

	all, _, err := store.Scan()
	require.NoError(t, err)

	var out []asks.Ask

	for _, a := range all {
		if a.By == housekeepingBy {
			out = append(out, a)
		}
	}

	return out
}

// crewNotes is what the dispatcher was told about the crew file's source: the signals waiting for it, and the health notes.
func crewNotes(f fix) []string {
	var out []string

	for _, v := range append(append([]string{}, f.s.State.Signals...), f.s.State.Notes...) {
		if strings.Contains(v, "crew file:") {
			out = append(out, v)
		}
	}

	return out
}

// gitIdentity gives the test's git an identity and no config of the machine's.
func gitIdentity(t *testing.T) {
	t.Helper()

	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "alex", "GIT_AUTHOR_EMAIL": "alex@example.com",
		"GIT_COMMITTER_NAME": "alex", "GIT_COMMITTER_EMAIL": "alex@example.com",
	} {
		t.Setenv(k, v)
	}
}

// officeClone is a clone with the crew file committed, and a second clone that pushes: push(n) commits a change there and pushes it,
// fetch makes the first one see it. The shift reads the crew file's source from the first, as the ticker does.
type officeClone struct {
	t           *testing.T
	clone, file string
	other       string
	n           int
}

func newOffice(t *testing.T, f fix) *officeClone {
	t.Helper()
	gitIdentity(t)

	root := t.TempDir()
	remote, clone, other := filepath.Join(root, "remote.git"), filepath.Join(root, "office"), filepath.Join(root, "other")

	testgit.Run(t, root, "init", "-q", "--bare", "-b", "main", remote)
	testgit.Run(t, root, "clone", "-q", remote, clone)
	require.NoError(t, os.WriteFile(filepath.Join(clone, "crew.yaml"), []byte("roles: {}\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(clone, "README.md"), []byte("office\n"), 0o644))
	testgit.Run(t, clone, "add", "crew.yaml", "README.md")
	testgit.Run(t, clone, "commit", "-q", "-m", "start")
	testgit.Run(t, clone, "push", "-q", "-u", "origin", "main")
	testgit.Run(t, root, "clone", "-q", remote, other)

	// The source names the clone with its links followed.
	clone, err := filepath.EvalSymlinks(clone)
	require.NoError(t, err)

	o := &officeClone{t: t, clone: clone, file: filepath.Join(clone, "crew.yaml"), other: other}
	f.s.SourceOf = func() crew.Source { return crew.ReadSource(o.file) }

	return o
}

// push commits a change to a file nobody here holds, in the other clone, pushes it, and fetches it here.
func (o *officeClone) push() {
	o.t.Helper()

	o.n++
	require.NoError(o.t, os.WriteFile(filepath.Join(o.other, "notes.txt"), []byte(strings.Repeat("x\n", o.n)), 0o644))
	testgit.Run(o.t, o.other, "add", "notes.txt")
	testgit.Run(o.t, o.other, "commit", "-q", "-m", "notes")
	testgit.Run(o.t, o.other, "push", "-q")
	require.NoError(o.t, crew.FetchSource(crew.ReadSource(o.file), crew.SourceTimeout))
}

// A clone ahead of its remote stays the dispatcher's line, word for word: a crew's standing order matches its source and its text.
func TestAheadStillReachesTheDispatcherWithItsTextIntact(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	store := withTodo(f)
	sourceAs(f, &crew.Source{File: "/office/crew.yaml", Repo: "/office", Rel: "crew.yaml", State: crew.SourceClean,
		Branch: "main", Upstream: "origin/main", Head: "0123456789", Ahead: 4})

	f.s.Tick()
	f.s.Tick()

	want := "crew file: the clone /office has 4 commits not pushed to origin/main: other nodes do not have them"
	assert.True(t, f.s.Noted("zmina", want), "source zmina, text as the order's `has` reads it: %v", f.s.State.Signals)
	assert.Len(t, crewNotes(f), 1, "told once however many beats")
	assert.Empty(t, housekeeping(t, store), "nothing of it goes to the owner's todo")
}

// Commits made a moment ago are zmina's to push, not news: the dispatcher hears of them only once they stood AheadQuiet unpushed.
func TestFreshCommitsNotPushedYetAreNotTold(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	withTodo(f)
	sourceAs(f, &crew.Source{File: "/office/crew.yaml", Repo: "/office", Rel: "crew.yaml", State: crew.SourceClean,
		Branch: "main", Upstream: "origin/main", Head: "0123456789", Ahead: 1, AheadSince: f.s.Now().Add(-time.Minute)})

	f.s.Tick()
	assert.Empty(t, crewNotes(f), "a commit a minute old is the ticker's to push")

	sourceAs(f, &crew.Source{File: "/office/crew.yaml", Repo: "/office", Rel: "crew.yaml", State: crew.SourceClean,
		Branch: "main", Upstream: "origin/main", Head: "0123456789", Ahead: 1, AheadSince: f.s.Now().Add(-AheadQuiet - time.Minute)})

	f.s.Tick()
	assert.Len(t, crewNotes(f), 1, "one that stayed unpushed is told")
}

// A clone behind its remote with a clean tree is moved by zmina itself and logged: nothing goes to the dispatcher or the owner.
func TestACleanCloneBehindIsFastForwardedAndLogged(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	store := withTodo(f)
	o := newOffice(t, f)
	o.push()
	o.push()

	before := testgit.Run(t, o.clone, "rev-parse", "HEAD")
	remote := testgit.Run(t, o.clone, "rev-parse", "origin/main")
	require.NotEqual(t, before, remote)

	f.s.Tick()

	assert.Equal(t, remote, testgit.Run(t, o.clone, "rev-parse", "HEAD"), "the clone is level with the remote branch")
	assert.Equal(t, "main", testgit.Run(t, o.clone, "branch", "--show-current"))
	assert.Equal(t, remote, testgit.Run(t, o.other, "rev-parse", "origin/main"), "nothing was pushed or reset")

	require.Equal(t, 1, eventsOf(f, "source-ff"))
	assert.Contains(t, eventDetails(f, "source-ff"), "was 2 commits behind origin/main with nothing changed in it: zmina fast-forwarded it")
	assert.Contains(t, eventDetails(f, "source-ff"), "now at "+remote[:8])

	assert.Empty(t, crewNotes(f), "nothing for the dispatcher")
	assert.Empty(t, housekeeping(t, store), "nothing for the owner")

	f.s.Tick()
	assert.Equal(t, 1, eventsOf(f, "source-ff"), "level: nothing more to do")
}

// A clone behind its remote with a change in its tree is not touched: one item on the owner's todo, from zmina, with the command;
// a later beat adds none, a growing count updates it, the owner's close is not undone while it lasts, and the item closes by
// itself once the clone is level again.
func TestADirtyCloneBehindIsOneTodoItemUntilItIsLevel(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	store := withTodo(f)
	o := newOffice(t, f)
	o.push()

	// Someone's work in the clone: a changed tracked file (not the crew file: that would stop the crew starting, which is told to
	// the dispatcher).
	readme := filepath.Join(o.clone, "README.md")
	require.NoError(t, os.WriteFile(readme, []byte("mine\n"), 0o644))
	before := testgit.Run(t, o.clone, "rev-parse", "HEAD")

	f.s.Tick()
	f.s.Tick()

	assert.Equal(t, before, testgit.Run(t, o.clone, "rev-parse", "HEAD"), "zmina did not touch the clone")
	raw, err := os.ReadFile(readme)
	require.NoError(t, err)
	assert.Equal(t, "mine\n", string(raw), "nor its changed file")
	assert.Zero(t, eventsOf(f, "source-ff"))
	assert.Empty(t, crewNotes(f), "nothing for the dispatcher")

	items := housekeeping(t, store)
	require.Len(t, items, 1, "one item however many beats")
	first := items[0]
	assert.True(t, first.Open())
	assert.Equal(t, "zmina", first.Role, "marked as zmina's own")
	assert.Equal(t, "source/clone"+o.clone+"/behind/origin/main", first.Cond)
	assert.Contains(t, first.Title, " is behind origin/main")
	assert.Contains(t, first.Text, "1 commit behind origin/main")
	assert.Contains(t, first.Text, "zmina did not pull it itself: its working tree has 1 changed or new file.")
	assert.Contains(t, first.Text, "To fix it, run: git -C "+crew.CmdPath(o.clone)+" pull --ff-only")

	// More commits land: the same item says so, none is added.
	o.push()
	f.s.Tick()

	items = housekeeping(t, store)
	require.Len(t, items, 1)
	assert.Equal(t, first.ID, items[0].ID, "updated, not repeated")
	assert.Contains(t, items[0].Text, "2 commits behind origin/main")

	// The owner puts it aside while the clone is still behind: it is not made again.
	_, err = store.Close(first.ID, asks.Done, "later", *f.now)
	require.NoError(t, err)
	f.s.Tick()
	assert.Len(t, housekeeping(t, store), 1, "said once while it lasts")

	// Level again: the owner drops his change and pulls. Nothing is open, and the mark is gone.
	testgit.Run(t, o.clone, "checkout", "--", "README.md")
	testgit.Run(t, o.clone, "pull", "-q", "--ff-only")
	f.s.Tick()

	for k := range f.s.State.RecordNotified {
		assert.False(t, strings.HasPrefix(k, housekeepingMark), "a condition that cleared is forgotten: %s", k)
	}

	// It comes back: said again, as a new item.
	require.NoError(t, os.WriteFile(readme, []byte("mine again\n"), 0o644))
	o.push()
	f.s.Tick()

	items = housekeeping(t, store)
	require.Len(t, items, 2)
	assert.True(t, items[1].Open())
}

// A git that did not answer (an index lock, a time out, a sibling's pull in the way) is no reason to tell the owner anything: nothing is
// raised for it, and an item already open is not closed for it either, so none flaps between beats.
func TestAGitThatDidNotAnswerRaisesNothingAndClosesNothing(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	store := withTodo(f)
	o := newOffice(t, f)
	o.push()

	f.s.FastForward = func(crew.Source) crew.Moved { return crew.Moved{Unsure: "git did not answer in 30s"} }

	f.s.Tick()
	f.s.Tick()

	assert.Empty(t, housekeeping(t, store), "a clone that is clean and behind, not moved for a doubt, is not an item")
	assert.Empty(t, crewNotes(f), "nor a line for the dispatcher")
	assert.Zero(t, eventsOf(f, "source-ff"))

	// Next beat git answers: the clone is moved, as it always was to be.
	f.s.FastForward = nil
	f.s.Tick()

	assert.Equal(t, 1, eventsOf(f, "source-ff"))
	assert.Empty(t, housekeeping(t, store))

	// A clone held by a change in its tree is an item; a beat where git did not answer leaves it open and adds none.
	require.NoError(t, os.WriteFile(filepath.Join(o.clone, "README.md"), []byte("mine\n"), 0o644))
	o.push()
	f.s.Tick()

	items := housekeeping(t, store)
	require.Len(t, items, 1)
	require.True(t, items[0].Open())

	f.s.FastForward = func(crew.Source) crew.Moved { return crew.Moved{Unsure: "git did not answer in 30s"} }
	f.s.Tick()
	f.s.Tick()

	items = housekeeping(t, store)
	require.Len(t, items, 1, "no second item")
	assert.True(t, items[0].Open(), "and not closed by a beat that learned nothing")
	assert.Zero(t, eventsOf(f, "housekeeping-closed"))
}

// A clone another zmina pulled between the read and the fast-forward is level: nothing is raised, and nothing is logged as done.
func TestACloneThatWasPulledMeanwhileRaisesNothing(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	store := withTodo(f)
	o := newOffice(t, f)
	o.push()

	// A change in the tree would be refused; the pull of the sibling comes first and the clone is level when it is looked at again.
	require.NoError(t, os.WriteFile(filepath.Join(o.clone, "README.md"), []byte("mine\n"), 0o644))
	f.s.FastForward = func(crew.Source) crew.Moved {
		testgit.Run(t, o.clone, "checkout", "--", "README.md")
		testgit.Run(t, o.clone, "pull", "-q", "--ff-only")

		return crew.Moved{Level: true, Unsure: "it is not behind any more"}
	}

	f.s.Tick()

	assert.Empty(t, housekeeping(t, store))
	assert.Empty(t, crewNotes(f))
	assert.Zero(t, eventsOf(f, "source-ff"), "this beat did not move it")
}

// When the clone moved but cannot be read again, nothing is known of it: no item is raised for the behind it was read with, and
// the move is logged all the same.
func TestACloneThatCannotBeReadAfterTheMoveRaisesNothing(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	store := withTodo(f)
	o := newOffice(t, f)
	o.push()

	read := f.s.SourceOf
	f.s.FastForward = func(src crew.Source) crew.Moved {
		m := crew.FastForward(src)
		f.s.SourceOf = func() crew.Source { return crew.Source{File: o.file, State: crew.SourceUnread, Err: assert.AnError} }

		return m
	}

	f.s.Tick()

	assert.Equal(t, 1, eventsOf(f, "source-ff"))
	assert.Empty(t, housekeeping(t, store))
	assert.Empty(t, crewNotes(f))

	f.s.SourceOf = read
}

// Of the crews of a machine whose files lie in one clone, one raises the item: another that is told the duty is not its own raises none,
// closes the one it had, and raises it again when the duty comes back; a duty that cannot be asked about changes nothing.
func TestOnlyTheCrewThatKeepsTheCloneRaisesItsItem(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	store := withTodo(f)
	o := newOffice(t, f)
	o.push()
	require.NoError(t, os.WriteFile(filepath.Join(o.clone, "README.md"), []byte("mine\n"), 0o644))

	duties := &scriptedDuties{kept: true}
	f.s.Duties = duties

	f.s.Tick()

	items := housekeeping(t, store)
	require.Len(t, items, 1)
	require.True(t, items[0].Open())
	assert.Contains(t, duties.asked, "clone"+o.clone, "the duty is the clone, the same for every crew whose file lies in it")

	// Another crew of the machine keeps it now.
	duties.kept = false
	f.s.Tick()

	items = housekeeping(t, store)
	require.Len(t, items, 1, "no second item")
	assert.False(t, items[0].Open(), "the one this crew had is closed: the other crew's is the owner's")
	assert.Contains(t, items[0].Answer, "another crew of this machine keeps it")

	f.s.Tick()
	assert.Len(t, housekeeping(t, store), 1, "and none is made")

	// Not known who keeps it: nothing is made.
	duties.kept, duties.err = true, errors.New("the lock is held")
	f.s.Tick()
	assert.Len(t, housekeeping(t, store), 1)

	// The duty is this crew's again.
	duties.err = nil
	f.s.Tick()
	items = housekeeping(t, store)
	require.Len(t, items, 2)
	assert.True(t, items[1].Open())

	// Not known who keeps it, with an item open: it stays open.
	duties.err = errors.New("the lock is held")
	f.s.Tick()
	assert.True(t, housekeeping(t, store)[1].Open())
}

// The item closes by itself, and says who closed it, once the clone is level again.
func TestTheItemClosesWhenTheCloneIsLevelAgain(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	store := withTodo(f)
	o := newOffice(t, f)
	o.push()

	require.NoError(t, os.WriteFile(filepath.Join(o.clone, "README.md"), []byte("mine\n"), 0o644))
	f.s.Tick()

	items := housekeeping(t, store)
	require.Len(t, items, 1)
	require.True(t, items[0].Open())

	// The owner drops his change and pulls: level.
	testgit.Run(t, o.clone, "checkout", "--", "README.md")
	testgit.Run(t, o.clone, "pull", "-q", "--ff-only")
	f.s.Tick()

	items = housekeeping(t, store)
	require.Len(t, items, 1)
	assert.False(t, items[0].Open(), "closed")
	assert.Equal(t, asks.Done, items[0].State)
	assert.Empty(t, items[0].ClosedBy, "by zmina itself")
	assert.Contains(t, items[0].Answer, "zmina closed it")
	assert.Empty(t, store.Pending())
	assert.Equal(t, 1, eventsOf(f, "housekeeping-closed"))
}

// A folder of settings with files not committed is one item too, and a clone zmina cannot ask about changes none: only a read
// that worked closes an item.
func TestAGitThatCouldNotBeAskedClosesNothing(t *testing.T) {
	f := fixtureWith(t, crewYAML)
	store := withTodo(f)
	src := &crew.Source{File: "/office/crew.yaml", Repo: "/office", Rel: "crew.yaml", State: crew.SourceClean,
		Branch: "main", Upstream: "origin/main", Head: "0123456789",
		Folders: []crew.FolderSource{{What: "agents", Dir: "/office/agents", Repo: "/office", Changed: []string{"dev/AGENT.md"}}}}
	sourceAs(f, src)
	f.s.FastForward = func(crew.Source) crew.Moved { return crew.Moved{} }

	f.s.Tick()

	items := housekeeping(t, store)
	require.Len(t, items, 1)
	assert.Equal(t, "source/folder/office/agents/agents/changed", items[0].Cond)
	assert.Contains(t, items[0].Text, "agents /office/agents: 1 file not committed (dev/AGENT.md)")
	assert.Contains(t, items[0].Text, "To fix it, run: git -C /office status --short -- /office/agents")

	// The crew file's git cannot be asked: the clone says nothing, and the item stays.
	*src = crew.Source{File: "/office/crew.yaml", State: crew.SourceUnread, Err: assert.AnError}
	f.s.sourceRead = nil
	f.s.Tick()
	assert.True(t, housekeeping(t, store)[0].Open(), "an unread clone is no news")

	// The folder itself cannot be read while the clone can: its item stays too, and none is made for the read.
	*src = crew.Source{File: "/office/crew.yaml", Repo: "/office", Rel: "crew.yaml", State: crew.SourceClean,
		Branch: "main", Upstream: "origin/main", Head: "0123456789",
		Folders: []crew.FolderSource{{What: "agents", Dir: "/office/agents", Err: assert.AnError}}}
	f.s.sourceRead = nil
	f.s.Tick()
	items = housekeeping(t, store)
	require.Len(t, items, 1)
	assert.True(t, items[0].Open())

	// Committed: it closes.
	*src = crew.Source{File: "/office/crew.yaml", Repo: "/office", Rel: "crew.yaml", State: crew.SourceClean,
		Branch: "main", Upstream: "origin/main", Head: "0123456789"}
	f.s.sourceRead = nil
	f.s.Tick()
	assert.Empty(t, store.Pending())
}

// A role whose session runs the hooks of an older zmina is one item on the owner's todo, from zmina, with the restart that fixes
// it; the item closes once the session runs this zmina's hooks, and the dispatcher is told nothing of it.
func TestStaleHooksBecomeATodoItemThatClosesAtTheRestart(t *testing.T) {
	f, _ := nativeFixture(t, crewYAML)
	store := withTodo(f)
	upNative(t, f, "designer")
	f.s.Self = "/opt/zmina-now"
	f.s.State.Role("designer").Hooks = hooksNone

	r, err := f.s.Role("designer")
	require.NoError(t, err)

	b := &tickBeat{now: *f.now}
	f.s.hooksWatch(b, "designer", r, true)
	f.s.hooksWatch(b, "designer", r, true)

	assert.Empty(t, b.notes, "the dispatcher is told nothing")

	items := housekeeping(t, store)
	require.Len(t, items, 1, "once however many beats")
	assert.Equal(t, "zmina", items[0].Role)
	assert.Equal(t, "hooks/designer/stale", items[0].Cond)
	assert.Contains(t, items[0].Text, "designer runs without zmina's turn-end hook and session-start hook")
	assert.Contains(t, items[0].Text, "To fix it, run: zmina --crew "+shellWord(f.s.Crew.Path)+" restart "+shellWord("designer")+" --continue")

	// Still stale a beat later, its session unchanged: the item stays open.
	f.s.hooksWatch(b, "designer", r, true)
	assert.True(t, housekeeping(t, store)[0].Open())

	// Restarted with this zmina: its hooks are this zmina's, and the item closes.
	exe := filepath.Join(t.TempDir(), "zmina")
	require.NoError(t, os.WriteFile(exe, nil, 0o600))
	f.s.State.Role("designer").Hooks = exe
	f.s.hooksWatch(b, "designer", r, true)

	assert.False(t, housekeeping(t, store)[0].Open())
	assert.Empty(t, b.notes)
}

// Without a todo the same findings go to the dispatcher as they did.
func TestWithoutATodoStaleHooksAreTheDispatchersNote(t *testing.T) {
	f, _ := nativeFixture(t, crewYAML)
	upNative(t, f, "designer")
	f.s.Self = "/opt/zmina-now"
	f.s.State.Role("designer").Hooks = hooksNone

	r, err := f.s.Role("designer")
	require.NoError(t, err)

	b := &tickBeat{now: *f.now}
	f.s.hooksWatch(b, "designer", r, true)

	require.Len(t, b.notes, 1)
	assert.Contains(t, b.notes[0], "designer: runs without zmina's turn-end hook")
}

// failingTodo is a todo that cannot be written.
type failingTodo struct{ *asks.Store }

func (failingTodo) Add(asks.Ask, time.Time) (asks.Ask, error) {
	return asks.Ask{}, errors.New("disk full")
}

// A todo that cannot be written loses nothing: the finding goes to the dispatcher as a note, and the condition is raised by the beat
// that can.
func TestATodoThatCannotBeWrittenFallsBackToTheDispatcher(t *testing.T) {
	f, _ := nativeFixture(t, crewYAML)
	store := withTodo(f)
	f.s.Asks = failingTodo{store}

	var warned []error

	f.s.Warn = func(err error) { warned = append(warned, err) }

	upNative(t, f, "designer")
	f.s.Self = "/opt/zmina-now"
	f.s.State.Role("designer").Hooks = hooksNone

	r, err := f.s.Role("designer")
	require.NoError(t, err)

	b := &tickBeat{now: *f.now}
	f.s.hooksWatch(b, "designer", r, true)

	require.Len(t, b.notes, 1, "told to the dispatcher instead")
	assert.Contains(t, b.notes[0], "designer: runs without zmina's turn-end hook")
	require.Len(t, warned, 1)
	assert.Contains(t, warned[0].Error(), "disk full")

	// The same condition from the source: nothing is marked raised, so a beat with a working todo raises it.
	made, err := f.s.Raise(Condition{Key: "source/behind/origin/main", Title: "t", Text: "x", Fix: "y"})
	require.Error(t, err)
	assert.False(t, made)
	assert.False(t, f.s.State.RecordNotified[housekeepingMark+"source/behind/origin/main"])

	f.s.Asks = store
	made, err = f.s.Raise(Condition{Key: "source/behind/origin/main", Title: "t", Text: "x", Fix: "y"})
	require.NoError(t, err)
	assert.True(t, made)
}

// scriptedDuties is shift.Duties that answers as a test says: who keeps what, and that nothing was closed by the owner.
type scriptedDuties struct {
	kept  bool
	err   error
	asked []string
}

func (d *scriptedDuties) Hold(duty string) (bool, error) {
	d.asked = append(d.asked, duty)

	return d.kept, d.err
}

func (d *scriptedDuties) OwnerClosed(string) (bool, error) { return false, d.err }
func (d *scriptedDuties) NoteOwnerClosed(string) error     { return nil }
func (d *scriptedDuties) Reopen(string) error              { return nil }
func (d *scriptedDuties) Release(string)                   {}

// board is the duties of one machine for tests: who holds each, what the owner closed, and the crews on it (each with its own todo).
type board struct {
	holder map[string]string
	closed map[string]bool
	seats  []*seat
}

// seat is one crew's view of the board.
type seat struct {
	b     *board
	name  string
	f     fix
	store *asks.Store
}

func newBoard() *board { return &board{holder: map[string]string{}, closed: map[string]bool{}} }

// join puts a crew with its own todo on the board.
func (b *board) join(name string, f fix) *seat {
	st := &seat{b: b, name: name, f: f, store: withTodo(f)}
	f.s.Duties = st
	b.seats = append(b.seats, st)

	return st
}

// lapse is the holder of the duty falling silent: the next to ask takes it.
func (b *board) lapse(duty string) { delete(b.holder, duty) }

func (st *seat) Hold(duty string) (bool, error) {
	if who, ok := st.b.holder[duty]; ok && who != st.name {
		return false, nil
	}

	st.b.holder[duty] = st.name

	return true, nil
}

func (st *seat) OwnerClosed(cond string) (bool, error) { return st.b.closed[cond], nil }
func (st *seat) NoteOwnerClosed(cond string) error     { st.b.closed[cond] = true; return nil }
func (st *seat) Reopen(cond string) error              { delete(st.b.closed, cond); return nil }

func (st *seat) Release(cond string) {
	for _, other := range st.b.seats {
		if other != st {
			_, _ = Yield(other.store, other.f.s.State, cond, *st.f.now)
		}
	}
}

// open is the items of zmina's own housekeeping still open in this crew's todo.
func (st *seat) open(t *testing.T) []asks.Ask {
	t.Helper()

	var out []asks.Ask

	for _, a := range housekeeping(t, st.store) {
		if a.Open() {
			out = append(out, a)
		}
	}

	return out
}

// folderSource is a crew file in the clone /office whose settings folder dir holds files not committed (none when changed is empty).
func folderSource(dir string, changed ...string) *crew.Source {
	src := &crew.Source{File: "/office/crew.yaml", Repo: "/office", Rel: "crew.yaml", State: crew.SourceClean,
		Branch: "main", Upstream: "origin/main", Head: "0123456789"}
	if len(changed) > 0 {
		src.Folders = []crew.FolderSource{{What: "agents", Dir: dir, Repo: "/office", Changed: changed}}
	}

	return src
}

// A crew's own folder is its own duty: another crew of the clone holding the clone's drift does not hold its item back, nor is the item
// it has taken for another's. Two crews that share a folder have one item for it between them.
func TestAFolderIsItsOwnDutyNotTheClones(t *testing.T) {
	m := newBoard()
	a, b, c := m.join("a", fixtureWith(t, crewYAML)), m.join("b", fixtureWith(t, crewYAML)), m.join("c", fixtureWith(t, crewYAML))

	behind := func() *crew.Source {
		src := folderSource("/office/agents-b", "dev/AGENT.md")
		src.Behind = 1

		return src
	}

	// Crews a and b are in one clone, behind its remote with a change in its tree: a asks first and holds the clone. b's folder has
	// files not committed, c has the same folder as b's and c's clone is level.
	refuse := func(crew.Source) crew.Moved { return crew.Moved{Refused: "its working tree has 1 changed or new file"} }
	srcA, srcB, srcC := behind(), behind(), folderSource("/office/agents-b", "dev/AGENT.md")
	srcA.Folders = nil

	for _, st := range []struct {
		s   *seat
		src *crew.Source
	}{{a, srcA}, {b, srcB}, {c, srcC}} {
		sourceAs(st.s.f, st.src)
		st.s.f.s.FastForward = refuse
	}

	for range 2 {
		a.f.s.Tick()
		b.f.s.Tick()
		c.f.s.Tick()
	}

	require.Len(t, a.open(t), 1)
	assert.Equal(t, "source/clone/office/behind/origin/main", a.open(t)[0].Cond, "a holds the clone's drift")

	require.Len(t, b.open(t), 1, "b's folder is not held back by a's clone, and b's behind is a's")
	assert.Equal(t, "source/folder/office/agents-b/agents/changed", b.open(t)[0].Cond)
	assert.Contains(t, b.open(t)[0].Title, "files not committed")

	assert.Empty(t, c.open(t), "c has the folder b has: b keeps it")

	// The item b has is not closed as another crew's while a goes on holding the clone.
	b.f.s.Tick()
	require.Len(t, b.open(t), 1)
	assert.Zero(t, eventsOf(b.f, "housekeeping-closed"))
}

// A crew that stops leaves its open item in its own todo: the crew that takes the duty over closes it, and has its own.
func TestTheCrewThatTakesADutyClosesWhatTheLastHolderLeft(t *testing.T) {
	m := newBoard()
	a, b := m.join("a", fixtureWith(t, crewYAML)), m.join("b", fixtureWith(t, crewYAML))

	for _, st := range []*seat{a, b} {
		sourceAs(st.f, folderSource("/office/agents", "dev/AGENT.md"))
		st.f.s.FastForward = func(crew.Source) crew.Moved { return crew.Moved{} }
	}

	a.f.s.Tick()
	b.f.s.Tick()
	require.Len(t, a.open(t), 1)
	require.Empty(t, b.open(t))

	// a stops. A beat of b's takes the duty over.
	m.lapse("folder/office/agents")
	*b.f.now = b.f.now.Add(15 * time.Minute)
	b.f.s.Tick()

	assert.Len(t, b.open(t), 1, "b has its own")
	assert.Empty(t, a.open(t), "and a's is closed, though a is not running")

	items := housekeeping(t, a.store)
	require.Len(t, items, 1)
	assert.Contains(t, items[0].Answer, "another crew of this machine keeps it now")
	assert.Empty(t, a.f.s.State.RecordNotified[housekeepingMark+"source/folder/office/agents/agents/changed"], "and a does not remember saying it")

	// a comes back: the duty is b's, nothing new.
	a.f.s.Tick()
	assert.Empty(t, a.open(t))
	assert.Len(t, b.open(t), 1)
}

// What the owner closed stays closed for the condition, whoever holds the duty: the crew that takes it over does not make it again,
// until the condition clears and comes back.
func TestTheOwnersCloseIsKeptWhenTheDutyChangesHands(t *testing.T) {
	m := newBoard()
	a, b := m.join("a", fixtureWith(t, crewYAML)), m.join("b", fixtureWith(t, crewYAML))

	src := folderSource("/office/agents", "dev/AGENT.md")
	for _, st := range []*seat{a, b} {
		sourceAs(st.f, src)
	}

	a.f.s.Tick()
	items := a.open(t)
	require.Len(t, items, 1)

	// The owner puts it aside; a's beat says so to the board.
	_, err := a.store.Close(items[0].ID, asks.Done, "later", *a.f.now)
	require.NoError(t, err)
	a.f.s.Tick()
	assert.Empty(t, a.open(t), "not made again by a")

	// a stops, b takes the duty: nothing is made.
	m.lapse("folder/office/agents")
	*b.f.now = b.f.now.Add(15 * time.Minute)
	b.f.s.Tick()
	b.f.s.Tick()
	assert.Empty(t, b.open(t), "b respects what the owner did")
	assert.Empty(t, housekeeping(t, b.store))

	// The condition clears: the owner's close is forgotten, and if it comes back it is a new item.
	*src = *folderSource("/office/agents")
	b.f.s.Tick()
	assert.False(t, m.closed["source/folder/office/agents/agents/changed"])

	*src = *folderSource("/office/agents", "dev/AGENT.md")
	b.f.s.Tick()
	assert.Len(t, b.open(t), 1, "a new episode is a new item")
}

// The owner closes the item of a crew that has lost the duty meanwhile: the crew's own beat tells the crew that holds it.
func TestACrewThatLostTheDutyTellsWhatTheOwnerHadClosed(t *testing.T) {
	m := newBoard()
	a, b := m.join("a", fixtureWith(t, crewYAML)), m.join("b", fixtureWith(t, crewYAML))

	src := folderSource("/office/agents", "dev/AGENT.md")
	for _, st := range []*seat{a, b} {
		sourceAs(st.f, src)
	}

	a.f.s.Tick()
	items := a.open(t)
	require.Len(t, items, 1)
	_, err := a.store.Close(items[0].ID, asks.Done, "later", *a.f.now)
	require.NoError(t, err)

	// b has the duty by now (a was silent); a's beat finds it so with the owner's close not yet told.
	m.holder["folder/office/agents"] = "b"
	a.f.s.Tick()
	assert.True(t, m.closed["source/folder/office/agents/agents/changed"], "told, though a no longer holds the duty")

	b.f.s.Tick()
	assert.Empty(t, b.open(t), "so b makes no item for what the owner put aside")
}
