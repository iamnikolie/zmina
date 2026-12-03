package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
)

// orgTells says whether who, a role of the crew cr this command runs for, may tell the crew at to because both stand in the
// organization cr's file names (nil when it may), and why not: the sender's file is read here, the receiver's too when it is on
// this node, and the declaration this node holds binds both to their nodes (org.Reaches). Only tell widens so: a task for
// another crew's role still goes to that crew's dispatcher, a line that stays a dispatcher's notification with its receipts. A
// crew outside an organization is never asked (crossCrewSender alone, as before).
func (a *app) orgTells(me *mesh.Node, cr *crew.Crew, who string, to mesh.Address) error {
	if me == nil {
		return errors.New("this machine is no node, so it holds no organization's declaration")
	}

	if base, _, _ := strings.Cut(who, "#"); cr.Roles[base] == nil {
		return fmt.Errorf("%s is no role of this crew: an organization opens tell to its roles", who)
	}

	if to.Crew == "" {
		return fmt.Errorf("%s names no crew: an organization opens the crews it lists, <node>/<crew>", to)
	}

	d, loadErr := orgStore().Load(cr.Org, me.Owner)

	from := org.Side{Crew: a.crewKey(), Node: me.Name, Says: cr.Org, Read: true}
	dest := org.Side{Crew: to.Crew, Node: to.Node}

	if to.Node == me.Name {
		c, err := localCrew(to.Crew)
		if err != nil {
			return err
		}

		tc, err := crew.Load(c.Path)
		if err != nil {
			return fmt.Errorf("crew %s's file does not load here, so nothing opens for it: %w", to.Crew, err)
		}

		dest.Says, dest.Read = tc.Org, true
	}

	return org.Reaches(cr.Org, d, loadErr, from, dest)
}

// taskForAnotherCrew refuses task new <crew>/<role> or <node>/<crew>/<role>: a role name has no slash, so the first argument
// names a role of another crew, whose work is that crew's ledger's. Its dispatcher hands it on: the refusal names the tell that
// reaches it, the node taken from the organization's declaration when it lists the crew on one node, else this node when the
// crew is here. Nil when arg names no other crew.
func (a *app) taskForAnotherCrew(arg, asked string) error {
	if !strings.Contains(arg, "/") {
		return nil
	}

	text := quoteCommandArg(asked)
	if strings.TrimSpace(asked) == "" {
		text = `"<text>"`
	}

	parts := strings.Split(arg, "/")

	var node, crewKey string

	switch len(parts) {
	case 2:
		crewKey = parts[0]
	case 3:
		node, crewKey = parts[0], parts[1]
	default:
		return fmt.Errorf("task new %s: a role is a name of this crew; a task for another crew's role goes to that crew's dispatcher: "+
			"zmina tell <node>/<crew> %s", arg, text)
	}

	if node == "" && crewKey == a.crewKey() {
		return fmt.Errorf("task new %s: %s is this crew: name the role alone, zmina task new %s %s", arg, crewKey, parts[1], text)
	}

	me, _ := openNode()

	if node == "" {
		var err error
		if node, err = a.tellNode(me, crewKey); err != nil {
			return fmt.Errorf("task new %s: a task for another crew's role is that crew's own, handed on by its dispatcher: %w", arg, err)
		}
	}

	dest := node + "/" + crewKey
	if node != "<node>" {
		dest = shellWord(dest)
	}

	return fmt.Errorf("task new %s: a task for another crew's role is that crew's own, handed on by its dispatcher: zmina tell %s %s",
		arg, dest, text)
}

// tellNode is the node whose crewKey the refusal of task new names: the one node the declaration of this crew's organization lists
// for it, else this node when the crew is here, else a placeholder. A crew the declaration lists on more nodes is an error naming
// them: never the first.
func (a *app) tellNode(me *mesh.Node, crewKey string) (string, error) {
	if me != nil {
		if cr, err := crew.Load(a.crewPath()); err == nil && cr.Org != "" {
			if d, err := orgStore().Load(cr.Org, me.Owner); err == nil {
				if c, ok := d.Crews[crewKey]; ok {
					if len(c.Nodes) == 1 {
						return c.Nodes[0], nil
					}

					tells := make([]string, 0, len(c.Nodes))
					for _, n := range c.Nodes {
						tells = append(tells, "zmina tell "+shellWord(n+"/"+crewKey))
					}

					return "", fmt.Errorf("organization %s lists crew %s on %s; name the node: %s", d.Name, crewKey,
						strings.Join(c.Nodes, ", "), strings.Join(tells, " or "))
				}
			}
		}

		if _, err := localCrew(crewKey); err == nil {
			return me.Name, nil
		}
	}

	return "<node>", nil
}
