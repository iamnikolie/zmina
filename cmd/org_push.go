package cmd

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/orgops"
)

func (a *app) orgPushCommand() *cobra.Command {
	var name string

	c := &cobra.Command{
		Use:   "push [<node>...] [--org <org>]",
		Short: "Send the organization's declaration this node holds to other nodes (owner's hand on the owner's node only); no node: every node of its crews",
		RunE: func(cmd *cobra.Command, args []string) error {
			// A declaration is what opens one crew's roles to another's on the node that holds it: the owner's word, sent by his hand.
			// A role of a session on the owner's node has the key's file within reach, and the command in its environment.
			if err := a.OwnerHand("zmina org push"); err != nil {
				return err
			}

			me, err := openNode()
			if err != nil {
				return err
			}

			if !me.HoldsOwnerKey() {
				return errors.New("zmina org push is the owner's: the request is signed with owner.key, which only the owner's node holds")
			}

			store := cli.OrgStore()

			if name == "" {
				if name, err = orgops.OnlyOrg(store); err != nil {
					return err
				}
			}

			d, err := store.Load(name, me.Owner)
			if err != nil {
				return fmt.Errorf("%w: nothing is sent", err)
			}

			raw, err := os.ReadFile(store.Path(name))
			if err != nil {
				return err
			}

			book, err := me.Peers()
			if err != nil {
				return err
			}

			// The nodes this node sent the declaration to before: a node a newer rev took every crew from is found here, whatever
			// its last hello told (the hello of a push comes before what the push writes).
			sent, err := store.Sent(name)
			if err != nil {
				return fmt.Errorf("the nodes it was sent to do not read, and a revocation could miss one: %w", err)
			}

			targets := args
			if len(targets) == 0 {
				if targets = orgops.PushTargets(d, me.Name, book, sent); len(targets) == 0 {
					return fmt.Errorf("%s: no other node to send it to (its crews run on %s)", d.Describe(), strings.Join(d.Nodes(), ", "))
				}
			}

			var failed []string

			for _, target := range targets {
				line, err := a.orgPushTo(cmd.Context(), me, store, book, d, raw, target)
				if err != nil {
					fmt.Fprintf(a.Err, "zmina: %s: %v\n", target, err)
					failed = append(failed, target)

					continue
				}

				fmt.Fprintln(a.Out, line)
			}

			if len(failed) > 0 {
				return fmt.Errorf("organization %s rev %d was not taken by %s", d.Name, d.Rev, strings.Join(failed, ", "))
			}

			return nil
		},
	}

	c.Flags().StringVar(&name, "org", "", "the organization whose declaration is sent (when this node holds more than one)")

	return c
}

// orgPushTo sends the declaration to one node and says what it did.
func (a *app) orgPushTo(ctx context.Context, me *mesh.Node, store org.Store, book []mesh.Peer, d org.Declaration, raw []byte,
	target string,
) (string, error) {
	if target == me.Name {
		return "", fmt.Errorf("%s is this node", target)
	}

	if !mesh.ValidName(target) {
		return "", fmt.Errorf("%q is not a node's name", target)
	}

	i := slices.IndexFunc(book, func(p mesh.Peer) bool { return p.Name == target })
	if i < 0 {
		return "", fmt.Errorf("%s is not a node this one knows (zmina node ls)", target)
	}

	if why := orgops.V1Refusal(book[i]); why != "" {
		return "", errors.New(why)
	}

	ctx, cancel := context.WithTimeout(ctx, cli.PeerActTimeout)
	defer cancel()

	var transport mesh.Transport = mesh.Exec{}
	if a.PushTransport != nil {
		transport = a.PushTransport
	}

	// The node is a recipient from here on, answered or not: a push cut short may have been kept there.
	if err := store.NoteSending(d.Name, target, d.Rev, time.Now()); err != nil {
		return "", fmt.Errorf("nothing sent: %w", err)
	}

	res, err := me.OrgPut(ctx, transport, target, mesh.TerminalRequest{Org: d.Name, Payload: raw})
	if err != nil {
		// Left as noted: the node may have kept it, and the hello of this session, said before the push wrote, is no answer to it.
		return "", err
	}

	// Its signed answer says which rev it holds now, newer than the hello of this session told.
	if err := store.NoteAnswer(d.Name, target, res.Rev, time.Now()); err != nil {
		fmt.Fprintf(a.Err, "zmina: %s: its answer is not kept: %v\n", target, err)
	}

	// A node that says it holds a rev holds the one sent, or it is not believed to.
	note := ""
	if !slices.Contains(d.Nodes(), target) {
		note = fmt.Sprintf(" (%s runs none of its crews: the declaration opens nothing there, it only says what was dropped)", target)
	}

	switch res.Status {
	case mesh.OrgPutDone:
		if res.Rev != d.Rev {
			return "", fmt.Errorf("it answers that it took rev %d, not rev %d sent", res.Rev, d.Rev)
		}

		was := "it held none"
		if res.Was > 0 {
			was = fmt.Sprintf("it held rev %d", res.Was)
		}

		return fmt.Sprintf("pushed organization %s rev %d to %s: %s%s", d.Name, d.Rev, target, was, note), nil
	case mesh.OrgPutSame:
		return fmt.Sprintf("%s already holds organization %s rev %d: nothing written%s", target, d.Name, res.Rev, note), nil
	}

	if res.Rev > d.Rev {
		return "", fmt.Errorf("it holds organization %s rev %d, above rev %d this node holds: nothing written; this node is behind, and "+
			"the owner's node with the newest rev sends it", d.Name, res.Rev, d.Rev)
	}

	return "", fmt.Errorf("it holds organization %s rev %d with another content than this node's: nothing written; a rev only goes up, "+
		"so zmina org set the next rev here and push that", d.Name, res.Rev)
}

// localOrgPut keeps a declaration the owner pushed to this node (org/put), after the mesh checked the request is the owner's, bound
// to this node and sent by the node that signed it (orgops.KeepOrg), and leaves an event in the log of each crew of this node it concerns.
func (a *app) localOrgPut(name string, payload []byte, by string) (mesh.OrgPutResult, error) {
	me, err := openNode()
	if err != nil {
		return mesh.OrgPutResult{}, err
	}

	res, d, err := orgops.KeepOrg(cli.OrgStore(), me.Owner, name, payload)
	if err == nil && res.Status == mesh.OrgPutDone {
		logOrgChanged(d, res.Was, by)
	}

	return res, err
}

// logOrgChanged leaves an event org-changed in the log of each crew of this node the declaration lists or whose file names it, so
// that what opened or closed for a crew, and who sent it, is in its own log.
func logOrgChanged(d org.Declaration, was int64, by string) {
	detail := fmt.Sprintf("%s (was rev %d)", d.Describe(), was)
	if was == 0 {
		detail = d.Describe() + " (first held here)"
	}

	for _, c := range cli.LocalCrews("") {
		if !slices.Contains(d.CrewNames(), c.Key) && crewFileOrg(c.Path) != d.Name {
			continue
		}

		cr, err := crew.Load(c.Path)
		if err != nil {
			continue
		}

		_ = cli.EventLog(cr).Add(events.Event{Event: "org-changed", By: by, Detail: detail})
	}
}

// heldOrgRevs are the organizations this node holds a declaration of that reads and that owner signed, with their revs: what it tells
// its peers under org_v1. A declaration that does not count is not told.
func heldOrgRevs(owner ed25519.PublicKey) []mesh.OrgRev {
	return orgops.HeldRevs(cli.OrgStore(), owner)
}
