package running

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/verdict"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/pluginhost"
	"github.com/iamnikolie/zmina/internal/screenview"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
)

func init() { commands.Add(cli.GroupSetup, build((*area).pluginCommand)) }

func (a *area) pluginCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "plugin",
		Short: "Plugins: programs told of what reaches the owner (a question on his todo or a role's screen), able to answer back",
	}

	c.AddCommand(a.pluginLsCommand(), a.pluginTestCommand(), a.pluginGiveUpCommand(), a.pluginDeliverCommand())

	return c
}

func (a *area) pluginLsCommand() *cobra.Command {
	var asJSON bool

	c := &cobra.Command{
		Use:   "ls",
		Short: "The crew's plugins: each one's program (or not found), the events it is told of, and how its last run ended",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			rows, warns := pluginhost.Rows(c)
			for _, w := range warns {
				fmt.Fprintln(a.Err, "zmina: warning:", w)
			}

			if asJSON {
				if rows == nil {
					rows = []pluginhost.Row{}
				}

				return a.PrintJSON(rows)
			}

			if len(rows) == 0 {
				fmt.Fprintln(a.Out, "no plugins in the crew file")

				return nil
			}

			w := tabwriter.NewWriter(a.Out, 0, 0, 2, ' ', 0)

			for _, r := range rows {
				program := r.Program
				if !r.Found {
					program = "not found"
				} else if r.Via == "PATH" {
					program += " (on PATH)"
				}

				fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", r.Name, program, cmp.Or(strings.Join(r.Events, ","), "no events"), lastWords(c, r))
			}

			if err := w.Flush(); err != nil {
				return err
			}

			for _, r := range rows {
				if !r.Found {
					fmt.Fprintf(a.Out, "%s: %s\n", r.Name, r.Problem)
				}
			}

			return nil
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}

// lastWords is a plugin's last run in a few words: what it was about, how it ended, when; and what waits.
func lastWords(c *crew.Crew, r pluginhost.Row) string {
	out := "never run"

	if l := r.Last; l != nil {
		when := l.At.In(c.Location()).Format("Mon 15:04")
		if l.OK {
			out = fmt.Sprintf("%s %s ok %s", l.Event, l.ID, when)
		} else {
			out = fmt.Sprintf("%s %s failed %s: %s", l.Event, l.ID, when, txt.Clip(cli.OneLine(l.Error), 80))
		}
	}

	if r.Waiting > 0 {
		out += fmt.Sprintf(" · %d waiting for a retry", r.Waiting)
	}

	if r.Partial != "" {
		out += " · last look partial: " + r.Partial
	}

	if s := r.Source; s != nil {
		out += " · source: "

		switch p := s.Pull; {
		case p == nil:
			out += "not asked yet"
		case p.OK:
			out += "asked " + p.At.In(c.Location()).Format("Mon 15:04")
		default:
			out += "pull failed " + p.At.In(c.Location()).Format("Mon 15:04") + ": " + txt.Clip(cli.OneLine(p.Err), 80)
		}

		out += fmt.Sprintf(", %d open, %d reports waiting", s.Open, s.Waiting)

		if s.Asked > 0 {
			out += fmt.Sprintf(", %d waiting for your yes", s.Asked)
		}

		if len(s.On) > 0 {
			out += ", told of its own tasks' " + strings.Join(s.On, " ")
		}
	}

	return out
}

func (a *area) pluginTestCommand() *cobra.Command {
	var event string

	c := &cobra.Command{
		Use:   "test <name> [--event ask]",
		Short: "Run a plugin once on an event made up for the test (marked \"test\": true) and print how it went",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// A made-up event goes to the owner's phone: a role has no business sending one.
			if role := os.Getenv("ZMINA_ROLE"); role != "" {
				return fmt.Errorf("zmina plugin test is the owner's; a role (%s) does not run it", role)
			}

			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			pl, ok := c.PluginNamed(args[0])
			if !ok {
				return fmt.Errorf("no plugin %q in the crew file (plugins: %s)", args[0], pluginNames(c))
			}

			line, err := sampleLine(c, pl, event, time.Now())
			if err != nil {
				return err
			}

			prog, err := plugin.Resolve(pl, c.Layout().Dir)
			if err != nil {
				return err
			}

			spec := plugin.Spec{Program: prog, Dir: c.Dir, Stdin: line, Timeout: pl.TimeoutD(),
				Env: plugin.Env(os.Environ(), pl.Name, event, c.Path)}
			if event == plugin.Pull {
				spec.StdoutMax = plugin.PullMax
			}

			res := plugin.Exec(spec)

			fmt.Fprintf(a.Out, "%s: %s (test) → %s, %s\n", pl.Name, event, outcome(res, pl.TimeoutD()), res.Took.Round(time.Millisecond))
			fmt.Fprintf(a.Out, "program: %s\nexit code: %d\n", prog.Path, res.Code)

			for _, o := range []struct{ label, text string }{{"stdout", res.Stdout}, {"stderr", res.Stderr}} {
				if text := printable(o.text); strings.TrimSpace(text) != "" {
					fmt.Fprintf(a.Out, "%s:\n%s\n", o.label, indent(strings.TrimRight(text, "\n")))
				}
			}

			if !res.OK() {
				return &cli.ExitError{Code: 1, Msg: fmt.Sprintf("%s: %s", pl.Name, res.Reason(pl.TimeoutD()))}
			}

			if event == plugin.Pull {
				return a.pullVerdicts(pl, res)
			}

			return nil
		},
	}

	c.Flags().StringVar(&event, "event", "ask", "the event to send: ask, blocking, dialog, reminder or answered; to a source also pull, work or result")

	return c
}

// pluginGiveUpCommand drops one report a source does not take: nothing else does, for a result is kept until it is taken.
func (a *area) pluginGiveUpCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "give-up <name> <item>",
		Short: "Stop sending a source the report of an item that it does not take (doctor names it); what comes after it is sent",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.OwnerHand("zmina plugin give-up"); err != nil {
				return err
			}

			c, err := a.LoadCrew()
			if err != nil {
				return err
			}

			if pl, ok := c.PluginNamed(args[0]); !ok || pl.Source == nil {
				return fmt.Errorf("%q is no plugin with a source: in the crew file", args[0])
			}

			release, ok := lockPlugin(c, args[0])
			if !ok {
				return fmt.Errorf("plugin %s is being served now: try again in a moment", args[0])
			}
			defer release()

			path := c.Layout().PluginSource(args[0])

			st, err := plugin.LoadSource(path)
			if err != nil {
				return err
			}

			e := st.Items[args[1]]
			if e == nil || e.Tries == 0 {
				return fmt.Errorf("no report of %s waits", shift.QuoteN(args[1], 80))
			}

			why := e.Err
			e.Took()

			if err := st.Save(path); err != nil {
				return err
			}

			sourceLog(c, cli.By(), "source-given-up", e.Task, args[0]+" "+shift.QuoteN(args[1], 80)+": "+shift.QuoteN(why, 200))
			fmt.Fprintf(a.Out, "%s: the report of %s is given up; the source does not know of it\n", args[0], shift.QuoteN(args[1], 80))

			return nil
		},
	}
}

// sampleLine is the event plugin test sends, as its line: one of the owner's events, or, to a plugin that is a source, one of a
// source's.
func sampleLine(c *crew.Crew, pl crew.Plugin, event string, now time.Time) ([]byte, error) {
	b := plugin.Builder{Crew: c.Path, Plugin: pl.Name, Lang: cli.OwnerLang(c), Clean: shift.QuoteN}
	if ev, ok := b.Sample(event, now); ok {
		return ev.Line(), nil
	}

	switch event {
	case plugin.Pull, plugin.Work, plugin.SourceResult:
		if pl.Source == nil {
			return nil, fmt.Errorf("--event %s: plugin %s is no source (it has no source: in the crew file)", event, pl.Name)
		}

		line, _ := plugin.SampleSource(event, pl.Source, sourceRoles(c), now)

		return line, nil
	}

	return nil, fmt.Errorf("--event %q: one of ask, blocking, dialog, reminder, answered; to a source also pull, work, result", event)
}

// pullVerdicts prints what the crew makes of each item a tested pull printed. Nothing is filed.
func (a *area) pullVerdicts(pl crew.Plugin, res plugin.Result) error {
	bad := func(err error) error { return &cli.ExitError{Code: 1, Msg: fmt.Sprintf("%s: pull: %v", pl.Name, err)} }

	if res.StdoutCut {
		return bad(fmt.Errorf("it printed over %d bytes: nothing of such a reply is taken", plugin.PullMax))
	}

	reply, err := plugin.ParsePull(res.Stdout)
	if err != nil {
		return bad(err)
	}

	fmt.Fprintf(a.Out, "read: %d items, %d changes; nothing is filed by a test\n", len(reply.Items), len(reply.Changes))

	for _, it := range reply.Items {
		words, refused := "taken for "+cmp.Or(it.Role, "the seat the routes pick, else the dispatcher"), ""

		if err := a.ReadState(func(s *shift.Shift) error {
			refused = a.sourceJudge(s, it)
			if !sourceTrusts(s) {
				words += ", once you say yes"
			}

			return nil
		}); err != nil {
			return bad(err)
		}

		if refused != "" {
			words = "refused: " + refused
			if it.Problem != "" {
				words += " (" + it.Problem + ")"
			}
		}

		if len(it.Ignored) > 0 {
			words += "; ignored: " + shift.QuoteN(strings.Join(it.Ignored, ", "), 200)
		}

		fmt.Fprintf(a.Out, "  %s: %s\n", shift.QuoteN(it.ID, 80), words)
	}

	for _, ch := range reply.Changes {
		words := shift.QuoteN(ch.Change, 40)
		if ch.Problem != "" {
			words += ", refused: " + ch.Problem
		}

		fmt.Fprintf(a.Out, "  %s: %s\n", shift.QuoteN(ch.ID, 80), words)
	}

	return nil
}

// printable is what a plugin printed, fit for the owner's terminal: its lines as they were, with every control character but the
// tab gone (an escape sequence in it is data, not something for the terminal to act on).
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r == ' ' || unicode.IsGraphic(r) {
			return r
		}

		return -1
	}, s)
}

func pluginNames(c *crew.Crew) string {
	var names []string
	for _, p := range c.Plugins {
		names = append(names, p.Name)
	}

	if len(names) == 0 {
		return "none"
	}

	return strings.Join(names, ", ")
}

// pluginDeliverCommand is what the beat starts to deliver to the plugins (see pluginsBeat): hidden, run by the ticker and by
// tests. Run by hand it does the beat's delivery once.
func (a *area) pluginDeliverCommand() *cobra.Command {
	var beat bool

	c := &cobra.Command{
		Use:    "deliver",
		Short:  "Tell the plugins of what is owed them (the ticker starts this after each beat)",
		Args:   cobra.NoArgs,
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			// A role has no business telling the owner's plugins of anything: it could stand its own program in their place, or
			// page him as it likes.
			// The environment names a role; a shared Codex seat's tool has none, and is told over every crew of the node, not the one
			// --crew names (ownerHand). The ticker's beat runs it as the hand.
			if err := a.OwnerHand("zmina plugin deliver"); err != nil {
				return err
			}

			// The log names who ran it: the beat that started it, or the hand that ran it.
			caller := cli.By()
			if beat {
				caller = "ticker"
			}

			return a.pluginsDeliver(time.Now(), caller)
		},
	}

	c.Flags().BoolVar(&beat, "beat", false, "started by the ticker's beat (the log names the ticker)")

	return c
}

func init() { commands.Add(cli.GroupSetup, build((*area).chooseCommand)) }

// chooseCommand is zmina choose, the old name of zmina keys <role> --choice <n>: it keeps its own words, <role> <n>.
func (a *area) chooseCommand() *cobra.Command {
	var dialog, voice string

	c := &cobra.Command{
		Use:    "choose <role> <n> [--dialog <id>]",
		Short:  "Old name of zmina keys --choice",
		Hidden: true,
		Args:   cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := strconv.Atoi(args[1])
			if err != nil || n < 1 || n > 9 {
				return errors.New("choose <role> <n>: n is the number of a choice, 1 to 9")
			}

			// A plugin's press runs the argv it was told, which keeps this name: its run hears of no new one.
			err = a.choose(args[0], n, dialog, voice)
			if voice == "" {
				a.OldNameNotice(cmd, "keys --choice")
			}

			return err
		},
	}

	c.Flags().StringVar(&dialog, "dialog", "", "the question's id (role:fingerprint, as a plugin was told it): refused when the screen shows another")
	c.Flags().StringVar(&voice, "by", "", "a plugin answering in the owner's voice: its name, with ZMINA_PLUGIN=<name> set; needs --dialog")

	return c
}

// choose answers the question on a role's screen with its numbered choice n, as the arrows and Enter would: zmina keys --choice.
// dialog is the question's id, refused when the screen shows another; voice a plugin answering in the owner's voice.
func (a *area) choose(role string, n int, dialog, voice string) error {
	return a.WithState(func(s *shift.Shift) error {
		via, err := verdict.PluginVoice(a.App, s, voice)
		if err != nil {
			return err
		}

		// The id is role:fingerprint, or the fingerprint, and for a plugin's press with the nonce of the event it was
		// told in: role:fingerprint:nonce.
		id := strings.TrimPrefix(dialog, role+":")
		fingerprint, nonce, _ := strings.Cut(id, ":")

		// A plugin answers the dialog it was told of and no other, and once: a late tap on a phone must never press a key in
		// another question, nor a second time in this one.
		var (
			before func(d *shift.Dialog, since time.Time) error
			rearm  func(err error)
		)

		if via != "" {
			if dialog == "" {
				return errors.New("--by needs --dialog <id>: a plugin answers only the question it was told of")
			}

			if nonce == "" {
				return errors.New("--dialog has no one-shot mark: give the id of the event as it was told (role:fingerprint:mark)")
			}

			armed := plugin.Armed{Path: s.Crew.Layout().PluginArmed(via), Lock: s.Crew.Layout().PluginArmedLock(via)}
			now := s.Now()

			spent := false

			before = func(d *shift.Dialog, since time.Time) error {
				if err := armed.Consume(nonce, plugin.DialogID(role, d.ID), since, now); err != nil {
					return err
				}

				spent = true

				return nil
			}

			// Keys that could not be sent are no press: the mark is given back. Not when tmux did not answer in time: it may have sent
			// them, and a second press must not follow a first that may have landed.
			rearm = func(err error) {
				if spent && !tmux.NoAnswer(err) {
					_ = armed.Rearm(nonce, now)
				}
			}
		}

		d, since, err := screenview.PressChoice(s, role, n, fingerprint, dialog != "", before)
		if err != nil {
			if rearm != nil {
				rearm(err)
			}

			return err
		}

		// A press has gone into this wait, whoever made it: no other card of it, a plugin's or the same one's, follows it
		// while the question is still on the screen.
		screenview.SpendMarks(s, role, d, since)

		label := ""
		for _, o := range d.Options {
			if o.N == n {
				label = o.Label
			}
		}

		detail := fmt.Sprintf("%d: %s", n, shift.QuoteN(label, 200))
		if via != "" {
			detail += " (answered through plugin " + via + ")"
		}

		s.Log(role, "chose", "", detail)

		// What was chosen is kept under the id the plugin was told, so that its answered says so.
		key := plugin.DialogID(role, d.ID)
		if via != "" {
			key = plugin.EventDialogID(role, d.ID, nonce)
		}

		screenview.NoteChosen(s, role, key, todoflow.AnsweredBy(nil, s.By, via), n, label)

		fmt.Fprintf(a.Out, "%s · chose %d: %s\n", role, n, label)

		return nil
	})
}

func init() { commands.Add(cli.GroupPlumbing, build((*area).keysCommand)) }

// keysCommand presses named keys in a role, or answers the question on its screen with a numbered choice.
func (a *area) keysCommand() *cobra.Command {
	var (
		choice        int
		dialog, voice string
	)

	c := &cobra.Command{
		Use:   "keys <role> <key...> | keys <role> --choice <n> [--dialog <id>]",
		Short: "Press named keys in a role: Enter, Escape, Up, Down, Tab, C-c, y, n, 1-9 ...; --choice n: answer the question on its screen with choice n",
		Args: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("choice") {
				if len(args) != 1 {
					return errors.New("keys <role> --choice <n>: the role and no keys")
				}

				return nil
			}

			if cmd.Flags().Changed("dialog") || cmd.Flags().Changed("by") {
				return errors.New("--dialog and --by go with --choice")
			}

			return cobra.MinimumNArgs(2)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("choice") {
				if choice < 1 || choice > 9 {
					return errors.New("keys <role> --choice <n>: n is the number of a choice, 1 to 9")
				}

				return a.choose(args[0], choice, dialog, voice)
			}

			return a.WithState(func(s *shift.Shift) error { return s.PressKeys(args[0], args[1:]) })
		},
	}

	c.Flags().IntVar(&choice, "choice", 0, "answer the question on the role's screen with its numbered choice n, as the arrows and Enter would")
	c.Flags().StringVar(&dialog, "dialog", "", "with --choice: the question's id (role:fingerprint, as a plugin was told it): refused when the screen shows another")
	c.Flags().StringVar(&voice, "by", "", "with --choice: a plugin answering in the owner's voice: its name, with ZMINA_PLUGIN=<name> set; needs --dialog")

	return c
}
