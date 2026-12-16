// Package orgview finds crews and gathers their recorded decisions for organization-wide commands.
package orgview

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/crewname"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/word"
)

func SaidStore(c *crew.Crew) word.Store { return word.Store{Dir: c.Layout().Words()} }

// SaidHere is the owner's word in the crew of file on this node: its records and his answers on its todo.
func SaidHere(a *cli.App, file string) (out []word.Said, problems []string, err error) {
	// What reading a crew says on the way (a state that does not read) is a line of the list, never the asker's stderr.
	var said bytes.Buffer

	sub := a.Copy()
	sub.CrewFile, sub.Config, sub.Err = file, "", &said

	defer func() {
		for _, l := range strings.Split(said.String(), "\n") {
			if l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "zmina:")); l != "" {
				problems = append(problems, l)
			}
		}
	}()

	err = sub.ReadState(func(s *shift.Shift) error {
		words, bad, err := SaidStore(s.Crew).Scan()
		if err != nil {
			return err
		}

		all, badAsks, err := cli.AskStore(s.Crew).Scan()
		if err != nil {
			return err
		}

		problems = append(bad, badAsks...)

		for _, w := range words {
			out = append(out, word.FromWord(w, s.Crew.Name))
		}

		for _, it := range all {
			if said, ok := word.FromAsk(it, s.Crew.Name); ok {
				out = append(out, said)
			}
		}

		return nil
	})

	return out, problems, err
}

// SaidOrg is the owner's word on every node of the organization this crew is a member of (a crew in none is one of its
// own), each read where zmina <org> asks reads it: the places here from their files, the far ones over the owner's command
// line to their node (said ls --here --json there) within ctx. problems name what was not read, or not read whole.
func SaidOrg(a *cli.App, ctx context.Context) (out []word.Said, problems []string) {
	o := ownOrg(a)

	type got struct {
		said     []word.Said
		problems []string
		err      error
	}

	read := orgops.AtPlaces(o.Places, func(p orgops.Place) (g got) {
		switch {
		case p.Err != nil:
			g.err = p.Err
		case p.File != "":
			g.said, g.problems, g.err = SaidHere(a, p.File)
		default:
			var list struct {
				Said     []word.Said `json:"said"`
				Complete *bool       `json:"complete"`
				Problems []string    `json:"problems"`
			}

			ask, err := peercli.FarAskCtx(ctx, o.Me, p)
			if err == nil {
				err = ask(&list, "said", "ls", "--here", "--json")
			}

			g.said, g.problems, g.err = list.Said, list.Problems, err
		}

		for i := range g.said {
			g.said[i].Crew, g.said[i].Node = p.Crew, p.Node
		}

		return g
	})

	labels := o.Labels()

	for i, g := range read {
		out = append(out, g.said...)

		switch {
		case g.err != nil:
			problems = append(problems, labels[i]+" not read: "+g.err.Error())
		case len(g.problems) > 0:
			problems = append(problems, labels[i]+" not all read: "+strings.Join(g.problems, "; "))
		}
	}

	return out, problems
}

// ownOrg is the organization the crew of this command is a member of, as zmina <org> reads it, with this crew's own file
// among its places whatever the declaration binds it to; a crew of no organization, or one not under ~/.zmina, is an
// organization of one on this node.
func ownOrg(a *cli.App) crewname.OrgAt {
	path := a.CrewPath()

	n := crewname.Index{}
	paths := n.Read()

	key := ""

	for k, files := range paths {
		if slices.ContainsFunc(files, func(f string) bool { return cli.SamePath(f, path) }) {
			key = k
		}
	}

	name := key
	if o := n.MemberOrg(key); o != "" {
		name = o
	}

	o, err := crewname.OpenOrg(name)
	if key == "" || err != nil {
		o = crewname.OrgAt{Name: cmp.Or(key, "here")}
		o.Me, _ = mesh.Open(localnode.MeshDir())
		o.Places = nil
	}

	if !slices.ContainsFunc(o.Places, func(p orgops.Place) bool { return p.File != "" && cli.SamePath(p.File, path) }) {
		here := "here"
		if o.Me != nil {
			here = o.Me.Name
		}

		c := key
		if cr, err := crew.Load(path); err == nil && cr.Name != "" {
			c = cr.Name
		}

		o.Places = append([]orgops.Place{{Crew: cmp.Or(c, "here"), Node: here, File: path}}, o.Places...)
	}

	return o
}
