package cmd

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
)

// byName is the command line a line that starts with a name runs: zmina acme office todo is zmina --config acme-office
// todo, and zmina acme office alex attaches to alex where the crew places it (attachLine). A line whose first word is a
// command or names nothing is itself, so cobra runs it or suggests the command meant.
func byName(root *cobra.Command, args []string) ([]string, error) {
	n := names{Commands: commandWords(root)}
	if len(args) == 0 || n.command(args[0]) {
		return args, nil
	}

	paths := n.read()
	n.readRoles(paths, n.orgs()[args[0]])

	hit, ok, err := n.resolve(args)

	switch {
	case err != nil:
		return nil, err
	case !ok:
		return args, nil
	case hit.Crew == "" && (len(hit.Rest) == 0 || isFlagWord(hit.Rest[0])):
		return append([]string{"org", "overview", hit.Org}, hit.Rest...), nil
	case hit.Crew == "":
		return nil, fmt.Errorf("zmina %s: an organization's lists are not here yet; zmina %s shows it at a glance, zmina %s [<crew>] [<role>] attaches, zmina %s [<crew>] <command> runs it in that crew",
			strings.Join(args, " "), hit.Org, hit.Org, hit.Org)
	case hit.Role != "" && len(hit.Rest) > 0:
		return nil, fmt.Errorf("zmina %s: a role after a name attaches to it, so nothing goes after it; a command goes right after the crew: zmina %s",
			strings.Join(args, " "), strings.Join(nameWords(hit.Org, hit.Crew, strings.Join(hit.Rest, " ")), " "))
	case len(hit.Rest) == 0:
		return n.attachLine(paths, hit)
	}

	switch files := paths[hit.Crew]; {
	case len(files) == 0:
		return nil, fmt.Errorf("crew %s of organization %s is not on this node: run the command on the node it is on", hit.Crew, hit.Org)
	case len(files) > 1:
		return nil, twoCrews(hit.Crew, files)
	}

	return append(crewWords(paths[hit.Crew][0], hit.Crew), hit.Rest...), nil
}

// twoCrews is the refusal of a name two crew files here carry.
func twoCrews(name string, files []string) error {
	return fmt.Errorf("two crews are named %s here, %s: name one with --crew <file>", name, strings.Join(files, " and "))
}

// attachLine is the line zmina <org> <crew> [role] runs: attach to the role, the crew's dispatcher when none is named, on
// the node the crew places it. A role placed here is this crew's attach; one placed on another node, or a crew that is
// not on this node at all but on the one node its organization binds it to, is attach <node>/<crew>, over ssh -t.
func (n names) attachLine(paths map[string][]string, hit nameHit) ([]string, error) {
	files := paths[hit.Crew]
	if len(files) > 1 {
		return nil, twoCrews(hit.Crew, files)
	}

	if len(files) == 0 {
		// The far crew names its own dispatcher: its file is not here to say which role that is.
		role := cmp.Or(hit.Role, "--dispatcher")

		nodes := n.nodesOf(hit.Org, hit.Crew)
		if len(nodes) != 1 {
			return nil, fmt.Errorf("crew %s of organization %s is not on this node but on %s: name the node, zmina attach <node>/%s %s",
				hit.Crew, hit.Org, strings.Join(nodes, ", "), hit.Crew, role)
		}

		return []string{"attach", nodes[0] + "/" + hit.Crew, role}, nil
	}

	path := files[0]

	c, err := crew.Load(path)
	if err != nil {
		return nil, err
	}

	role := cmp.Or(hit.Role, c.Dispatcher)
	base, _, _ := strings.Cut(role, "#") // a copy runs where its role is placed

	r, err := c.Role(base)
	if err != nil {
		return nil, err
	}

	if c.PlacedHere(r) {
		return append(crewWords(path, hit.Crew), "attach", role), nil
	}

	return []string{"attach", cmp.Or(c.PlacementOf(r), c.Home) + "/" + hit.Crew, role}, nil
}

// crewWords are the words that run a command in crew key, whose file is path: the default crew by its file.
func crewWords(path, key string) []string {
	if path == crew.ExpandHome("~/.zmina/crew.yaml") {
		return []string{"--crew", path}
	}

	return []string{"--config", key}
}

// nodesOf are the nodes organization o binds crew c to.
func (n names) nodesOf(o, c string) []string {
	for _, d := range n.Orgs {
		if d.Name == o {
			return d.Crews[c].Nodes
		}
	}

	return nil
}

// read fills in the crews under ~/.zmina and the declarations the owner signed that this node holds; it returns the
// crews' files by name, two for default when ~/.zmina/crew.yaml and ~/.zmina/default/crew.yaml are both there. The
// main crew's call word names its file too, as a crew in ~/.zmina/<call>/ would be named (two files when one is).
func (n *names) read() map[string][]string {
	paths := map[string][]string{}
	add := func(key, path string) {
		if paths[key] == nil {
			n.Crews = append(n.Crews, key)
		}

		paths[key] = append(paths[key], path)
	}

	for _, c := range uiCrews("") {
		add(c.Key, c.Path)
	}

	main := crew.ExpandHome("~/.zmina/crew.yaml")
	if slices.Contains(paths["default"], main) {
		if c, err := crew.Load(main); err == nil && c.Call != "" && !slices.Contains(paths[c.Call], main) {
			n.Call = c.Call
			add(c.Call, main)
		}
	}

	if me, err := mesh.Open(meshDir()); err == nil {
		store := orgStore()
		held, _ := store.Names()

		for _, o := range held {
			if d, err := store.Load(o, me.Owner); err == nil {
				n.Orgs = append(n.Orgs, d)
			}
		}
	}

	return paths
}

// readRoles fills in the roles of each of crews whose one file is here and loads.
func (n *names) readRoles(paths map[string][]string, crews []string) {
	n.Roles = map[string][]string{}

	for _, c := range crews {
		if files := paths[c]; len(files) == 1 {
			if cr, err := crew.Load(files[0]); err == nil {
				n.Roles[c] = cr.Names()
			}
		}
	}
}

// commandWords are every top-level command name and alias, hidden ones too, and the ones cobra adds as it runs.
func commandWords(root *cobra.Command) []string {
	out := []string{"help", "completion", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd}
	for _, c := range root.Commands() {
		out = append(append(out, c.Name()), c.Aliases...)
	}

	return out
}

// nameLine is the names to type that zmina --help shows first: each organization with its crews' shorts, a lone crew as
// itself; "" when this node has none. A name a command shadows is not one to type: doctor says it.
func nameLine(root *cobra.Command) string {
	n := names{Commands: commandWords(root)}
	n.read()

	orgs := n.orgs()

	var words []string

	for _, o := range slices.Sorted(maps.Keys(orgs)) {
		if n.command(o) || o == "default" && n.Call != "" { // default still names the main crew, unlisted
			continue
		}

		if s := shorts(o, orgs[o]); len(s) > 0 {
			o += " (" + strings.Join(s, ", ") + ")"
		}

		words = append(words, o)
	}

	if len(words) == 0 {
		return ""
	}

	return "Names to type, zmina <name> [<crew>] [<role> | <command>]: " + strings.Join(words, " · ")
}

// checkNames is doctor's look at the names: each word the way in by name reads otherwise than a reader could think.
func checkNames(root *cobra.Command, add func(name, level, format string, args ...any)) {
	n := names{Commands: commandWords(root)}
	paths := n.read()
	n.readRoles(paths, n.Crews)

	clashes := n.clashes()
	for _, c := range n.Crews {
		if files := paths[c]; len(files) > 1 {
			clashes = append(clashes, fmt.Sprintf("two crews are named %s, %s: zmina %s runs in neither", c, strings.Join(files, " and "), c))
		}
	}

	for _, c := range clashes {
		add("names", "warn", "%s", c)
	}

	if len(clashes) == 0 {
		add("names", "ok", "no organization, crew or role word is read two ways")
	}

	if n.Call != "" {
		if far := n.farCrews(n.Call); len(far) > 0 {
			add("names", "ok", "%s here is the main crew; %s", n.Call, strings.Join(far, ", "))
		}
	}
}

// farCrews are the other nodes' crews named c, as "node1's is node1/c": the ones the peers said they run and the ones
// an organization this node holds binds to another node.
func (n names) farCrews(c string) []string {
	me, err := mesh.Open(meshDir())
	if err != nil {
		return nil
	}

	var nodes []string

	peers, _ := me.Peers()
	for _, p := range peers {
		if slices.ContainsFunc(p.Crews, func(h mesh.CrewHealth) bool { return h.Crew == c }) {
			nodes = append(nodes, p.Name)
		}
	}

	for _, d := range n.Orgs {
		nodes = append(nodes, d.Crews[c].Nodes...)
	}

	slices.Sort(nodes)

	var out []string

	for _, node := range slices.Compact(nodes) {
		if node != me.Name {
			out = append(out, fmt.Sprintf("%s's is %s/%s", node, node, c))
		}
	}

	return out
}
