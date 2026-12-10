package orgops

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/space"
)

// Target is a role of another crew an address names: <crew>/<role>, or <node>/<crew>/<role>.
type Target struct{ Node, Crew, Role string }

// String is the target as <crew>/<role>.
func (t Target) String() string { return t.Crew + "/" + t.Role }

// ParseTarget reads arg as a role of another crew: <crew>/<role>, or <node>/<crew>/<role>.
func ParseTarget(arg string) (Target, error) {
	var t Target

	parts := strings.Split(arg, "/")

	switch len(parts) {
	case 2:
		t.Crew, t.Role = parts[0], parts[1]
	case 3:
		t.Node, t.Crew, t.Role = parts[0], parts[1], parts[2]
		if !mesh.ValidName(t.Node) {
			return t, fmt.Errorf("%q: another crew's role is <crew>/<role>, or <node>/<crew>/<role>", arg)
		}
	default:
		return t, fmt.Errorf("%q: another crew's role is <crew>/<role>, or <node>/<crew>/<role>", arg)
	}

	if !org.ValidName(t.Crew) || t.Role == "" {
		return t, fmt.Errorf("%q: another crew's role is <crew>/<role>, or <node>/<crew>/<role>", arg)
	}

	return t, nil
}

// TargetNode is the node a target names, or the one node the declaration binds its crew to; never the first of several.
func TargetNode(d org.Declaration, t Target) (string, error) {
	c, ok := d.Crews[t.Crew]
	if !ok {
		return "", fmt.Errorf("organization %s rev %d does not list crew %s (crews: %s)", d.Name, d.Rev, t.Crew,
			strings.Join(d.CrewNames(), ", "))
	}

	switch {
	case t.Node != "" && !slices.Contains(c.Nodes, t.Node):
		return "", fmt.Errorf("organization %s rev %d binds crew %s to %s, not to node %s", d.Name, d.Rev, t.Crew,
			strings.Join(c.Nodes, ", "), t.Node)
	case t.Node != "":
		return t.Node, nil
	case len(c.Nodes) != 1:
		named := make([]string, 0, len(c.Nodes))
		for _, n := range c.Nodes {
			named = append(named, n+"/"+t.String())
		}

		return "", fmt.Errorf("organization %s rev %d binds crew %s to %s: name the node, %s", d.Name, d.Rev, t.Crew,
			strings.Join(c.Nodes, ", "), strings.Join(named, " or "))
	}

	return c.Nodes[0], nil
}

// RoleHere says why role of crew key (s is its shift) does not take a line from another crew's role on node here: no
// such role, its dispatcher (reached by zmina tell), or a role placed on another node. "" when it does.
func RoleHere(s *shift.Shift, key, role, here string) string {

	tr, err := s.Role(role)

	switch {
	case err != nil:
		return fmt.Sprintf("no role %s in crew %s on %s", role, key, here)
	case tr.Name == s.Crew.Dispatcher:
		return fmt.Sprintf("%s is crew %s's dispatcher: a line from another crew goes to it by zmina send %s, not to a role", role, key,
			key)
	case !s.Crew.PlacedHere(tr):
		return fmt.Sprintf("%s is placed on %s, not on %s: a line for it is not carried on", role, s.Crew.WhereIs(tr), here)
	}

	return ""
}

// LineWait is the evidence the rule reads on node me for a line written under rev of organization name and bound for
// node dest: the declaration this node holds of it, or why the line waits. It waits when the line names no
// organization (a record from before lines carried one), when this node holds no declaration of it or one that does not
// read, when that declaration is older than the line's rev or a rev a peer told, or, for another node, when a rev newer
// than the line's is known here and dest has not told it holds one as new. A dest that told a rev as new as any known
// here reads the line on that rev itself, so the line goes to it even while this node's own is behind.
func LineWait(me *mesh.Node, name string, rev int64, dest string) (org.Declaration, string) {
	if name == "" || rev < 1 {
		return org.Declaration{}, "it carries no organization and rev of its own (written before a line between crews did), so " +
			"nothing decides on it: it is held; write it again"
	}

	d, err := Store().Load(name, me.Owner)

	held := int64(0)
	if err == nil {
		held = d.Rev
	}

	told, by := orgToldNewest(me, name)
	known := max(held, told, rev)

	switch {
	case err != nil && !errors.Is(err, org.ErrNone):
		return d, fmt.Sprintf("this node's declaration of organization %s does not read, so a line between its crews waits "+
			"until it does: %v", name, err)
	case err == nil && dest != me.Name && orgToldBy(me, name, dest) >= known:
		return d, ""
	case held < known && told == known:
		return d, orgWaitWords(by, told, name, me.Name, held)
	case held < known:
		return d, fmt.Sprintf("the line was written under rev %d of organization %s and %s holds %s: it waits until the "+
			"owner's push brings that rev here (zmina org push %s --org %s)", rev, name, me.Name, orgRevWord(held), me.Name, name)
	case dest != me.Name && held > rev:
		return d, fmt.Sprintf("rev %d of organization %s is newer than rev %d the line was written under, and %s told %s: it "+
			"waits until %s holds rev %d (zmina org push %s --org %s)", held, name, rev, dest, orgRevWord(orgToldBy(me, name, dest)),
			dest, held, dest, name)
	}

	return d, ""
}

// orgWaitWords is why a line between the crews of organization name waits on node here, which holds rev held: peer by
// told rev, a newer one.
func orgWaitWords(by string, rev int64, name, here string, held int64) string {
	return fmt.Sprintf("%s told rev %d of organization %s and %s holds %s: a line between its crews waits until the owner's push "+
		"brings that rev here (zmina org push %s --org %s)", by, rev, name, here, orgRevWord(held), here, name)
}

// orgToldNewest is the newest rev of organization name a peer told this node in its last session with it (signed under
// org_v1), and the first peer that told it; 0 and "" when none told one. Any peer's word counts, the writer's node, a
// relay or another member's: each proves an older rev stale.
func orgToldNewest(me *mesh.Node, name string) (int64, string) {
	book, _ := me.Peers()
	newest, by := int64(0), ""

	for _, p := range book {
		if p.OrgV1 && p.RevOf(name) > newest {
			newest, by = p.RevOf(name), p.Name
		}
	}

	return newest, by
}

// orgToldBy is the rev of organization name node told this node in its last session with it under org_v1; 0 for none.
func orgToldBy(me *mesh.Node, name, node string) int64 {
	book, _ := me.Peers()

	for _, p := range book {
		if p.Name == node && p.OrgV1 {
			return p.RevOf(name)
		}
	}

	return 0
}

// orgRevWord is a rev a node holds, as a line says it: none when it holds no declaration.
func orgRevWord(rev int64) string {
	if rev == 0 {
		return "none"
	}

	return fmt.Sprintf("rev %d", rev)
}

// SpaceRefs are the files of the space the text of a line written under organization name names; or why it is not
// handed over or taken: a reference that does not read, a file of another organization's space, a revision not whole.
func SpaceRefs(text, name string) ([]space.Ref, string) {
	refs, err := space.ParseRefs(text)
	if err != nil {
		return nil, "it names a file of the shared space that does not read: " + err.Error()
	}

	for _, r := range refs {
		switch {
		case r.Org != name:
			return nil, fmt.Sprintf("it names %s, a file of organization %s's space, and was written under organization %s: "+
				"one organization's line names nothing of another's", r, r.Org, name)
		case !r.Full():
			return nil, fmt.Sprintf("it names %s by a prefix of its revision, which its writer's node makes whole: it was not "+
				"sent by zmina send", r)
		}
	}

	return refs, ""
}

// SpaceNames are the files of the space a line taken names, as its record keeps them; the take checked them
// (orgLineRefusal).
func SpaceNames(p mesh.CrewLine) []string {
	refs, _ := SpaceRefs(p.Text, p.Org)

	out := make([]string, 0, len(refs))
	for _, r := range refs {
		out = append(out, r.String())
	}

	return out
}
