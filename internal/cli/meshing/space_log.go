package meshing

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crewname"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/peercli"
	"github.com/iamnikolie/zmina/internal/space"
	"github.com/iamnikolie/zmina/internal/txt"
)

// spaceLog is the space's log, oldest first, this node's copy's when a member crew is read here, else the first far
// place's that answers; notes name the places asked that did not.
func spaceLog(o crewname.OrgAt) ([]space.Revision, []string, error) {
	if slices.ContainsFunc(o.Places, func(p orgops.Place) bool { return p.File != "" }) {
		revs, err := space.Open(localnode.OrgStore().Dir, o.Name).Log()

		return revs, nil, err
	}

	var notes []string

	for i, label := range o.Labels() {
		var revs []space.Revision

		err := o.Places[i].Err
		if err == nil {
			var ask func(any, ...string) error
			if ask, err = farAsk(o.Me, o.Places[i]); err == nil {
				// The old word, which a far zmina from before org space knows too.
				err = ask(&revs, "space", "log", "--limit", "0", "--json")
			}
		}

		if err == nil {
			slices.Reverse(revs)

			return revs, notes, nil
		}

		notes = append(notes, label+" not read: "+txt.Clip(cli.PrintableLine(err.Error()), 200))
	}

	return nil, nil, errors.New(cmp.Or(strings.Join(notes, "; "), "no member crew to read it from"))
}

// farAsk is how to ask p's node about p's crew: ask runs words in that crew there and reads its answer as JSON into v,
// data, printed and never run; its error names the node.
func farAsk(me *mesh.Node, p orgops.Place) (ask func(v any, words ...string) error, err error) {
	return peercli.FarAskCtx(context.Background(), me, p)
}
