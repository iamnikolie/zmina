package shifting

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/roleproc"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/tmux"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func init() { commands.Add(cli.GroupOwner, build((*area).attachCommand)) }

func (a *area) attachCommand() *cobra.Command {
	var raw, dispatcher, asJSON bool
	var node, crewKey string
	c := &cobra.Command{
		Use:   "attach [<node>/<crew>] [<role>[@<node>]]",
		Short: "Open a role's terminal (shared Codex: native TUI; --raw: tmux bridge); <node>/<crew>: another crew's, over ssh -t; <role>@<node>: that node's copy; no role: list the terminals",
		Args: func(cmd *cobra.Command, args []string) error {
			if dispatcher {
				return cobra.MaximumNArgs(1)(cmd, args)
			}
			return cobra.RangeArgs(0, 2)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			// role@node: this node's copy is attached here, another node's over that node's address, as attach
			// <node>/<crew> <role> does.
			if !dispatcher && len(args) == 1 && strings.Contains(args[0], "@") {
				if node != "" || crewKey != "" {
					return fmt.Errorf("%s names its node: attach it without --node and --crew-key", args[0])
				}

				var role, at string
				if err := a.ReadState(func(s *shift.Shift) error {
					var err error
					role, at, err = s.CopyAt(args[0])

					return err
				}); err != nil {
					return err
				}

				args = []string{role}
				if at != "" {
					args = []string{at + "/" + a.CrewKey(), role}
				}
			}

			// A role the crew file places on another node is attached there, over that node's address, as
			// zmina attach <node>/<crew> <role> does: --config <crew> attach <role> finds it wherever it runs.
			if !dispatcher && !asJSON && len(args) == 1 && node == "" && crewKey == "" && !strings.Contains(args[0], "@") {
				if at := placedAwayAt(a.CrewPath(), args[0]); at != "" {
					fmt.Fprintf(a.Err, "zmina: %s runs on %s: attaching there\n", args[0], at)
					args = []string{at + "/" + a.CrewKey(), args[0]}
				}
			}

			done, args, err := a.RunRemote(cmd, args, true)
			if done || err != nil {
				return err
			}

			switch {
			case dispatcher && len(args) > 0:
				return fmt.Errorf("attach --dispatcher takes no role, %q: zmina attach [<node>/<crew>] --dispatcher", args[0])
			case dispatcher:
				// The crew's own dispatcher, whatever its key: zmina <org> <crew> asks it of a crew whose file is elsewhere.
				c, err := a.LoadCrew()
				if err != nil {
					return err
				}
				args = []string{c.Dispatcher}
			case len(args) == 0:
				// No role: the terminals of this node, or of the --node peer, as terminal ls listed them.
				return a.printTerminals(cmd.Context(), node, asJSON)
			case len(args) == 2:
				return fmt.Errorf("%q is no <node>/<crew> address: zmina attach <role>, or zmina attach <node>/<crew> <role>", args[0])
			case asJSON:
				return fmt.Errorf("attach --json lists the terminals and takes no role, %q: zmina attach --json", args[0])
			case node != "" || crewKey != "":
				// Over the mesh: the way to a node with no address of its own here (it calls in, or a relay reaches it).
				if crewKey == "" {
					crewKey = "default"
				}
				return a.meshAttach(cmd.Context(), node, crewKey, args[0])
			}

			process, err := a.attachProcess(args[0], raw)
			if err != nil {
				return err
			}
			if !term.IsTerminal(int(os.Stdin.Fd())) {
				argv := []string{"zmina", "--crew", a.CrewPath(), "attach", args[0]}
				if raw {
					argv = append(argv, "--raw")
				}
				return fmt.Errorf("no terminal here; run it in one: %s", attachCommandLine(argv))
			}
			if process.Err != nil {
				return process.Err
			}
			if process.Dir != "" {
				if err := os.Chdir(process.Dir); err != nil {
					return err
				}
			}
			return syscall.Exec(process.Path, process.Args, process.Env)
		},
	}
	c.Flags().BoolVar(&raw, "raw", false, "attach to the original tmux console (Codex bridge debugging)")
	c.Flags().BoolVar(&dispatcher, "dispatcher", false, "attach to the crew's dispatcher, whatever its key (how zmina <org> <crew> reaches a crew on another node)")
	_ = c.Flags().MarkHidden("dispatcher")
	c.Flags().StringVar(&node, "node", "", "mesh node: with no role list its terminals, with a role attach over the mesh (default this node)")
	c.Flags().StringVar(&crewKey, "crew-key", "", "crew key on the --node node (default: default)")
	c.Flags().BoolVar(&asJSON, "json", false, "with no role: print the terminals as JSON")
	return c
}

// attachProcess prepares the native terminal without modifying the role, its queues or its saved thread.
func (a *area) attachProcess(name string, raw bool) (*exec.Cmd, error) {
	var process *exec.Cmd
	err := a.ReadState(func(s *shift.Shift) error {
		r, err := s.Role(name)
		if err != nil {
			return err
		}
		if r.IsCodex() && r.CodexTransport != "shared" && !raw {
			command := attachCommandLine([]string{"zmina", "--crew", s.Crew.Path, "attach", name, "--raw"})
			return fmt.Errorf("%s uses codex_transport: stdio; native TUI attachment requires codex_transport: shared and its daemon. For the current bridge console run: %s. Change transport only after stopping the role and its copies", name, command)
		}
		if r.IsAntigravity() && !raw {
			command := attachCommandLine([]string{"zmina", "--crew", s.Crew.Path, "attach", name, "--raw"})
			return fmt.Errorf("%s runs Antigravity behind zmina's bridge, which has no native client to attach; for the bridge console run: %s. After zmina down its conversation goes on in agy itself: agy --resume <session-id> (zmina ls --json names it)", name, command)
		}
		if r.IsCodex() && r.CodexTransport == "shared" && !raw {
			p, err := s.Tmux.Probe(name)
			if err != nil {
				return err
			}
			if p.State != tmux.Up {
				return fmt.Errorf("%s is not up; start it with zmina up %s before attaching", name, name)
			}
			reg := codex.Registry{Dir: filepath.Join(s.Crew.StateDir(), "codex")}
			current, err := reg.ByPID(p.PID)
			if err != nil {
				return err
			}
			if current == nil || current.Name != r.Session || current.SessionID == "" {
				return fmt.Errorf("%s has no current Codex thread yet; wait for startup or inspect zmina attach %s --raw", name, name)
			}
			dir := current.Cwd
			if dir == "" {
				dir = s.State.Role(name).Dir
			}
			if dir == "" {
				dir = r.Dir
			}
			// In the mode the seat runs in: the native client's own would replace the thread's.
			r = shift.RoleIn(r, shift.StartedIn(s.State.Role(name)))

			argv := []string{"resume", current.SessionID, "--remote", "unix://", "--cd", dir}
			for _, pair := range [][2]string{{"--profile", r.Profile}, {"--model", r.Model}, {"--sandbox", r.Sandbox}} {
				if pair[1] != "" {
					argv = append(argv, pair[0], pair[1])
				}
			}
			// Native CLI config rejects explicit "untrusted" too. Rejoin the live
			// daemon thread without a policy override so its existing policy survives.
			if r.ApprovalPolicy != "" && r.ApprovalPolicy != "untrusted" {
				argv = append(argv, "-c", "approval_policy="+strconv.Quote(r.ApprovalPolicy))
			}
			if r.ReasoningEffort != "" {
				argv = append(argv, "-c", "model_reasoning_effort="+strconv.Quote(r.ReasoningEffort))
			}
			// The thread's tier as the bridge set it, so the native client never switches it to the owner's global one.
			// A profile that does not read is left to the native client to report (the bridge could not have started).
			profile, _ := codex.LoadProfile(r.CodexHome, r.Profile)
			argv = append(argv, "-c", "service_tier="+strconv.Quote(codex.ServiceTier(r.ServiceTier, profile)))
			process = exec.Command(s.Crew.Codex, argv...)
			process.Dir = dir
			process.Env = attachEnvironment(os.Environ(), s.Env(r))
			return process.Err
		}
		client, err := s.Tmux.(*roleproc.LazyTmux).Client()
		if err != nil {
			return err
		}
		argv := client.AttachArgv(name)
		process = exec.Command(argv[0], argv[1:]...)
		process.Env = os.Environ()
		return process.Err
	})
	return process, err
}

func attachEnvironment(base, overrides []string) []string {
	replaced := map[string]bool{}
	for _, value := range overrides {
		key, _, _ := strings.Cut(value, "=")
		replaced[key] = true
	}
	result := make([]string, 0, len(base)+len(overrides))
	for _, value := range base {
		key, _, _ := strings.Cut(value, "=")
		if !replaced[key] {
			result = append(result, value)
		}
	}
	return append(result, overrides...)
}

func attachCommandLine(argv []string) string {
	args := make([]string, len(argv))
	for i, arg := range argv {
		args[i] = txt.QuoteArg(arg)
	}
	return strings.Join(args, " ")
}

// placedAwayAt is the node a role of the crew at path runs on when the crew file places it on another node than this one, else "".
func placedAwayAt(path, name string) string {
	c, err := crew.Load(path)
	if err != nil {
		return ""
	}
	return c.AwayNode(name)
}
