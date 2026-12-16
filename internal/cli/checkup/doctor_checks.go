package checkup

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/donecheck"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/screenrules"
	"github.com/iamnikolie/zmina/internal/turn"
	"github.com/iamnikolie/zmina/internal/txt"
)

// checkTurnDoctor says, for a crew whose done check takes the machine's test turn, who holds it and who waits.
func checkTurnDoctor(c *crew.Crew, add func(name, level, format string, args ...any)) {
	if c.DoneCheck == nil || !c.DoneCheck.Turn {
		return
	}

	m, err := turn.FromEnv(os.Getenv)
	if err != nil {
		add("test turn", "warn", "%v", err)

		return
	}

	st := m.Look()

	var mine int

	for _, w := range st.Waiting {
		if w.Crew == c.Path {
			mine++
		}
	}

	add("test turn", "ok", "%d slot(s) at %s.<n>, %s; %d of this crew's checks waiting, each for %s at most", m.Slots,
		m.Prefix, st, mine, donecheck.Span(c.DoneCheck.WaitLimit()))
}

// checkSource is doctor's line for the crew file against git: a fail when the crew would start nothing, a warning for a clone
// behind or ahead of its remote and for folders of settings not committed.
func checkSource(c *crew.Crew, add func(name, level, format string, args ...any)) {
	if cli.SourceOf == nil {
		return
	}

	src := cli.SourceOf(c)
	if err := src.StartErr(); err != nil {
		add("source", "fail", "%s", err)
	} else {
		add("source", "ok", "%s", src.Line())
	}

	for _, l := range src.Drift() {
		add("source", "warn", "%s", l)
	}
}

// checkOrgDrift is doctor's look at the organizations of this crew: the one its file names and each one this node holds a
// declaration of that lists it, and whether the nodes that should hold that declaration hold this node's rev.
func checkOrgDrift(c *crew.Crew, key string, add func(name, level, format string, args ...any)) {
	me, err := localnode.Open()
	if err != nil {
		return
	}

	store := localnode.OrgStore()

	var names []string
	if c.Org != "" && org.ValidName(c.Org) {
		names = append(names, c.Org)
	}

	held, _ := store.Names()
	for _, n := range held {
		if d, err := store.Load(n, me.Owner); err == nil && slices.Contains(d.CrewNames(), key) && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}

	if len(names) == 0 {
		return
	}

	peers, _ := me.Peers()

	for _, name := range names {
		for _, n := range orgops.DriftOf(name, me.Name, me.Owner, peers) {
			add("org", n.Level, "%s: %s", name, n.Text)
		}
	}
}

// checkScreenRules is doctor's line about the crew's screen rules: one line when the file is there, none when it is not.
func checkScreenRules(c *crew.Crew, add func(name, level, format string, args ...any)) {
	_, o := screenrules.LoadOverrides(screenrules.Default(), c.Layout().ScreenRules())

	switch {
	case !o.Present:
	case o.Err != nil:
		add("screens", "warn", "%s is ignored and the built-in rules stay in force: %s", cli.PrintableLine(o.Path), cli.RefusalReason(o.Err))
	case o.Count == 0:
		add("screens", "ok", "overrides in effect: 0 rules (%s lists none)", cli.PrintableLine(o.Path))
	default:
		add("screens", "ok", "overrides in effect: %d %s from %s: %s", o.Count, txt.Plural(o.Count, "rule", "rules"), cli.PrintableLine(o.Path),
			overrideWords(o))
	}
}

// doctorIDsMax is how many rows doctor names before it counts the rest.
const doctorIDsMax = 12

// overrideWords is what an override file did, row by row: "added a, b; replaced c; disabled d". The ids are plain (the loader
// refuses any other), at most doctorIDsMax of them are named, and the rest are counted.
func overrideWords(o screenrules.Overrides) string {
	left := doctorIDsMax

	var parts []string

	for _, g := range []struct {
		what string
		ids  []string
	}{{"added", o.Added}, {"replaced", o.Replaced}, {"disabled", o.Disabled}} {
		if len(g.ids) == 0 || left == 0 {
			continue
		}

		shown := g.ids[:min(len(g.ids), left)]
		left -= len(shown)
		parts = append(parts, g.what+" "+strings.Join(shown, ", "))
	}

	words := strings.Join(parts, "; ")

	if more := len(o.Added) + len(o.Replaced) + len(o.Disabled) - (doctorIDsMax - left); more > 0 {
		words += fmt.Sprintf("; and %d more", more)
	}

	return words
}
