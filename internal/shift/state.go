package shift

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/chat"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/watch"
)

// stateVersion is the number this zmina writes. Files without a number are the first format and are converted on read;
// a file with a higher number than this is from a newer zmina and is refused, never rewritten (ErrStateFuture). A
// number below it reads as it is: what changed between two numbers is only optional fields. The number moves with the
// set of fields State holds, and TestStateFieldsGolden fails until it has: a zmina that reads a field it does not know
// drops it and saves the state back, unless the number tells it to refuse.
//
// 3 covers every field added since 2 first shipped, none of which moved the number (RoleState.Partial, TypedAt and
// DispatchTriedAt among them). All of them are optional, so a 2 reads as it is and no conversion is made. 4 adds Sent.Typed,
// the text a queued line was typed as when that is not the line (behind a crossing mark): a 3 reads as it is, and a zmina
// that does not know the field must not save the state back without it, or an input line it holds would no longer be
// recognised as the line's. 5 adds RoleState.LongTalk, the conversation the dispatcher was told is long: a 4 reads as
// it is, and a zmina that does not know the field would tell the dispatcher again. 6 adds RoleState.GoOn, the line that
// told a role to go on with its open task: a 5 reads as it is, and a zmina that does not know the field would never tell
// the dispatcher the role sat idle after it. 7 adds RoleState.GoOnDue, such a line owed and not yet told: a 6 reads as it
// is, and a zmina that does not know the field would never tell the role to go on. 8 adds RoleState.LastPost, the last text
// posted to a role and how many times in a row: a 7 reads as it is, and a zmina that does not know the field would post a
// line said again as it was, which Claude Code drops as a duplicate. 9 adds RoleState.LastEnd, how a role's last session
// ended: an 8 reads as it is, and a zmina that does not know the field would drop it, and zmina ls would no longer say
// why a seat that died is down. 10 adds RoleState.BatchedAt, when zmina last gave a role with a batch window a turn: a 9
// reads as it is (never given: nothing waits), and a zmina that does not know the field would drop it and let the next
// routine line start a turn inside the window. 11 adds the identity of the next scheduled run and its skip notices.
// A 10 reads as it is. Losing these fields could repeat a run or lose a notice after a partial write.
// 12 adds RoleState.Bypass, the permission mode a session was started in, and what a restart for a switch of it still has to do: an 11
// reads as it is (started as the crew file says), and a zmina that does not know the fields would leave a role put down.
const stateVersion = 12

// LockWait is how long a command waits for another zmina holding the lock before it gives up.
var LockWait = 30 * time.Second

var (
	// ErrStateBroken is returned for a state file that cannot be read; nothing writes over it.
	ErrStateBroken = errors.New("state file unreadable")
	// ErrStateFuture is returned for a state file written by a newer zmina.
	ErrStateFuture = errors.New("state file from a newer zmina")
)

// State is what zmina remembers between calls, in state.json next to the crew file. Some of it is what zmina saw
// (up, started, stretches already reported) and could be seen again; most is what it was told or decided (holds,
// broken marks, queues, last sessions, schedule progress) and exists nowhere else.
type State struct {
	// Titles is the name each Claude conversation of the crew last ran under, by session id: a conversation resumed
	// under another name keeps its stored title until it is renamed.
	Titles map[string]string `json:"titles,omitempty"`
	// AcceptanceNotified commits alert deduplication with its dispatcher queue entry. Keys include the
	// submitted session/time; legacy task/packet keys remain readable until a fresh submission.
	AcceptanceNotified map[string]time.Time `json:"acceptance_notified,omitempty"`
	MessageLines       map[string]string    `json:"message_lines,omitempty"`
	// MessageIDs binds a line of another crew (its marker) to the S-id of the signal it was queued as: its
	// receipts follow that signal, never a later line with the same text. Lines that coalesced into one queued
	// signal share its id.
	MessageIDs    map[string]string               `json:"message_ids,omitempty"`
	MessageStages map[string]map[string]time.Time `json:"message_stages,omitempty"`
	RemoteBatches int                             `json:"remote_batches,omitempty"`
	// Acks are the delivered lines that wait for their reader's ack; AckSeq numbers them (S-<n>).
	Acks           map[string]*Ack        `json:"acks,omitempty"`
	AckSeq         int                    `json:"ack_seq,omitempty"`
	RecordNotified map[string]bool        `json:"record_notified,omitempty"`
	NoticeMeta     map[string]NoticeMeta  `json:"notice_meta,omitempty"`
	SignalCounts   map[string]int         `json:"signal_counts,omitempty"`
	Reports        map[string]ReportState `json:"reports,omitempty"`
	Version        int                    `json:"version"`
	// Roles is per role and instance.
	Roles map[string]*RoleState `json:"roles,omitempty"`
	// Signals wait for the dispatcher: work found by zmina send dispatcher --signal and the watches. They are refused at intake when
	// too many wait, never dropped once accepted.
	Signals []string `json:"signals,omitempty"`
	// SignalSent is when a signal from another crew (zmina tell) was sent, by its text, so the line typed into the
	// dispatcher says how late it comes.
	SignalSent map[string]time.Time `json:"signal_sent,omitempty"`
	// Notes wait for the dispatcher too: the ticker's own health notes, deduplicated and capped.
	Notes []string `json:"notes,omitempty"`
	// Info is the class of a line made for the dispatcher that asks nothing of it (info.go), by the line's text as
	// it waits in Signals or Notes, with when it was queued. A line that is not here is one to act on: a state
	// written before the classes has none, and every line of it waits for its ack as it did.
	Info map[string]time.Time `json:"info,omitempty"`
	// Unreadable is when the dispatcher was told that a task or ask file does not read, by "tasks/T-5.json" (zero:
	// logged, not told yet), so each breakage is logged and told once.
	Unreadable map[string]time.Time `json:"unreadable,omitempty"`
	// Watch holds, per watch, its stored keys, held events, failures and cache.
	Watch map[string]*watch.State `json:"watch,omitempty"`
	// LastTick is when the ticker last beat, so a stopped ticker shows.
	LastTick time.Time `json:"last_tick,omitzero"`
	// Stopped is set while the shift is stopped: the ticker starts nothing.
	Stopped time.Time `json:"stopped,omitzero"`
	// BudgetAt is when the ticker last checked the budgets; Budgeted the budgets it has told the dispatcher are
	// crossed (role:<name>:<day>, task:<id>:<budget>), so each is told once.
	BudgetAt time.Time `json:"budget_at,omitzero"`
	Budgeted []string  `json:"budgeted,omitempty"`
	// MorningDay is the day (2006-01-02) the morning line last told the dispatcher of.
	MorningDay string `json:"morning_day,omitempty"`
	// Pushed is when each item on the owner's todo (A-3, T-12) last went through the notify command; an item leaves
	// it when it leaves the todo. PushFrom is when the ticker began pushing: asks older than that are not new.
	Pushed   map[string]time.Time `json:"pushed,omitempty"`
	PushFrom time.Time            `json:"push_from,omitzero"`
	// PushFailed is when the last push could not be sent; the next waits a while after it.
	PushFailed time.Time `json:"push_failed,omitzero"`
	// WorktreeGCAt is when the ticker last began its sweep of closed tasks' worktrees (worktree_gc: daily). It is
	// written under the lock before the sweep, which runs outside it, so a beat that overlaps does not sweep too.
	WorktreeGCAt time.Time `json:"worktree_gc_at,omitzero"`

	// Legacy is set when the file read was in the first format (converted in memory, written as this one on
	// the next save).
	Legacy bool `json:"-"`
}

// RoleEnd is how a role's session ended without zmina ending it: when, how its process exited (Exit, as tmux tells it:
// "status 1"), the last line it left on its screen (Last, empty when it printed nothing), the file that screen was kept in
// (Screen, relative to the crew's state dir) and whether that came soon after its start (Early, within quickEnd). Exit, Last
// and Screen are empty when the session was gone before zmina could read it.
type RoleEnd struct {
	At     time.Time `json:"at"`
	Exit   string    `json:"exit,omitempty"`
	Last   string    `json:"last,omitempty"`
	Screen string    `json:"screen,omitempty"`
	Early  bool      `json:"early,omitempty"`
}

// RoleState is what zmina keeps of one role.
type RoleState struct {
	RecoverySession string `json:"recovery_session,omitempty"`
	RecoveryContext int    `json:"recovery_context,omitempty"`
	RecoveryDrops   int    `json:"recovery_drops,omitempty"`
	// ChatReceipts deduplicates accepted owner messages from browser/mesh clients.
	ChatReceipts []chat.Receipt `json:"chat_receipts,omitempty"`
	// AnsweredQuestions are the screen questions (tool call ids) Chat has answered or is answering: never twice.
	AnsweredQuestions []string `json:"answered_questions,omitempty"`
	// Up is whether the role was up when zmina last looked; a role that was up and is not has ended.
	Up bool `json:"up,omitempty"`
	// Started is when zmina last started (or tried to start) it.
	Started time.Time `json:"started,omitzero"`
	// Pending is a restart or release the ticker began (BeginDown) and must finish, saved with Downing: the process
	// that began it may die during the wait outside the lock, and the next beat finishes it (Shift.finishStale).
	Pending *PendingDown `json:"pending,omitempty"`
	// AbsentBeats counts the ticker's beats in a row that found the role missing from the crew file; at
	// pruneAfterBeats its state is archived and dropped (Shift.pruneAbsent).
	AbsentBeats int `json:"absent_beats,omitempty"`
	// Booted is when this start's boot turn was seen over: once set, the role stays booted until its next start,
	// whatever its later turns are doing.
	Booted time.Time `json:"booted,omitzero"`
	// Bypass is the permission mode its session was started in (crew.BypassOn, BypassOff, BypassOwn); empty, by a zmina that knew none.
	Bypass string `json:"bypass,omitempty"`
	// StuckAt and IdleAt are the busy and idle stretches (their statusUpdatedAt) already reported; IdleAt for an idle seat
	// with no active task (idle) and for one holding an open task (idleHolding) alike.
	StuckAt int64 `json:"stuck_at,omitempty"`
	IdleAt  int64 `json:"idle_at,omitempty"`
	// QuickEnds counts the ends in a row that came soon after a start.
	QuickEnds int `json:"quick_ends,omitempty"`
	// LastEnd is how the role's last session ended when zmina did not end it (Shift.ended): a start clears it.
	LastEnd *RoleEnd `json:"last_end,omitempty"`
	// Downing is set while a down waits for the role to exit, so the ticker leaves it alone meanwhile.
	Downing time.Time `json:"downing,omitzero"`

	// Instance marks an extra copy started with up --as (dev#2); it is forgotten once down.
	Instance bool `json:"instance,omitempty"`
	// Held roles were put down by hand: the ticker leaves them down until the next up.
	Held bool `json:"held,omitempty"`
	// Broken roles die on boot: the ticker stops starting them until the next hand up.
	Broken bool `json:"broken,omitempty"`
	// LastRuntime identifies the runtime owning LastSession; empty means legacy Claude.
	LastRuntime string `json:"last_runtime,omitempty"`
	LastHome    string `json:"last_home,omitempty"`
	LastDir     string `json:"last_dir,omitempty"`
	// LastSession is the role's last conversation id, for --resume.
	LastSession string `json:"last_session,omitempty"`
	// Title is the session name the role's current start runs under (claude --name). QueuedRename is the /rename this
	// start queued, taken out again (from the inbox and the failed lines) at the next start.
	Title        string `json:"title,omitempty"`
	QueuedRename string `json:"queued_rename,omitempty"`
	// RenameOf is the conversation that rename is for: its title in State.Titles changes only once the rename is typed.
	RenameOf string `json:"rename_of,omitempty"`
	// Inbox holds lines typed into the role the next time it is idle; Attempts counts failed tries of the first.
	Inbox    []string `json:"inbox,omitempty"`
	Attempts int      `json:"attempts,omitempty"`
	// TriedAt is when the try Attempts last counted failed: a failed first line is neither tried nor counted again
	// within countedGap, so passes seconds apart (a command's delivery, then the beat) are one try. It means something
	// only while Attempts is above zero.
	TriedAt time.Time `json:"tried_at,omitzero"`
	// DispatchTriedAt is when a post or a typed line of signals and notes to the dispatcher last failed. Nothing is
	// counted there; the next try only waits retryGap (dispatchTriedLately).
	DispatchTriedAt time.Time `json:"dispatch_tried_at,omitzero"`
	// BatchedAt is when zmina last gave the role a line between turns (a post or a typed line that starts a turn), kept for a
	// role with a batch window only: its routine lines wait until the window has passed since then (batch.go).
	BatchedAt time.Time `json:"batched_at,omitzero"`
	// TypedAt is when a line for the conversation was last typed into the role's input line. The line after it waits
	// for the transcript to show a turn after it, or for typedSettle (atPrompt).
	TypedAt time.Time `json:"typed_at,omitzero"`
	// Partial is a line whose typing failed half way and whose start may still sit in the role's input line. It is
	// cleared from there, and the mark dropped, once the input line can be read (clearLeftover).
	Partial string `json:"partial,omitempty"`
	// SlashAt is when a slash command (/compact, /clear, /rename) was last typed into the role. It leaves no Sent
	// record to wait for, so nothing is delivered to the role until slashSettle has passed.
	SlashAt time.Time `json:"slash_at,omitzero"`
	// Failed holds lines that could not be typed after several tries, for zmina queue.
	Failed []Failed `json:"failed,omitempty"`
	// NextRun is the next scheduled run, counted from the schedule in NextSpec: the schedule, and the crew's
	// timezone when its file sets one, so a change of either counts the run anew.
	NextRun  time.Time `json:"next_run,omitzero"`
	NextSpec string    `json:"next_spec,omitempty"`
	// ScheduleRun links a task and any skipped-run look to the next run. It changes with the queued prompt,
	// so a crash after a ledger write but before saving the queue reuses the same task and look.
	ScheduleRun string `json:"schedule_run,omitempty"`
	// SkipAsk is "pending" while a second skip needs a look, then its A-id. SkipClose keeps each
	// schedule key and the reason for closing its look until the owner's todo accepts the close.
	SkipAsk   string            `json:"skip_ask,omitempty"`
	SkipClose map[string]string `json:"skip_close,omitempty"`
	// Expired is the expires value already reported; SkipNoted the tasks a skipped run was reported for.
	Expired   string `json:"expired,omitempty"`
	SkipNoted string `json:"skip_noted,omitempty"`
	// Unstarted are the open tasks the dispatcher was told sit on this role while it is down, never accepted.
	Unstarted []string `json:"unstarted,omitempty"`
	// Trimmed is when the ticker last typed /compact or /clear into the role (context_max), TrimFrom the
	// conversation it was typed into. TrimSession and TrimBase are the conversation after it and the size it first
	// showed once the trim took (a compaction after it, or another conversation): a conversation that starts over
	// the limit is not trimmed again.
	Trimmed     time.Time `json:"trimmed,omitzero"`
	TrimPending bool      `json:"trim_pending,omitempty"`
	TrimFrom    string    `json:"trim_from,omitempty"`
	// TrimTook is set once this trim's compaction or new conversation showed: from then on its first size is
	// awaited without seeing that compaction again (a long first turn may push it out of the part read).
	TrimTook    bool   `json:"trim_took,omitempty"`
	TrimSession string `json:"trim_session,omitempty"`
	TrimBase    int    `json:"trim_base,omitempty"`
	// NoPrompt is since when the role's screen has shown no input line (a dialog, a login, a crash); BlockedNoted
	// that the dispatcher heard of this stretch. ErrorNoted is the API error last reported, LimitNoted the usage
	// limit line last reported from the screen.
	NoPrompt     time.Time `json:"no_prompt,omitzero"`
	BlockedNoted bool      `json:"blocked_noted,omitempty"`
	ErrorNoted   string    `json:"error_noted,omitempty"`
	LimitNoted   string    `json:"limit_noted,omitempty"`
	// Now is the role's last status line on its screen (see NowLine) as the ticker last read it, NowAt since when it
	// has read that line.
	Now   string    `json:"now,omitempty"`
	NowAt time.Time `json:"now_at,omitzero"`
	// Releasing is when the ticker queued the release line for the role (release_idle_minutes): it parks what the
	// role leaves and puts it down. ReleaseTasks are the tasks the role held then, ReleaseIdle how long it had sat
	// idle.
	Releasing    time.Time     `json:"releasing,omitzero"`
	ReleaseTasks []string      `json:"release_tasks,omitempty"`
	ReleaseIdle  time.Duration `json:"release_idle,omitempty"`
	// RestartAsked is when the ticker asked the role for its note before a restart (restart_at, restart_idle), in
	// conversation RestartSession, for RestartTasks, and why (RestartWhy). RestartOff is when the last ask was called
	// off; RestartGaveUp the conversation no note came in, or whose restart could not start fresh (the role went back to
	// it, or could not be started at all): it is not asked again, context_max trims it as before.
	RestartAsked   time.Time `json:"restart_asked,omitzero"`
	RestartSession string    `json:"restart_session,omitempty"`
	RestartTasks   []string  `json:"restart_tasks,omitempty"`
	RestartWhy     string    `json:"restart_why,omitempty"`
	RestartOff     time.Time `json:"restart_off,omitzero"`
	RestartGaveUp  string    `json:"restart_gave_up,omitempty"`
	// LongTalk is the conversation the dispatcher was told is long and nothing shortens (see longTalk): told once; a
	// conversation that shrank clears it.
	LongTalk string `json:"long_talk,omitempty"`
	// RestartHeld is the background work (its ids) the log last said holds a restart off, so it is said once; or, at a
	// turn's end over restart_at, the conversation and the other hold it said (restartWaits).
	RestartHeld string `json:"restart_held,omitempty"`
	// RestartDue is the conversation whose turn ended at or over restart_at with a task held (seen by its Stop hook):
	// the beat restarts it once it is plainly idle and has settled restartDueSettle, not restartSettle. RestartNoted
	// is the conversation asked early, at restartEarly of restart_at, for its note; once a climb: both are forgotten
	// when a turn ends with the context under restartReset of restart_at (a compaction, a trim).
	RestartDue   string `json:"restart_due,omitempty"`
	RestartNoted string `json:"restart_noted,omitempty"`
	// GoOn is the line that told the role to go on with its open task after a restart was called off or the ticker
	// compacted its conversation (goOn), kept until it went on or the dispatcher heard it sat idle (stalled).
	GoOn *GoOn `json:"go_on,omitempty"`
	// GoOnDue is the go-on line the role is owed and could not be told yet (goOnDue): kept across beats until it is told or
	// no longer holds.
	GoOnDue *GoOnDue `json:"go_on_due,omitempty"`
	// Sent is the last line typed into the role, until the role shows it took it.
	Sent *Sent `json:"sent,omitempty"`
	// Posted are lines posted to its inbox socket not yet seen in its conversation; Inbound that it was started
	// with zmina's settings, which let such lines in (crossSessionInbound: accept).
	Posted  []Posted `json:"posted,omitempty"`
	Inbound bool     `json:"inbound,omitempty"`
	// LastPost is the last text posted to the role's channel and how many times in a row it went to that session (againMark).
	LastPost *LastPost `json:"last_post,omitempty"`
	// Tag is the random tag of this start: a Claude role's session-start hook names it (never a command line), a Codex
	// role's boot file does, every line posted to it carries it, so a message another session sends cannot pass for
	// zmina's.
	Tag string `json:"tag,omitempty"`
	// Hooks is the zmina whose hooks this start runs (the turn-end hook, the start hook), "-" for a start without
	// them, empty when an earlier zmina started it without saying (its process is asked); HooksFlagged is the
	// session the dispatcher was told runs without working hooks.
	Hooks        string `json:"hooks,omitempty"`
	HooksFlagged string `json:"hooks_flagged,omitempty"`
	// Version is the version of the zmina that started the role (zmina version): the command lines its hooks run
	// and a Codex role's bridge stay those of that zmina until the role is started again; doctor compares it with
	// the zmina installed now. Empty for a start by a zmina that did not record it.
	Version string `json:"zmina_version,omitempty"`
	// QueuedBoot is the boot line a clear queued for the role: it goes alone, before anything else waiting for it.
	QueuedBoot string `json:"queued_boot,omitempty"`
	// QueuedIDs are the S-ids each queued line carries, by the line: a tracked line's own id from the moment it is
	// queued, those of a line given back (its conversation ended before it showed, a failed line retried). A queued
	// line is known by them alone; its text is never searched for an id. A line queued by a zmina that kept no ids
	// has none, for good: no ack takes it out; it leaves by delivery or zmina queue drop.
	QueuedIDs map[string][]string `json:"queued_ids,omitempty"`
	// Dir is where the role was started when not its crew dir (zmina up --task: the task's worktree); Trusted
	// that zmina answered Claude Code's "trust this folder" there.
	Dir     string `json:"dir,omitempty"`
	Trusted bool   `json:"trusted,omitempty"`
}

// Sent is a typed line not yet seen to land: the role's status has not changed since.
type Sent struct {
	Line string    `json:"line"`
	At   time.Time `json:"at"`
	// Typed is the text that went into the input line when it is not Line: a queued line typed behind a crossing mark
	// (crossing.go). Line stays the line as it was queued, which every record of it is kept under; what the input line is
	// compared with, to know whether the line is still there, is Typed when it is set (typedText).
	Typed string `json:"typed,omitempty"`
	Tries int    `json:"tries,omitempty"`
	// IDs are the S-ids the line carries (the dispatcher's signals).
	IDs []string `json:"ids,omitempty"`
	// Parts are what a line to the dispatcher was made of, given back each on its own when it never lands.
	Parts []Part `json:"parts,omitempty"`
	// AckedIDs are the ids of the line that were acked while it had not landed, each recorded by the ack that named it
	// (clearInFlight), never inferred from an id missing among the acks: landed closes the line without a failed mark
	// only when every id it carries is here.
	AckedIDs []string `json:"acked_ids,omitempty"`
}

// typedText is what was typed into the input line: Typed where it is set, else the line.
func (s *Sent) typedText() string {
	if s.Typed != "" {
		return s.Typed
	}

	return s.Line
}

// LastPost is what zmina keeps of the last text it posted to a role: the session it went to, a digest of the text as it
// was given to post (without the tag and the again mark), and how many times in a row that text went to that session.
type LastPost struct {
	Session string `json:"session"`
	Sum     string `json:"sum"`
	N       int    `json:"n"`
}

// Posted is a line posted to a role's inbox socket: the message's id, and the session it went to.
type Posted struct {
	Line    string    `json:"line"`
	MsgID   string    `json:"msg_id"`
	Session string    `json:"session"`
	At      time.Time `json:"at"`
	// IDs are the S-ids the post carries, as zmina put them in it; a line's text is never searched for them.
	IDs []string `json:"ids,omitempty"`
	// Parts are what a post to the dispatcher was made of, given back each on its own when it never shows.
	Parts []Part `json:"parts,omitempty"`
	// Boot is that the line is the boot a clear queued for the role (QueuedBoot, which the dispatcher's deliver clears
	// once the boot has left the queue): the conversation that ends before it shows it takes it with it.
	Boot bool `json:"boot,omitempty"`
}

// Part is one item of a line or post to the dispatcher, kept so that what never reached it goes back where it
// waited, each item with its own ids: a queued line of its own, a signal (with its id at its head), the notices.
type Part struct {
	Line   string    `json:"line,omitempty"`
	Signal string    `json:"signal,omitempty"`
	Count  int       `json:"count,omitempty"`
	Sent   time.Time `json:"sent,omitzero"`
	Notes  []string  `json:"notes,omitempty"`
	IDs    []string  `json:"ids,omitempty"`
}

// Failed is a queued line that could not be typed.
type Failed struct {
	Line  string    `json:"line"`
	Error string    `json:"error"`
	At    time.Time `json:"at"`
	// IDs are the S-ids the line carries, kept for its retry; Parts what a line to the dispatcher was made of.
	IDs   []string `json:"ids,omitempty"`
	Parts []Part   `json:"parts,omitempty"`
}

// Role is the state of one role, made on first use.
func (s *State) Role(name string) *RoleState {
	r := s.Roles[name]
	if r == nil {
		r = &RoleState{}
		s.Roles[name] = r
	}

	return r
}

// Locked is the state held under an exclusive lock, so the ticker and a hand-run command never interleave.
type Locked struct {
	*State

	path string
	lock *hold
	// legacy is the raw first-format file this state was converted from, kept as a backup on the first save.
	legacy []byte
}

// Lock takes the lock in dir and reads the state. It waits up to LockWait for another zmina, then fails naming it.
// A state file that cannot be read, or one from a newer zmina, is an error: nothing may write over it.
func Lock(dir string) (*Locked, error) { return LockAs(dir, LockOpts{}) }

// LockAs is Lock for a command that names itself (the holder record, the lock-wait and lock-held events).
func LockAs(dir string, opts LockOpts) (*Locked, error) {
	f, err := takeLock(dir, opts)
	if err != nil {
		return nil, err
	}

	return readLocked(dir, f)
}

// ErrLockHeld is TryLockAs finding the lock held by another process.
var ErrLockHeld = errors.New("state: locked by another zmina")

// TryLockAs is LockAs that does not wait: when another process holds the lock it returns ErrLockHeld at once, having
// written nothing and logged nothing (no lock-wait event, no holder record, the state file not read). All it may
// make is what taking the lock needs: the state directory (acquire runs MkdirAll) and a lock file that did not exist
// yet, empty.
func TryLockAs(dir string, opts LockOpts) (*Locked, error) {
	f, err := tryTakeLock(dir, opts)
	if err != nil {
		return nil, err
	}

	return readLocked(dir, f)
}

// readLocked reads the state under the lock just taken; a state that cannot be read lets the lock go.
func readLocked(dir string, f *hold) (*Locked, error) {
	l := &Locked{path: crew.Layout{Dir: dir}.State(), lock: f}

	raw, err := os.ReadFile(l.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		l.Release()

		return nil, fmt.Errorf("state: %w", err)
	}

	st, legacy, err := decode(raw)
	if err != nil {
		l.Release()

		return nil, stateError(l.path, err)
	}

	l.State = st
	if legacy {
		l.legacy = raw
	}

	return l, nil
}

// Read reads the state in dir without the lock, for commands that only look: the file is replaced whole (rename),
// so a read never sees half of it. An unreadable file gives an empty state and the error, so a look still works.
func Read(dir string) (*State, error) {
	path := crew.Layout{Dir: dir}.State()

	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return NewState(), fmt.Errorf("state: %w", err)
	}

	st, _, err := decode(raw)
	if err != nil {
		return NewState(), stateError(path, err)
	}

	return st, nil
}

// Recover moves an unreadable state file aside as state.json.broken-<time> so zmina starts fresh, and returns the
// new name. A readable file is left alone, and so is one from a newer zmina (ErrStateFuture).
func Recover(dir string, now time.Time) (string, error) {
	f, err := takeLock(dir, LockOpts{Verb: "state recover"})
	if err != nil {
		return "", err
	}
	defer f.release()

	path := crew.Layout{Dir: dir}.State()

	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("state: %w", err)
	}

	if _, _, err := decode(raw); err == nil {
		return "", errors.New("state.json reads fine; nothing to recover")
	} else if errors.Is(err, ErrStateFuture) {
		// A state a newer zmina wrote reads fine there: an older one does not move it aside to start over.
		return "", stateError(path, err)
	}

	aside := path + ".broken-" + now.Format("20060102-150405")

	return aside, os.Rename(path, aside)
}

func stateError(path string, err error) error {
	if errors.Is(err, ErrStateFuture) {
		return fmt.Errorf("%s: %w; upgrade zmina (nothing was changed)", path, err)
	}

	return fmt.Errorf("%s: %w (%v); nothing was changed — 'zmina sys state recover' moves it aside and starts fresh",
		path, ErrStateBroken, err)
}

// takeLock opens and locks the lock file in dir, waiting up to LockWait, and writes this pid into it.
func takeLock(dir string, opts LockOpts) (*hold, error) { return acquire(dir, opts, true) }

// tryTakeLock is takeLock that makes one try: a lock another process holds is ErrLockHeld, with nothing written.
func tryTakeLock(dir string, opts LockOpts) (*hold, error) { return acquire(dir, opts, false) }

func acquire(dir string, opts LockOpts, wait bool) (*hold, error) {
	if err := fsx.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("state: %w", err)
	}

	path := crew.Layout{Dir: dir}.Lock()

	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("state: %w", err)
	}

	w := newWaiter(dir, opts)
	deadline := w.start.Add(LockWait)

	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}

		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()

			return nil, fmt.Errorf("state: lock: %w", err)
		}

		if !wait {
			_ = f.Close()

			return nil, ErrLockHeld
		}

		w.poll()

		if lockNow().After(deadline) {
			_ = f.Close()

			return nil, w.gaveUp(path)
		}

		lockSleep(100 * time.Millisecond)
	}

	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)

	return w.took(f), nil
}

// Save writes the state and releases the lock. The first save of a converted first-format file keeps the original
// as state.json.v1.bak.
func (l *Locked) Save() error {
	defer l.Release()

	l.Mark("save", "")

	return l.write()
}

// Flush writes the state and keeps the lock: a beat saves what it did after each effect it cannot take back.
func (l *Locked) Flush() error { return l.write() }

// StateUnsavedEvent is the event a save or flush of the state that failed leaves in the crew's log (the lock's Log), with
// the command and why: a count of the shifts reads it, as the failure is otherwise only a line on the command's
// error stream, which the ticker's tick.log keeps cut and folded.
const StateUnsavedEvent = "state-unsaved"

// write puts the state on disk whole (writeState); a failure is logged (StateUnsavedEvent) and returned.
func (l *Locked) write() error {
	err := l.writeState()
	if err != nil && l.lock != nil && l.lock.opts.Log != nil {
		l.lock.opts.Log(events.Event{Event: StateUnsavedEvent, Detail: l.lock.opts.Verb + ": " + err.Error()})
	}

	return err
}

// writeState puts the state on disk whole (fsx.WriteFile); the one it replaces stays as state.json.prev.
func (l *Locked) writeState() error {
	if l.legacy != nil {
		bak := l.path + ".v1.bak"
		if _, err := os.Stat(bak); errors.Is(err, os.ErrNotExist) {
			if err := fsx.WriteFile(bak, l.legacy, 0o600); err != nil {
				return fmt.Errorf("state: %w", err)
			}
		}
	}

	l.Version = stateVersion

	raw, err := json.MarshalIndent(l.State, "", "  ")
	if err != nil {
		return fmt.Errorf("state: %w", err)
	}

	// The state before this save stays beside it as state.json.prev (fsx.Backup: a hard link to the file
	// state.json leads to, or a synced copy where it cannot link, as when that file is on another file system); a
	// save that cannot keep it fails before it replaces anything.
	if err := fsx.Backup(l.path, l.path+".prev"); err != nil {
		return fmt.Errorf("state: keeping the previous state as state.json.prev: %w", err)
	}

	if err := fsx.WriteFile(l.path, raw, 0o600); err != nil {
		return fmt.Errorf("state: %w", err)
	}

	return nil
}

// Release drops the lock without writing.
func (l *Locked) Release() {
	if l.lock != nil {
		l.lock.release()
		l.lock = nil
	}
}

// Mark notes that the holder has reached a step (see Shift.Mark); a lock already let go notes nothing.
func (l *Locked) Mark(phase, detail string) {
	if l != nil && l.lock != nil {
		l.lock.mark(phase, detail)
	}
}

// NewState is an empty state.
func NewState() *State {
	s := &State{Version: stateVersion}
	s.init()

	return s
}

func (s *State) init() {
	if s.Roles == nil {
		s.Roles = map[string]*RoleState{}
	}

	if s.Watch == nil {
		s.Watch = map[string]*watch.State{}
	}

	for name, r := range s.Roles {
		if r == nil {
			delete(s.Roles, name)
		}
	}
}

// decode reads a state file of either format; an empty file is an empty state. legacy reports a first-format file.
func decode(raw []byte) (st *State, legacy bool, err error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return NewState(), false, nil
	}

	var probe struct {
		Version *int `json:"version"`
	}

	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, false, err
	}

	if probe.Version == nil {
		st, err := decodeV1(raw)

		return st, true, err
	}

	if *probe.Version > stateVersion {
		return nil, false, fmt.Errorf("%w (version %d, this zmina writes %d)", ErrStateFuture, *probe.Version,
			stateVersion)
	}

	st = &State{}
	if err := json.Unmarshal(raw, st); err != nil {
		return nil, false, err
	}

	st.init()

	return st, false, nil
}

// stateV1 is the first format: one map per fact, keyed by role.
type stateV1 struct {
	Started     map[string]time.Time    `json:"started"`
	Up          map[string]bool         `json:"up"`
	Held        map[string]bool         `json:"held"`
	Stuck       map[string]int64        `json:"stuck"`
	Notes       []string                `json:"notes"`
	Instances   map[string]bool         `json:"instances"`
	LastSession map[string]string       `json:"last_session"`
	Idle        map[string]int64        `json:"idle"`
	QuickEnds   map[string]int          `json:"quick_ends"`
	Broken      map[string]bool         `json:"broken"`
	Inbox       map[string][]string     `json:"inbox"`
	NextRun     map[string]time.Time    `json:"next_run"`
	Expired     map[string]string       `json:"expired"`
	NextSpec    map[string]string       `json:"next_spec"`
	SkipNoted   map[string]string       `json:"skip_noted"`
	Watch       map[string]*watch.State `json:"watch"`
}

func decodeV1(raw []byte) (*State, error) {
	var v stateV1
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}

	st := NewState()
	st.Legacy = true
	// The first format mixed task signals and health notes in one queue; all of it is kept as signals, which are
	// never dropped.
	st.Signals = v.Notes

	if v.Watch != nil {
		st.Watch = v.Watch
	}

	for k, x := range v.Started {
		st.Role(k).Started = x
	}

	for k, x := range v.Up {
		st.Role(k).Up = x
	}

	for k, x := range v.Held {
		st.Role(k).Held = x
	}

	for k, x := range v.Stuck {
		st.Role(k).StuckAt = x
	}

	for k, x := range v.Instances {
		st.Role(k).Instance = x
	}

	for k, x := range v.LastSession {
		st.Role(k).LastSession = x
	}

	for k, x := range v.Idle {
		st.Role(k).IdleAt = x
	}

	for k, x := range v.QuickEnds {
		st.Role(k).QuickEnds = x
	}

	for k, x := range v.Broken {
		st.Role(k).Broken = x
	}

	for k, x := range v.Inbox {
		st.Role(k).Inbox = x
	}

	for k, x := range v.NextRun {
		st.Role(k).NextRun = x
	}

	for k, x := range v.Expired {
		st.Role(k).Expired = x
	}

	for k, x := range v.NextSpec {
		st.Role(k).NextSpec = x
	}

	for k, x := range v.SkipNoted {
		st.Role(k).SkipNoted = x
	}

	st.init()

	return st, nil
}

// titlesMax is how many conversations' titles a role keeps.
const titlesMax = 200

// noteTitle records the name a conversation runs under, for the whole crew (one conversation may be resumed by
// another role); past titlesMax one older entry gives way.
func (s *State) noteTitle(session, title string) {
	if s.Titles == nil {
		s.Titles = map[string]string{}
	}
	if _, ok := s.Titles[session]; !ok && len(s.Titles) >= titlesMax {
		for k := range s.Titles {
			delete(s.Titles, k)
			break
		}
	}
	s.Titles[session] = title
}

// WorktreeGCEvery is how often the ticker sweeps the worktrees of closed tasks.
const WorktreeGCEvery = 24 * time.Hour

// WorktreeGCDue reports whether the daily sweep is due: none yet, a day since the last one began, or a last one dated
// ahead of now (the clock was set back).
func (s *State) WorktreeGCDue(now time.Time) bool {
	return s.WorktreeGCAt.IsZero() || now.Sub(s.WorktreeGCAt) >= WorktreeGCEvery || s.WorktreeGCAt.After(now)
}
