package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

func init() { register(groupPlumbing, (*app).ackCommand) }

func (a *app) ackCommand() *cobra.Command {
	var (
		all  bool
		role string
	)

	c := &cobra.Command{
		Use:   "ack [S-n...]",
		Short: "Lines handled: stop saying them again (ids from the lines; --all: every line of the calling role)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if all == (len(args) > 0) {
				return errors.New("name the ids to ack (S-12 S-13), or --all")
			}

			return a.WithState(func(s *shift.Shift) error {
				// The caller is who the shift knows runs it: a shared Codex seat's tools carry their thread and no $ZMINA_ROLE.
				caller, who := s.By, role
				if who == "" {
					who = caller
				}

				acked, warn := s.AckLines(args, all, who, caller)
				for _, w := range warn {
					fmt.Fprintln(a.Err, "zmina ack: "+w)
				}

				if len(acked) == 0 {
					fmt.Fprintln(a.Out, "nothing acked")

					return nil
				}

				fmt.Fprintln(a.Out, "acked "+strings.Join(acked, " "))

				return nil
			})
		},
	}

	c.Flags().BoolVar(&all, "all", false, "ack every line of the role")
	c.Flags().StringVar(&role, "role", "", "the role whose lines --all acks (default $ZMINA_ROLE)")

	return c
}

// linesRole is the role whose lines a run lists: --role, else the calling role; "" for every role (--all, or a run by hand or
// by a shared Codex seat's tools, which name no role).
func linesRole(s *shift.Shift, role string, every bool) string {
	if role == "" && !every {
		role = s.By
		if role == "hand" || role == shift.ActorCodexThread {
			role = ""
		}
	}

	return role
}

// printUnacked prints the lines delivered and not acked, one row each: id, role, since when, the text in one clipped line
// (full: whole, as it was given).
func (a *app) printUnacked(list []shift.Ack, indent string, full bool) {
	for _, p := range list {
		when := "queued"
		if !p.First.IsZero() {
			when = "since " + p.First.Local().Format("Mon 15:04")
			if p.Renotes > 0 {
				when += fmt.Sprintf(", %d %s scheduled", p.Renotes, txt.Plural(p.Renotes, "repeat", "repeats"))
			}
			if p.Capped() {
				when += " (repeat limit reached)"
			}
		}

		text := p.Text
		if !full {
			text = txt.Clip(cli.OneLine(text), 120)
		}

		fmt.Fprintf(a.Out, "%s%s  %s  %s  %s\n", indent, p.ID, p.Role, when, text)
	}
}

// unackedCommand is zmina lines unacked, once zmina pending (its old name runs it, and the session-start hook still says
// pending --brief).
func (a *app) unackedCommand() *cobra.Command {
	var (
		role                 string
		brief, every, capped bool
		asJSON               bool
	)

	c := &cobra.Command{
		Use:   "unacked",
		Short: "Lines delivered and not acked yet: the calling role's (--role, --all for every role)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.ReadState(func(s *shift.Shift) error {
				role = linesRole(s, role, every)

				if brief {
					// The hook a socket role runs at a session's start and resume and after a trim: what it prints goes
					// into the context. The tag rule at each of them (the boot line in the command names no tag), only
					// from the hook (run by hand it has no source) and only to the role itself — another seat could be
					// asked to run this and pass the tag on.
					hook := readHook(cmd.InOrStdin())
					self := role != "" && role == os.Getenv("ZMINA_ROLE")
					rule := tagTold(hook.Source) && self

					if text := s.PendingBrief(role, rule); text != "" {
						// Only a rule printed whole is recorded as told: until then no line of zmina's goes to the
						// session (tagKnown). A record that cannot be written holds them too, and the dispatcher is told.
						if _, err := fmt.Fprintln(a.Out, text); err == nil && rule && hook.SessionID != "" {
							_ = s.RecordTagTold(role, hook.SessionID, hook.Source)
						}
					}

					// The session's start is the evidence a rotation of the role waits for first: noted in its record with no
					// lock, and never a failure of the hook. Only the role's own hook (a command run by hand, or for another
					// role, names no session of it).
					if self && hook.SessionID != "" {
						_ = shift.RecordRotationEvidence(s.Crew.Layout(), role, shift.EvidenceHookStart, "", role, hook.SessionID, s.Now())
					}

					// A compaction or a clear ends what the role was asked in its conversation: a question its last turn ended on is
					// not awaited of the one that begins.
					if self && trimmed(hook.Source) {
						_ = shift.DropTurn(s.Crew.Layout(), role)
					}

					return nil
				}

				list := s.Pending(role)
				if capped {
					list = slices.DeleteFunc(list, func(p shift.Ack) bool { return !p.Capped() })
				}
				if asJSON {
					return a.PrintJSON(list)
				}

				if len(list) == 0 {
					if capped {
						fmt.Fprintln(a.Out, "no unacked line has reached the repeat limit")
					} else {
						fmt.Fprintln(a.Out, "nothing waits for an ack")
					}

					return nil
				}

				a.printUnacked(list, "", false)
				if capped {
					fmt.Fprintln(a.Out, "Inspect each line with zmina lines show S-n. Check its answer or task and ack only handled IDs.")
				}

				return nil
			})
		},
	}

	c.Flags().StringVar(&role, "role", "", "this role's lines (default $ZMINA_ROLE)")
	c.Flags().BoolVar(&every, "all", false, "every role's lines")
	c.Flags().BoolVar(&brief, "brief", false, "one block for the role's context (the hook after a compaction)")
	c.Flags().BoolVar(&capped, "capped", false, "only lines that reached the automatic repeat limit")
	c.MarkFlagsMutuallyExclusive("brief", "capped")
	c.Flags().BoolVar(&asJSON, "json", false, "JSON output")

	return c
}

// hookInput is the part of the JSON Claude Code gives a hook on stdin that zmina reads.
type hookInput struct {
	Source    string `json:"source"`
	SessionID string `json:"session_id"`
	// LastMessage is a Stop hook's last reply of the turn, a string (anything else is no reply: see lastReply).
	LastMessage json.RawMessage `json:"last_assistant_message"`
}

// lastReply is the turn's last reply of a Stop hook's input; empty when it has none or it is not a string.
func (h hookInput) lastReply() string {
	var s string
	if json.Unmarshal(h.LastMessage, &s) != nil {
		return ""
	}

	return s
}

// readHook reads a hook's input: empty when run by hand (a terminal on stdin) or when it is not JSON. The whole
// object is read, however long: a Stop hook's carries the turn's last reply (last_assistant_message).
func readHook(in io.Reader) hookInput {
	if !piped(in) {
		return hookInput{}
	}

	var hook hookInput

	_ = json.NewDecoder(in).Decode(&hook)

	return hook
}

// piped reports whether a reader is not a terminal: a hook's stdin, a pipe or a file.
func piped(in io.Reader) bool {
	f, ok := in.(*os.File)
	if !ok {
		return true
	}

	st, err := f.Stat()

	return err == nil && st.Mode()&os.ModeCharDevice == 0
}

// trimmed reports a session-start source after which the boot line may be gone.
func trimmed(source string) bool { return source == "compact" || source == "clear" }

// tagTold reports a session-start source the role is told its start's tag at: every one (startup, resume, clear,
// compact), since no boot line names it. Empty is a run by hand.
func tagTold(source string) bool { return source != "" }
