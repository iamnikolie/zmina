package cmd

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
)

func init() { register(groupDispatcher, (*app).seatCommand) }

func (a *app) seatCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "seat",
		Short: "Add, change, merge or remove a role in the crew file, comments kept, checked before it is written; place it on nodes, move it to another",
	}

	c.AddCommand(a.seatAddCommand(), a.seatSetCommand(), a.seatRemoteCommand(), a.seatRmCommand(), a.seatMergeCommand(), a.seatPlaceCommand(),
		a.moveCommand())

	return c
}

func (a *app) seatAddCommand() *cobra.Command {
	values := map[string]*string{}

	c := &cobra.Command{
		Use:   "add <role>",
		Short: "Add a role (--about, --dir, --boot, --model, --keep, --args, --expires 3d, --schedule, --prompt, ...)",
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

			return a.editSeat(args[0], sortedPairs(set), func(s *shift.Shift, e *crew.Edit) (string, error) {
				return "added", e.Add(args[0], set)
			})
		},
	}

	for _, k := range crew.SeatKeys {
		values[k] = c.Flags().String(k, "", "the role's "+k)
	}

	return c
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

			fmt.Fprintln(a.out, live)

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

				return "removed", e.Remove(name)
			})
		},
	}

	c.Flags().BoolVar(&force, "force", false, "remove it although it holds active tasks")

	return c
}

func (a *app) editSeat(role, detail string, fn func(s *shift.Shift, e *crew.Edit) (string, error)) error {
	return a.withState(func(s *shift.Shift) error {
		e, err := crew.Open(s.Crew.Path)
		if err != nil {
			return err
		}

		did, err := fn(s, e)
		if err != nil {
			return err
		}

		e.Note(s.By, crewCommandOf(did))

		if err := e.Save(); err != nil {
			return err
		}

		crew.LogVersions(eventLog(s.Crew), e.Saved.Versions)
		a.warnCrewHistory(e.Saved)

		s.Log(role, "seat", "", strings.TrimSpace(did+" "+detail))
		fmt.Fprintf(a.out, "%s %s in %s (the version it replaced is kept: zmina crew history)\n", role, did, s.Crew.Path)

		// A crew over nodes is one file on every node: an edit made here is made on this node only. A file in git goes to the other
		// nodes by git: the edit is a commit here, and the push and the pull there are a hand's.
		if e.Saved.Committed {
			fmt.Fprintln(a.err, "zmina: committed in the crew file's clone, not pushed: push it, and git pull in the clone on every other node of the crew")
		} else if s.Crew.Spread() && crew.ReadSource(s.Crew.Path).Repo == "" {
			fmt.Fprintln(a.err, "zmina: warning: this crew declares nodes:, so its file is one for every node, and this edit changed it "+
				"here only: zmina node ls says «differs from …» until zmina crew push <node> sends it. A push replaces the file this "+
				"node last sent or confirmed there, so a node whose file was edited there since is refused, with the difference shown")
		}

		return nil
	})
}

// expiry turns 3d or 12h into a date and time from now; dates and times are kept as given.
func expiry(v string) (string, error) {
	if d, err := parseAge(v); err == nil {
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
