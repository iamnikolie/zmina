package cli

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/spf13/cobra"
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
// AttachLine is the line zmina <org> <crew> [role] runs: attach to the role, the crew's dispatcher when none is named, on
// the node the crew places it. A role placed here is this crew's attach; one placed on another node, or a crew that is
// not on this node at all but on the one node its organization binds it to, is attach <node>/<crew>, over ssh -t.
func (n NameIndex) AttachLine(paths map[string][]string, hit NameHit) ([]string, error) {
	files := paths[hit.Crew]
	if len(files) > 1 {
		return nil, TwoCrews(hit.Crew, files)
	}

	if len(files) == 0 {
		// The far crew names its own dispatcher: its file is not here to say which role that is.
		role := cmp.Or(hit.Role, "--dispatcher")

		nodes := n.NodesOf(hit.Org, hit.Crew)
		if len(nodes) == 0 {
			return nil, fmt.Errorf("crew %s of organization %s is not on this node, and the organization binds it to no node", hit.Crew, hit.Org)
		}

		if len(nodes) > 1 {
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
		return append(CrewWords(path, hit.Crew), "attach", role), nil
	}

	// The far node knows the main crew by its mesh key, default, never by this node's call word for it.
	key := hit.Crew
	if path == crew.ExpandHome("~/.zmina/crew.yaml") {
		key = "default"
	}

	return []string{"attach", cmp.Or(c.PlacementOf(r), c.Home) + "/" + key, role}, nil
}

// NodesOf are the nodes organization o binds crew c to.
func (n NameIndex) NodesOf(o, c string) []string {
	for _, d := range n.Orgs {
		if d.Name == o {
			return d.Crews[c].Nodes
		}
	}

	return nil
}

// Read fills in the crews under ~/.zmina and the declarations the owner signed that this node holds; it returns the
// crews' files by name, two for default when ~/.zmina/crew.yaml and ~/.zmina/default/crew.yaml are both there. The
// main crew's call word names its file too, as a crew in ~/.zmina/<call>/ would be named (two files when one is).
func (n *NameIndex) Read() map[string][]string {
	paths := map[string][]string{}
	add := func(key, path string) {
		if paths[key] == nil {
			n.Crews = append(n.Crews, key)
		}

		paths[key] = append(paths[key], path)
	}

	for _, c := range LocalCrews("") {
		add(c.Key, c.Path)
	}

	main := crew.ExpandHome("~/.zmina/crew.yaml")
	if slices.Contains(paths["default"], main) {
		if c, err := crew.Load(main); err == nil && c.Call != "" && !slices.Contains(paths[c.Call], main) {
			n.Call = c.Call
			add(c.Call, main)
		}
	}

	if me, err := mesh.Open(MeshDir()); err == nil {
		store := OrgStore()
		held, _ := store.Names()

		for _, o := range held {
			if d, err := store.Load(o, me.Owner); err == nil {
				n.Orgs = append(n.Orgs, d)
			}
		}
	}

	return paths
}

// ReadRoles fills in the roles of each of crews whose one file is here and loads.
func (n *NameIndex) ReadRoles(paths map[string][]string, crews []string) {
	n.Roles = map[string][]string{}

	for _, c := range crews {
		if files := paths[c]; len(files) == 1 {
			if cr, err := crew.Load(files[0]); err == nil {
				n.Roles[c] = cr.Names()
			}
		}
	}
}

// FarCrews are the other nodes' crews named c, as "node1's is node1/c": the ones the peers said they run and the ones
// an organization this node holds binds to another node.
func (n NameIndex) FarCrews(c string) []string {
	me, err := mesh.Open(MeshDir())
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

// NameIndex is what the way in by name knows on this node.
type NameIndex struct {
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

// Resolve reads words, the command line without the program's name. ok is false when the first word names no
// organization or crew, so the line is a command's; an error is a name with a word after it that is not one.
func (n NameIndex) Resolve(words []string) (hit NameHit, ok bool, err error) {
	if len(words) == 0 || n.Command(words[0]) {
		return NameHit{}, false, nil
	}

	orgs := n.OrgMembers()

	members, ok := orgs[words[0]]
	if !ok {
		return NameHit{}, false, nil
	}

	hit.Org, words = words[0], words[1:]
	if len(words) == 0 || IsFlagWord(words[0]) || slices.Contains(OrgViews, words[0]) {
		hit.Rest = RestOf(words)

		return hit, true, nil
	}

	main := slices.Contains(members, hit.Org)

	switch w := words[0]; {
	case n.Command(w):
		if !main {
			return hit, true, fmt.Errorf("organization %s has no crew named %s to run %s in: name one, zmina %s <crew> %s (crews: %s)",
				hit.Org, hit.Org, w, hit.Org, w, strings.Join(Shorts(hit.Org, members), ", "))
		}

		hit.Crew = hit.Org
	case MemberNamed(hit.Org, members, w) != "":
		hit.Crew, words = MemberNamed(hit.Org, members, w), words[1:]
	case main && n.IsRole(hit.Org, w):
		hit.Crew = hit.Org
	default:
		return hit, true, n.Unknown(hit.Org, members, w)
	}

	if len(words) > 0 && !n.Command(words[0]) {
		if !n.IsRole(hit.Crew, words[0]) {
			return hit, true, n.Unknown(hit.Crew, nil, words[0])
		}

		hit.Role, words = words[0], words[1:]
	}

	hit.Rest = RestOf(words)

	return hit, true, nil
}

// Clashes are the words a rule settles another way than a reader could think, one line each, sorted by
// organization: doctor says them.
func (n NameIndex) Clashes() []string {
	var out []string

	// default and the call word name one crew file: its crews' and roles' clashes are said once, under the call word, or
	// under default when the call word is a command's.
	twice := ""
	if n.Call != "" {
		twice = "default"
		if n.Command(n.Call) {
			twice = n.Call
		}
	}

	orgs := n.OrgMembers()
	for _, o := range slices.Sorted(maps.Keys(orgs)) {
		switch {
		case n.Command(o) && o == n.Call:
			out = append(out, fmt.Sprintf("call word %s of the main crew is a command: zmina %s runs the command; zmina default names the crew", o, o))
		case n.Command(o):
			out = append(out, fmt.Sprintf("%s is a command: zmina %s runs it, never organization or crew %s", o, o, o))
		}

		if o == twice {
			continue
		}

		members := orgs[o]
		for _, c := range members {
			short := ShortOf(o, c)
			switch {
			case c != o && n.Command(short):
				out = append(out, fmt.Sprintf("zmina %s %s is the command %s, never crew %s", o, short, short, c))
			case c != o && slices.Contains(OrgViews, short):
				out = append(out, fmt.Sprintf("zmina %s %s is the organization's %s, never crew %s", o, short, short, c))
			}
		}

		for _, c := range members {
			for _, r := range n.Roles[c] {
				switch {
				case n.Command(r):
					out = append(out, fmt.Sprintf("role %s of crew %s is a command: zmina %s runs the command", r, c, strings.Join(NameWords(o, c, r), " ")))
				case c == o && slices.Contains(OrgViews, r):
					out = append(out, fmt.Sprintf("zmina %s %s is the organization's %s, never role %s of crew %s", o, r, r, r, c))
				case c == o && MemberNamed(o, members, r) != "":
					out = append(out, fmt.Sprintf("zmina %s %s is crew %s, never role %s of crew %s", o, r, MemberNamed(o, members, r), r, c))
				}
			}
		}
	}

	for _, c := range n.Crews {
		if slices.ContainsFunc(n.Orgs, func(d org.Declaration) bool { return d.Name == c }) && !n.Member(c) {
			out = append(out, fmt.Sprintf("crew %s is in no organization but has organization %s's name: zmina %s is the organization", c, c, c))
		}
	}

	return out
}

// OrgMembers are the organizations by name, each with its member crews: the declarations', then every crew none lists as an
// organization of one, unless a declaration already has its name.
func (n NameIndex) OrgMembers() map[string][]string {
	out := map[string][]string{}
	for _, d := range n.Orgs {
		out[d.Name] = d.CrewNames()
	}

	for _, c := range n.Crews {
		if _, taken := out[c]; !taken && !n.Member(c) {
			out[c] = []string{c}
		}
	}

	return out
}

// MemberOrg is the organization whose declaration lists crew c, not as its main crew, "" for none: a member's whole name
// names it only after its organization's.
func (n NameIndex) MemberOrg(c string) string {
	for _, d := range n.Orgs {
		if _, ok := d.Crews[c]; ok && d.Name != c {
			return d.Name
		}
	}

	return ""
}

// Member reports whether a declaration lists crew c.
func (n NameIndex) Member(c string) bool {
	return slices.ContainsFunc(n.Orgs, func(d org.Declaration) bool { _, ok := d.Crews[c]; return ok })
}

// Command reports whether w is a Command's word, or a flag: either ends the names.
func (n NameIndex) Command(w string) bool { return IsFlagWord(w) || slices.Contains(n.Commands, w) }

// IsRole reports whether crew c has role w, an instance of it (dev#2) too; any word is one of a crew not read here.
func (n NameIndex) IsRole(c, w string) bool {
	roles, read := n.Roles[c]
	if !read {
		return true
	}

	base, num, inst := strings.Cut(w, "#")

	return slices.Contains(roles, w) || inst && num != "" && strings.Trim(num, "0123456789") == "" && slices.Contains(roles, base)
}

// Unknown is the error for a word after a name that is none of the words that may stand there.
func (n NameIndex) Unknown(name string, members []string, w string) error {
	var known []string

	what := "role"
	if crews := Shorts(name, members); len(crews) > 0 {
		what, known = "crew or role", append(known, "crews: "+strings.Join(crews, ", "))
	}

	if roles, read := n.Roles[name]; read && (members == nil || slices.Contains(members, name)) {
		known = append(known, "roles of "+name+": "+strings.Join(roles, ", "))
	}

	return fmt.Errorf("%s has no %s %q, and zmina no command of that name (%s)", name, what, w, strings.Join(known, "; "))
}

// OrgViews are the words an organization answers itself, across its member crews.
var OrgViews = []string{"asks", "files", "tasks"}

// NameHit is what the words named: an organization, the crew in it to run in ("" for the organization itself), the
// role ("" for none), and the words left over, a command and its arguments or one of orgViews.
type NameHit struct {
	Org, Crew, Role string
	Rest            []string
}

// MemberNamed is the member crew of organization o that word w names, by its short or its whole name, "" for none.
// The main crew is named by no word after the organization: it is the organization's own.
func MemberNamed(o string, members []string, w string) string {
	for _, c := range members {
		if c != o && (c == o+"-"+w || c == w) {
			return c
		}
	}

	return ""
}

// ShortOf is crew c's short in organization o: its name minus "<o>-", its whole name when it does not start so.
func ShortOf(o, c string) string {
	if s, ok := strings.CutPrefix(c, o+"-"); ok && s != "" {
		return s
	}

	return c
}

// Shorts are the Shorts of the member crews but the main one.
func Shorts(o string, members []string) []string {
	var out []string

	for _, c := range members {
		if c != o {
			out = append(out, ShortOf(o, c))
		}
	}

	return out
}

// NameWords are the words that name role r of crew c in organization o.
func NameWords(o, c, r string) []string {
	if c == o {
		return []string{o, r}
	}

	return []string{o, ShortOf(o, c), r}
}

// RestOf is the words left over, nil for none.
func RestOf(words []string) []string {
	if len(words) == 0 {
		return nil
	}

	return words
}

// IsFlagWord reports whether a word on the command line is a flag.
func IsFlagWord(w string) bool { return strings.HasPrefix(w, "-") }

// TwoCrews is the refusal of a name two crew files here carry.
func TwoCrews(name string, files []string) error {
	return fmt.Errorf("two crews are named %s here, %s: name one with --crew <file>", name, strings.Join(files, " and "))
}

// CrewWords are the words that run a command in crew key, whose file is path: the default crew by its file.
func CrewWords(path, key string) []string {
	if path == crew.ExpandHome("~/.zmina/crew.yaml") {
		return []string{"--crew", path}
	}

	return []string{"--config", key}
}

// CommandWords are every top-level command name and alias, hidden ones too, and the ones cobra adds as it runs.
func CommandWords(root *cobra.Command) []string {
	out := []string{"help", "completion", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd}
	for _, c := range root.Commands() {
		out = append(append(out, c.Name()), c.Aliases...)
	}

	return out
}

// CheckNames is doctor's look at the names: each word the way in by name reads otherwise than a reader could think.
func CheckNames(root *cobra.Command, add func(name, level, format string, args ...any)) {
	n := NameIndex{Commands: CommandWords(root)}
	paths := n.Read()
	n.ReadRoles(paths, n.Crews)

	clashes := n.Clashes()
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
		if far := n.FarCrews(n.Call); len(far) > 0 {
			add("names", "ok", "%s here is the main crew; %s", n.Call, strings.Join(far, ", "))
		}
	}
}

// AliasNoticeEvery is how often an old name says what it is now, per crew and name.
const AliasNoticeEvery = 24 * time.Hour

// OldNameNotice says `zmina <old> is now zmina <to>` on the error stream for the old name cmd, at most once a day for each
// crew and name and never on a hook's or the ticker's run: an aliasCommand, or an old name that keeps its own run (tell).
func (a *App) OldNameNotice(cmd *cobra.Command, to string) {
	oldPath := strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
	if !AliasQuiet(a.Verb, a.Hook) && a.AliasNoticeDue(oldPath, time.Now()) {
		fmt.Fprintf(a.Err, "zmina %s is now zmina %s\n", oldPath, to)
	}
}

// AliasQuiet reports whether the run an old name made says nothing of the new name: a role's hooks and its bridge (isHookRun,
// as the new command's run set it) and the ticker read no notice.
func AliasQuiet(verb string, hook bool) bool {
	return hook || verb == "tick" || strings.HasSuffix(verb, " tick")
}

// AliasNoticeDue reports whether the old name was not told within aliasNoticeEvery in this crew, and marks it told now: a
// file per name under the crew's noise directory, its time the last notice, checked and set under a lock on the file
// itself, so one file stays per name. A crew file that is not there keeps no mark (nothing is made where there is no crew)
// and tells each time, as does a directory that cannot keep one.
func (a *App) AliasNoticeDue(old string, now time.Time) bool {
	path := a.CrewPath()
	if _, err := os.Stat(path); err != nil {
		return true
	}

	sum := sha256.Sum256([]byte(old))
	mark := filepath.Join(filepath.Dir(path), "noise", "alias", hex.EncodeToString(sum[:8]))

	if fsx.MkdirAll(filepath.Dir(mark), 0o700) != nil {
		return true
	}

	// The lock file an earlier build kept beside the mark.
	_ = os.Remove(mark + ".lock")

	// Runs side by side claim it under the mark's lock: the check and the new time are one step.
	f, err := os.OpenFile(mark, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return true
	}

	defer func() { _ = f.Close() }()

	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX) != nil {
		return true
	}

	// A mark within a day of now, before or after it, was told: a run beside this one may have read a later clock and taken
	// the lock first. One further off either way is old, or a clock gone wrong, and is told again; an empty one was just
	// made and never told.
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 && now.Sub(fi.ModTime()).Abs() < AliasNoticeEvery {
		return false
	}

	if f.Truncate(0) == nil {
		if _, err := f.WriteAt([]byte("told\n"), 0); err == nil {
			_ = os.Chtimes(mark, now, now)
		}
	}

	return true
}
