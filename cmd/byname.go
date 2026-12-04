package cmd

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
)

// byName is the command line a line that starts with a name runs: zmina acme office todo is zmina --config acme-office
// todo. A line whose first word is a command or names nothing is itself, so cobra runs it or suggests the command meant.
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
	case hit.Crew == "" || hit.Role != "" || len(hit.Rest) == 0:
		return nil, fmt.Errorf("zmina %s: an organization's lists and attaching by name are not here yet; a name and a command run it in that crew: zmina %s [<crew>] <command>",
			strings.Join(args, " "), hit.Org)
	}

	switch files := paths[hit.Crew]; {
	case len(files) == 0:
		return nil, fmt.Errorf("crew %s of organization %s is not on this node: run the command on the node it is on", hit.Crew, hit.Org)
	case len(files) > 1:
		return nil, fmt.Errorf("two crews are named %s here, %s: name one with --crew <file>", hit.Crew, strings.Join(files, " and "))
	}

	if path := paths[hit.Crew][0]; path == crew.ExpandHome("~/.zmina/crew.yaml") {
		return append([]string{"--crew", path}, hit.Rest...), nil
	}

	return append([]string{"--config", hit.Crew}, hit.Rest...), nil
}

// read fills in the crews under ~/.zmina and the declarations the owner signed that this node holds; it returns the
// crews' files by name, two for default when ~/.zmina/crew.yaml and ~/.zmina/default/crew.yaml are both there.
func (n *names) read() map[string][]string {
	paths := map[string][]string{}
	for _, c := range uiCrews("") {
		if paths[c.Key] == nil {
			n.Crews = append(n.Crews, c.Key)
		}

		paths[c.Key] = append(paths[c.Key], c.Path)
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
		if n.command(o) {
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

	return "Names to type, zmina <name> [<crew>] <command>: " + strings.Join(words, " · ")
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
}
