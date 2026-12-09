package rule

import (
	"fmt"
	"slices"
	"strings"
)

// CrewSyncVersion is the version of the crew-sync rule; a verdict keeps it, so a changed rule is told from the old one.
const CrewSyncVersion = 1

// CrewSyncKeys are the crew's own keys a push must leave as they are: which nodes the crew is on, its home, its organization, its
// owner, and which decisions rules take in his place (a change of the rules is always his). Each call is a copy of its own.
func CrewSyncKeys() []string { return slices.Clone(crewSyncKeys) }

var crewSyncKeys = []string{"nodes", "home", "org", "owner", "rules"}

// CrewSyncHarmless are the crew's keys a push may change: when to nudge or restart a role, how lines reach the roles, how the
// owner's questions are worded. Every other key (a model, a tier, a budget, limits, a kit, hooks, remote control, a command the
// node runs, routes, plugins) must be as it was; so must a key that changes who is asked, when the owner is reached or when his
// question lapses (notify_on, quiet_hours, notify_again, ask_shelf, the timezone and day_start they are read on). A key added to
// zmina is the owner's until it is put here. Each call is a copy of its own.
func CrewSyncHarmless() []string { return slices.Clone(crewSyncHarmless) }

var crewSyncHarmless = []string{"stuck_minutes", "idle_minutes", "idle_task_minutes", "release_idle_minutes", "renotify", "morning", "delivery",
	"delivery_mid_turn", "info_lines", "doorbell", "crossing", "boot_grace", "context_max", "context_action", "restart_at",
	"restart_idle", "restart_done", "owner_lang", "output_cap"}

// CrewSyncHarmlessRole are a role's keys a push may change, the role added or not: what it is about, where it is placed and how
// many copies (the roles facts hold what the node runs now), and when it restarts. Every other key of a role must be as it was,
// its lead and its old names too (they change who may close its tasks and whose records are its own), and a role added sets
// none of them. Each call is a copy of its own.
func CrewSyncHarmlessRole() []string { return slices.Clone(crewSyncHarmlessRole) }

var crewSyncHarmlessRole = []string{"about", "place", "instances", "session", "resume", "expires", "delivery",
	"output_cap", "context_max", "context_action", "restart_at", "restart_idle", "restart_done", "release_idle_minutes", "batch"}

// CrewSyncFacts is what the crew-sync rule (this crew's file pushed to one node, in place of the file there) is given. The caller
// reads both files itself, the one this node would send and the one the node holds as the ask kept it, never the asker's words;
// a fact it could not gather stays at its zero value, which never holds.
type CrewSyncFacts struct {
	// Decide and Security are the asker's marks on the ask (--decide, --security): such an ask is always the owner's.
	Decide   bool
	Security bool

	// Node is the node the file goes to.
	Node string

	// Sent is the crew as the node would run the file sent, There as it runs the file it holds; nil when that file does not load,
	// SentWhy and ThereWhy say why.
	Sent, There       *CrewSide
	SentWhy, ThereWhy string

	// Source and Target are the sums the ask was made of: this node's file and the node's. SourceNow and TargetNow are those
	// files' sums now, empty when they could not be read.
	Source, SourceNow string
	Target, TargetNow string
}

// CrewSide is a crew file as one node reads it.
type CrewSide struct {
	// Roles is every role of the file, by name.
	Roles map[string]SideRole
	// Keys is the value of each of CrewSyncKeys the file sets, in one canonical form; a key it does not set is absent.
	Keys map[string]string
	// Other is the value of every other key, none of CrewSyncKeys nor CrewSyncHarmless(Role), by its path (roles.alex.sandbox,
	// roles.alex.model, notify, limits), in one canonical form; a key the file does not set is absent.
	Other map[string]string
}

// SideRole is one role as a node reads the file: whether the node runs it, where the file places it, how many copies it has.
type SideRole struct {
	On        bool
	Places    string
	Instances int
}

// CrewSync decides whether this crew's file may be pushed to a node without the owner. Yes only when every fact holds: the ask is
// not marked --decide or --security; both files load (the one sent on the node and on every node it lists, the one there so that
// what the node runs now is known); every role the node runs now is still in the file, still placed on that node, with no fewer
// copies; nodes:, home:, org:, owner: and rules: are as they were; no other key changed but the harmless ones (CrewSyncHarmless,
// CrewSyncHarmlessRole); and neither file changed since the ask (drift).
func CrewSync(f CrewSyncFacts) Verdict {
	node := orNone(f.Node)

	facts := []Fact{
		{
			Name: "ask marks", Want: "neither --decide nor --security", Got: askMarks(f.Decide, f.Security),
			Held: !f.Decide && !f.Security,
		},
		loads("file sent loads", "on "+node+" and every node it lists", f.Sent != nil, f.SentWhy),
		loads("file there loads", "here, so what "+node+" runs now is known", f.There != nil, f.ThereWhy),
	}

	facts = append(facts, roleFacts(f.There, f.Sent, node)...)

	for _, k := range crewSyncKeys {
		facts = append(facts, keyFact(k, f.There, f.Sent))
	}

	facts = append(facts,
		otherFact(f.There, f.Sent),
		sumFact("this node's file", f.Source, f.SourceNow),
		sumFact("file there", f.Target, f.TargetNow),
	)

	return verdict(KindCrewSync, CrewSyncVersion, facts)
}

func loads(name, want string, ok bool, why string) Fact {
	f := Fact{Name: name, Want: want, Got: "loads", Held: ok}
	if !ok {
		f.Got = "does not load: " + orNone(why)
	}

	return f
}

// roleFacts are the facts of the roles the node runs now: each still in the file sent, still placed on the node, with no fewer
// copies. With either file not read none of them is known, and none holds.
func roleFacts(there, sent *CrewSide, node string) []Fact {
	kept := Fact{Name: "roles kept", Want: "every role " + node + " runs now"}
	placed := Fact{Name: "roles placed", Want: "each still on " + node}
	copies := Fact{Name: "instances", Want: "no fewer on " + node}

	if there == nil || sent == nil {
		for _, f := range []*Fact{&kept, &placed, &copies} {
			f.Got = "not known"
		}

		return []Fact{kept, placed, copies}
	}

	var (
		runs                  int
		dropped, moved, fewer []string
	)

	for _, name := range sortedKeys(there.Roles) {
		was := there.Roles[name]
		if !was.On {
			continue
		}

		runs++

		now, ok := sent.Roles[name]

		switch {
		case !ok:
			dropped = append(dropped, name)
		case !now.On:
			moved = append(moved, name+" to "+orNone(now.Places))
		case now.Instances < was.Instances:
			fewer = append(fewer, fmt.Sprintf("%s %d to %d", name, was.Instances, now.Instances))
		}
	}

	kept.Got, kept.Held = listGot("all "+fmt.Sprint(runs), "dropped", dropped), len(dropped) == 0
	placed.Got, placed.Held = listGot("all", "moved", moved), len(moved) == 0
	copies.Got, copies.Held = listGot("none fewer", "fewer", fewer), len(fewer) == 0

	return []Fact{kept, placed, copies}
}

// keyFact is the fact that one of the crew's own keys is as it was.
func keyFact(key string, there, sent *CrewSide) Fact {
	f := Fact{Name: key, Want: "unchanged"}

	switch {
	case there == nil || sent == nil:
		f.Got = "not known"
	case there.Keys[key] != sent.Keys[key]:
		f.Got = "changed"
	default:
		f.Got, f.Held = "unchanged", true
	}

	return f
}

// otherFact is the fact that no key changed but the harmless ones: one set, taken away, or set otherwise.
func otherFact(there, sent *CrewSide) Fact {
	f := Fact{Name: "other keys", Want: "none changed but places, copies, timers and notices"}

	if there == nil || sent == nil {
		f.Got = "not known"

		return f
	}

	paths := map[string]bool{}
	for p := range there.Other {
		paths[p] = true
	}

	for p := range sent.Other {
		paths[p] = true
	}

	var changed []string

	for _, p := range sortedKeys(paths) {
		was, wasSet := there.Other[p]
		now, nowSet := sent.Other[p]

		switch {
		case wasSet != nowSet:
			changed = append(changed, p+" "+map[bool]string{true: "set", false: "taken away"}[nowSet])
		case was != now:
			changed = append(changed, p)
		}
	}

	f.Got, f.Held = listGot("none changed", "changed", changed), len(changed) == 0

	return f
}

// sumFact is the fact that a file is still the one the ask was made of.
func sumFact(name, asked, now string) Fact {
	f := Fact{Name: name, Want: "the one asked, " + orNone(short(asked))}

	switch {
	case now == "":
		f.Got = "not read"
	case asked == "":
		f.Got = short(now) + ", the ask names none"
	case now != asked:
		f.Got = "drift: " + short(now)
	default:
		f.Got, f.Held = "the one asked", true
	}

	return f
}

// listGot says a list a fact found: ok when it is empty, else what it is and the items.
func listGot(ok, what string, items []string) string {
	if len(items) == 0 {
		return ok
	}

	return what + ": " + strings.Join(items, ", ")
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}

	slices.Sort(out)

	return out
}
