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
// todo, zmina acme office alex peek is zmina --config acme-office peek alex (roleLine), and zmina acme office alex
// attaches to alex where the crew places it (attachLine). A line whose first word is a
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
	case len(hit.Rest) == 0 || hit.Role != "" && slices.Equal(hit.Rest, []string{"attach"}):
		return n.attachLine(paths, hit)
	case hit.Role != "":
		if hit.Rest, err = roleLine(root, hit); err != nil {
			return nil, err
		}
	}

	switch files := paths[hit.Crew]; {
	case len(files) == 0:
		return nil, fmt.Errorf("crew %s of organization %s is not on this node: run the command on the node it is on", hit.Crew, hit.Org)
	case len(files) > 1:
		return nil, twoCrews(hit.Crew, files)
	}

	return append(crewWords(paths[hit.Crew][0], hit.Crew), hit.Rest...), nil
}

// roleTakers are the commands a role after a name goes to, by their path under zmina: as the first argument after the
// command's words (roleArg) or as --role at the end (roleFlag). Any other command after a role is refused, naming the
// line without it. TestRoleTakersTakeARole pins each to a command that takes a role so.
var roleTakers = map[string]roleTake{
	"attach": roleArg, "peek": roleArg, "send": roleArg, "keys": roleArg, "restart": roleArg, "up": roleArg,
	"down": roleArg, "explain": roleArg, "choose": roleArg, "sleep": roleArg, "task new": roleArg,
	"log": roleFlag, "usage": roleFlag, "lines": roleFlag,
}

// roleTake is where a command takes the role a name line puts before it.
type roleTake int

const (
	roleArg roleTake = iota + 1
	roleFlag
)

// roleLine is hit's command line with its role where the command takes one: zmina acme office alex peek is peek alex,
// zmina acme office alex log is log --role alex. A flag before the command is refused; a first word that is no command
// is left as it is, for cobra to name the command meant (it runs nothing then).
func roleLine(root *cobra.Command, hit nameHit) ([]string, error) {
	rest := hit.Rest

	c, n := root, 0
	for ; n < len(rest); n++ {
		sub := subcommand(c, rest[n])
		if sub == nil {
			break
		}

		c = sub
	}

	switch {
	case n == 0 && isFlagWord(rest[0]):
		// Cobra would find the command after the flag and run it without the role, a whole crew's stop among them.
		return nil, fmt.Errorf("zmina %s: the command goes right after the role, its flags after the command: zmina %s <command> %s",
			strings.Join(slices.Concat(nameWords(hit.Org, hit.Crew, hit.Role), rest), " "),
			strings.Join(nameWords(hit.Org, hit.Crew, hit.Role), " "), rest[0])
	case n == 0:
		return rest, nil
	}

	path := commandPath(c)

	switch roleTakers[path] {
	case roleArg:
		return slices.Concat(rest[:n], []string{hit.Role}, rest[n:]), nil
	case roleFlag:
		end := slices.Index(rest, "--")
		if end < 0 {
			end = len(rest)
		}

		return slices.Concat(rest[:end], []string{"--role", hit.Role}, rest[end:]), nil
	}

	return nil, fmt.Errorf("%s takes no role: zmina %s", path, strings.Join(nameWords(hit.Org, hit.Crew, strings.Join(rest, " ")), " "))
}

// subcommand is c's command that word w names, by its name or an alias; nil for none.
func subcommand(c *cobra.Command, w string) *cobra.Command {
	for _, s := range c.Commands() {
		if s.Name() == w || s.HasAlias(w) {
			return s
		}
	}

	return nil
}

// commandPath is c's path under the root, its names joined by spaces: "task new".
func commandPath(c *cobra.Command) string {
	var words []string
	for ; c.HasParent(); c = c.Parent() {
		words = append([]string{c.Name()}, words...)
	}

	return strings.Join(words, " ")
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
