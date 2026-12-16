package cmd

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/txt"
)

func init() { register(groupDispatcher, (*app).seatCommand) }

func (a *app) seatCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "seat",
		Short: "Add, change, merge or remove a role in the crew file, comments kept, checked before it is written; place it on nodes, move it to another",
	}

	c.AddCommand(a.seatAddCommand(), a.seatSetCommand(), a.seatRemoteCommand(), a.seatRmCommand(), a.seatMergeCommand(), a.seatPlaceCommand(),
		a.moveCommand(), a.seatHopCommand(), a.seatPromoteCommand(), a.seatFolderCommand())

	return c
}

func (a *app) seatAddCommand() *cobra.Command {
	values := map[string]*string{}

	var temp bool

	c := &cobra.Command{
		Use:   "add <role>",
		Short: "Add a role (--about, --dir, --boot, --model, --keep, --args, --expires 3d, --schedule, --prompt, ...); --temp: a temporary one, never in git",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			set := map[string]string{}

			for k, p := range values {
				if cmd.Flags().Changed(k) {
					set[k] = *p
				}
			}

			if v, ok := set["expires"]; ok {
				var err error
				if set["expires"], err = expiry(v); err != nil {
					return err
				}
			}

			if temp {
				if err := tempKeys(set, true); err != nil {
					return err
				}
			}

			return a.editSeatIn(args[0], sortedPairs(set), temp, func(s *shift.Shift, e *crew.Edit) (string, error) {
				if temp {
					if err := a.tempAddCheck(s, args[0]); err != nil {
						return "", err
					}
				}

				return "added", e.Add(args[0], set)
			})
		},
	}

	for _, k := range crew.SeatKeys {
		values[k] = c.Flags().String(k, "", "the role's "+k)
	}

	c.Flags().BoolVar(&temp, "temp", false, "a temporary role: this node's only, never in the crew file or git, removed past --expires (both --expires and --budget are required; owner's hand)")

	return c
}

// tempKeys checks the keys of a temporary role's add (adding) or set: expires is a time within crew.TempMaxLife from now, budget
// a number of dollars a day above 0, both kept (an add names both, a set never removes either), and no instances.
func tempKeys(set map[string]string, adding bool) error {
	exp, hasExp := set["expires"]
	budget, hasBudget := set["budget"]

	switch {
	case adding && (!hasExp || !hasBudget):
		return errors.New("--temp needs --expires (up to 30d) and --budget (dollars a day): a temporary role always has both")
	case hasExp && exp == "", hasBudget && budget == "":
		return errors.New("a temporary role keeps its expires and budget: zmina seat promote makes it permanent")
	case set["instances"] != "":
		return errors.New("instances are not for a temporary role")
	}

	if hasExp {
		at, err := crew.ParseTime(exp)
		if err != nil {
			return fmt.Errorf("expires: %w", err)
		}

		now := time.Now()
		if !at.After(now) {
			return fmt.Errorf("expires %s is past", exp)
		}

		if at.Sub(now) > crew.TempMaxLife {
			return fmt.Errorf("expires %s: a temporary role lives 30 days at most (zmina seat promote makes it permanent)", exp)
		}
	}

	if hasBudget {
		if b, err := strconv.ParseFloat(budget, 64); err != nil || b <= 0 {
			return fmt.Errorf("budget %q: dollars a day, a number above 0", budget)
		}
	}

	return nil
}

// tempAddCheck refuses a temporary role where it may not be made: by anyone but the owner's hand, on a machine that is no node of a
// crew over nodes or a node that is not its home, and under a name the crew has already.
func (a *app) tempAddCheck(s *shift.Shift, name string) error {
	if err := a.OwnerHandIn(s, "zmina seat add --temp"); err != nil {
		return err
	}

	c := s.Crew

	switch {
	case c.Spread() && !c.Runs():
		return errors.New("--temp: this machine is no node of the crew")
	case c.Spread() && c.Here != c.Home:
		return fmt.Errorf("--temp: a temporary role is made on the crew's home (%s), not on %s", c.Home, c.Here)
	case c.Roles[name] != nil:
		return fmt.Errorf("role %s is already in the crew", name)
	}

	return nil
}

func (a *app) seatSetCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "set <role> <key=value...>",
		Short: "Change keys of a role; key= removes the key (keys: " + strings.Join(crew.SeatKeys, ", ") + ")",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			set := map[string]string{}

			for _, kv := range args[1:] {
				k, v, ok := strings.Cut(kv, "=")
				if !ok {
					return fmt.Errorf("%q: key=value", kv)
				}

				if k == "expires" && v != "" {
					var err error
					if v, err = expiry(v); err != nil {
						return err
					}
				}

				set[k] = v
			}

			return a.editSeat(args[0], sortedPairs(set), func(s *shift.Shift, e *crew.Edit) (string, error) {
				if err := ownContextKeys(s, args[0], set); err != nil {
					return "", err
				}

				if e.Temp() {
					if err := a.tempSetCheck(s, set); err != nil {
						return "", err
					}
				}

				for _, key := range []string{"runtime", "codex_home", "profile", "codex_transport"} {
					if _, changed := set[key]; !changed {
						continue
					}
					for _, v := range s.Views() {
						base, _, _ := shift.SplitInstance(v.Role)
						if base == args[0] && v.State != shift.PresenceDown {
							return "", fmt.Errorf("%s is %s; zmina down %s before changing runtime, codex_home, profile or codex_transport", v.Role, v.State, v.Role)
						}
					}
				}
				return "changed", e.Set(args[0], set)
			})
		},
	}
}

// seatRemoteCommand opens a Claude role to Remote Control or closes it: the role's remote_control key in the crew file,
// which every later start carries, and what its running session does now (shift.RemoteLive). A copy (dev#2) is refused:
// it runs on its role's key.
func (a *app) seatRemoteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "remote <role> on|off",
		Short: "Open a Claude role to Remote Control or close it: its crew-file key, and a running session opened at once",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]

			var value string

			switch args[1] {
			case "on":
				value = "true"
			case "off":
				value = "false"
			default:
				return fmt.Errorf("%q: on or off", args[1])
			}

			// A copy runs on its role's key: naming one would open or close the role and every copy of it.
			if base, _, copied := shift.SplitInstance(name); copied {
				return fmt.Errorf("%s is a copy of %s and runs on its key, which opens or closes %s and every copy: "+
					"zmina seat remote %s %s if that is meant", name, base, base, base, args[1])
			}

			var live string

			err := a.editSeat(name, "remote_control="+value, func(s *shift.Shift, e *crew.Edit) (string, error) {
				if r, err := s.Role(name); err != nil {
					return "", err
				} else if r.IsBridge() {
					return "", fmt.Errorf("%s runs %s: Remote Control is Claude-only", name, r.Runtime)
				}

				if err := e.Set(name, map[string]string{"remote_control": value}); err != nil {
					return "", err
				}

				var err error
				live, err = s.RemoteLive(name, value == "true")

				return "changed", err
			})
			if err != nil {
				return err
			}

			fmt.Fprintln(a.Out, live)

			return nil
		},
	}
}

// ownKeys are the keys that bound a role's conversation: what restarts it fresh and what compacts it. A role does not
// change its own: the owner and the dispatcher do.
var ownKeys = []string{"restart_at", "restart_idle", "restart_done", "fresh_each_run", "context_max", "context_action"}

// ownContextKeys refuses a role's own session (or a copy's of it) a change of its own ownKeys (its restart and context keys): a role that turned its
// restarts off would grow without bound, and the owner would not know. The owner's hand and the dispatcher pass.
func ownContextKeys(s *shift.Shift, role string, set map[string]string) error {
	if s.By == "" || s.By == "hand" || s.By == s.Crew.Dispatcher {
		return nil
	}

	if base, _, _ := shift.SplitInstance(s.By); base != role {
		return nil
	}

	var own []string

	for _, k := range ownKeys {
		if _, ok := set[k]; ok {
			own = append(own, k)
		}
	}

	if len(own) == 0 {
		return nil
	}

	return fmt.Errorf("%s: a role does not change its own %s; the owner or the dispatcher does (zmina todo add asks him)",
		role, strings.Join(own, ", "))
}

func (a *app) seatRmCommand() *cobra.Command {
	var force bool

	c := &cobra.Command{
		Use:   "rm <role>",
		Short: "Remove a role that is down and holds no active task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]

			return a.editSeat(name, "", func(s *shift.Shift, e *crew.Edit) (string, error) {
				if name == s.Crew.Dispatcher {
					return "", errors.New("the dispatcher stays; point dispatcher: at another role first")
				}

				// A temporary role that works under it would be left out of every load, and run as no role, until its end.
				if under := crew.TempUnder(s.Crew.Path, name); !e.Temp() && len(under) > 0 {
					return "", fmt.Errorf("%s leads the temporary role %s: zmina seat set %s lead= first",
						name, strings.Join(under, ", "), under[0])
				}

				for _, v := range s.Views() {
					if base, _, _ := shift.SplitInstance(v.Role); base != name {
						continue
					}

					if v.State != shift.PresenceDown {
						return "", fmt.Errorf("%s is %s; zmina down %s first", v.Role, v.State, v.Role)
					}

					if len(v.Tasks) > 0 && !force {
						return "", fmt.Errorf("%s holds %s; close or hand them over first (--force removes it anyway)",
							v.Role, strings.Join(v.Tasks, ", "))
					}
				}

				if e.Temp() {
					// The tombstone first: its spend stays the crew's (usage), whatever happens to the save.
					if r := s.Crew.Roles[name]; r != nil {
						if err := crew.AddGone(s.Crew.Path, crew.Gone{Role: name, Session: r.Session, Expires: r.Expires, Removed: s.Now()}); err != nil {
							return "", err
						}
					}
				}

				return "removed", e.Remove(name)
			})
		},
	}

	c.Flags().BoolVar(&force, "force", false, "remove it although it holds active tasks")

	return c
}

func (a *app) editSeat(role, detail string, fn func(s *shift.Shift, e *crew.Edit) (string, error)) error {
	return a.editSeatIn(role, detail, false, fn)
}

// editSeatIn is editSeat; temp edits this node's temporary roles (crew.OpenTemp) instead of the crew file, as it does anyway for a
// role that is temporary.
func (a *app) editSeatIn(role, detail string, temp bool, fn func(s *shift.Shift, e *crew.Edit) (string, error)) error {
	committed := false

	err := a.WithState(func(s *shift.Shift) error {
		open := crew.Open
		if temp || s.Crew.Roles[role].Temp() {
			open = crew.OpenTemp
		}

		e, err := open(s.Crew.Path)
		if err != nil {
			return err
		}

		did, err := fn(s, e)
		if err != nil {
			return err
		}

		if e.Temp() {
			if err := e.Save(); err != nil {
				return err
			}

			s.Log(role, "seat", "", strings.TrimSpace(did+" "+detail+" (temporary)"))
			fmt.Fprintf(a.Out, "%s %s in %s (a temporary role: this node's only, never in the crew file or git)\n", role, did,
				s.Crew.Layout().TempRoles())

			return nil
		}

		e.Note(s.By, crewCommandOf(did))

		if err := e.Save(); err != nil {
			return err
		}

		a.savedSeat(s, e, role, did, detail)
		committed = e.Saved.Committed

		return nil
	})

	// The commit goes to the crew's remote at once, the state lock let go: the other nodes take it from there by themselves.
	if err == nil && committed {
		a.shareCrewEdit()
	}

	return err
}

// savedSeat tells what a saved edit of the crew file did: its versions and event, and where the change has still to go.
func (a *app) savedSeat(s *shift.Shift, e *crew.Edit, role, did, detail string) {
	crew.LogVersions(cli.EventLog(s.Crew), e.Saved.Versions)
	a.warnCrewHistory(e.Saved)

	s.Log(role, "seat", "", strings.TrimSpace(did+" "+detail))
	fmt.Fprintf(a.Out, "%s %s in %s (the version it replaced is kept: zmina crew history)\n", role, did, s.Crew.Path)

	// A crew over nodes is one file on every node: an edit made here is made on this node only. A file in git goes to the other
	// nodes by git: the edit is a commit here, which the caller pushes once the state lock is let go (shareCrewEdit), and the other
	// nodes fast-forward to it by themselves.
	if e.Saved.Committed {
		return
	}

	if s.Crew.Spread() && crew.ReadSource(s.Crew.Path).Repo == "" {
		fmt.Fprintln(a.Err, "zmina: warning: this crew declares nodes:, so its file is one for every node, and this edit changed it "+
			"here only: zmina node ls says «differs from …» until zmina crew push <node> sends it. A push replaces the file this "+
			"node last sent or confirmed there, so a node whose file was edited there since is refused, with the difference shown")
	}
}

// tempSetCheck holds a set of a temporary role to tempKeys; its expires and budget are the owner's hand's to change.
func (a *app) tempSetCheck(s *shift.Shift, set map[string]string) error {
	if err := tempKeys(set, false); err != nil {
		return err
	}

	_, exp := set["expires"]
	_, budget := set["budget"]

	if exp || budget {
		return a.OwnerHandIn(s, "a temporary role's expires and budget")
	}

	return nil
}

// seatPromoteCommand makes a temporary role permanent: its entry goes into the crew file through the crew file's own edit (checked,
// kept in its history, committed in its clone), without expires, and then leaves the store. A promote cut short between the two
// leaves the role in both; the file wins at every load, and the next beat, or the promote run again, drops the entry.
func (a *app) seatPromoteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "promote <role>",
		Short: "Make a temporary role permanent: written into the crew file and committed, its expires dropped (owner's hand)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]

			err := a.WithState(func(s *shift.Shift) error {
				if err := a.OwnerHandIn(s, "zmina seat promote"); err != nil {
					return err
				}

				te, err := crew.OpenTemp(s.Crew.Path)
				if err != nil {
					return err
				}

				if !te.Has(name) {
					return fmt.Errorf("no temporary role %q (zmina ls marks them temp)", name)
				}

				// In the crew file already: a promote cut short after its write. What is left is the entry.
				if r := s.Crew.Roles[name]; r != nil && !r.Temp() {
					if _, err := crew.RemoveTemp(s.Crew.Path, name, nil); err != nil {
						return err
					}

					s.Log(name, "seat", "", "promoted (its temporary entry dropped)")
					fmt.Fprintf(a.Out, "%s is in the crew file already; its temporary entry is dropped\n", name)

					return nil
				}

				fe, err := crew.Open(s.Crew.Path)
				if err != nil {
					return err
				}

				// Where it ran: a crew over nodes runs a role with no place on home, and a temporary one ran here.
				place := ""
				if s.Crew.Spread() && s.Crew.Here != s.Crew.Home {
					place = s.Crew.Here
				}

				if err := fe.AddTempRole(te, name, place); err != nil {
					return err
				}

				fe.Note(s.By, crewCommandOf("promoted"))

				if err := fe.Save(); err != nil {
					return err
				}

				a.savedSeat(s, fe, name, "promoted", "")

				// The file has it now; the entry goes. Its session runs on, so no tombstone: the role's spend is the file's role's.
				if _, err := crew.RemoveTemp(s.Crew.Path, name, nil); err != nil {
					return fmt.Errorf("%s is in the crew file, and its temporary entry is not dropped (%w): the next beat drops it", name, err)
				}

				return nil
			})
			if err == nil {
				a.shareCrewEdit()
			}

			return err
		},
	}
}

// expiry turns 3d or 12h into a date and time from now; dates and times are kept as given.
func expiry(v string) (string, error) {
	if d, err := txt.ParseAge(v); err == nil {
		return time.Now().Add(d).Format("2006-01-02 15:04"), nil
	}

	if _, err := crew.ParseTime(v); err != nil {
		return "", fmt.Errorf("expires: %w, or a span: 12h, 3d", err)
	}

	return v, nil
}

func sortedPairs(m map[string]string) string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}

	sort.Strings(out)

	return strings.Join(out, " ")
}
