// Package crew reads the crew file: which role sessions work the shift, where they start, how they boot, and which
// of them the ticker keeps up.
package crew

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/iamnikolie/zmina/internal/cron"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/kit"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/route"
)

// Keep says what the ticker does with a role that is down.
type Keep string

const (
	// KeepManual roles run only when someone starts them.
	KeepManual Keep = "manual"
	// KeepAlways roles are started again by the ticker whenever they are down.
	KeepAlways Keep = "always"
)

const (
	defaultNamespace    = "~/.claude"
	defaultDir          = "~"
	defaultAgents       = "agents"
	defaultDispatcher   = "dispatcher"
	defaultStuckMinutes = 90
	defaultIdleMinutes  = 30
	// defaultIdleTaskMinutes is idle_task_minutes when the crew file does not say.
	defaultIdleTaskMinutes = 15
	defaultBootGrace       = 2 * time.Minute
	defaultPrefix          = "zm-"
	socket                 = "zmina"
	launchdLabel           = "io.iamnikolie.zmina"
	bootMax                = 16 * 1024
)

var (
	roleRe    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
	sessionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,59}$`)
)

// Role is one long-lived named session.
type Role struct {
	Handoff *HandoffShape `yaml:"handoff"`
	// Runtime selects claude (default), codex or antigravity.
	Runtime        string `yaml:"runtime"`
	Profile        string `yaml:"profile"`
	CodexTransport string `yaml:"codex_transport"`
	// CodexHome selects Codex configuration and authentication; empty uses ~/.codex.
	CodexHome       string `yaml:"codex_home"`
	ReasoningEffort string `yaml:"reasoning_effort"`
	// ServiceTier is the Codex service tier of the seat's thread: default (zmina's choice when neither the role nor
	// its profile sets one, so a global service_tier never leaks into a crew) or priority (Codex's fast mode, 2× the price).
	ServiceTier    string `yaml:"service_tier"`
	Sandbox        string `yaml:"sandbox"`
	ApprovalPolicy string `yaml:"approval_policy"`
	// bypass is the mode WithBypass laid over this copy of the role.
	bypass string
	// Mode is an Antigravity seat's agent mode: accept-edits, auto or plan; empty is agy's default.
	Mode string `yaml:"mode"`

	// Name is the role's key in the crew file; it is also its tmux session.
	Name string `yaml:"-"`
	// Session is the Claude Code session name other sessions message it by (default <prefix><role>).
	Session string `yaml:"session"`
	// Dir is the working directory (default: the crew's dir).
	Dir string `yaml:"dir"`
	// Boot is the first message (default: read the role's AGENT.md and boot, when there is one). With builtin: it
	// comes after the built-in text's start line, so the role runs both.
	Boot string `yaml:"boot"`
	// Builtin names a role text zmina ships (Builtins: planner, dev, reviewer) that the role runs first; empty: none,
	// the role runs its own text alone.
	Builtin string `yaml:"builtin"`
	// Keep is manual or always; the dispatcher is always.
	Keep Keep `yaml:"keep"`
	// Model is passed to claude as --model when set.
	Model string `yaml:"model"`
	// Args are extra claude flags, placed before the session name.
	Args []string `yaml:"args"`
	// About is one line on what the role takes; the dispatcher routes by it.
	About string `yaml:"about"`
	// RemoteControl overrides the crew's remote_control for this role.
	RemoteControl *bool `yaml:"remote_control"`
	// ReadGuard overrides the crew's read_guard for this role.
	ReadGuard *bool `yaml:"read_guard"`
	// Skills overrides the crew's skills for this role, field by field.
	Skills *Skills `yaml:"skills"`
	// OutputCap overrides the crew's output_cap for this role, field by field.
	OutputCap *OutputCap `yaml:"output_cap"`
	// Kit names the skills, agents, rules, hooks, MCP servers and settings the role gets, each taken from the crew's
	// kit_from, kit_base's before them (see internal/kit). Absent: no kit, the role starts as it always has.
	Kit *kit.Names `yaml:"kit"`
	// Delivery overrides the crew's delivery for this role.
	Delivery string `yaml:"delivery"`
	// Resume "always" starts the role on its last conversation (claude --resume) whenever one is known.
	Resume string `yaml:"resume"`
	// Schedule is a five-field cron spec; at each time the ticker starts the role if needed and types Prompt.
	Schedule string `yaml:"schedule"`
	// Prompt is the one line a scheduled run types into the role.
	Prompt string `yaml:"prompt"`
	// Pace off lets the role's scheduled runs and loop tasks go while its plan is spent ahead of the weekly pace (urgent work);
	// on, the default, keeps them back then (see limits: pace).
	Pace *OnOff `yaml:"pace"`
	// FreshEachRun restarts a scheduled role fresh for a run when its conversation has grown past restart_done since the
	// last (every run when restart_done is off), so a poller does not carry every earlier run in its context.
	FreshEachRun bool `yaml:"fresh_each_run"`
	// Expires marks a temporary seat: past it, a role that is down is reported for removal.
	Expires string `yaml:"expires"`
	// ContextMax is how full the role's conversation may get (150k, 1m or a number of tokens) before the ticker
	// types ContextAction into it, once it sits idle; empty: the crew's context_max; off: never.
	ContextMax string `yaml:"context_max"`
	// AskBudget is how many questions this role may put to the owner in 7 days (a number, or off); empty: the crew's
	// ask_budget, which the dispatcher, where a role past its budget takes its question, never has.
	AskBudget string `yaml:"ask_budget"`
	// DropTools are Claude Code tools this role starts without, on top of the crew's drop_tools; KeepTools are
	// tools of the crew's list this role keeps.
	DropTools []string `yaml:"drop_tools"`
	KeepTools []string `yaml:"keep_tools"`
	// ContextAction is compact (the default, or the crew's: /compact, the conversation goes on summarised) or clear
	// (/clear, then
	// the boot line again: a fresh conversation).
	ContextAction string `yaml:"context_action"`
	// ReleaseIdleMinutes overrides the crew's release_idle_minutes for this role: minutes, or off.
	ReleaseIdleMinutes string `yaml:"release_idle_minutes"`
	// SleepIdleMinutes, on the dispatcher's entry only, lets it sleep: down once idle that long with nothing waiting for it,
	// started again by the ticker when something does (minutes; off or empty: it never sleeps).
	SleepIdleMinutes string `yaml:"sleep_idle_minutes"`
	// RestartAt, RestartIdle and RestartDone override the crew's restart_at, restart_idle and restart_done for
	// this role.
	RestartAt   string `yaml:"restart_at"`
	RestartIdle string `yaml:"restart_idle"`
	RestartDone string `yaml:"restart_done"`
	// Budget is what the role (its copies with it) may spend a day, in API-equivalent dollars, before the ticker
	// tells the dispatcher; 0: no budget.
	Budget float64 `yaml:"budget"`
	// Place is the node, or the list of nodes, that runs the role when the crew file declares nodes: (default: home).
	// Each node it lists runs its own copy of the role (its own conversation, tasks and state there); the other nodes
	// keep the role in the file and never start it. One node reads as a list of one.
	Place Places `yaml:"place"`
	// Roam makes a role whose place lists two or more nodes one roaming agent instead of a copy on each: it runs on one
	// node of its place at a time, the holder its record names (roam.go), and the others treat it as placed elsewhere.
	// Refused, with a load warning, for the dispatcher, a pool (instances over 1), a temporary role and a runtime that is
	// not claude.
	Roam bool `yaml:"roam"`
	// Twin makes the copies of a role whose place lists two or more nodes behave as one agent: each still runs on its
	// node, and each is told what the others did and are doing, a stream of their turns zmina carries between the nodes
	// (twin.go). Refused, with a load warning, where roam is, for a role whose lines are typed (its hooks carry the stream),
	// and beside roam: true.
	Twin bool `yaml:"twin"`
	// Folder is the role's seat folder, a path relative to its dir that is one folder over the nodes of its place: what a copy
	// writes there reaches the others through the organization's shared space (folder.go). Refused, with a load warning, for a
	// crew in no organization, a role placed on fewer than two nodes, the dispatcher, a temporary role and a pool.
	Folder string `yaml:"folder"`
	// FolderSkip are globs, relative to the folder, of what its sync leaves out ("**" any number of folders).
	FolderSkip []string `yaml:"folder_skip"`
	// FolderMax is how much the folder's shelf in the space may take (a size: 200M, 1G); empty: DefaultFolderMax.
	FolderMax string `yaml:"folder_max"`
	// Instances, when set, makes the role a set of that many instances (the role itself and its copies #2 … #N): a task
	// given to the role's name goes to a free instance, else a new one up to N, else queues at the least loaded; an
	// instance goes down as soon as it holds no task after closing one, so an idle instance is always a fresh one. 0: an
	// ordinary role.
	Instances int `yaml:"instances"`
	// Lead names the role this one works under: a worker role whose work its lead files and closes (one level only: a lead
	// has no lead, and neither is the dispatcher). Its copies (instances) work under the same lead. Empty: an ordinary role.
	Lead string `yaml:"lead"`
	// Was lists the role's old names (was.go): tasks, lines, state, delivery and rotations kept under one are the role's,
	// and a line or task sent to one reaches the role. Empty: the role has no old name.
	Was []string `yaml:"was"`
	// Batch is the role's batch window (batch.go in shift): a duration from 1m to 1h, or off; empty is off. Its routine
	// lines start at most one turn of it a window.
	Batch string `yaml:"batch"`

	schedule    *cron.Schedule
	expiresAt   time.Time
	contextMax  int
	askBudget   int
	releaseIdle time.Duration
	sleepIdle   time.Duration
	restartAt   int
	skills      SkillList
	outputCap   OutputCaps
	restartIdle time.Duration
	restartDone int
	batch       time.Duration
	dirErr      error
	ownDir      bool
	kit         kit.Kit
	kitErr      error
	// temp marks a temporary role: read from this node's crew.d/temp-roles.yaml, never from the crew file (temp.go).
	temp bool
}

// The values of context_action.
const (
	ContextCompact = "compact"
	ContextClear   = "clear"
)

// contextFloor is the least context_max: a fresh session already fills tens of thousands of tokens (system prompt,
// tools, skills), and below that a role would be trimmed every pause.
const contextFloor = 50_000

// AskBudgetLimit is how many questions the role may put to the owner in 7 days, 0 when it has no ask_budget.
func (r *Role) AskBudgetLimit() int { return r.askBudget }

// ContextLimit is the parsed context_max in tokens, 0 when the role has none.
func (r *Role) ContextLimit() int { return r.contextMax }

// ContextDo is what the ticker types when the role's conversation is past context_max: compact or clear.
func (r *Role) ContextDo() string { return or(r.ContextAction, ContextCompact) }

// ContextOff is the context_max value that keeps a role out of the crew's context_max.
const ContextOff = "off"

// ReleaseOff is the release_idle_minutes value that keeps a role up however long it sits idle.
const ReleaseOff = "off"

// ReleaseAfter is how long the role may sit idle before the ticker releases it (parks what it holds and puts it
// down); 0: never. Only a keep: manual role other than the dispatcher is ever released.
func (r *Role) ReleaseAfter() time.Duration { return r.releaseIdle }

// SleepAfter is how long the dispatcher may sit idle, with nothing waiting for it, before the ticker puts it to sleep; 0:
// never. Set on the dispatcher's own entry only (sleep_idle_minutes).
func (r *Role) SleepAfter() time.Duration { return r.sleepIdle }

// DirErr says why the role's dir cannot be used (gone, not a directory), nil when it can. The crew still loads
// with such a role, so one stale seat never stops the ticker; the role itself does not start.
func (r *Role) DirErr() error { return r.dirErr }

// OwnDir says whether the role's own dir: key names its dir, rather than the crew's dir (or its default) giving it.
func (r *Role) OwnDir() bool { return r.ownDir }

// RestartOff is the restart_at, restart_idle and restart_done value that turns the restart off.
const RestartOff = "off"

// The defaults of restart_at and restart_idle, and the least restart_idle: the note is asked for restartNoteAhead
// before it, while the conversation's cache is still warm.
const (
	DefaultRestartAt   = 250_000
	DefaultRestartIdle = time.Hour
	restartIdleFloor   = 20 * time.Minute
	// DefaultRestartDone is restart_done's default: a role whose task is done is restarted fresh past it.
	DefaultRestartDone = 150_000
)

// RestartContext is the context, in tokens, past which a role holding a task is restarted fresh with its note once it
// is between turns (restart_at); 0: never.
func (r *Role) RestartContext() int { return r.restartAt }

// SkillList is the role's skills setting, its own over the crew's.
func (r *Role) SkillList() SkillList { return r.skills }

// OutputCaps is the role's output_cap, its own over the crew's.
func (r *Role) OutputCaps() OutputCaps { return r.outputCap }

// Settings are the Claude Code settings zmina passes the role for its skills and output caps; empty for none.
func (r *Role) Settings() map[string]any {
	out := r.skills.Settings()
	for k, v := range r.outputCap.Settings() {
		out[k] = v
	}

	return out
}

// Env is the environment zmina sets for the role's skills and output caps.
func (r *Role) Env() []string { return append(r.skills.Env(), r.outputCap.Env()...) }

// RestartAfter is how long a role holding a task and a conversation over 100k may sit idle before it is restarted
// fresh rather than woken on a cold cache (restart_idle); 0: never.
func (r *Role) RestartAfter() time.Duration { return r.restartIdle }

// BatchWindow is how long a role's routine lines wait after zmina last gave it a turn, so that what comes meanwhile
// goes in one post (batch); 0: they never wait.
func (r *Role) BatchWindow() time.Duration { return r.batch }

// RestartDoneAt is the context, in tokens, past which a role whose last task is done, and that holds none, is restarted
// fresh once it has sat idle a while (restart_done); 0: never.
func (r *Role) RestartDoneAt() int { return r.restartDone }

// ResumeAlways is the Resume value that resumes the role's last conversation on every start.
const ResumeAlways = "always"

// Scheduled is the role's parsed schedule, nil when it has none.
func (r *Role) Scheduled() *cron.Schedule { return r.schedule }

// Unpaced reports whether the role's scheduled runs and loop tasks go ahead of the weekly pace (pace: off).
func (r *Role) Unpaced() bool { return r.Pace != nil && !bool(*r.Pace) }

// ExpiresAt is when a temporary seat expires; zero for a permanent one.
func (r *Role) ExpiresAt() time.Time { return r.expiresAt }

// MaxInstance is the highest copy number of one role (dev#2 ... dev#9).
const MaxInstance = 9

// checkInstances checks a role's instances: 1 to MaxInstance, never the dispatcher's, never with keep: always (an instance
// goes down after its task).
func (c *Crew) checkInstances(name string, r *Role) error {
	switch {
	case r.Instances == 0:
		return nil
	case r.Instances < 0 || r.Instances > MaxInstance:
		return fmt.Errorf("role %s: instances is 1 to %d (the role and its copies #2 … #%d), not %d", name, MaxInstance, MaxInstance, r.Instances)
	case name == c.Dispatcher:
		return fmt.Errorf("role %s: the dispatcher has no instances", name)
	case r.Keep == KeepAlways:
		return fmt.Errorf("role %s: instances goes with keep: manual: an instance goes down after its task", name)
	}

	return nil
}

// Instance is copy n of the role: dev#2 under the session zm-dev-2, same dir, boot, model and args, never kept up,
// never scheduled, never resumed on its own.
func (r *Role) Instance(n int) *Role {
	cp := *r
	cp.Name = r.Name + "#" + strconv.Itoa(n)
	cp.Session = r.Session + "-" + strconv.Itoa(n)
	cp.Keep = KeepManual
	cp.Resume, cp.Schedule, cp.Prompt, cp.Expires, cp.FreshEachRun = "", "", "", "", false
	cp.schedule, cp.expiresAt = nil, time.Time{}
	cp.Args = slices.Clone(r.Args)
	cp.DropTools, cp.KeepTools = slices.Clone(r.DropTools), slices.Clone(r.KeepTools)

	return &cp
}

// Crew is the whole crew file.
type Crew struct {
	Handoff *HandoffShape `yaml:"handoff"`
	// Path is where the file was read from, made absolute; zmina's state lives next to it.
	Path string `yaml:"-"`
	// Warnings are what is wrong with the file without stopping it: unknown keys, a namespace that differs from
	// the caller's.
	Warnings []string `yaml:"-"`
	// Name sets a second crew apart from the first: its own tmux server and ticker (default: none).
	Name string `yaml:"name"`
	// Call is the word the owner types for the main crew on this node (zmina <call> ...), in place of default; only the
	// main crew has one, so it changes no tmux server, ticker or session name. Absent: none. A named crew's, or one that
	// is not one word, is a warning and is dropped (checkCall).
	Call string `yaml:"call"`
	// Prefix starts every default session name (default zm-).
	Prefix string `yaml:"prefix"`
	// Retired marks a crew the owner says is no longer the live one (zmina retire): the date it was marked.
	Retired string `yaml:"retired"`
	// MovedTo is the crew it went on as, <node>/<crew>; set alone it marks the crew retired too.
	MovedTo string `yaml:"moved_to"`
	// Spare marks the owner's standby copy of a crew: no ticker by design, its dispatcher started by hand. Its silent
	// ticker is never an alarm on the cockpit.
	Spare bool `yaml:"spare"`
	// Owner lists the names the owner goes by where a task says whom it waits on (his handle in the tracker, his
	// first name): a task waiting --on one of them waits on the owner and is on his todo, as one with no name is.
	Owner []string `yaml:"owner"`
	// Org names the organization this crew is a member of (see internal/org): it opens lines with the roles of the other
	// member crews only while this node also holds the owner's signed declaration listing the crew. Absent: no organization.
	Org string `yaml:"org"`
	// Home is the node that runs the roles with no place, and the dispatcher beside every node that holds a role;
	// required once nodes: is set.
	Home string `yaml:"home"`
	// Nodes are the machines the crew runs on, each with the keys it sets for itself (see NodeKeys). The file is the
	// same on every node; a role's place says where it runs. Absent: the crew runs on one machine, as always.
	Nodes map[string]yaml.Node `yaml:"nodes"`
	// Namespace is the CLAUDE_CONFIG_DIR every role runs with.
	Namespace string `yaml:"namespace"`
	// Dir is the default working directory.
	Dir string `yaml:"dir"`
	// Agents holds <role>/AGENT.md boot documents (default: agents/ next to the crew file).
	Agents string `yaml:"agents"`
	// Claude is the claude binary (default: claude from PATH).
	Claude string `yaml:"claude"`
	Codex  string `yaml:"codex"`
	// Antigravity is the agy binary an antigravity role's bridge runs (default: agy from PATH).
	Antigravity string `yaml:"antigravity"`
	// Dispatcher names the role that never sleeps and hears the ticker's notes.
	Dispatcher string `yaml:"dispatcher"`
	// StuckMinutes is how long a role may stay busy before the dispatcher hears of it.
	StuckMinutes int `yaml:"stuck_minutes"`
	// RecoverStalls permits a bounded nudge and checkpoint resume for an
	// accepted task. No terminal keys or process management are involved.
	RecoverStalls bool `yaml:"recover_stalls"`
	// BypassKey is bypass: on or off, whether the roles that name no mode of their own run without permission prompts (BypassOf);
	// absent, zmina adds nothing.
	BypassKey string `yaml:"bypass"`
	// IdleMinutes is how long a role may sit idle without an active task before the dispatcher hears of it.
	IdleMinutes int `yaml:"idle_minutes"`
	// IdleTaskMinutes is how long a role may sit idle while it holds an open task that waits on nothing before the dispatcher
	// hears of it (default 15).
	IdleTaskMinutes int `yaml:"idle_task_minutes"`
	// ReleaseIdleMinutes is how long a keep: manual role may sit idle before the ticker parks what it holds on the
	// later list and puts it down: minutes, or off (the default).
	ReleaseIdleMinutes string `yaml:"release_idle_minutes"`
	// RemoteControl opens every role to Remote Control (claude --remote-control); default true, the dispatcher on
	// whatever it says (RemoteControlFor).
	RemoteControl *bool `yaml:"remote_control"`
	// ReadGuard gives every Claude role the read guard: a PreToolUse hook that turns a big cat, sed, head or tail
	// into zmina read and answers a Read of a big file without offset/limit with its outline. Default false.
	ReadGuard *bool `yaml:"read_guard"`
	// Skills trims the skill list every Claude role is sent with each request (listing budget, desc_max, off,
	// name_only, user_only); a role's own skills override it field by field.
	Skills *Skills `yaml:"skills"`
	// OutputCap caps what one Bash, Read or MCP result puts into every Claude role's context; a role's own
	// output_cap overrides it field by field. Default: Claude Code's own caps.
	OutputCap *OutputCap `yaml:"output_cap"`
	// KitFrom are the folders a role's kit is taken from, in order, the first that holds a name giving it: a path
	// (relative to the crew file), or the word namespace (the namespace's skills/ and agents/, read as files). KitBase
	// are the entries every role with a kit gets before its own. Absent: no kits.
	KitFrom []string   `yaml:"kit_from"`
	KitBase *kit.Names `yaml:"kit_base"`
	// Renotify is how long a delivered line waits for its reader's ack before it is said again (default 30m; off).
	Renotify string `yaml:"renotify"`
	// Morning is when the ticker tells the dispatcher yesterday's cost in one line (HH:MM in the crew's time zone;
	// default 08:00; off).
	Morning string `yaml:"morning"`
	// Delivery is how lines reach a role: native (the default: its agent's own channel — a Claude session's inbox
	// socket, a Codex bridge's inbox) or tmux (typed into its input line).
	Delivery string `yaml:"delivery"`
	// DeliveryMidTurn lets the dispatcher's lines that wait for its ack (crew results, other crews' lines) be posted
	// into a turn it is in: Claude Code puts them into that turn at its next tool call. Notices and the dispatcher's
	// own queue still wait for the turn's end, and nothing goes into a dialog. Default true; false waits for every
	// turn's end.
	DeliveryMidTurn *bool `yaml:"delivery_mid_turn"`
	// InfoLines lets the dispatcher's lines that ask nothing of it (a result ready, a role released, a keep: always
	// role started again) go as `FYI …` lines with no ack id, closed once its conversation shows them. Default true;
	// false gives every such line the id and the wait for an ack it had before.
	InfoLines *bool `yaml:"info_lines"`
	// Doorbell lets the lines that wait for a role go as a short doorbell, `[zmina] N lines wait for you (…): zmina
	// lines show <id>`, when together they are big (more than a line waits for a role typed into, or one line is long),
	// the text itself stored in the crew's inbox for the role to read with the command. Default true; false sends every
	// line whole, as before.
	Doorbell *bool `yaml:"doorbell"`
	// Crossing marks a line delivered to a role that its writer wrote before the writer had read, or before the role
	// wrote, its own newest line to the writer on the same task: `[written 14:02, before your last line on T-12
	// (14:05)] …`. The task is only what the line's sender said by structure (zmina send --task), never read from its
	// words. Default true; false delivers every line as it was written.
	Crossing *bool `yaml:"crossing"`
	// Decide has every role take its own recommendation instead of stopping for the owner's answer, carry on, and record
	// it for his review (zmina todo decided); only what is critical waits on him. Default false.
	Decide *bool `yaml:"decide"`
	// TaskBrief has a role asked for its note before a restart for its context also write or update its task's working brief
	// (Layout.Brief), which every later packet of the task names first, to be read instead of the big documents. Default true.
	TaskBrief *bool `yaml:"task_brief"`
	// BootGrace is how long a started role is left to boot before lines are typed into it (default 2m).
	BootGrace string `yaml:"boot_grace"`
	// DropEnv lists environment variables (NAME, or PREFIX*) kept from the roles, on top of the built-in list.
	DropEnv []string `yaml:"drop_env"`
	// ContextMax and ContextAction are every role's context_max and context_action unless it sets its own.
	ContextMax    string `yaml:"context_max"`
	ContextAction string `yaml:"context_action"`
	// RestartAt (tokens, default 250k), RestartIdle (a duration, default 1h) and RestartDone (tokens, default
	// 150k) are every role's restart_at, restart_idle and restart_done unless it sets its own; off turns each off.
	RestartAt   string `yaml:"restart_at"`
	RestartIdle string `yaml:"restart_idle"`
	RestartDone string `yaml:"restart_done"`
	// StartMax (tokens, default 40k; off) is how full a fresh Claude session's first request may be: past it the ticker
	// puts one item on the owner's todo that names what fills it (StartLimit).
	StartMax string `yaml:"start_max"`
	// DropTools are Claude Code tools (Artifact, mcp__server) every role starts without (claude --disallowedTools):
	// each tool's description fills the context of every turn.
	DropTools []string `yaml:"drop_tools"`
	// Notify is the command a reminder for the owner also goes through when it rings (a push, a bot), with its
	// text as the last argument and in $ZMINA_REMIND; a list is argv, a string runs with /bin/sh -c. Empty: the
	// reminder only lands on the todo. The word off says no channel is wanted: doctor does not warn of it.
	Notify Command `yaml:"notify"`
	// NotifyOn are the events that go through notify (reminder, blocking, ask); default reminder and blocking.
	// QuietHours (HH:MM-HH:MM in the crew's time zone) holds blocking and ask pushes until it is over;
	// NotifyAgain is how long an item that still blocks waits before it is pushed again (default 24h; off).
	NotifyOn    []string `yaml:"notify_on"`
	QuietHours  string   `yaml:"quiet_hours"`
	NotifyAgain string   `yaml:"notify_again"`
	// AskShelf is how long a question of the class look waits unanswered before it lapses: a decision takes its
	// recommendation, any other closes as lapsed, and the dispatcher hears it (default 7d; off). A decide never lapses.
	AskShelf string `yaml:"ask_shelf"`
	// AskBudget is how many questions each role may put to the owner in 7 days, counted from each question's making; past
	// it a look is refused and the role decides itself or asks the dispatcher. A number, or off (the default). A role's
	// own ask_budget overrides it; the dispatcher has only its own.
	AskBudget string `yaml:"ask_budget"`
	// AutonomyBudget bounds new autonomous tasks and execution operations per local day across this crew.
	AutonomyBudget int `yaml:"autonomy_budget"`
	// OwnerLang is the language the owner reads (ru, en, …): every role is told to write the titles, texts and answers
	// of its questions to him in it. Empty: nothing is said of it.
	OwnerLang string `yaml:"owner_lang"`
	// DayStart is when a day named without a time rings (morning, tomorrow, thu, a date): HH:MM, default 09:00.
	DayStart string `yaml:"day_start"`
	// Timezone is the clock the times of reminders, role schedules, the budget's day and usage's days are read on
	// (Europe/Warsaw); default this machine's.
	Timezone string `yaml:"timezone"`
	// Has is what this machine has that a role may need here and not elsewhere, in a few words (the owner's laptop: the local
	// code, a browser with his logins), set under nodes.<node>. A roaming role is told each node's at its start and when it
	// hops, so that it knows where to go for what.
	Has string `yaml:"has"`
	// Lessons is the daily triage of the roles' lessons into one draft MR on the crew's agentic-os; off unless
	// the crew file says lessons: on (or gives a block).
	Lessons Lessons `yaml:"lessons"`
	// Planner holds the values the built-in planner (a role with builtin: planner) works by; nil: the defaults.
	Planner *Planner `yaml:"planner"`
	// Learn is zmina's count of its own shifts (every crew of this user on this node, a day at a time, no model) and
	// its optional weekly pass over what rose; off unless the crew file says learn: on (or gives a block).
	Learn Learn `yaml:"learn"`
	// Memory is zmina's pass that tidies the Claude auto memory of the crew's directories once its index grows past a
	// size; on unless memory: off.
	Memory Memory `yaml:"memory"`
	// GoCache is the ticker's trim of the machine's Go build cache past a cap, only while no check runs; off unless
	// the crew file gives one.
	GoCache GoCache `yaml:"go_cache"`
	// WorktreeGC is daily or off (the default): daily has the ticker run `zmina task gc` (never --force) once a
	// day, so the worktrees of closed tasks whose branch is merged do not pile up.
	WorktreeGC string `yaml:"worktree_gc"`
	// Cleanup is the ticker's daily clearing of what the work leaves on this machine outside the worktrees: things
	// named after a task that has been closed for a while, and the crew's own daily commands. Absent or off: off.
	Cleanup *Cleanup `yaml:"cleanup"`
	// LaterSweep is the ticker's own sweep of the parked list: a task for one role to give each stale item a verdict
	// (see LaterSweep). Absent: off.
	LaterSweep *LaterSweep `yaml:"later_sweep"`
	// Checker is the role that compares what waits on the owner with its source (see CheckerIs). A decided item it found
	// to hold leaves the owner's list: he sees the ones it found wrong or could not check. Absent: none.
	Checker string `yaml:"checker"`
	// Dispatch is the crew's dispatch rules: standing orders applied in code, notes for the dispatcher's model, the
	// ladder's limits (see Dispatch). Absent: none, the default limits.
	Dispatch *Dispatch `yaml:"dispatch"`
	// AutoReview is review without the dispatcher: on, off or {rounds: N} (see AutoReview). Absent: off.
	AutoReview AutoReview `yaml:"auto_review"`
	// Loop is the merge loop on one repository: an accepted task merged into local main by the ticker with no model (see
	// Loop); install is by hand. Absent or off: none.
	Loop *Loop `yaml:"loop"`
	// Rules is which kinds of typed question a rule decides in the owner's place, and how: {<kind>: off|shadow|on} (see Rules). The
	// owner's key. Absent: every kind off, and nothing changes.
	Rules Rules `yaml:"rules"`
	// Rank is the owner's order of his crews for the next seat start while memory is short: the lower first (see Rank). The owner's
	// key. Absent: no rank, and nothing changes.
	Rank Rank `yaml:"rank"`
	// Reconcile is the rule that a seat holding an open task should be up: on, off or a block naming the parts (see
	// Reconcile). Absent: off, and nothing changes.
	Reconcile Reconcile `yaml:"reconcile"`
	// DoneCheck is the command closing a task as done runs in the task's worktree, unless the task sets its own: a
	// command line, or run, timeout and commit (see donecheck.Spec). Empty, off or none: no check, as before.
	DoneCheck *donecheck.Spec `yaml:"done_check"`
	// Courier is on (the default) or off: with the ticker installed, on also installs a resident service that runs
	// `zmina _courier` for this crew, so a line waits for a role at most a moment instead of up to a beat; off keeps
	// that service out (and takes an installed one away at the next `ticker install`).
	Courier string `yaml:"courier"`
	// Retention is how long finished work (handoff packets of closed tasks, their results, old messages, ...) stays
	// where it is before the ticker's daily pass moves it to the archive directory: a span of 30 days at least
	// (45d), or off. Empty: 30d.
	Retention string `yaml:"retention"`
	// WorkIdleAfter is how long an open work may sit idle (no step at work or waiting, no part open, nothing waited on)
	// before the dispatcher hears of it, and how long its own wait may hold one with every step done, once for each stretch: a
	// span (2h, 1d), or off. Empty: 2h.
	WorkIdleAfter string `yaml:"work_idle_after"`
	// Limits states how the crew spends its Claude and Codex plans (see Limits); empty: the defaults.
	Limits *Limits `yaml:"limits"`
	// Routes are the dispatcher's routing rules in order, as the file wrote them (see checkRoutes); Busy says what a
	// busy seat gives way to (copy-or-pool, pool) and RouteOverride whether a hand pick against the routes must say
	// why (optional, required). Empty: no routes, as before.
	Routes        []yaml.Node `yaml:"routes"`
	Busy          string      `yaml:"busy"`
	RouteOverride string      `yaml:"route_override"`
	// Plugins are programs told of what reaches the owner (a question on his todo, one on a role's screen, a reminder)
	// and able to answer back (see Plugin). Empty: none, as before; notify keeps working beside them.
	Plugins []Plugin `yaml:"plugins"`

	// Here is the node this crew was loaded for, "" when the crew file declares no nodes or this machine is none.
	Here string `yaml:"-"`

	sum string
	// holders are the roaming roles' holders as this node's records say (roam.go): only roles whose roam is taken.
	holders map[string]Holder
	// twins are the roles whose twin: true is taken (twin.go).
	twins map[string]bool
	// folders are the roles whose folder: is taken, with what it is (folder.go).
	folders   map[string]SeatFolder
	bootGrace time.Duration
	renotify  time.Duration
	askShelf  time.Duration
	askBudget int
	morning   time.Duration // past midnight; -1 off
	notify    notifyRules
	notifyOff bool
	loc       *time.Location
	routes    route.Table
	// was is every role's old names, old name to role (was.go).
	was map[string]string
	// tempLeft is the store's entries the load left out (temp.go, TempLeftOut).
	tempLeft []TempLeft
	kitRoots []kit.Root
	// Roles are keyed by role name.
	Roles map[string]*Role `yaml:"roles"`
	// Watches are periodic detectors the ticker runs, keyed by name; each queues notes for the dispatcher.
	Watches map[string]*Watch `yaml:"watch"`
	// Projects holds what `zmina ui` shows per project, keyed by the tasks' project name.
	Projects map[string]*Project `yaml:"projects"`
}

// Project is one project's look on the ui page.
type Project struct {
	// Tint pins the project's colour, p1 … p5, when the one picked from its name collides with another's.
	Tint string `yaml:"tint"`
}

// Tints are the projects' pinned tints, keyed by project name; a tint the page does not have is left out.
func (c *Crew) Tints() map[string]string {
	out := map[string]string{}

	for name, p := range c.Projects {
		if p != nil && tintRe.MatchString(p.Tint) {
			out[name] = p.Tint
		}
	}

	return out
}

var tintRe = regexp.MustCompile(`^p[1-5]$`)

// DefaultPath is $ZMINA_CREW, else ~/.zmina/crew.yaml.
func DefaultPath() string {
	if p := os.Getenv("ZMINA_CREW"); p != "" {
		return p
	}

	return ExpandHome("~/.zmina/crew.yaml")
}

// ConfigPath is the crew file of a named config: ~/.zmina/<name>/crew.yaml.
func ConfigPath(name string) string {
	return filepath.Join(ExpandHome("~/.zmina"), filepath.Base(name), "crew.yaml")
}

// Load reads, completes and checks a crew file. A role whose dir is missing loads with DirErr set. A file that declares
// nodes: is read for the node this machine is (ThisNode); LoadFor says which node.
func Load(path string) (*Crew, error) { return load(path, false, thisNode) }

// LoadFor is Load for the named node ("" for a machine that is none), whoever the machine is: the node whose overlay
// of nodes: is merged and whose slice PlacedHere answers for.
func LoadFor(path, node string) (*Crew, error) { return load(path, false, namedNode(node)) }

// namedNode answers for the named node, whoever the machine is.
func namedNode(node string) func() (string, string) {
	return func() (string, string) {
		if node == "" {
			return "", "no node was named"
		}

		return node, ""
	}
}

// NoFileError is a crew file that is not there.
type NoFileError struct{ Path string }

func (e *NoFileError) Error() string {
	return fmt.Sprintf("crew: %s does not exist; run 'zmina init' to write a starter", e.Path)
}

// LoadStrict reads a crew file and also refuses a role whose dir is not a directory: for checking an edit before
// it is written.
func LoadStrict(path string) (*Crew, error) { return load(path, true, thisNode) }

// LoadFile is Load of the crew file alone, without this node's temporary roles: what git, a push and the file's history hold.
func LoadFile(path string) (*Crew, error) {
	return loadWith(path, loadOpts{node: thisNode, fileOnly: true})
}

// LoadFileStrict is LoadStrict of the crew file alone (LoadFile).
func LoadFileStrict(path string) (*Crew, error) {
	return loadWith(path, loadOpts{strict: true, node: thisNode, fileOnly: true})
}

// LoadFileFor is LoadFor of the crew file alone (LoadFile).
func LoadFileFor(path, node string) (*Crew, error) {
	return loadWith(path, loadOpts{node: namedNode(node), fileOnly: true})
}

// load reads the crew file and merges this node's temporary roles into it (temp.go); node says which node this is, and is
// asked only of a file that declares nodes:, so a crew that does not reads nothing more than it did.
func load(path string, strict bool, node func() (name, why string)) (*Crew, error) {
	return loadWith(path, loadOpts{strict: strict, node: node})
}

// loadOpts says how a crew file is read: strict refuses a role whose dir is not a directory; fileOnly leaves the temporary roles
// out (the crew file alone, as git, a push and the history know it); temp, when not nil, is the temporary roles' store to merge
// in place of the one on disk, and tempStrict makes a problem with it an error instead of a warning (the check of a temp edit).
type loadOpts struct {
	strict     bool
	node       func() (name, why string)
	fileOnly   bool
	temp       []byte
	tempStrict bool
}

// loadWith reads the crew file in two passes: the file alone first, which is the gate (a file that does not load alone does not
// load); then, when the temporary roles' store holds entries, again with them merged in. A temporary role never breaks the load:
// an entry that clashes or does not read is left out with a warning, and a merge that does not load gives the file alone back,
// with a warning.
func loadWith(path string, o loadOpts) (*Crew, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, &NoFileError{Path: path}
	}

	if err != nil {
		return nil, fmt.Errorf("crew: %w", err)
	}

	if abs, err := filepath.Abs(path); err == nil {
		// A job (the ticker) runs from another directory: the crew is always known by its absolute path.
		path = abs
	}

	node := onceNode(o.node)

	c, err := build(path, raw, o.strict, node, nil)
	if err != nil || o.fileOnly {
		return c, err
	}

	return c.mergeTemp(raw, o, node)
}

// onceNode asks node once, however often its answer is read: both passes of a load read one node.
func onceNode(node func() (string, string)) func() (string, string) {
	asked, name, why := false, "", ""

	return func() (string, string) {
		if !asked {
			asked = true
			name, why = node()
		}

		return name, why
	}
}

// build reads, completes and checks the crew file's bytes; temp is the temporary roles merged into it (nil for none), each read
// from the store as one more role of the file and marked temporary.
func build(path string, raw []byte, strict bool, node func() (name, why string), temp map[string]*Role) (*Crew, error) {
	c, warnings, err := decode(raw)
	if err != nil {
		return nil, fmt.Errorf("crew: %s: %w", path, err)
	}

	for name, r := range temp {
		if c.Roles == nil {
			c.Roles = map[string]*Role{}
		}

		r.temp = true
		c.Roles[name] = r
	}

	here, why := "", ""
	if len(c.Nodes) > 0 {
		here, why = node()
	}

	if err := c.placement(here, why, func(w string) { warnings = append(warnings, w) }); err != nil {
		return nil, fmt.Errorf("crew: %s: %w", path, err)
	}

	c.sum = sumOf(raw)

	for name, p := range c.Projects {
		if p != nil && p.Tint != "" && !tintRe.MatchString(p.Tint) {
			warnings = append(warnings, fmt.Sprintf("project %s: tint %q is not one of p1 … p5, ignored", name, p.Tint))
		}
	}

	for _, w := range warnings {
		c.Warnings = append(c.Warnings, filepath.Base(path)+" "+w)
	}

	c.Path = path
	c.complete()

	for _, w := range c.roam() {
		c.Warnings = append(c.Warnings, filepath.Base(path)+" "+w)
	}

	for _, w := range c.twin() {
		c.Warnings = append(c.Warnings, filepath.Base(path)+" "+w)
	}

	for _, w := range c.folder() {
		c.Warnings = append(c.Warnings, filepath.Base(path)+" "+w)
	}

	c.checkRetired()
	c.checkCall()

	if err := c.check(); err != nil {
		return nil, fmt.Errorf("crew: %s: %w", path, err)
	}

	if err := c.checkWas(); err != nil {
		return nil, fmt.Errorf("crew: %s: %w", path, err)
	}

	if err := c.resolve(strict); err != nil {
		return nil, fmt.Errorf("crew: %s: %w", path, err)
	}

	if err := c.checkWatches(); err != nil {
		return nil, fmt.Errorf("crew: %s: %w", path, err)
	}

	return c, nil
}

// ownKeyPrefix starts a top-level key that belongs to the owner: zmina never reads it and never defines a key of
// that name, so it is no unknown key. It is the extension convention of Docker Compose; an anchor kept under one can
// be merged into a role with <<.
const ownKeyPrefix = "x-"

// ownKey says whether a top-level key is the owner's own: the prefix x- in lower case (X-foo is not one) and at least one more
// character, of any case (x-Notes is).
func ownKey(key string) bool {
	return len(key) > len(ownKeyPrefix) && strings.HasPrefix(key, ownKeyPrefix)
}

// decode reads the crew file. Keys it does not know are warnings (with their line), not errors, so a typo is seen
// without stopping the crew. A top-level key of the owner's own (x-<name>) is no unknown key and is not warned of.
func decode(raw []byte) (*Crew, []string, error) {
	var c Crew

	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)

	err := dec.Decode(&c)
	if errors.Is(err, io.EOF) {
		return &c, nil, nil
	}

	var te *yaml.TypeError
	if err == nil || !errors.As(err, &te) {
		return &c, nil, err
	}

	var warnings []string

	for _, e := range te.Errors {
		if !strings.Contains(e, "not found in type") {
			return nil, nil, err
		}

		// "line 12: field scheduel not found in type crew.Role"
		line, rest, _ := strings.Cut(e, ": ")
		field, typ, _ := strings.Cut(rest, " not found in type ")
		key := strings.TrimPrefix(field, "field ")

		topLevel := typ == "crew.Crew"
		if topLevel && ownKey(key) {
			continue
		}

		warning := fmt.Sprintf("%s: unknown key %q, ignored", line, key)
		if topLevel {
			warning += " (a key of your own is named x-<name>)"
		}

		warnings = append(warnings, warning)
	}

	c = Crew{}
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, nil, err
	}

	return &c, warnings, nil
}

// StateDir is the directory zmina keeps its state and lock in (Layout names every file in it).
func (c *Crew) StateDir() string { return c.Layout().Dir }

// Socket is the crew's tmux server (tmux -L): zmina, or zmina-<name>.
func (c *Crew) Socket() string { return suffixed(socket, "-", c.Name) }

// LaunchdLabel is the crew's ticker: io.iamnikolie.zmina, or io.iamnikolie.zmina.<name>.
func (c *Crew) LaunchdLabel() string { return suffixed(launchdLabel, ".", c.Name) }

// CourierLabel is the crew's courier on macOS: io.iamnikolie.zmina-courier, or io.iamnikolie.zmina-courier.<name>. The
// ticker's labels are io.iamnikolie.zmina and io.iamnikolie.zmina.<name>: the dash after zmina is in no crew name's
// place, so a crew named courier never takes the courier's label.
func (c *Crew) CourierLabel() string { return suffixed(launchdLabel+"-courier", ".", c.Name) }

// MorningAt is the time of day, in the crew's time zone (Location), the morning line is due; ok is false when it
// is off.
func (c *Crew) MorningAt() (hour, minute int, ok bool) {
	return int(c.morning / time.Hour), int(c.morning % time.Hour / time.Minute), c.morning >= 0
}

// defaultMorning is when the morning line is due unless the crew file says otherwise.
const defaultMorning = 8 * time.Hour

// ownerLangRe is what owner_lang takes: a language code (ru, en, pt-BR).
var ownerLangRe = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z]{2,4})?$`)

// parseAskBudget reads an ask_budget: a number of questions, 1 at least; off, 0 or empty is none (0).
func parseAskBudget(v string) (int, error) {
	switch v = strings.TrimSpace(v); v {
	case "", "off", "0":
		return 0, nil
	}

	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("ask_budget %q: a number of questions to the owner in 7 days, such as 5, or off", v)
	}

	return n, nil
}

// defaultAskShelf is how long a look waits unanswered before it lapses unless the crew file says otherwise.
const defaultAskShelf = 7 * 24 * time.Hour

// AskShelfD is how long a question of the class look waits unanswered before it lapses; zero is never.
func (c *Crew) AskShelfD() time.Duration { return c.askShelf }

// RenotifyD is how long a delivered line waits for its ack before it is said again; zero is never.
func (c *Crew) RenotifyD() time.Duration { return c.renotify }

// BootGraceD is how long a started role is left to boot before lines are typed into it.
func (c *Crew) BootGraceD() time.Duration { return c.bootGrace }

// Location is the clock reminders are read and shown on: timezone, else this machine's.
func (c *Crew) Location() *time.Location {
	if c.loc == nil {
		return time.Local
	}

	return c.loc
}

// ToolsOff are the tools a role starts without: the crew's drop_tools and its own, less its keep_tools, each once.
// A role whose args pass --disallowedTools themselves gets none.
func (c *Crew) ToolsOff(r *Role) []string {
	if r.ownsTools() {
		return nil
	}

	return c.toolsListed(r)
}

func (c *Crew) toolsListed(r *Role) []string {
	var out []string

	for _, t := range append(slices.Clone(c.DropTools), r.DropTools...) {
		if !slices.Contains(r.KeepTools, t) && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}

	return out
}

// ReadGuardFor reports whether a role starts with the read guard: its own setting, else the crew's, else no.
func (c *Crew) ReadGuardFor(r *Role) bool {
	switch {
	case r.ReadGuard != nil:
		return *r.ReadGuard
	case c.ReadGuard != nil:
		return *c.ReadGuard
	default:
		return false
	}
}

// RemoteControlFor reports whether a role starts with --remote-control: its own setting, else the dispatcher does,
// else the crew's setting, else yes. The dispatcher has it unless its own key says false. A Codex role never does
// (Claude-only). A copy (dev#2) carries its base role's key. False only leaves the flag out: Claude's own auto-connect
// (remoteControlAtStartup in its settings) may still open the session.
func (c *Crew) RemoteControlFor(r *Role) bool {
	switch {
	case r.IsBridge():
		return false
	case r.RemoteControl != nil:
		return *r.RemoteControl
	case r.Name == c.Dispatcher:
		return true
	case c.RemoteControl != nil:
		return *c.RemoteControl
	default:
		return true
	}
}

// The values of delivery.
const (
	DeliveryNative = "native"
	DeliveryTmux   = "tmux"
)

// DeliveryFor is how lines reach a role: its own delivery, else the crew's, else native. A Claude role whose args
// pass their own --settings is typed into, since zmina's settings open its inbox socket.
func (c *Crew) DeliveryFor(r *Role) string {
	if r.IsClaude() && r.ownsSettings() {
		return DeliveryTmux
	}

	// The pass reads only its inbox: a line typed into its console would be lost.
	if r.IsPass() {
		return DeliveryNative
	}

	return or(r.Delivery, or(c.Delivery, DeliveryNative))
}

// MidTurn reports whether the dispatcher's acked lines may be posted into a turn it is in (delivery_mid_turn).
func (c *Crew) MidTurn() bool { return c.DeliveryMidTurn == nil || *c.DeliveryMidTurn }

// InfoLinesOn reports whether the dispatcher's lines that ask nothing of it go as FYI lines without an ack id
// (info_lines).
func (c *Crew) InfoLinesOn() bool { return c.InfoLines == nil || *c.InfoLines }

// DoorbellOn reports whether big deliveries to a role may go as a doorbell and a command that reads their text
// (doorbell).
func (c *Crew) DoorbellOn() bool { return c.Doorbell == nil || *c.Doorbell }

// CrossingOn reports whether a line that crossed a newer line on its task is delivered with a mark that says so
// (crossing).
func (c *Crew) CrossingOn() bool { return c.Crossing == nil || *c.Crossing }

// DecideOn reports whether every role is told at boot to take its own recommendation and record it for the owner's review
// instead of waiting for his answer (decide).
func (c *Crew) DecideOn() bool { return c.Decide != nil && *c.Decide }

// TaskBriefOn reports whether a restart for its context asks a role for its task's working brief and the task's packets name it
// (task_brief).
func (c *Crew) TaskBriefOn() bool { return c.TaskBrief == nil || *c.TaskBrief }

// SystemdUnit is the crew's ticker on Linux: zmina (.service and .timer), or zmina-<name>.
func (c *Crew) SystemdUnit() string { return suffixed("zmina", "-", c.Name) }

// CourierUnit is the crew's courier on Linux: zmina.courier.service, or zmina-<name>.courier.service, named for the
// ticker's unit with .courier after it. A crew name is lowercase letters, digits and dashes, never a dot, so no crew's
// ticker unit (zmina, zmina-<name>) is ever the courier's.
func (c *Crew) CourierUnit() string { return c.SystemdUnit() + ".courier" }

// Role returns a role by name.
func (c *Crew) Role(name string) (*Role, error) {
	r, ok := c.Roles[name]
	if !ok {
		return nil, fmt.Errorf("no role %q in %s (roles: %s)", name, c.Path, strings.Join(c.Names(), ", "))
	}

	return r, nil
}

// Names lists the roles, the dispatcher first, then by name.
func (c *Crew) Names() []string {
	names := make([]string, 0, len(c.Roles))
	for n := range c.Roles {
		if n != c.Dispatcher {
			names = append(names, n)
		}
	}

	sort.Strings(names)

	if _, ok := c.Roles[c.Dispatcher]; ok {
		names = append([]string{c.Dispatcher}, names...)
	}

	return names
}

func (c *Crew) complete() {
	home := filepath.Dir(c.Path)

	// later_sweep's role is read the way its check reads it, so the ticker asks for the role the check let through.
	if c.LaterSweep != nil {
		c.LaterSweep.Role = strings.TrimSpace(c.LaterSweep.Role)
	}

	c.Checker = strings.TrimSpace(c.Checker)

	// done_check: off, none or nothing is no check, as the other keys that take off.
	if c.DoneCheck != nil && c.DoneCheck.Off() {
		c.DoneCheck = nil
	}

	// The namespace has one default for every caller — a terminal, the ticker, a session — so one crew file never
	// resolves to two namespaces. 'zmina init' writes the caller's own explicitly.
	if c.Namespace == "" {
		if env := os.Getenv("CLAUDE_CONFIG_DIR"); env != "" && ExpandHome(env) != ExpandHome(defaultNamespace) {
			c.Warnings = append(c.Warnings, fmt.Sprintf("namespace is not set, so roles use %s, while this session "+
				"runs in %s; set namespace: in the crew file", defaultNamespace, env))
		}
	}

	// A crew of its own directory (~/.zmina/<x>/crew.yaml) is named after it unless it says otherwise, so it never
	// shares the default crew's tmux server, ticker or session names.
	if c.Name == "" && filepath.Dir(home) == ExpandHome("~/.zmina") && roleRe.MatchString(filepath.Base(home)) {
		c.Name = filepath.Base(home)
	}

	if c.Prefix == "" && c.Name != "" {
		c.Prefix = c.Name + "-"
	}

	c.Namespace = ExpandHome(or(c.Namespace, defaultNamespace))
	c.Dir = anchor(home, ExpandHome(or(c.Dir, defaultDir)))
	c.Agents = anchor(home, ExpandHome(or(c.Agents, defaultAgents)))

	if c.Lessons.Repo != "" {
		c.Lessons.Repo = anchor(home, ExpandHome(c.Lessons.Repo))
	}

	if c.Lessons.Deny != "" {
		c.Lessons.Deny = anchor(home, ExpandHome(c.Lessons.Deny))
	}

	if c.Learn.Repo != "" {
		c.Learn.Repo = anchor(home, ExpandHome(c.Learn.Repo))
	}
	c.Claude = ExpandHome(or(c.Claude, "claude"))
	c.Codex = ExpandHome(or(c.Codex, "codex"))
	c.Antigravity = ExpandHome(or(c.Antigravity, "agy"))
	c.Dispatcher = or(c.Dispatcher, defaultDispatcher)
	c.Prefix = or(c.Prefix, defaultPrefix)

	if c.StuckMinutes == 0 {
		c.StuckMinutes = defaultStuckMinutes
	}

	if c.IdleMinutes == 0 {
		c.IdleMinutes = defaultIdleMinutes
	}

	if c.IdleTaskMinutes == 0 {
		c.IdleTaskMinutes = defaultIdleTaskMinutes
	}

	for name, r := range c.Roles {
		if r == nil {
			r = &Role{}
			c.Roles[name] = r
		}

		r.Name = name
		r.Runtime = or(r.Runtime, "claude")
		if r.CodexHome != "" {
			r.CodexHome = anchor(home, ExpandHome(r.CodexHome))
		}
		r.Session = or(r.Session, c.Prefix+name)
		r.ownDir = r.Dir != ""
		r.Dir = anchor(c.Dir, ExpandHome(or(r.Dir, c.Dir)))
		r.Keep = Keep(or(string(r.Keep), string(KeepManual)))
		r.ContextAction = or(r.ContextAction, c.ContextAction)

		if name == c.Dispatcher {
			r.Keep = KeepAlways

			if r.RestartAt != "" || r.RestartIdle != "" || r.RestartDone != "" {
				c.Warnings = append(c.Warnings, fmt.Sprintf("role %s is the dispatcher: it is never restarted for "+
					"its context (restart_at, restart_idle, restart_done); context_max compacts it", name))
			}

			if c.Dispatch != nil && !r.IsPass() {
				c.Warnings = append(c.Warnings, fmt.Sprintf("dispatch: only the built-in dispatcher (runtime: pass) "+
					"applies it, and %s runs %s", name, or(r.Runtime, "claude")))
			}
		}

		if r.Boot == "" {
			r.Boot = c.defaultBoot(r)
		}

		r.Boot = c.builtinBoot(r, r.Boot)

		if r.ownsSettings() && r.IsClaude() && or(r.Delivery, or(c.Delivery, DeliveryNative)) == DeliveryNative {
			c.Warnings = append(c.Warnings, fmt.Sprintf("role %s: args has --settings, so zmina's own settings "+
				"are not passed and lines are typed into it (delivery tmux)", name))
		}

		if r.ownsTools() && len(c.toolsListed(r)) > 0 {
			c.Warnings = append(c.Warnings, fmt.Sprintf("role %s: args has --disallowedTools, so drop_tools and "+
				"keep_tools are not applied to it; move the list to drop_tools", name))
		}
	}

	if w := c.plannerUnused(); w != "" {
		c.Warnings = append(c.Warnings, w)
	}
}

// parseRelease reads release_idle_minutes: empty or off is never, else a whole number of minutes.
func parseRelease(v string) (time.Duration, error) {
	if v == "" || v == ReleaseOff {
		return 0, nil
	}

	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("release_idle_minutes %q: a number of minutes, or %s", v, ReleaseOff)
	}

	return time.Duration(n) * time.Minute, nil
}

// parseRestartAt reads restart_at: empty is the default given, off is never, else a token count as context_max
// takes it.
func parseRestartAt(v string, def int) (int, error) { return parseRestartTokens("restart_at", v, def) }

// parseRestartTokens reads a token threshold of the restart (restart_at, restart_done) named key.
func parseRestartTokens(key, v string, def int) (int, error) {
	switch strings.TrimSpace(v) {
	case "":
		return def, nil
	case RestartOff:
		return 0, nil
	}

	n, err := ParseTokens(v)
	if err != nil {
		return 0, fmt.Errorf("%s %q: %w, or %s", key, v, err, RestartOff)
	}

	return n, nil
}

// parseRestartIdle reads restart_idle: empty is the default given, off is never, else a duration of at least 20m.
func parseRestartIdle(v string, def time.Duration) (time.Duration, error) {
	switch strings.TrimSpace(v) {
	case "":
		return def, nil
	case RestartOff:
		return 0, nil
	}

	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil || d < restartIdleFloor {
		return 0, fmt.Errorf("restart_idle %q: a duration of at least %s such as 1h or 90m, or %s", v,
			restartIdleFloor, RestartOff)
	}

	return d, nil
}

// Batch windows are bounded: a shorter one saves no turn, a longer one keeps a line from its reader too long.
const (
	batchFloor = time.Minute
	batchCeil  = time.Hour
)

// parseBatch reads batch: empty or off is none, else a duration from 1m to 1h.
func parseBatch(v string) (time.Duration, error) {
	switch strings.TrimSpace(v) {
	case "", RestartOff:
		return 0, nil
	}

	d, err := time.ParseDuration(strings.TrimSpace(v))
	if err != nil || d < batchFloor || d > batchCeil {
		return 0, fmt.Errorf("batch %q: a duration from %s to %s such as 5m, or %s", v, batchFloor, batchCeil, RestartOff)
	}

	return d, nil
}

// ownsSettings reports a role whose args pass their own --settings.
func (r *Role) ownsSettings() bool {
	for _, a := range r.Args {
		if a == "--settings" || strings.HasPrefix(a, "--settings=") {
			return true
		}
	}

	return false
}

// ownsTools reports whether the role's args already pass --disallowedTools, as crew files before drop_tools did;
// zmina then adds no second one.
func (r *Role) ownsTools() bool {
	for _, a := range r.Args {
		if strings.HasPrefix(a, "--disallowedTools") || strings.HasPrefix(a, "--disallowed-tools") {
			return true
		}
	}

	return false
}

// defaultBoot points the role at its AGENT.md, relative to its directory when the file is inside it.
func (c *Crew) defaultBoot(r *Role) string {
	doc := filepath.Join(c.Agents, r.Name, "AGENT.md")
	if _, err := os.Stat(doc); err != nil {
		return ""
	}

	if rel, err := filepath.Rel(r.Dir, doc); err == nil && !strings.HasPrefix(rel, "..") {
		doc = rel
	}

	return "read " + doc + " and boot"
}

// checkCall keeps a call word only where it can be typed: one word, on the main crew. A named crew is typed by its own
// name, so its call is dropped with a warning, as is a call that is not one word; the crew loads either way.
func (c *Crew) checkCall() {
	if c.Call == "" {
		return
	}

	switch {
	case !roleRe.MatchString(c.Call):
		c.Warnings = append(c.Warnings, fmt.Sprintf("call %q: one word, lowercase letters, digits and dashes, ignored", c.Call))
	case c.Name != "":
		c.Warnings = append(c.Warnings, fmt.Sprintf("call is for the main crew; this crew is called %s, ignored", c.Name))
	default:
		return
	}

	c.Call = ""
}

// check validates what the file states; it changes nothing.
func (c *Crew) check() error {
	if len(c.Roles) == 0 {
		return errors.New("no roles")
	}

	if _, ok := c.Roles[c.Dispatcher]; !ok {
		return fmt.Errorf("dispatcher %q is not one of the roles", c.Dispatcher)
	}

	for _, o := range c.Owner {
		name := strings.TrimPrefix(strings.TrimSpace(o), "@")
		if name == "" {
			return errors.New("owner: an empty name")
		}

		if _, ok := c.Roles[name]; ok {
			return fmt.Errorf("owner: %q is a role of this crew; a task waiting on it waits on that role", name)
		}
	}

	if c.Name != "" && !roleRe.MatchString(c.Name) {
		return fmt.Errorf("name %q: a lowercase word joined by dashes", c.Name)
	}

	if c.Org != "" && !org.ValidName(c.Org) {
		return fmt.Errorf("org %q: an organization's name, letters, digits, '.', '_' and '-'", c.Org)
	}

	if c.StuckMinutes < 0 {
		return errors.New("stuck_minutes must be positive")
	}

	if c.IdleMinutes < 0 {
		return errors.New("idle_minutes must be positive")
	}

	if c.IdleTaskMinutes < 0 {
		return errors.New("idle_task_minutes must be positive")
	}

	if err := checkTools(c.DropTools); err != nil {
		return err
	}

	if a := c.ContextAction; a != "" && a != ContextCompact && a != ContextClear {
		return fmt.Errorf("context_action is %s or %s, not %q", ContextCompact, ContextClear, a)
	}

	if err := c.Handoff.check(); err != nil {
		return err
	}

	if err := c.checkLimits(); err != nil {
		return err
	}

	if err := c.checkRoutes(); err != nil {
		return err
	}

	if err := checkDelivery(c.Delivery); err != nil {
		return err
	}

	if err := checkWorktreeGC(c.WorktreeGC); err != nil {
		return err
	}

	if c.DoneCheck != nil {
		if err := c.DoneCheck.Validate(); err != nil {
			return fmt.Errorf("done_check: %w", err)
		}
	}

	if err := c.checkDispatch(); err != nil {
		return err
	}

	if err := c.checkLaterSweep(); err != nil {
		return err
	}

	if err := c.checkChecker(); err != nil {
		return err
	}

	if err := c.checkBypass(); err != nil {
		return err
	}

	if err := c.checkPlugins(); err != nil {
		return err
	}

	if err := checkRetention(c.Retention); err != nil {
		return err
	}

	if err := checkWorkIdle(c.WorkIdleAfter); err != nil {
		return err
	}

	if err := checkCourier(c.Courier); err != nil {
		return err
	}

	if err := c.Planner.check(); err != nil {
		return err
	}

	if err := c.checkKits(); err != nil {
		return err
	}

	sessions := map[string]string{}

	for _, name := range c.Names() {
		r := c.Roles[name]
		if err := r.Handoff.check(); err != nil {
			return fmt.Errorf("role %s: %w", name, err)
		}

		if err := r.CheckRuntime(); err != nil {
			return fmt.Errorf("role %s: %w", name, err)
		}

		if r.IsPass() && name != c.Dispatcher {
			return fmt.Errorf("role %s: runtime pass is the dispatcher's only", name)
		}

		// A scheduled prompt creates a task directly on the beat, outside the ledger.
		if r.Schedule != "" {
			if why := c.TakesNoTask(name); why != "" {
				return fmt.Errorf("role %s: schedule: %s", name, why)
			}
		}

		if err := checkDelivery(r.Delivery); err != nil {
			return fmt.Errorf("role %s: %w", name, err)
		}

		if err := checkBuiltin(r.Builtin); err != nil {
			return fmt.Errorf("role %s: %w", name, err)
		}

		if !roleRe.MatchString(name) {
			return fmt.Errorf("role %q: names are lowercase words joined by dashes", name)
		}

		if !sessionRe.MatchString(r.Session) {
			if strings.Contains(r.Session, "/") {
				// '/' already means <node>/<crew> across zmina: a session named so would read as an address.
				return fmt.Errorf("role %s: session %q: no '/' (it reads as a <node>/<crew> address); use %q, the "+
					"cockpit and zmina ls show node and crew beside every session", name, r.Session,
					strings.ReplaceAll(r.Session, "/", "-"))
			}

			return fmt.Errorf("role %s: session %q: letters, digits, '.', '_' and '-' only", name, r.Session)
		}

		if other, dup := sessions[r.Session]; dup {
			return fmt.Errorf("roles %s and %s share the session %q", other, name, r.Session)
		}

		sessions[r.Session] = name

		if r.Keep != KeepManual && r.Keep != KeepAlways {
			return fmt.Errorf("role %s: keep is manual or always, not %q", name, r.Keep)
		}

		// claude reads a first message that starts with a dash as a flag.
		if strings.HasPrefix(strings.TrimSpace(r.Boot), "-") || len(r.Boot) > bootMax || !utf8.ValidString(r.Boot) {
			return fmt.Errorf("role %s: boot must start with a word and be at most %d bytes", name, bootMax)
		}

		if r.Resume != "" && r.Resume != ResumeAlways {
			return fmt.Errorf("role %s: resume is %q or empty, not %q", name, ResumeAlways, r.Resume)
		}

		if err := checkTools(append(slices.Clone(r.DropTools), r.KeepTools...)); err != nil {
			return fmt.Errorf("role %s: %w", name, err)
		}

		if a := r.ContextAction; a != "" && a != ContextCompact && a != ContextClear {
			return fmt.Errorf("role %s: context_action is %s or %s, not %q", name, ContextCompact, ContextClear, a)
		}

		if err := c.checkInstances(name, r); err != nil {
			return err
		}

		if err := c.checkLead(name, r); err != nil {
			return err
		}
	}

	return nil
}

// LeadOf is the lead the named role works under (lead:): a copy's (dev#2) and an old name's (was:) are their role's. Empty for
// an ordinary role and for a name that is no role.
func (c *Crew) LeadOf(name string) string {
	base, _, _ := strings.Cut(c.Canonical(name), "#")
	if r, ok := c.Roles[base]; ok {
		return r.Lead
	}

	return ""
}

// checkLead checks a worker's lead: another role of the file, not the dispatcher, with no lead of its own (one level of
// leads); the dispatcher works under no lead.
func (c *Crew) checkLead(name string, r *Role) error {
	if r.Lead == "" {
		return nil
	}

	lead, ok := c.Roles[r.Lead]

	switch {
	case !ok:
		return fmt.Errorf("role %s: lead %q is not one of the roles", name, r.Lead)
	case r.Lead == name:
		return fmt.Errorf("role %s: lead is the role itself; a lead is another role", name)
	case name == c.Dispatcher:
		return fmt.Errorf("role %s: the dispatcher works under no lead", name)
	case r.Lead == c.Dispatcher:
		return fmt.Errorf("role %s: lead %s is the dispatcher; a lead is another role, and the dispatcher gives the worker work through it", name, r.Lead)
	case lead.Lead != "":
		return fmt.Errorf("role %s: lead %s works under %s itself; one level of leads only", name, r.Lead, lead.Lead)
	}

	return nil
}

// resolve turns what the file states as text into values (boot_grace, schedules, expiry dates) and looks at the
// filesystem: a role whose dir is gone is marked (DirErr), and with strict refused.
func (c *Crew) resolve(strict bool) error {
	if err := c.resolveTimings(); err != nil {
		return err
	}

	if err := c.resolveOwnerFacing(); err != nil {
		return err
	}

	if err := c.resolveClock(); err != nil {
		return err
	}

	d, err := c.resolveLimits()
	if err != nil {
		return err
	}

	if err := c.resolveLearning(); err != nil {
		return err
	}

	if err := c.resolveToolkit(); err != nil {
		return err
	}

	return c.resolveRoles(strict, d)
}

// crewDefaults are the crew-level limits a role's own setting overrides, worked out before the roles are.
type crewDefaults struct {
	contextMax  int
	release     time.Duration
	restartAt   int
	restartIdle time.Duration
	restartDone int
}

// resolveTimings reads the crew's spans: boot_grace, renotify and ask_shelf.
func (c *Crew) resolveTimings() error {
	c.bootGrace = defaultBootGrace

	if c.BootGrace != "" {
		d, err := time.ParseDuration(c.BootGrace)
		if err != nil || d < 0 {
			return fmt.Errorf("boot_grace %q: a duration such as 90s or 3m", c.BootGrace)
		}

		c.bootGrace = d
	}

	c.renotify = defaultRenotify
	switch v := strings.TrimSpace(c.Renotify); v {
	case "":
	case "off", "0":
		c.renotify = 0
	default:
		d, err := ParseSpan(v)
		if err != nil || d < time.Minute {
			return fmt.Errorf("renotify %q: a span of a minute at least, such as 30m or 2h, or off", c.Renotify)
		}

		c.renotify = d
	}

	c.askShelf = defaultAskShelf
	switch v := strings.TrimSpace(c.AskShelf); v {
	case "":
	case "off", "0":
		c.askShelf = 0
	default:
		d, err := ParseSpan(v)
		if err != nil || d < time.Hour {
			return fmt.Errorf("ask_shelf %q: a span of an hour at least, such as 7d or 72h, or off", c.AskShelf)
		}

		c.askShelf = d
	}

	return nil
}

// resolveOwnerFacing reads what concerns the owner: ask_budget, owner_lang, morning and the notify settings.
func (c *Crew) resolveOwnerFacing() error {
	if c.AutonomyBudget < 0 {
		return fmt.Errorf("autonomy_budget must be zero or positive")
	}
	askBudget, err := parseAskBudget(c.AskBudget)
	if err != nil {
		return err
	}

	c.askBudget = askBudget

	if v := strings.TrimSpace(c.OwnerLang); v != "" && !ownerLangRe.MatchString(v) {
		return fmt.Errorf("owner_lang %q: a language code such as ru or en", c.OwnerLang)
	}

	c.morning = defaultMorning
	switch v := strings.TrimSpace(c.Morning); v {
	case "":
	case "off":
		c.morning = -1
	default:
		t, err := time.Parse("15:04", v)
		if err != nil {
			return fmt.Errorf("morning %q: a time of day such as 08:00, or off", c.Morning)
		}

		c.morning = time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute
	}

	return c.parseNotify()
}

// resolveClock reads the crew's timezone and the start of its day.
func (c *Crew) resolveClock() error {
	c.loc = nil
	if c.Timezone != "" {
		loc, err := time.LoadLocation(c.Timezone)
		if err != nil {
			return fmt.Errorf("timezone %q: an IANA name such as Europe/Warsaw", c.Timezone)
		}

		c.loc = loc
	}

	if c.DayStart != "" {
		if _, err := time.Parse("15:04", c.DayStart); err != nil {
			return fmt.Errorf("day_start %q: HH:MM", c.DayStart)
		}
	}

	return nil
}

// resolveLimits reads the crew's context, release and restart limits, and checks start_max. It returns the ones a role
// may override.
func (c *Crew) resolveLimits() (crewDefaults, error) {
	crewMax, err := ParseTokens(c.ContextMax)
	if err != nil {
		return crewDefaults{}, fmt.Errorf("context_max: %w", err)
	}

	crewRelease, err := parseRelease(c.ReleaseIdleMinutes)
	if err != nil {
		return crewDefaults{}, err
	}

	crewRestartAt, err := parseRestartAt(c.RestartAt, DefaultRestartAt)
	if err != nil {
		return crewDefaults{}, err
	}

	crewRestartIdle, err := parseRestartIdle(c.RestartIdle, DefaultRestartIdle)
	if err != nil {
		return crewDefaults{}, err
	}

	crewRestartDone, err := parseRestartTokens("restart_done", c.RestartDone, DefaultRestartDone)
	if err != nil {
		return crewDefaults{}, err
	}

	if _, err := parseStartMax(c.StartMax); err != nil {
		return crewDefaults{}, err
	}

	return crewDefaults{
		contextMax:  crewMax,
		release:     crewRelease,
		restartAt:   crewRestartAt,
		restartIdle: crewRestartIdle,
		restartDone: crewRestartDone,
	}, nil
}

// resolveLearning checks the crew's lessons, memory, go cache and learn settings, and that the lessons' targets are roles.
func (c *Crew) resolveLearning() error {
	if err := c.Lessons.check(); err != nil {
		return err
	}

	if err := c.Memory.check(); err != nil {
		return err
	}

	if err := c.GoCache.check(); err != nil {
		return err
	}

	if err := c.Cleanup.check(); err != nil {
		return err
	}

	if err := c.Learn.check(); err != nil {
		return err
	}

	for role := range c.Lessons.Targets {
		if _, ok := c.Roles[role]; !ok {
			return fmt.Errorf("lessons.targets: no role %s", role)
		}
	}

	return nil
}

// resolveToolkit checks the crew's output caps and skills, and reads its kit roots.
func (c *Crew) resolveToolkit() error {
	var err error

	if _, err := resolveOutputCap(c.OutputCap, nil); err != nil {
		return err
	}

	if _, err := resolveSkills(c.Skills, nil); err != nil {
		return err
	}

	if c.kitRoots, err = c.resolveKitRoots(); err != nil {
		return err
	}

	return nil
}

// resolveRoles resolves each role, in the order of the crew's names, against the crew's defaults d.
func (c *Crew) resolveRoles(strict bool, d crewDefaults) error {
	for _, name := range c.Names() {
		r := c.Roles[name]

		if err := c.resolveRoleSite(name, r, strict); err != nil {
			return err
		}

		if err := c.resolveRoleLimits(name, r, d); err != nil {
			return err
		}

		if err := c.resolveRoleToolkit(name, r); err != nil {
			return err
		}

		if err := c.resolveRoleRestart(name, r, d); err != nil {
			return err
		}

		if err := resolveRoleExpiry(name, r); err != nil {
			return err
		}
	}

	return nil
}

// resolveRoleSite looks at the role's dir (marked DirErr when it is gone, refused when strict), its kit and its schedule.
func (c *Crew) resolveRoleSite(name string, r *Role, strict bool) error {
	// A role the file places on another node starts there and never here, so its directory is that node's to have: it
	// may exist only there. A crew on one node, and a role placed here, are held to theirs.
	r.dirErr = nil
	if st, err := os.Stat(r.Dir); (err != nil || !st.IsDir()) && !c.placedElsewhere(r) {
		r.dirErr = fmt.Errorf("role %s: dir %s is not a directory", name, r.Dir)
		if strict {
			return r.dirErr
		}
	}

	if err := c.resolveKit(r, strict); err != nil {
		return err
	}

	if err := r.parseSchedule(); err != nil {
		return fmt.Errorf("role %s: %w", name, err)
	}

	return nil
}

// resolveRoleLimits reads the role's context, budget, ask budget, release and sleep limits and restart threshold, over the
// crew's defaults d.
func (c *Crew) resolveRoleLimits(name string, r *Role, d crewDefaults) error {
	var err error

	r.contextMax = d.contextMax

	if r.ContextMax == ContextOff {
		r.contextMax = 0
	} else if r.ContextMax != "" {
		if r.contextMax, err = ParseTokens(r.ContextMax); err != nil {
			return fmt.Errorf("role %s: context_max: %w", name, err)
		}
	}

	if r.Budget < 0 {
		return fmt.Errorf("role %s: budget must be positive", name)
	}

	// The dispatcher is where a role past its budget takes its question: the crew's ask_budget never limits it.
	r.askBudget = c.askBudget
	if name == c.Dispatcher {
		r.askBudget = 0
	}

	if strings.TrimSpace(r.AskBudget) != "" {
		if r.askBudget, err = parseAskBudget(r.AskBudget); err != nil {
			return fmt.Errorf("role %s: %w", name, err)
		}
	}

	r.releaseIdle = d.release

	if r.ReleaseIdleMinutes != "" {
		if r.releaseIdle, err = parseRelease(r.ReleaseIdleMinutes); err != nil {
			return fmt.Errorf("role %s: %w", name, err)
		}
	}

	if r.SleepIdleMinutes != "" {
		sleep, err := parseRelease(r.SleepIdleMinutes)
		if err != nil {
			return fmt.Errorf("role %s: sleep_idle_minutes: %w", name, err)
		}

		if name == c.Dispatcher {
			r.sleepIdle = sleep
		} else {
			c.Warnings = append(c.Warnings, fmt.Sprintf("role %s: sleep_idle_minutes is for the dispatcher's entry only, ignored", name))
		}
	}

	if r.restartAt, err = parseRestartAt(r.RestartAt, d.restartAt); err != nil {
		return fmt.Errorf("role %s: %w", name, err)
	}

	return nil
}

// resolveRoleToolkit reads the role's skills and output caps over the crew's, and what its kind of role passes on.
func (c *Crew) resolveRoleToolkit(name string, r *Role) error {
	var err error

	if r.skills, err = resolveSkills(c.Skills, r.Skills); err != nil {
		return fmt.Errorf("role %s: %w", name, err)
	}

	if r.outputCap, err = resolveOutputCap(c.OutputCap, r.OutputCap); err != nil {
		return fmt.Errorf("role %s: %w", name, err)
	}

	switch {
	case r.IsBridge():
		r.skills, r.outputCap = SkillList{}, OutputCaps{}
	case r.ownsSettings() && len(r.Settings()) > 0:
		c.Warnings = append(c.Warnings, fmt.Sprintf("role %s: args has --settings, so skills desc_max, off, "+
			"name_only, user_only and output_cap.bash are not passed to it (listing, read_tokens and mcp_tokens are)", name))
		r.skills = SkillList{Listing: r.skills.Listing}
		r.outputCap.Bash = 0
	}

	return nil
}

// resolveRoleRestart reads the role's restart idle span, batch window and restart token threshold, over the crew's defaults d.
func (c *Crew) resolveRoleRestart(name string, r *Role, d crewDefaults) error {
	var err error

	if r.restartIdle, err = parseRestartIdle(r.RestartIdle, d.restartIdle); err != nil {
		return fmt.Errorf("role %s: %w", name, err)
	}

	if r.batch, err = parseBatch(r.Batch); err != nil {
		return fmt.Errorf("role %s: %w", name, err)
	}

	if r.restartDone, err = parseRestartTokens("restart_done", r.RestartDone, d.restartDone); err != nil {
		return fmt.Errorf("role %s: %w", name, err)
	}

	return nil
}

// resolveRoleExpiry reads the time the role expires, when it has one.
func resolveRoleExpiry(name string, r *Role) error {
	r.expiresAt = time.Time{}

	if r.Expires != "" {
		t, err := ParseTime(r.Expires)
		if err != nil {
			return fmt.Errorf("role %s: expires: %w", name, err)
		}

		r.expiresAt = t
	}

	return nil
}

func (r *Role) parseSchedule() error {
	r.schedule = nil

	if r.Schedule == "" {
		if r.Prompt != "" {
			return errors.New("prompt without a schedule")
		}

		if r.FreshEachRun {
			return errors.New("fresh_each_run without a schedule")
		}

		return nil
	}

	sched, err := cron.Parse(r.Schedule)
	if err != nil {
		return err
	}

	if strings.TrimSpace(r.Prompt) == "" || strings.ContainsAny(r.Prompt, "\r\n") || strings.HasPrefix(r.Prompt, "/") {
		return errors.New("a schedule needs a prompt: one line, not a slash command")
	}

	r.schedule = sched

	return nil
}

// checkTools refuses a tool name claude would read as two: one --disallowedTools value carries them all,
// comma-separated.
func checkTools(tools []string) error {
	for _, t := range tools {
		if strings.TrimSpace(t) == "" || strings.ContainsAny(t, ",\n") {
			return fmt.Errorf("drop_tools / keep_tools: %q is not a tool name", t)
		}

		if t == "ToolSearch" {
			return errors.New("drop_tools: not ToolSearch — without it every deferred tool loads in full")
		}
	}

	return nil
}

// ParseTokens reads a token count: 150000, 150k, 1.5m; empty is 0.
func ParseTokens(s string) (int, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return 0, nil
	}

	mult := 1.0
	if num, ok := strings.CutSuffix(s, "k"); ok {
		s, mult = num, 1e3
	} else if num, ok := strings.CutSuffix(s, "m"); ok {
		s, mult = num, 1e6
	}

	f, err := strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64)
	if err != nil || !(f*mult >= contextFloor && f*mult <= 1e9) { // NaN fails both
		return 0, fmt.Errorf("a token count of at least %dk, such as 150k or 1m", contextFloor/1000)
	}

	return int(f * mult), nil
}

// ParseTime reads a date (2026-11-01, end of that day), a date and time (2026-11-01 18:00) in local time, or RFC 3339.
func ParseTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}

	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}

	if t, err := time.ParseInLocation(time.DateOnly, s, time.Local); err == nil {
		return t.AddDate(0, 0, 1).Add(-time.Second), nil
	}

	return time.Time{}, fmt.Errorf("%q: a date (2026-11-01), date and time (2026-11-01 18:00) or RFC 3339", s)
}

// anchor makes a relative path relative to dir, so it means the same from any caller.
func anchor(dir, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}

	return filepath.Join(dir, p)
}

// ExpandHome turns a leading ~ into the home directory.
func ExpandHome(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}

	return filepath.Join(home, strings.TrimPrefix(p, "~"))
}

func suffixed(base, sep, name string) string {
	if name == "" {
		return base
	}

	return base + sep + name
}

func or(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}

	return v
}

// The values of worktree_gc.
const (
	WorktreeGCDaily = "daily"
	WorktreeGCOff   = "off"
)

// WorktreeGCOn reports whether the ticker sweeps the worktrees of closed tasks once a day (worktree_gc: daily).
func (c *Crew) WorktreeGCOn() bool { return c.WorktreeGC == WorktreeGCDaily }

func checkWorktreeGC(v string) error {
	if v != "" && v != WorktreeGCDaily && v != WorktreeGCOff {
		return fmt.Errorf("worktree_gc is %s or %s, not %q", WorktreeGCDaily, WorktreeGCOff, v)
	}

	return nil
}

// The values of courier.
const (
	CourierWordOn  = "on"
	CourierWordOff = "off"
)

// CourierOn reports whether the ticker's install also installs the courier (courier: on, the default).
func (c *Crew) CourierOn() bool { return c.Courier != CourierWordOff }

func checkCourier(v string) error {
	if v != "" && v != CourierWordOn && v != CourierWordOff {
		return fmt.Errorf("courier is %s or %s, not %q", CourierWordOn, CourierWordOff, v)
	}

	return nil
}

func checkDelivery(v string) error {
	if v != "" && v != DeliveryNative && v != DeliveryTmux {
		return fmt.Errorf("delivery is %s or %s, not %q", DeliveryNative, DeliveryTmux, v)
	}

	return nil
}

// IsOwner reports whether name is one of the names the crew file says the owner goes by (owner:), whatever its case
// and with or without a leading @.
func (c *Crew) IsOwner(name string) bool {
	name = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	if c == nil || name == "" {
		return false
	}

	for _, o := range c.Owner {
		if strings.ToLower(strings.TrimPrefix(strings.TrimSpace(o), "@")) == name {
			return true
		}
	}

	return false
}

// OnOthers reports whether a task waiting on `on` waits on someone other than the owner: a name is given and it is
// not one of his.
func (c *Crew) OnOthers(on string) bool { return on != "" && !c.IsOwner(on) }
