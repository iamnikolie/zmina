package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/txt"
)

// pullBase is the base a pull sends: the hash of no file, so the node's compare and swap never matches it and nothing is written
// there; the node answers with the file it holds (a conflict) or that it holds this node's file already.
const pullBase = "0000000000000000000000000000000000000000000000000000000000000000"

func (a *app) crewPullCommand() *cobra.Command {
	var (
		write, diff bool
	)

	c := &cobra.Command{
		Use:   "pull <node> [--diff] [--write]",
		Short: "Read this crew's file as another node holds it and say which roles and keys differ from this node's; --write takes it here (owner node only)",
		Long: `zmina crew pull asks another node of the crew for the crew file it holds and compares it with this node's, role by role:
the roles only one of them has, the roles both have and the keys of them that differ, and the other keys that differ. --diff
prints the whole difference as well. Nothing is written on that node: the request is a push based on no file, which the node
refuses with the file it holds.

--write puts that node's file in place of this node's (it must load here; kept in the crew file's history as "crew pull"), and
records it as the file that node holds, so the next zmina crew push to it is based on it. Run it on the owner's node, by hand.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// --write replaces this node's crew file with another's: the owner's hand, never a role's, asked over every crew of the node
			// (ownerHand), as crew push is.
			if err := a.OwnerHand("zmina crew pull"); err != nil {
				return err
			}

			cr, err := a.LoadCrew()
			if err != nil {
				return err
			}

			me, err := openNode()
			if err != nil {
				return err
			}

			if !me.HoldsOwnerKey() {
				return errors.New("crew pull is the owner's: its request is signed with owner.key, which only the owner's node holds")
			}

			target := args[0]

			switch {
			case !cr.Spread():
				return errors.New("this crew's file declares no nodes:, so no other node holds it")
			case target == me.Name:
				return fmt.Errorf("%s is this node", target)
			case !cr.HasNode(target):
				return fmt.Errorf("%s is not one of nodes: (%s)", target, strings.Join(cr.NodeNames(), ", "))
			}

			p := peerOf(me, target)
			if why := crewSyncRefusal(p); why != "" {
				return errors.New(why)
			}

			local, err := os.ReadFile(cr.Path)
			if err != nil {
				return fmt.Errorf("crew: %w", err)
			}

			if len(local) > mesh.CrewFileMax {
				return fmt.Errorf("the crew file is %d bytes: a request carries at most %d", len(local), mesh.CrewFileMax)
			}

			key, err := a.pushKey()
			if err != nil {
				return err
			}

			ctx, cancel := context.WithTimeout(cmd.Context(), peerActTimeout)
			defer cancel()

			var transport mesh.Transport = mesh.Exec{}
			if a.pushTransport != nil {
				transport = a.pushTransport
			}

			res, err := me.CrewPut(ctx, transport, target, mesh.TerminalRequest{Crew: key, Payload: local, Base: pullBase})

			var conflict *mesh.CrewConflict

			switch {
			case errors.As(err, &conflict):
			case err != nil:
				return fmt.Errorf("%s: %w", target, err)
			case res.Status == mesh.PutSame && (res.Sum == "" || res.Sum != crew.SumOf(local)):
				// Same as this file, says a node, with the hash of another: nothing is confirmed, as crew push refuses it too.
				return fmt.Errorf("%s says it holds this node's file but names another (%s): nothing is confirmed", target, txt.Short12(res.Sum))
			case res.Status == mesh.PutSame:
				if err := me.MarkPushed(target, key, res.Sum); err != nil {
					fmt.Fprintf(a.Err, "zmina: warning: %v\n", err)
				}

				fmt.Fprintf(a.Out, "%s holds this node's file (%s): nothing differs\n", target, txt.Short12(res.Sum))

				return nil
			default:
				// A node that wrote what was sent on a base of no file is not one to believe.
				return fmt.Errorf("%s answered %q to a request based on no file: zmina node ls shows what it tells", target, res.Status)
			}

			switch {
			case conflict.Have == "":
				return fmt.Errorf("%s has no file for %s", target, key)
			case conflict.Current == nil:
				return fmt.Errorf("%s's file is over %d bytes and was not sent: compare the two by hand", target, mesh.CrewFileMax)
			case crew.SumOf(conflict.Current) != conflict.Have:
				return fmt.Errorf("%s sent a file that is not the one it names (%s): nothing is taken", target, txt.Short12(conflict.Have))
			}

			there := conflict.Current

			d, err := crew.DiffFiles(local, there)
			if err != nil {
				return err
			}

			fmt.Fprintf(a.Out, "%s holds file %s; this node's is %s\n", target, txt.Short12(conflict.Have), txt.Short12(crew.SumOf(local)))

			lines := d.Lines("this node", target)
			if len(lines) == 0 {
				lines = []string{"they run the same: only comments, order or spacing differ"}
			}

			for _, l := range lines {
				fmt.Fprintln(a.Out, "  "+mesh.Plain(l))
			}

			if diff {
				fmt.Fprint(a.Out, mesh.PlainText(crew.UnifiedDiff(local, there, "this node's "+filepath.Base(cr.Path), target+"/"+key+" crew.yaml")))
			}

			if !write {
				fmt.Fprintf(a.Out, "nothing was written; zmina crew pull %s --write takes its file here, zmina crew push %s --base %s sends this one there\n",
					target, target, conflict.Have)

				return nil
			}

			// A rules: value the file brings was written on that node, by whoever wrote it there: kept as carried, it reads as shadow
			// here until the owner writes it himself.
			by, rules := crew.ByHand, crew.RulesChange(local, there)
			if rules != "" {
				by = crew.ByCarried
			}

			put, err := crew.Put(cr.Path, there, crew.PutOptions{Node: me.Name, Base: crew.SumOf(local), By: by, How: "crew pull " + target})
			if err != nil {
				return fmt.Errorf("%s's file is not taken here: %w", target, err)
			}

			crew.LogVersions(cli.EventLog(cr), put.Saved.Versions)

			for _, w := range put.Warnings {
				fmt.Fprintf(a.Err, "zmina: warning: %s\n", w)
			}

			if err := me.MarkPushed(target, key, conflict.Have); err != nil {
				fmt.Fprintf(a.Err, "zmina: warning: the sum of the file on %s could not be kept (%v): the next push to it asks for --base\n", target, err)
			}

			fmt.Fprintf(a.Out, "took %s's file here (%s), the one before kept in crew.d/history: zmina crew history\n", target, txt.Short12(conflict.Have))

			if rules != "" {
				fmt.Fprintf(a.Out, "%s; a kind it sets on reads as shadow until zmina rules set <kind> on\n", rules)
			}

			return nil
		},
	}

	c.Flags().BoolVar(&diff, "diff", false, "print the whole difference too")
	c.Flags().BoolVar(&write, "write", false, "put that node's file in place of this node's (kept in the history)")

	return c
}
