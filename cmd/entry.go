package cmd

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/iamnikolie/zmina/internal/org"
)

// The way in by name: zmina <org> [<crew-short>] [role] [command ...]. This file is the rule that reads the words
// against what the node knows; it reads no file and runs nothing.
//
// An organization is named by its declaration. A crew under ~/.zmina that no declaration lists is an organization of
// one, named as the crew. The crew named as its organization is the organization's main crew. A member crew is named
// by its short, its name minus "<org>-" (or by its whole name). The clashes, in the order they are settled:
//
//   - a command name beats an organization, a crew or a role word, wherever it stands;
//   - an organization's own words (tasks, files, asks) come right after its name, before its crews' shorts and roles;
//   - a crew short beats a role of the main crew;
//   - an organization beats a crew of its name that it does not list.
//
// A word that is none of these after an organization or a crew is an error; a first word that names nothing is left
// to cobra, which suggests the command meant.

// orgViews are the words an organization answers itself, across its member crews.
var orgViews = []string{"asks", "files", "tasks"}

// nameIndex is what the way in by name knows on this node.
type nameIndex struct {
	// Crews are the crews under ~/.zmina, by their directory's name.
	Crews []string
	// Orgs are the declarations this node holds.
	Orgs []org.Declaration
	// Roles are the role keys of each crew this node can read. A crew it cannot (one on another node) takes any word
	// that is not a command as a role: the node that runs it says whether it has one.
	Roles map[string][]string
	// Commands are every top-level command name and alias, hidden ones too.
	Commands []string
	// Call is the main crew's call word (crew file call:), one of Crews; "" for none. It is typing on this node only.
	Call string
}

// nameHit is what the words named: an organization, the crew in it to run in ("" for the organization itself), the
// role ("" for none), and the words left over, a command and its arguments or one of orgViews.
type nameHit struct {
	Org, Crew, Role string
	Rest            []string
}

// resolve reads words, the command line without the program's name. ok is false when the first word names no
// organization or crew, so the line is a command's; an error is a name with a word after it that is not one.
func (n nameIndex) resolve(words []string) (hit nameHit, ok bool, err error) {
	if len(words) == 0 || n.command(words[0]) {
		return nameHit{}, false, nil
	}

	orgs := n.orgs()

	members, ok := orgs[words[0]]
	if !ok {
		return nameHit{}, false, nil
	}

	hit.Org, words = words[0], words[1:]
	if len(words) == 0 || isFlagWord(words[0]) || slices.Contains(orgViews, words[0]) {
		hit.Rest = restOf(words)

		return hit, true, nil
	}

	main := slices.Contains(members, hit.Org)

	switch w := words[0]; {
	case n.command(w):
		if !main {
			return hit, true, fmt.Errorf("organization %s has no crew named %s to run %s in: name one, zmina %s <crew> %s (crews: %s)",
				hit.Org, hit.Org, w, hit.Org, w, strings.Join(shorts(hit.Org, members), ", "))
		}

		hit.Crew = hit.Org
	case memberNamed(hit.Org, members, w) != "":
		hit.Crew, words = memberNamed(hit.Org, members, w), words[1:]
	case main && n.isRole(hit.Org, w):
		hit.Crew = hit.Org
	default:
		return hit, true, n.unknown(hit.Org, members, w)
	}

	if len(words) > 0 && !n.command(words[0]) {
		if !n.isRole(hit.Crew, words[0]) {
			return hit, true, n.unknown(hit.Crew, nil, words[0])
		}

		hit.Role, words = words[0], words[1:]
	}

	hit.Rest = restOf(words)

	return hit, true, nil
}

// clashes are the words a rule settles another way than a reader could think, one line each, sorted by
// organization: doctor says them.
func (n nameIndex) clashes() []string {
	var out []string

	// default and the call word name one crew file: its crews' and roles' clashes are said once, under the call word, or
	// under default when the call word is a command's.
	twice := ""
	if n.Call != "" {
		twice = "default"
		if n.command(n.Call) {
			twice = n.Call
		}
	}

	orgs := n.orgs()
	for _, o := range slices.Sorted(maps.Keys(orgs)) {
		switch {
		case n.command(o) && o == n.Call:
			out = append(out, fmt.Sprintf("call word %s of the main crew is a command: zmina %s runs the command; zmina default names the crew", o, o))
		case n.command(o):
			out = append(out, fmt.Sprintf("%s is a command: zmina %s runs it, never organization or crew %s", o, o, o))
		}

		if o == twice {
			continue
		}

		members := orgs[o]
		for _, c := range members {
			short := shortOf(o, c)
			switch {
			case c != o && n.command(short):
				out = append(out, fmt.Sprintf("zmina %s %s is the command %s, never crew %s", o, short, short, c))
			case c != o && slices.Contains(orgViews, short):
				out = append(out, fmt.Sprintf("zmina %s %s is the organization's %s, never crew %s", o, short, short, c))
			}
		}

		for _, c := range members {
			for _, r := range n.Roles[c] {
				switch {
				case n.command(r):
					out = append(out, fmt.Sprintf("role %s of crew %s is a command: zmina %s runs the command", r, c, strings.Join(nameWords(o, c, r), " ")))
				case c == o && slices.Contains(orgViews, r):
					out = append(out, fmt.Sprintf("zmina %s %s is the organization's %s, never role %s of crew %s", o, r, r, r, c))
				case c == o && memberNamed(o, members, r) != "":
					out = append(out, fmt.Sprintf("zmina %s %s is crew %s, never role %s of crew %s", o, r, memberNamed(o, members, r), r, c))
				}
			}
		}
	}

	for _, c := range n.Crews {
		if slices.ContainsFunc(n.Orgs, func(d org.Declaration) bool { return d.Name == c }) && !n.member(c) {
			out = append(out, fmt.Sprintf("crew %s is in no organization but has organization %s's name: zmina %s is the organization", c, c, c))
		}
	}

	return out
}

// orgs are the organizations by name, each with its member crews: the declarations', then every crew none lists as an
// organization of one, unless a declaration already has its name.
func (n nameIndex) orgs() map[string][]string {
	out := map[string][]string{}
	for _, d := range n.Orgs {
		out[d.Name] = d.CrewNames()
	}

	for _, c := range n.Crews {
		if _, taken := out[c]; !taken && !n.member(c) {
			out[c] = []string{c}
		}
	}

	return out
}

// memberOrg is the organization whose declaration lists crew c, not as its main crew, "" for none: a member's whole name
// names it only after its organization's.
func (n nameIndex) memberOrg(c string) string {
	for _, d := range n.Orgs {
		if _, ok := d.Crews[c]; ok && d.Name != c {
			return d.Name
		}
	}

	return ""
}

// member reports whether a declaration lists crew c.
func (n nameIndex) member(c string) bool {
	return slices.ContainsFunc(n.Orgs, func(d org.Declaration) bool { _, ok := d.Crews[c]; return ok })
}

// command reports whether w is a command's word, or a flag: either ends the names.
func (n nameIndex) command(w string) bool { return isFlagWord(w) || slices.Contains(n.Commands, w) }

// isRole reports whether crew c has role w, an instance of it (dev#2) too; any word is one of a crew not read here.
func (n nameIndex) isRole(c, w string) bool {
	roles, read := n.Roles[c]
	if !read {
		return true
	}

	base, num, inst := strings.Cut(w, "#")

	return slices.Contains(roles, w) || inst && num != "" && strings.Trim(num, "0123456789") == "" && slices.Contains(roles, base)
}

// unknown is the error for a word after a name that is none of the words that may stand there.
func (n nameIndex) unknown(name string, members []string, w string) error {
	var known []string

	what := "role"
	if crews := shorts(name, members); len(crews) > 0 {
		what, known = "crew or role", append(known, "crews: "+strings.Join(crews, ", "))
	}

	if roles, read := n.Roles[name]; read && (members == nil || slices.Contains(members, name)) {
		known = append(known, "roles of "+name+": "+strings.Join(roles, ", "))
	}

	return fmt.Errorf("%s has no %s %q, and zmina no command of that name (%s)", name, what, w, strings.Join(known, "; "))
}

// memberNamed is the member crew of organization o that word w names, by its short or its whole name, "" for none.
// The main crew is named by no word after the organization: it is the organization's own.
func memberNamed(o string, members []string, w string) string {
	for _, c := range members {
		if c != o && (c == o+"-"+w || c == w) {
			return c
		}
	}

	return ""
}

// shortOf is crew c's short in organization o: its name minus "<o>-", its whole name when it does not start so.
func shortOf(o, c string) string {
	if s, ok := strings.CutPrefix(c, o+"-"); ok && s != "" {
		return s
	}

	return c
}

// shorts are the shorts of the member crews but the main one.
func shorts(o string, members []string) []string {
	var out []string

	for _, c := range members {
		if c != o {
			out = append(out, shortOf(o, c))
		}
	}

	return out
}

// nameWords are the words that name role r of crew c in organization o.
func nameWords(o, c, r string) []string {
	if c == o {
		return []string{o, r}
	}

	return []string{o, shortOf(o, c), r}
}

// restOf is the words left over, nil for none.
func restOf(words []string) []string {
	if len(words) == 0 {
		return nil
	}

	return words
}

func isFlagWord(w string) bool { return strings.HasPrefix(w, "-") }
