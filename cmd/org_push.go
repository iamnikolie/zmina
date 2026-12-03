package cmd

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/events"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
)

// orgV1Refusal is why a push of a declaration to the peer is not even tried, "" when its last session said org_v1: a zmina from
// before org push does not know the op, so the owner's node never sends it one.
func orgV1Refusal(p mesh.Peer) string {
	switch {
	case p.Cert == nil || p.OK.IsZero():
		return fmt.Sprintf("%s: no session with it yet, so it has not said org_v1: zmina node sync first", p.Name)
	case !p.OrgV1:
		return fmt.Sprintf("%s did not say org_v1 in its last session: a zmina from before org push, or no session since this one "+
			"was installed: update it, then zmina node sync", p.Name)
	}

	return ""
}

func (a *app) orgPushCommand() *cobra.Command {
	var name string

	c := &cobra.Command{
		Use:   "push [<node>...] [--org <org>]",
		Short: "Send the organization's declaration this node holds to other nodes (owner's hand on the owner's node only); no node: every node of its crews",
		RunE: func(cmd *cobra.Command, args []string) error {
			// A declaration is what opens one crew's roles to another's on the node that holds it: the owner's word, sent by his hand.
			// A role of a session on the owner's node has the key's file within reach, and the command in its environment.
			if err := a.ownerHand("zmina org push"); err != nil {
				return err
			}

			me, err := openNode()
			if err != nil {
				return err
			}

			if !me.HoldsOwnerKey() {
				return errors.New("zmina org push is the owner's: the request is signed with owner.key, which only the owner's node holds")
			}

			store := orgStore()

			if name == "" {
				if name, err = onlyOrg(store); err != nil {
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
				if targets = orgPushTargets(d, me.Name, book, sent); len(targets) == 0 {
					return fmt.Errorf("%s: no other node to send it to (its crews run on %s)", d.Describe(), strings.Join(d.Nodes(), ", "))
				}
			}

			var failed []string

			for _, target := range targets {
				line, err := a.orgPushTo(cmd.Context(), me, store, book, d, raw, target)
				if err != nil {
					fmt.Fprintf(a.err, "zmina: %s: %v\n", target, err)
					failed = append(failed, target)

					continue
				}

				fmt.Fprintln(a.out, line)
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

// onlyOrg is the one organization this node holds a declaration of, for a push that names none.
func onlyOrg(store org.Store) (string, error) {
	names, err := store.Names()
	if err != nil {
		return "", err
	}

	switch len(names) {
	case 0:
		return "", errors.New("this node holds no organization's declaration: zmina org set declares one")
	case 1:
		return names[0], nil
	}

	return "", fmt.Errorf("this node holds the declarations of %s: say which with --org", strings.Join(names, ", "))
}

// orgPushTargets are the nodes a push that names none goes to: every node of the declaration's crews but this one, every node this
// one sent it to before, and every peer that told it holds a lower rev (the node of a crew a newer rev dropped, which must hear of
// the drop).
func orgPushTargets(d org.Declaration, here string, book []mesh.Peer, sent map[string]org.Sent) []string {
	var out []string

	add := func(n string) {
		if n != here && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}

	for _, n := range d.Nodes() {
		add(n)
	}

	for _, n := range slices.Sorted(maps.Keys(sent)) {
		add(n)
	}

	for _, p := range book {
		if rev := p.RevOf(d.Name); rev > 0 && rev < d.Rev {
			add(p.Name)
		}
	}

	return out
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

	if why := orgV1Refusal(book[i]); why != "" {
		return "", errors.New(why)
	}

	ctx, cancel := context.WithTimeout(ctx, peerActTimeout)
	defer cancel()

	var transport mesh.Transport = mesh.Exec{}
	if a.pushTransport != nil {
		transport = a.pushTransport
	}

	// The node is a recipient from here on, answered or not: a push cut short may have been kept there.
	if err := store.NoteSending(d.Name, target, d.Rev, time.Now()); err != nil {
		return "", fmt.Errorf("nothing sent: %w", err)
	}

	res, err := me.OrgPut(ctx, transport, target, mesh.TerminalRequest{Org: d.Name, Payload: raw})
	if err != nil {
		// Noted again after the session's hello, which told what the node held before this push: that is no answer to it.
		_ = store.NoteSending(d.Name, target, d.Rev, time.Now())

		return "", err
	}

	// Its signed answer says which rev it holds now, newer than the hello of this session told.
	if err := store.NoteAnswer(d.Name, target, res.Rev, time.Now()); err != nil {
		fmt.Fprintf(a.err, "zmina: %s: its answer is not kept: %v\n", target, err)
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
// to this node and sent by the node that signed it (keepOrg), and leaves an event in the log of each crew of this node it concerns.
func (a *app) localOrgPut(name string, payload []byte, by string) (mesh.OrgPutResult, error) {
	me, err := openNode()
	if err != nil {
		return mesh.OrgPutResult{}, err
	}

	res, d, err := keepOrg(orgStore(), me.Owner, name, payload)
	if err == nil && res.Status == mesh.OrgPutDone {
		logOrgChanged(d, res.Was, by)
	}

	return res, err
}

// keepOrg puts a pushed declaration in store: it must read, name this organization and be the owner's, and its rev must be above
// the one held (Store.Put). A rev not above is an answer, not an error: the same declaration again is "same", another "held", and
// nothing is written.
func keepOrg(store org.Store, owner ed25519.PublicKey, name string, payload []byte) (mesh.OrgPutResult, org.Declaration, error) {
	d, err := org.Decode(payload)
	if err != nil {
		return mesh.OrgPutResult{}, d, err
	}

	if d.Name != name {
		return mesh.OrgPutResult{}, d, fmt.Errorf("the declaration is of organization %s, not %s", d.Name, name)
	}

	was, err := store.Put(d, owner)

	var re *org.RevError
	if errors.As(err, &re) {
		held, lerr := store.Load(name, owner)
		if lerr != nil {
			return mesh.OrgPutResult{}, d, lerr
		}

		if held.Rev == d.Rev && slices.Equal(held.Message(), d.Message()) {
			return mesh.OrgPutResult{Status: mesh.OrgPutSame, Rev: held.Rev, Line: "already this declaration"}, d, nil
		}

		return mesh.OrgPutResult{Status: mesh.OrgPutHeld, Rev: held.Rev, Line: re.Error()}, d, nil
	}

	if err != nil {
		return mesh.OrgPutResult{}, d, err
	}

	return mesh.OrgPutResult{Status: mesh.OrgPutDone, Rev: d.Rev, Was: was, Line: "declaration kept"}, d, nil
}

// logOrgChanged leaves an event org-changed in the log of each crew of this node the declaration lists or whose file names it, so
// that what opened or closed for a crew, and who sent it, is in its own log.
func logOrgChanged(d org.Declaration, was int64, by string) {
	detail := fmt.Sprintf("%s (was rev %d)", d.Describe(), was)
	if was == 0 {
		detail = d.Describe() + " (first held here)"
	}

	for _, c := range uiCrews("") {
		if !slices.Contains(d.CrewNames(), c.Key) && crewFileOrg(c.Path) != d.Name {
			continue
		}

		cr, err := crew.Load(c.Path)
		if err != nil {
			continue
		}

		_ = eventLog(cr).Add(events.Event{Event: "org-changed", By: by, Detail: detail})
	}
}

// heldOrgRevs are the organizations this node holds a declaration of that reads and that owner signed, with their revs: what it tells
// its peers under org_v1. A declaration that does not count is not told.
func heldOrgRevs(owner ed25519.PublicKey) []mesh.OrgRev { return heldRevs(orgStore(), owner) }

// heldRevs are the declarations store holds that read and owner signed, with their revs.
func heldRevs(store org.Store, owner ed25519.PublicKey) []mesh.OrgRev {
	names, err := store.Names()
	if err != nil {
		return nil
	}

	var out []mesh.OrgRev

	for _, n := range names {
		if d, err := store.Load(n, owner); err == nil {
			out = append(out, mesh.OrgRev{Name: n, Rev: d.Rev})
		}
	}

	return out
}
