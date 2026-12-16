package meshing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/hookinput"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/registry"
	"github.com/iamnikolie/zmina/internal/twin"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

// A twin role (twin: true) runs a copy on each node of its place, and its copies share a stream of their turns (internal/twin):
// each copy's hooks write an entry when a turn begins and when it ends, this node sends its copy's entries to the role's other
// nodes (twin/entries, at once and again on the ticker's beat), takes theirs, and tells its copy what they did, as data, in the
// additionalContext of its hooks. Nothing of it is ever typed into a role or queued as a line: an entry never starts a turn.

// twinPushWait is how long a send of a twin's stream may take, at once after a turn or on a beat: a node that does not answer in
// it is sent the rest at the next beat.
const twinPushWait = 20 * time.Second

func init() { commands.Add(cli.GroupSetup, build((*area).twinFeedCommand)) }

// twinFeedCommand is the hook of a twin role's copy (roleSettings): UserPromptSubmit, PostToolUse and Stop run the one line, and
// it reads which from its input. A turn that begins writes a busy entry (what the copy works on now); one that ends writes the turn's
// entry from its transcript; both are sent to the twins at once, by a detached copy of this command (--push). At the start of a turn
// and after each tool call the copy is told, in the hook's additionalContext, what its twins did since it last looked. Silent and
// exit 0 whatever goes wrong: it never blocks a prompt or a call.
func (a *area) twinFeedCommand() *cobra.Command {
	var (
		role string
		push bool
	)

	c := &cobra.Command{
		Use:    "_twin-feed",
		Hidden: true,
		Args:   cobra.ArbitraryArgs,
		// A line written by another zmina may carry a flag this one does not know: it still ends quietly.
		FParseErrWhitelist: cobra.FParseErrWhitelist{UnknownFlags: true},
		SilenceErrors:      true,
		SilenceUsage:       true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			defer a.SwallowPanic()

			if push {
				ctx, cancel := context.WithTimeout(context.Background(), twinPushWait)
				defer cancel()

				_ = a.twinPushRole(ctx, role)

				return nil
			}

			raw := hookinput.ReadBounded(cmd.InOrStdin())

			var in twinHookInput
			if role == "" || json.Unmarshal(raw, &in) != nil || in.SessionID == "" || !hookinput.OwnsRole(role) {
				return nil
			}

			// A subagent's call is no turn of the copy's own, and what it is told would go to the subagent.
			if in.AgentID != "" {
				return nil
			}

			switch in.Event {
			case "Stop":
				a.twinTurnEnded(role, in, false)
			case "StopFailure":
				// A turn that ends on an API error runs no Stop hook: it ends here, with nothing to tell but its memory files.
				a.twinTurnEnded(role, in, true)
			case "UserPromptSubmit":
				a.twinTurnBegun(role, in)
				a.twinTell(role, in)
			case "PostToolUse":
				a.twinTell(role, in)
			}

			return nil
		},
	}

	c.Flags().StringVar(&role, "role", "", "the twin role the hook runs for")
	c.Flags().BoolVar(&push, "push", false, "send what waits of the role's stream to its twins, then end (the detached copy)")

	return c
}

// twinHookInput is what the hook reads of its input, whichever event ran it.
type twinHookInput struct {
	Event      string          `json:"hook_event_name"`
	SessionID  string          `json:"session_id"`
	Transcript string          `json:"transcript_path"`
	AgentID    string          `json:"agent_id"`
	Prompt     string          `json:"prompt"`
	LastReply  json.RawMessage `json:"last_assistant_message"`
}

// twinHere is the crew and role of a twin hook when the role is a twin with a copy on this node: ok false otherwise, and the hook
// then does nothing (twin: true was taken off while the copy ran, or the crew does not load).
func (a *area) twinHere(role string) (*crew.Crew, *crew.Role, bool) {
	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return nil, nil, false
	}

	r := cr.Roles[role]
	if len(cr.TwinPeers(r)) == 0 {
		return nil, nil, false
	}

	return cr, r, true
}

// twinTurnEnded writes the entry of the turn the copy just ended, from its transcript, and has it sent. A turn with nothing to tell
// (a few words; an API error, failed) still ends: an idle entry says the copy is idle again, and carries the memory files the turn
// wrote, so its twin never waits on a turn that is over, nor misses a memory file.
func (a *area) twinTurnEnded(role string, in twinHookInput, failed bool) {
	cr, r, ok := a.twinHere(role)
	if !ok {
		return
	}

	var rec registry.TurnRecord

	if in.Transcript != "" {
		// A transcript that does not read leaves a record of nothing: the turn still ends.
		rec, _ = registry.LastTurnRecord(in.Transcript)
	}

	var reply string
	_ = json.Unmarshal(in.LastReply, &reply)

	// The memory files the turn wrote travel with their content; the rest by their paths.
	mem := cr.Layout().TwinMemory(role)
	others := rec.Wrote[:0:0]

	for _, p := range rec.Wrote {
		if !twin.InMemory(mem, p) {
			others = append(others, p)
		}
	}

	memory := twin.MemoryWrites(mem, rec.Wrote)
	rec.Wrote = others

	now := time.Now()

	e, err := twin.TurnEntry(rec, reply, cr.Here, role, in.SessionID, r.Dir, now)
	if err == nil && !failed {
		e.Memory = memory
	} else {
		id := rec.ID
		if failed {
			// The record's id may be a turn that ended before; the failed one is told apart.
			id = ""
		}

		if e, err = twin.IdleEntry(id, cr.Here, role, in.SessionID, memory, now); err != nil {
			return
		}
	}

	if twin.Check(e) != nil {
		e.Memory = nil
	}

	if _, added, err := twin.Append(cr.Layout(), role, e); err == nil && added {
		a.twinSpawnPush(role)
	}
}

// twinTurnBegun writes the busy entry of the turn the copy begins: what it works on now, which its twins are told.
func (a *area) twinTurnBegun(role string, in twinHookInput) {
	cr, _, ok := a.twinHere(role)
	if !ok {
		return
	}

	// A command typed at the prompt (/compact, /clear) starts no work a twin needs to hear of.
	if strings.HasPrefix(strings.TrimSpace(in.Prompt), "/") {
		return
	}

	e, err := twin.BusyEntry(in.Prompt, cr.Here, role, in.SessionID, time.Now())
	if err != nil {
		return
	}

	if _, added, err := twin.Append(cr.Layout(), role, e); err == nil && added {
		a.twinSpawnPush(role)
	}
}

// twinTell prints, as the hook's additionalContext, what the copy's twins did since this conversation last looked: nothing when
// nothing came, which is most calls (the stream files are only looked at, not read).
func (a *area) twinTell(role string, in twinHookInput) {
	l, ok := a.HookLayout()
	if !ok || twin.Unchanged(l, role, in.SessionID) {
		return
	}

	cr, _, ok := a.twinHere(role)
	if !ok {
		return
	}

	text, err := twin.Feed(cr.Layout(), role, in.SessionID, time.Now(), cr.Location())
	if err != nil || text == "" {
		return
	}

	out, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": in.Event, "additionalContext": text}})
	if err == nil {
		fmt.Fprintln(a.Out, string(out))
	}
}

// twinSpawnPush starts a detached copy that sends what waits of the role's stream at once, so a twin hears of a turn before the
// next beat. The hook does not wait for it: a node that does not answer costs the turn nothing.
func (a *area) twinSpawnPush(role string) {
	spawn := a.Spawn
	if spawn == nil {
		spawn = cli.SpawnDetached
	}

	_ = spawn([]string{"--crew", a.CrewPath(), "_twin-feed", "--role", role, "--push"})
}

// twinBeat is the ticker's part of twins: for each twin role whose stream has entries waiting for another node of its place, a
// detached zmina sends them from that node's cursor, so a node that is away costs the beat nothing; it gets them at a later beat.
func (a *area) twinBeat() {
	cr, err := crew.Load(a.CrewPath())
	if err != nil || !cr.Spread() || !cr.Runs() || len(cr.Twinned()) == 0 {
		return
	}

	// A node with no address that calls in takes what waits for it on its call-in (callsFor): no push is started for it.
	var book []mesh.Peer
	if me, err := localnode.Open(); err == nil {
		book, _ = me.Peers()
	}

	for _, role := range cr.Twinned() {
		for _, node := range cr.TwinPeers(cr.Roles[role]) {
			if mesh.CallsIn(book, node) {
				continue
			}

			if n, _, err := twin.Waiting(cr.Layout(), role, node); err == nil && n > 0 {
				a.twinSpawnPush(role)

				break
			}
		}
	}
}

// twinPushRole is twinPush for one role of the crew as it loads now.
func (a *area) twinPushRole(ctx context.Context, role string) error {
	cr, err := crew.Load(a.CrewPath())
	if err != nil {
		return err
	}

	return a.twinPush(ctx, cr, role)
}

// twinPush sends what waits of role's stream on this node to each other node of its place, in requests under mesh.TwinMax, and
// records each node's cursor once it answered. A node that did not say crew_sync, or that does not answer, keeps its cursor: what
// waits goes at a later beat. A node with no address that calls in is left to its call-in.
func (a *area) twinPush(ctx context.Context, cr *crew.Crew, role string) error {
	peers := cr.TwinPeers(cr.Roles[role])
	if len(peers) == 0 {
		return nil
	}

	me, err := localnode.Open()
	if err != nil {
		return err
	}

	var errs []error

	book, _ := me.Peers()

	for _, node := range peers {
		// What waits for a node with no address that calls in goes on its call-in (callsFor): no failure, no route to try.
		if !me.Reaches(a.MeshTransport(), node) && mesh.CallsIn(book, node) {
			continue
		}

		if why := cli.CrewSyncRefusal(peercli.PeerOf(me, node)); why != "" {
			errs = append(errs, errors.New(why))

			continue
		}

		if err := a.twinPushTo(ctx, me, cr, role, node); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

// twinPushTo sends what waits of role's stream to node, request by request, until nothing waits.
func (a *area) twinPushTo(ctx context.Context, me *mesh.Node, cr *crew.Crew, role, node string) error {
	// A quarter of the cap is left for the array's own bytes and the request around it.
	budget := mesh.TwinMax * 3 / 4

	for ctx.Err() == nil {
		batch, _, err := twin.Unsent(cr.Layout(), role, node, budget)
		if err != nil || len(batch) == 0 {
			return err
		}

		raw, err := json.Marshal(batch)
		if err != nil {
			return err
		}

		if _, err := me.SendTwin(ctx, a.MeshTransport(), node, mesh.TwinSend{Crew: a.CrewKey(), Role: role, Entries: raw}); err != nil {
			return err
		}

		if err := twin.MarkSent(cr.Layout(), role, node, batch[len(batch)-1].Seq); err != nil {
			return err
		}
	}

	return ctx.Err()
}

// twinRefusal is why entries of role name's stream from node from are not taken by crew cr here, "" when they are: both nodes are
// nodes of the file and places of the role, and the role is a twin here too. A role's place is the owner's consent to where it runs;
// its stream goes nowhere else.
func twinRefusal(cr *crew.Crew, r *crew.Role, name, from string) string {
	switch {
	case !cr.Spread():
		return "the crew file declares no nodes: at all"
	case from == cr.Here:
		return "a twin's stream does not travel from a node to itself"
	case !cr.HasNode(from) || !cr.HasNode(cr.Here):
		return fmt.Sprintf("nodes: does not list both %s and %s", from, cr.Here)
	case r == nil:
		return fmt.Sprintf("no role %q in the crew file", name)
	case !cr.Twins(r):
		return fmt.Sprintf("%s is no twin on %s (twin: true, on a role placed on two nodes or more)", name, cr.Here)
	case !slices.Contains(cr.PlacesOf(r), from) || !slices.Contains(cr.PlacesOf(r), cr.Here):
		return fmt.Sprintf("%s is placed on %s: its stream travels only between those nodes", name, strings.Join(cr.PlacesOf(r), ", "))
	}

	return ""
}

// localTwin takes entries of a twin role's stream another node of its place sends (twin/entries). The mesh has checked the request's
// signature, its sequence, its names and its size; this checks that the sender and this node are both places of the role and that
// the role is a twin here, and keeps each entry it does not hold yet, refusing the whole request when one is not the sender's own.
func (a *area) localTwin(call mesh.TwinCall) (mesh.TwinResult, error) {
	if err := mesh.CheckTwinCall(call); err != nil {
		return mesh.TwinResult{}, err
	}

	c, err := a.crewArea(call.Crew)
	if err != nil {
		return mesh.TwinResult{}, err
	}

	cr, err := crew.Load(c.CrewPath())
	if err != nil {
		return mesh.TwinResult{}, err
	}

	if why := twinRefusal(cr, cr.Roles[call.Role], call.Role, call.Node); why != "" {
		return mesh.TwinResult{}, errors.New(why)
	}

	var entries []twin.Entry
	if err := json.Unmarshal(call.Entries, &entries); err != nil {
		return mesh.TwinResult{}, fmt.Errorf("the entries do not read: %w", err)
	}

	took, top, err := twin.Take(cr.Layout(), call.Role, call.Node, entries, time.Now())
	if err != nil {
		return mesh.TwinResult{}, err
	}

	return mesh.TwinResult{Took: took, Top: top}, nil
}

// twinSeedNote is doctor's word on the seed of a twin's memory folder on this node (twin.Seed): when it was seeded and from where,
// that it waits for the copy's first start, or why it was not.
func twinSeedNote(c *crew.Crew, r *crew.Role) placementNote {
	rec, ok := twin.ReadSeeded(c.Layout(), r.Name)
	at := rec.At.In(c.Location()).Format("Jan 2 15:04")

	switch {
	case !ok:
		return placementNote{Level: "ok", Text: fmt.Sprintf("%s's memory folder is not seeded yet: its copy's first start here copies "+
			"%s into it", r.Name, twin.MemorySource(c.Namespace, r.Dir))}
	case rec.State == twin.SeedPending:
		return placementNote{Level: "warn", Text: fmt.Sprintf("%s's memory folder: its seed from %s began %s and is not done; the "+
			"next start of %s goes on with it", r.Name, rec.From, at, r.Name)}
	case rec.State == twin.SeedSkipped:
		return placementNote{Level: "ok", Text: fmt.Sprintf("%s's memory folder was not seeded (%s, %s)", r.Name, rec.Why, at)}
	case rec.Files == 0:
		return placementNote{Level: "ok", Text: fmt.Sprintf("%s's memory folder was seeded %s from %s: it held no memory to copy",
			r.Name, at, rec.From)}
	}

	line := fmt.Sprintf("%s's memory folder was seeded %s from %s: %s", r.Name, at, rec.From,
		txt.Plural(rec.Files, "1 file", fmt.Sprintf("%d files", rec.Files)))
	if rec.Conflicts > 0 {
		line += fmt.Sprintf(", %d of them beside a twin's own version", rec.Conflicts)
	}

	return placementNote{Level: "ok", Text: line}
}
