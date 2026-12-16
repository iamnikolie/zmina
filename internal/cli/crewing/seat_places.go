package crewing

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
)

// seatMergeCommand folds a hand-made pair (a second entry of a role for another node) into the role: the pair's node joins
// the role's place, the pair's entry goes and its name stays as was:, so what it held (tasks, queued lines, state, delivery,
// rotations, its last conversation) is the role's. A copy is checked on its own node: the pair must be placed here only and
// be down, and so must the role's copy here.
func (a *area) seatMergeCommand() *cobra.Command {
	var into string

	c := &cobra.Command{
		Use:   "merge <pair> --into <role>",
		Short: "Fold a pair into a role: its node joins the role's place, its name stays as was:, its tasks, lines and last conversation carry over",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pair := args[0]
			if into == "" {
				return errors.New("--into <role>: the role the pair folds into")
			}

			var dropped []string

			err := a.editSeat(into, "was+="+pair, func(s *shift.Shift, e *crew.Edit) (string, error) {
				places, err := mergeCheck(s, pair, into)
				if err != nil {
					return "", err
				}

				dropped, err = e.Merge(pair, into, places)

				return "took in " + pair, err
			})
			if err != nil {
				return err
			}

			if len(dropped) > 0 {
				fmt.Fprintf(a.Out, "%s's own keys (%s) went with its entry: zmina crew history shows them\n", pair, strings.Join(dropped, ", "))
			}

			return nil
		},
	}

	c.Flags().StringVar(&into, "into", "", "the role the pair folds into")

	return c
}

// mergeCheck refuses a merge that would leave a session or a file no one reads, and says the place the role gets: its own, then
// the pair's, each node once; nil for a crew that is not spread.
func mergeCheck(s *shift.Shift, pair, into string) ([]string, error) {
	cr := s.Crew
	p, r := cr.Roles[pair], cr.Roles[into]

	switch {
	case strings.Contains(pair, "#") || strings.Contains(into, "#"):
		return nil, errors.New("a merge takes roles, not copies (dev#2)")
	case pair == into:
		return nil, fmt.Errorf("%s is the role itself", pair)
	case p.Temp() || r.Temp():
		return nil, errors.New("a temporary role is not merged: zmina seat promote makes it permanent first")
	case p == nil:
		return nil, fmt.Errorf("no role %q in the crew (roles: %s)", pair, strings.Join(cr.Names(), ", "))
	case r == nil:
		return nil, fmt.Errorf("no role %q in the crew (roles: %s)", into, strings.Join(cr.Names(), ", "))
	case pair == cr.Dispatcher || into == cr.Dispatcher:
		return nil, fmt.Errorf("%s is the dispatcher: it runs on every node and takes in no pair", cr.Dispatcher)
	}

	var places []string

	if cr.Spread() {
		// The pair's state, its session and its queue are on the node it runs on: the merge is made there, where they are seen.
		if pp := cr.PlacesOf(p); !slices.Equal(pp, []string{cr.Here}) {
			return nil, fmt.Errorf("%s is placed on %s: merge it on that node, where its session and state are, then zmina crew push", pair,
				cr.WhereIs(p))
		}

		places = slices.Clone(cr.PlacesOf(r))
		if !slices.Contains(places, cr.Here) {
			places = append(places, cr.Here)
		}
	}

	for _, v := range s.Views() {
		if base, _, _ := shift.SplitInstance(v.Role); (base == pair || base == into) && v.State != shift.PresenceDown {
			return nil, fmt.Errorf("%s is %s; zmina down %s first: a session under the old name would run beside the role", v.Role, v.State, v.Role)
		}
	}

	return places, nil
}

func (a *area) seatPlaceCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "place",
		Short: "Add a node to a role's place or drop one: each node it lists runs its own copy of the role",
	}

	c.AddCommand(a.seatPlaceAddCommand(), a.seatPlaceRmCommand())

	return c
}

func (a *area) seatPlaceAddCommand() *cobra.Command {
	var up bool

	c := &cobra.Command{
		Use:   "add <role> <node> [--up]",
		Short: "Place a role on one more node: that node runs a copy of it too (--up: started there once it has the change)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			role, node := args[0], args[1]
			here := false

			err := a.editSeat(role, "place+="+node, func(s *shift.Shift, e *crew.Edit) (string, error) {
				places, err := placeEditCheck(s.Crew, role, node)
				if err != nil {
					return "", err
				}

				if slices.Contains(places, node) {
					return "", fmt.Errorf("%s is placed on %s already", role, node)
				}

				// The ask to start the copy goes with the commit: the node it names starts it once it has the commit, by its
				// own fast-forward or a hand's pull, and reads it nowhere else.
				here = node == s.Crew.Here
				if up && !here {
					e.Trailer(crew.UpLine(s.Crew.Canonical(role), node))
				}

				return "placed on " + node + " too", e.SetPlaces(role, append(places, node))
			})
			if err != nil || !up {
				return err
			}

			if here {
				return a.startPlacedHere(role)
			}

			if crew.ReadSource(a.CrewPath()).Repo == "" {
				fmt.Fprintf(a.Out, "the crew file is in no git clone, so no ask travels with it: once %s has the file, start the copy "+
					"there by hand (zmina up %s on %s)\n", node, role, node)

				return nil
			}

			fmt.Fprintf(a.Out, "%s starts on %s as soon as %s has this commit (a minute or two while it is on), with a first "+
				"line on how to get the work from its copy here; zmina attach %s@%s then\n", role, node, node, role, node)

			return nil
		},
	}

	c.Flags().BoolVar(&up, "up", false, "start the copy on that node once it has the change, told how to get the work from the copies elsewhere")

	return c
}

// startPlacedHere starts this node's new copy of a role, with the first line of a new copy.
func (a *area) startPlacedHere(role string) error {
	return a.WithState(func(s *shift.Shift) error {
		r, err := s.Role(role)
		if err != nil {
			return err
		}

		if s.IsUp(r.Name) {
			fmt.Fprintf(a.Out, "%s is up here already\n", r.Name)

			return nil
		}

		if err := s.QueueFrom(r.Name, newCopyLine(s.Crew, r), shift.Facts{From: "zmina"}); err != nil {
			return err
		}

		if why := s.StartForLine(r.Name); why != "" {
			return fmt.Errorf("%s is placed here; not started: %s", r.Name, why)
		}

		fmt.Fprintln(a.Out, s.StartedLine(r.Name, ""))

		return nil
	})
}

func (a *area) seatPlaceRmCommand() *cobra.Command {
	var force bool

	c := &cobra.Command{
		Use:   "rm <role> <node>",
		Short: "Drop a node from a role's place: refused while that copy is up or holds tasks (checked on that node)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			role, node := args[0], args[1]

			return a.editSeat(role, "place-="+node, func(s *shift.Shift, e *crew.Edit) (string, error) {
				places, err := placeEditCheck(s.Crew, role, node)
				if err != nil {
					return "", err
				}

				switch {
				case !slices.Contains(places, node):
					return "", fmt.Errorf("%s is not placed on %s (it is on %s)", role, node, strings.Join(places, ", "))
				case len(places) == 1:
					return "", fmt.Errorf("%s runs on %s only: a role keeps one node at least (zmina seat move moves it, zmina seat rm removes it)",
						role, node)
				case node != s.Crew.Here && !force:
					return "", fmt.Errorf("the copy of %s on %s keeps its tasks and session there: run this on %s, then zmina crew push "+
						"(--force drops it from here unasked)", role, node, node)
				}

				if node == s.Crew.Here {
					if err := copyIdle(s, role, force); err != nil {
						return "", err
					}
				}

				return "no longer placed on " + node, e.SetPlaces(role, slices.DeleteFunc(slices.Clone(places), func(n string) bool { return n == node }))
			})
		},
	}

	c.Flags().BoolVar(&force, "force", false, "drop the node although its copy holds tasks, or from another node, unasked")

	return c
}

// placeEditCheck refuses a place edit of what is not a role on a spread crew's node, and says where the role runs now.
func placeEditCheck(cr *crew.Crew, role, node string) ([]string, error) {
	r := cr.Roles[role]

	switch {
	case !cr.Spread():
		return nil, errors.New("this crew's file declares no nodes:, so a role runs on this machine only")
	case strings.Contains(role, "#"):
		return nil, fmt.Errorf("%s is a copy: a place is its role's", role)
	case r.Temp():
		return nil, fmt.Errorf("%s is a temporary role: it runs only on the node it was made on (zmina seat promote makes it permanent)", role)
	case r == nil:
		return nil, fmt.Errorf("no role %q in the crew (roles: %s)", role, strings.Join(cr.Names(), ", "))
	case role == cr.Dispatcher:
		return nil, fmt.Errorf("%s is the dispatcher: it runs on home and on every node that holds a role", role)
	case !cr.HasNode(node):
		return nil, fmt.Errorf("%s is not one of nodes: (%s)", node, strings.Join(cr.NodeNames(), ", "))
	}

	return slices.Clone(cr.PlacesOf(r)), nil
}

// copyIdle refuses to drop this node's copy of a role while it (or an instance of it) is up, or holds tasks unless forced.
func copyIdle(s *shift.Shift, role string, force bool) error {
	for _, v := range s.Views() {
		if base, _, _ := shift.SplitInstance(v.Role); base != role {
			continue
		}

		if v.State != shift.PresenceDown {
			return fmt.Errorf("%s is %s here; zmina down %s first", v.Role, v.State, v.Role)
		}

		if len(v.Tasks) > 0 && !force {
			return fmt.Errorf("%s holds %s here; close or hand them over first (--force drops the node anyway)", v.Role,
				strings.Join(v.Tasks, ", "))
		}
	}

	return nil
}
