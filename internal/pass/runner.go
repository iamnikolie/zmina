// Package pass is the dispatcher pass (runtime: pass): zmina's own bridge in the dispatcher's seat. It takes what the
// shift posts to the dispatcher from its file inbox, as a Codex bridge does, and answers each batch with one fresh
// headless model run that remembers nothing of the last: the crew as it stands is read anew for every batch, the
// run names what to do, and the pass does it through zmina's own commands, held to a ladder of steps and a daily
// budget that live here in code. No conversation grows, so nothing is ever compacted or restarted for its context.
package pass

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/bridge"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/registry"
)

// Options are one pass's.
type Options struct {
	// Name is the seat's session name; Role its crew role key.
	Name, Role string
	// Dir is the pass's state directory: its registry record, its inbox, its rungs and its spend.
	Dir string
	// Model is the model of each run (sonnet when empty).
	Model string
	// Budget is what the runs may cost a day, API-equivalent dollars (DefaultBudget when 0).
	Budget float64
	// Seat runs the model; Zmina runs one zmina command as the dispatcher and returns its output.
	Seat  Seat
	Zmina Zmina
	// Log records an event of the crew's log (pass-cost after each run); nil logs nothing.
	Log func(event, detail string)
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// Poll is how often the inbox is looked at; 0 is a second.
	Poll time.Duration
	// Rules reads the crew file's dispatch rules anew for each batch; nil is none (no orders, no notes, the default
	// limits).
	Rules func() Rules
	// Org reaches the organization's home: nil for a dispatcher of its own (ModeOwn), as before.
	Org Org
	// Renew is asked between batches, every renewEvery. When the zmina installed is no longer the program this pass
	// runs it goes on as that one and does not return; it returns nil when there is nothing to do, and an error when the
	// new program could not be started: the pass then serves on as it is, and says so once. nil never renews.
	Renew func() error
}

// Seat runs the model once on a prompt held to a schema and returns its structured answer and cost.
type Seat func(ctx context.Context, prompt, schema string, budget float64, out any) (float64, error)

// Zmina runs one zmina command (args without the binary) and returns what it printed, stdout and stderr together.
type Zmina func(ctx context.Context, args ...string) (string, error)

// DefaultBudget is what the pass may spend a day when the dispatcher's entry names no budget.
const DefaultBudget = 10.0

// RunBudget is what one run may spend at most: a batch's snapshot is a few thousand tokens.
const RunBudget = 0.30

func (o *Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}

	return time.Now()
}

// Run serves the seat: it keeps its registry record, takes each batch from the inbox once the last is done, and ends on
// a signal or when its console's input ends.
func Run(o Options, input io.Reader, out io.Writer) error {
	if o.Dir == "" || o.Name == "" {
		return fmt.Errorf("pass: --state-dir and --session are needed")
	}

	if o.Model == "" {
		o.Model = "sonnet"
	}

	if o.Budget <= 0 {
		o.Budget = DefaultBudget
	}

	reg := &codex.Registry{Dir: o.Dir}
	inbox := codex.InboxDir(o.Dir, o.Name)

	if err := bridge.OpenInbox(inbox); err != nil {
		return fmt.Errorf("pass: its inbox: %w", err)
	}

	pid := os.Getpid()
	rec := codex.Record{Session: registry.Session{PID: pid, Name: o.Name, Inbox: inbox, SessionID: "pass-" + strconv.Itoa(pid)}}
	rec.Cwd, _ = os.Getwd()

	// What the last run came to, kept across saves: what zmina shows as the role's status line (Turn.Said).
	said := ""

	// The mode marker and the input line under it are what zmina reads on the screen, as a Codex bridge's (internal/tmux).
	save := func(status string) error {
		now := o.now()
		rec.Status, rec.StatusUpdatedAt = status, now.UnixMilli()
		// A run under way is a turn not ended: a post then joins the queue, it does not count as taken at once.
		rec.Turn = registry.Turn{Ended: status == "idle", At: now}
		if status == "idle" {
			// Said at the end of a turn, as At: a run under way has said nothing yet, and zmina keeps the last line it read.
			rec.Turn.Said = said
		}

		if err := reg.Save(rec); err != nil {
			return err
		}

		fmt.Fprintf(out, "\n[zmina pass: %s]\n", status)
		if status == "idle" {
			fmt.Fprintln(out, "────────────────────────────────────────")
			fmt.Fprintln(out, "❯ ")
		}

		return nil
	}

	fmt.Fprintf(out, "zmina pass · %s: the dispatcher, a fresh %s run for each batch, $%.2f a day\n", o.Role, o.Model, o.Budget)

	if err := save("idle"); err != nil {
		return err
	}

	defer func() { _ = os.Remove(fmt.Sprintf("%s/%d.json", o.Dir, pid)) }()

	// A signal or /exit ends the run under way too: zmina down must find the pass gone, not an orphan still at work.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	// The console: /exit ends the pass, as zmina down types it; any other line is not for it.
	closed := make(chan struct{})
	go func() {
		defer close(closed)

		scan := bufio.NewScanner(input)
		for scan.Scan() {
			if strings.TrimSpace(scan.Text()) == "/exit" {
				return
			}

			fmt.Fprintln(out, "zmina pass: lines reach the dispatcher through zmina send dispatcher; /exit ends it")
		}
	}()

	poll := o.Poll
	if poll <= 0 {
		poll = time.Second
	}

	go func() {
		select {
		case <-closed:
			stop()
		case <-ctx.Done():
		}
	}()

	tick := time.NewTicker(poll)
	defer tick.Stop()

	// The organization's beat (Carry) runs right after a batch was held for home, and every carryEvery besides.
	var carryAt time.Time

	// holdBroke: a batch could not be held (carry.json does not read): said in the crew's log once while it lasts; zmina's
	// beat puts it on the owner's todo.
	holdBroke := false

	// renewAt is when Renew is asked next; renewBroke that its last answer was an error, said once while it lasts.
	var renewAt time.Time

	renewBroke := false

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			// An end that came with the tick wins: no batch is taken once the pass is to go.
			if ctx.Err() != nil {
				return nil
			}

			// A zmina installed since this pass started may read a crew file this one refuses (a key it does not know): the
			// pass goes on as the new one here, between batches, and what waits in the inbox is the new one's to take.
			if now := o.now(); o.Renew != nil && !now.Before(renewAt) {
				renewAt = now.Add(renewEvery)

				err := o.Renew()
				if err != nil && !renewBroke {
					fmt.Fprintln(out, "[zmina pass] "+err.Error())

					if o.Log != nil {
						o.Log("pass-renew", err.Error())
					}
				}

				renewBroke = err != nil
			}

			text := takeAll(inbox, out)

			// Where this node stands is read once for the batch, and the batch is acted on as it stood then.
			var st Stand

			if o.Org != nil {
				// A node that is not home acts on none of what it takes while home is reached: it holds it for home.
				if text != "" {
					st = o.Org.Stand()
					if m := st.Mode; m == ModeMember || m == ModeStandby || m == ModeUnknown {
						if err := Hold(ctx, o, text); err != nil {
							fmt.Fprintln(out, "[zmina pass] "+err.Error())

							if !holdBroke && o.Log != nil {
								o.Log("pass-hold", err.Error())
							}

							holdBroke = true
						} else {
							holdBroke = false
						}

						text, carryAt = "", time.Time{}
					}
				}

				if now := o.now(); !now.Before(carryAt) {
					carryAt = now.Add(carryEvery)

					if c, err := loadCarry(o.Dir); err != nil || c.busy() {
						if err := save("busy"); err != nil {
							return err
						}

						for _, res := range Carry(ctx, o) {
							fmt.Fprint(out, res.String())
							if s := res.Said(); s != "" {
								said = s
							}
						}

						if err := save("idle"); err != nil {
							return err
						}
					}
				}
			}

			if text == "" {
				continue
			}

			if err := save("busy"); err != nil {
				return err
			}

			res := handle(ctx, o, text, st)
			fmt.Fprint(out, res.String())
			said = res.Said()

			if err := save("idle"); err != nil {
				return err
			}
		}
	}
}

// carryEvery is how often the pass of an organization's crew looks whether what it holds can go to home, or is its own
// to act on.
const carryEvery = 15 * time.Second

// renewEvery is how often the pass asks whether a newer zmina was installed (Options.Renew); a var for the tests.
var renewEvery = 15 * time.Second

// takeAll takes every line that waits in the inbox, oldest first, marked taken as it goes, and returns them as one
// batch without zmina's marks; "" when none waits.
func takeAll(inbox string, out io.Writer) string {
	var lines []string

	for range 50 {
		l, path, err := bridge.NextLine(inbox)
		if err != nil || l == nil {
			break
		}

		if err := bridge.Take(inbox, path, l.ID); err != nil {
			fmt.Fprintln(out, "[zmina pass] inbox: "+err.Error())
			break
		}

		lines = append(lines, Unmark(l.Text))
	}

	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// mark is what zmina puts in front of every line it posts: the start's tag, and a repeat's count.
var mark = regexp.MustCompile(`(?m)^\[zmina:[^\]\s]*\] (\[again \d+\] )?`)

// Unmark is a posted text without zmina's marks.
func Unmark(text string) string { return mark.ReplaceAllString(text, "") }
