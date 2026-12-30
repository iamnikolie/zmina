package crew

import "path/filepath"

// Layout is where a crew keeps its files: all of them next to the crew file, so a crew is one directory.
type Layout struct {
	Dir string
}

// Layout of this crew.
func (c *Crew) Layout() Layout { return Layout{Dir: filepath.Dir(c.Path)} }

// State is zmina's state file.
func (l Layout) State() string { return filepath.Join(l.Dir, "state.json") }

// History is where the crew file's earlier versions are kept (crew.d/history; see History).
func (l Layout) History() string { return filepath.Join(l.Dir, "crew.d", "history") }

// Lock is the file every writing command and the ticker lock.
func (l Layout) Lock() string { return filepath.Join(l.Dir, "lock") }

// CourierLock is the lock file of the courier (zmina _courier): one courier runs per crew. It is its own file, never the
// state lock, so a courier that lives holds nothing the beat or a command waits for.
func (l Layout) CourierLock() string { return filepath.Join(l.Dir, "courier.lock") }

// LockHolder is the advisory record, beside the lock, of who holds it now (pid, command, phase); empty of a record
// when the lock is free.
func (l Layout) LockHolder() string { return filepath.Join(l.Dir, "lock.holder") }

// Tasks is the task ledger's directory (T-<n>.json).
func (l Layout) Tasks() string { return filepath.Join(l.Dir, "tasks") }

// Works is the owner's side of the ledger: one file per work, W-<n>.json (see internal/work).
func (l Layout) Works() string { return filepath.Join(l.Dir, "works") }

// Docs is the documents' directory: one directory a document, its revisions under revs/ (see internal/doc).
func (l Layout) Docs() string { return filepath.Join(l.Dir, "docs") }

// Later is the parked list's directory (L-<n>.json).
func (l Layout) Later() string { return filepath.Join(l.Dir, "later") }

// Moves is where a role's move to another node is kept (zmina move): the journal of an open one on the node the role leaves
// (moves/<role>.json), the receipts of the takes the node made (moves/taken/<id>.json) and, on the owner's node, the record
// of a move it drives (moves/<role>.drive.json).
func (l Layout) Moves() string { return filepath.Join(l.Dir, "moves") }

// Move is the journal of the open move of a role off this node. While it is there the ticker and every start refuse the role.
func (l Layout) Move(role string) string { return filepath.Join(l.Moves(), role+".json") }

// HopAsk is a hop of a roaming role asked for and not begun yet (move.HopAsk).
func (l Layout) HopAsk(role string) string { return filepath.Join(l.Moves(), role+".hop.json") }

// MoveDrive is what the owner's node keeps of a move it drives, so that its ticker takes the move on from where it stopped.
func (l Layout) MoveDrive(role string) string { return filepath.Join(l.Moves(), role+".drive.json") }

// MoveTaken is the receipt of a take of the move with this id, which makes a repeated take the same answer.
func (l Layout) MoveTaken(id string) string { return filepath.Join(l.Moves(), "taken", id+".json") }

// MoveTaking is the marker a node keeps of a take of a role's move from before the take's first side effect until it has the receipt:
// while it is there the take is running or was cut short, and the move is not called off.
func (l Layout) MoveTaking(role string) string { return filepath.Join(l.Moves(), role+".taking.json") }

// MoveAborted is the tombstone of the move with this id that was called off: a take of it is refused from then on.
func (l Layout) MoveAborted(id string) string { return filepath.Join(l.Moves(), "aborted", id+".json") }

// MoveLock is the lock file of a role's move on this node: one step of it runs at a time (a poll, a commit, an abort, a take).
func (l Layout) MoveLock(role string) string { return filepath.Join(l.Moves(), role+".lock") }

// RemoteRequests is where the requests for tasks that came from another node of the crew are kept, one record a request, from
// before anything is done for it until a while after its answer went back (see internal/remotereq).
func (l Layout) RemoteRequests() string { return filepath.Join(l.Dir, "remote-requests") }

// Alarms is the directory of reminders and wake-ups (R-<n>.json).
func (l Layout) Alarms() string { return filepath.Join(l.Dir, "alarms") }

// Asks is the directory of what the dispatcher asks the owner (A-<n>.json).
func (l Layout) Asks() string { return filepath.Join(l.Dir, "asks") }

// Words is where the owner's word, as the roles heard it, is kept (S-<n>.json; zmina said).
func (l Layout) Words() string { return filepath.Join(l.Dir, "words") }

// Inbox holds the whole text of lines too long to type into the dispatcher (in-<hex>.json).
func (l Layout) Inbox() string { return filepath.Join(l.Dir, "inbox") }

// Events is the event log.
func (l Layout) Events() string { return filepath.Join(l.Dir, "events.jsonl") }

// Reads is the read meter: one line per zmina read or grep of a role, and per step of its read guard.
func (l Layout) Reads() string { return filepath.Join(l.Dir, "reads.jsonl") }

// ReadsRate holds each session's count of reader calls in its current minute (the meter's bulk mark).
func (l Layout) ReadsRate() string { return filepath.Join(l.Dir, "reads-rate.json") }

// Limits holds what the plans' limits were last seen at: the Claude status-line tap writes claude.json here
// (zmina limits reads it; the Codex figures come from Codex's own rollouts and are not kept).
func (l Layout) Limits() string { return filepath.Join(l.Dir, "limits") }

// Screens holds the last screens of ended roles.
func (l Layout) Screens() string { return filepath.Join(l.Dir, "screens") }

// ScreenRules is the crew's own screen rules (screen-rules.yaml), optional: rows added to, replaced in or disabled in
// zmina's embedded tables of what it reads on a role's screen (internal/screenrules).
func (l Layout) ScreenRules() string { return filepath.Join(l.Dir, "screen-rules.yaml") }

// ScreenRulesTold is where the crew's commands keep when each reason a screen-rules.yaml was refused was last put in the event
// log (a map of a hash of the reason to the time), so that a ticker that is a new process every beat tells a reason once a day
// and does not read the log to find out. Nothing decides by it but that.
func (l Layout) ScreenRulesTold() string { return filepath.Join(l.Dir, "screen-rules.told") }

// LaterSweep is where the ticker keeps when its next sweep of the parked list may be due and how its last failed attempt
// went (see cmd's laterSweepBeat): one small file, so that a beat that is a new process reads nothing else to know it is too
// early. Nothing decides by it but that; a file that is missing or does not read says to look.
func (l Layout) LaterSweep() string { return filepath.Join(l.Dir, "later-sweep.json") }

// SourceFetch is the ticker's mark of when it last fetched the clone the crew file is in (cmd's sourceFetchBeat): its time is
// the file's own.
func (l Layout) SourceFetch() string { return filepath.Join(l.Dir, "source-fetch") }

// AfterMerge is where the ticker keeps when it next looks for checks after merge to run (see cmd's afterMergeBeat): one small file,
// so that a beat reads no task to know it is too early. A file that is missing or does not read says to look.
func (l Layout) AfterMerge() string { return filepath.Join(l.Dir, "after-merge.json") }

// AfterMergeLock is the lock a pass of the checks after merge holds from its read of the ledger to its record: two beats that
// overlap do not run a check twice.
func (l Layout) AfterMergeLock() string { return filepath.Join(l.Dir, "after-merge.lock") }

// WorkTreesLock is the lock a pass that removes the branches of closed works holds (see cmd's workTrees): two passes that overlap
// do not judge and remove the same branches.
func (l Layout) WorkTreesLock() string { return filepath.Join(l.Dir, "work-trees.lock") }

// FarClose is the mark that a close as done asked from another node waits on its task's check (see cmd's farCloseBeat): while it
// is there the ticker looks for such closes; a pass that finds none takes it away. Empty.
func (l Layout) FarClose() string { return filepath.Join(l.Dir, "far-close.pending") }

// FarCloseLock is the lock a pass of those checks holds from its read of the ledger to its record: two beats that overlap do not
// run a check twice.
func (l Layout) FarCloseLock() string { return filepath.Join(l.Dir, "far-close.lock") }

// Criteria is where the owner's criteria for kinds read by meaning are kept: a directory a kind, a file a version (see
// internal/criteria).
func (l Layout) Criteria() string { return filepath.Join(l.Dir, "criteria") }

// Brief is a task's working brief: one file, written by the role that holds the task before a restart for its context, that
// a fresh session reads with the checkpoint instead of the big documents (notes/<T-n>/brief.md).
func (l Layout) Brief(id string) string { return filepath.Join(l.Dir, "notes", id, "brief.md") }

// Loop is the merge loop's own file (see internal/loop): since when it runs, and the merge it has in hand.
func (l Layout) Loop() string { return filepath.Join(l.Dir, "loop.json") }

// LoopLock is the lock a pass of the merge loop holds while it runs: one pass at a time.
func (l Layout) LoopLock() string { return filepath.Join(l.Dir, "loop.lock") }

// WorktreeSweepLock is the lock the daily worktree sweep's pass (zmina _worktree-sweep) holds while it runs: one pass at a time.
func (l Layout) WorktreeSweepLock() string { return filepath.Join(l.Dir, "worktree-sweep.lock") }

// RulesLock is the lock a pass that gathers the facts of typed asks holds while it runs (zmina _rules): one pass at a time.
func (l Layout) RulesLock() string { return filepath.Join(l.Dir, "rules.lock") }

// RulesJournal is the rules' own journal (see Rules in the skill reference): each kind the owner's redo of a rule-taken item demoted to shadow,
// and each zmina rules resume that put it back on, oldest first.
func (l Layout) RulesJournal() string { return filepath.Join(l.Dir, "rules.json") }

// Deploys is where zmina deployed marks the named deploys: name to the times it was marked, newest last.
func (l Layout) Deploys() string { return filepath.Join(l.Dir, "deploys.json") }

// Hooks is the directory of what a role's hooks recorded for zmina to read: one small file a role and kind, replaced by
// the next record (HookQuestion, HookFailure, HookTurn). A file here is only ever read as a hint, with the session it is about
// and the time it was written; a role started before a hook existed has none.
func (l Layout) Hooks() string { return filepath.Join(l.Dir, "hooks") }

// HookQuestion is the question a role's PermissionRequest hook saw an AskUserQuestion put on its screen.
func (l Layout) HookQuestion(role string) string {
	return filepath.Join(l.Hooks(), role+".question.json")
}

// HookPermission is the tool call a role's PermissionRequest hook saw a permission prompt put on its screen: which tool, and what
// it was asked to do.
func (l Layout) HookPermission(role string) string {
	return filepath.Join(l.Hooks(), role+".permission.json")
}

// HookFailure is the API error a role's StopFailure hook saw end its turn.
func (l Layout) HookFailure(role string) string {
	return filepath.Join(l.Hooks(), role+".failure.json")
}

// HookTurn is the question a role's Stop hook found in its last reply: prose to the owner that nothing on his todo carries
// (hooks/<role>.turn.json). It is removed when the next reply holds none.
func (l Layout) HookTurn(role string) string {
	return filepath.Join(l.Hooks(), role+".turn.json")
}

// HookTag is the record a Claude role's session-start hook leaves once it has told the session the tag of its start
// (zmina pending --brief): the session and a digest of the tag, never the tag. Until it names the session the role's
// lines would go to, and the tag of its start, none of them goes (shift: tagKnown).
func (l Layout) HookTag(role string) string {
	return filepath.Join(l.Hooks(), role+".tag.json")
}

// HookTagStale is the tag record zmina found to speak for a context the session no longer has (compacted since, and
// no hook told the new one): a copy of it, so it stays no evidence once that compaction is out of what is read. zmina
// writes only this file and the hook only HookTag, so a record a hook made meanwhile is never written over; a record
// other than the copy is read on its own.
func (l Layout) HookTagStale(role string) string {
	return filepath.Join(l.Hooks(), role+".tag-stale.json")
}

// HookContext is what a role's PostToolUse hook last told it of its conversation's size inside a turn: the session and the
// size (zmina _context-check), so it says it once and again only once the conversation grew a quarter of the limit.
func (l Layout) HookContext(role string) string {
	return filepath.Join(l.Hooks(), role+".context.json")
}

// Delivery is the directory of the delivery cards: one file a role (DeliveryCards), the facts zmina saw of each line it
// queued, typed or posted. Cards are read by looks and never decide a delivery.
func (l Layout) Delivery() string { return filepath.Join(l.Dir, "delivery") }

// DeliveryCards is one role's cards (delivery/<role>.json).
func (l Layout) DeliveryCards(role string) string { return filepath.Join(l.Delivery(), role+".json") }

// DeliveryFetched is one role's fetches (delivery/<role>.fetched.jsonl): one line each time the text of a doorbell it was
// rung was read with zmina inbox show. It is appended to without the state lock, and read by the delivery.
func (l Layout) DeliveryFetched(role string) string {
	return filepath.Join(l.Delivery(), role+".fetched.jsonl")
}

// DeliveryBell is the mark of a role's start that told it what a doorbell is (delivery/<role>.bell): written by the start,
// read before a doorbell is rung. A role with none, or a mark of another start, is sent every line whole.
func (l Layout) DeliveryBell(role string) string { return filepath.Join(l.Delivery(), role+".bell") }

// DeliveryOwnerTries is the failed tries of the one line of a held role's queue that is not its head, the owner's own line taken
// through a hold (delivery/<role>.owner-tries): the tries counted in the state are the head's. It is written and read by the
// delivery under the state lock, apart from state.json, and never decides anything but when that line is tried again.
func (l Layout) DeliveryOwnerTries(role string) string {
	return filepath.Join(l.Delivery(), role+".owner-tries")
}

// DeliveryCarried is the conversation an old name's state carried to the role when it was folded into the role's (was:),
// for the role's next start to resume (delivery/<role>.carried, the session id): written and read under the state lock,
// apart from state.json, and removed by the start.
func (l Layout) DeliveryCarried(role string) string {
	return filepath.Join(l.Delivery(), role+".carried")
}

// RotationsDir is the directory of the rotation records: one append-only file a role (Rotations), the report of each
// restart of the role into a fresh conversation. A record is read by looks and never decides a restart.
func (l Layout) RotationsDir() string { return filepath.Join(l.Dir, "rotations") }

// Rotations is one role's rotation records (rotations/<role>.jsonl), one line a step of a rotation. It is appended to by
// the shift under the state lock and, for what the role itself did, by the role's own commands without it. The role's
// name is the file's, as the delivery cards' are (a copy is dev#2): two roles never share one.
func (l Layout) Rotations(role string) string { return filepath.Join(l.RotationsDir(), role+".jsonl") }

// RotationsFailed is where the shift keeps, for each role, when it last told that its rotation record could not be written
// (a map of role to time), so that a ticker that is a new process every beat tells it once a day and not every beat.
func (l Layout) RotationsFailed() string { return filepath.Join(l.Dir, "rotations.failed") }

// Worktrees holds the tasks' git worktrees.
func (l Layout) Worktrees() string { return filepath.Join(l.Dir, "worktrees") }

// Plants holds auto_review's plant records: one file per planted review, and the count of the reviews a plant was drawn
// for.
func (l Layout) Plants() string { return filepath.Join(l.Dir, "plants") }

// ScoutMemory is a scout's memory file by default (a watch with task:): what its seat keeps between its tasks.
func (l Layout) ScoutMemory(name string) string { return filepath.Join(l.Dir, "scouts", name+".md") }

// ScoutState is what zmina keeps of a scout beside its memory: when it was last resumed, and which pause it last said.
func (l Layout) ScoutState(name string) string { return filepath.Join(l.Dir, "scouts", name+".json") }

// Watch is one watch's own directory (its cache); its seen file sits beside it.
func (l Layout) Watch(name string) string { return filepath.Join(l.Dir, "watch", name) }

// CourierLog is where the courier's output goes when a service runs it.
func (l Layout) CourierLog() string { return filepath.Join(l.Dir, "courier.log") }

// TickLog is where the ticker's output goes.
func (l Layout) TickLog() string { return filepath.Join(l.Dir, "tick.log") }

// Plugins is the plugins' directory: the programs a crew keeps of its own (plugins/<name>, an executable), and what zmina
// keeps of them — each plugin's lock and its told file, and the owner's mark (PluginOwner).
func (l Layout) Plugins() string { return filepath.Join(l.Dir, "plugins") }

// PluginTold is what one plugin was told of and what is owed it (plugins/<name>.told.json): so that each event goes once and
// an `answered` goes only to a plugin that was told. A plugin's file is written only by the run that holds its lock
// (PluginLock), apart from state.json; nothing decides by it but what to send next.
func (l Layout) PluginTold(name string) string { return filepath.Join(l.Plugins(), name+".told.json") }

// PluginLock is held by the run that delivers to one plugin, so that one event is on its way at a time and a run that
// outlasts a beat is not met by the next.
func (l Layout) PluginLock(name string) string { return filepath.Join(l.Plugins(), name+".lock") }

// PluginArmed is the one-shot marks of a plugin's dialogs (plugins/<name>.armed.json): each dialog event it was told carries one,
// and the first press made with it disarms it. It is written by the delivery that told the event and by the choose that pressed,
// apart from the told file, under a lock of its own (PluginArmedLock).
func (l Layout) PluginArmed(name string) string {
	return filepath.Join(l.Plugins(), name+".armed.json")
}

// PluginArmedLock is the short lock the two writers of PluginArmed take.
func (l Layout) PluginArmedLock(name string) string {
	return filepath.Join(l.Plugins(), name+".armed.lock")
}

// PluginSource is what is remembered of the items a plugin's source brought (plugins/<name>.source.json), written by the run that
// holds PluginLock.
func (l Layout) PluginSource(name string) string {
	return filepath.Join(l.Plugins(), name+".source.json")
}

// PluginOwner is the owner's mark (plugins/owner.json): when he last answered in a terminal, and what he chose of a dialog,
// written by the answer commands under the state lock and read by the plugins' run for quiet_when_active and for how a
// dialog was closed.
func (l Layout) PluginOwner() string { return filepath.Join(l.Plugins(), "owner.json") }

// Kits holds what zmina builds for the roles with a kit (kits/<role>/; see internal/kit).
func (l Layout) Kits() string { return filepath.Join(l.Dir, "kits") }

// Kit is the dir a role's kit is built in at its start: a Claude plugin dir (skills/, agents/, hooks/hooks.json) with
// the role's rules.md and mcp.json beside them.
func (l Layout) Kit(role string) string { return filepath.Join(l.Kits(), role) }

// KitProbe is the record of the kit probes on one release of an engine (claude), role by role:
// kits/<engine>-<release>.probe.json, a name no role's kit dir can take (a role name has no dot).
func (l Layout) KitProbe(engine, release string) string {
	return filepath.Join(l.Kits(), engine+"-"+release+".probe.json")
}
