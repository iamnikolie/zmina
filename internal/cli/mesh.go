package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/ledger"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/orgops"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
)

// This node in the mesh: its directory, its crews by the names other nodes use, its peers, the transport and the lines that cross.

// CrewLineStore is where the crew keeps the lines that cross to other crews.
func CrewLineStore(c *crew.Crew) message.CrewLineStore {
	return message.CrewLineStore{Dir: filepath.Join(c.StateDir(), "crewlines")}
}

// AcrossFrom is where a line or a task request to a role on another node goes from: this node, the role's node, the
// crew's name (here and there alike) and the calling role.
type AcrossFrom struct {
	Me              *mesh.Node
	Node, Key, From string
}

// FarIDRe is <node>/<id>: a node's name, a slash, and the rest.
var FarIDRe = regexp.MustCompile(`^([^/\s]+)/(\S+)$`)

// FarRef is a task or an ask named on another node of the crew: <node>/T-<n>, <node>/A-<n>. here says the node is this one: id is
// then the local one.
type FarRef struct {
	Node, ID string
	Here     bool
}

// FarNumRe is the number of a far id.
var FarNumRe = regexp.MustCompile(`^[0-9]{1,9}$`)

// FarID reads id as <node>/<prefix><n> (T- or A-): ok is false for an id with no node, which is this node's as before. A node the
// crew file does not list is refused.
func (a *App) FarID(id, prefix string) (FarRef, bool, error) {
	m := FarIDRe.FindStringSubmatch(strings.TrimSpace(id))
	if m == nil {
		return FarRef{}, false, nil
	}

	c, err := crew.Load(a.CrewPath())
	if err != nil {
		return FarRef{}, false, err
	}

	local := task.Normalize(m[2])
	if prefix == "A-" {
		local = asks.Normalize(m[2])
	}

	if !strings.HasPrefix(local, prefix) || !FarNumRe.MatchString(strings.TrimPrefix(local, prefix)) {
		return FarRef{}, false, fmt.Errorf("%s: an id on another node is <node>/%s<n>", id, prefix)
	}

	switch {
	case !c.Spread():
		return FarRef{}, false, fmt.Errorf("%s: this crew file declares no nodes:, so nothing of it is kept on another node", id)
	case !c.HasNode(m[1]):
		return FarRef{}, false, fmt.Errorf("%s: %s is not one of nodes: (%s)", id, m[1], strings.Join(c.NodeNames(), ", "))
	}

	return FarRef{Node: m[1], ID: local, Here: m[1] == c.Here}, true, nil
}

// OwnRoleTarget reads <crew>/<role> or <node>/<crew>/<role> that names this crew: the role when no node is named, or the node
// named is this one and the role is placed here; else <role>@<node>, which send and task new carry to that node's copy, and CopyAt
// refuses when the role is not placed there. A node named is never dropped: a line for this node's copy of a role placed only
// elsewhere is refused, not sent to the other node. ok is false for any other address.
func (a *App) OwnRoleTarget(s *shift.Shift, arg string) (string, bool) {
	t, err := orgops.ParseTarget(arg)
	if err != nil || t.Crew != a.CrewKey() {
		return "", false
	}

	if t.Node == "" {
		return t.Role, true
	}

	here := t.Node == s.Crew.Here
	if me, err := localnode.Open(); err == nil && t.Node == me.Name {
		here = true
	}

	// This node, by its name in the crew file or the mesh's: the bare role only while the file places it here.
	if here {
		if r, err := s.Role(t.Role); err == nil && s.Crew.PlacedHere(r) {
			return t.Role, true
		}

		if s.Crew.Here != "" {
			return t.Role + "@" + s.Crew.Here, true
		}
	}

	return t.Role + "@" + t.Node, true
}

// CheckTaskRequest checks a task request as both ends do: something asked, criteria that clean, a worktree only with a repo,
// and the repo named as the crew there names it, never a path. criteria are set on p cleaned.
func CheckTaskRequest(p *mesh.TaskRequest, criteria []string) error {
	if strings.TrimSpace(p.Asked) == "" {
		return errors.New("nothing asked")
	}

	clean, err := task.CleanCriteria(criteria)
	if err != nil {
		return err
	}

	p.Criteria = clean

	if p.Worktree && p.Repo == "" {
		return errors.New("a worktree needs a repo")
	}

	if p.Repo != "" {
		return ledger.RepoName(p.Repo)
	}

	return nil
}
