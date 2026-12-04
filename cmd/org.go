package cmd

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/iamnikolie/zmina/internal/space"
)

// orgStore is the organizations' declarations this node holds: ~/.zmina/orgs/<org>/org.json.
func orgStore() org.Store { return org.Store{Dir: crew.ExpandHome("~/.zmina/orgs")} }

func (a *app) orgCommand() *cobra.Command {
	c := &cobra.Command{
		Use:   "org",
		Short: "Organizations: crews whose roles write each other, by the owner's signed declaration (set and push on the owner's node, show anywhere), and their shared space",
	}

	c.AddCommand(a.orgSetCommand(), a.orgShowCommand(), a.orgPushCommand(), a.orgOverviewCommand())
	c.AddCommand(a.orgListCommands()...)
	c.AddCommand(a.spaceCommand())

	return c
}

func (a *app) orgSetCommand() *cobra.Command {
	var (
		home     string
		crews    []string
		drops    []string
		spaceMax string
	)

	c := &cobra.Command{
		Use:   "set <org> [--home <node>] [--member <crew>=<node>[,<node>...]]... [--drop <crew>]...",
		Short: "Declare an organization, or change it as its next rev, signed with the owner's key (owner's hand on the owner's node only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The declaration is what opens one crew's roles to another's: the owner's word, signed with his key. A role of a session
			// on the owner's node has the key's file within reach, and the command in its environment; it is the owner's hand only.
			if err := a.ownerHand("zmina org set"); err != nil {
				return err
			}

			name := args[0]
			if !org.ValidName(name) {
				return fmt.Errorf("organization name %q: use letters, digits, '.', '_' and '-'", name)
			}

			me, err := openNode()
			if err != nil {
				return err
			}

			if !me.HoldsOwnerKey() {
				return errors.New("zmina org set is the owner's: the declaration is signed with owner.key, which only the owner's node holds")
			}

			store := orgStore()

			held, err := store.Load(name, me.Owner)

			fresh := errors.Is(err, os.ErrNotExist)
			if err != nil && !fresh {
				return fmt.Errorf("%w; set nothing over it until it is looked at", err)
			}

			next := org.Declaration{V: org.Version, Name: name, Home: held.Home, Crews: maps.Clone(held.Crews), SpaceMax: held.SpaceMax}
			if next.Crews == nil {
				next.Crews = map[string]org.Crew{}
			}

			if err := applyOrgFlags(&next, home, crews, drops); err != nil {
				return err
			}

			if cmd.Flags().Changed("space-max") {
				if next.SpaceMax, err = parseSpaceMax(spaceMax); err != nil {
					return err
				}
			}

			if fresh && next.Home == "" {
				return errors.New("a new organization names its home node: --home <node>")
			}

			if !fresh && sameDeclaration(held, next) {
				return fmt.Errorf("nothing changes: %s", held.Describe())
			}

			next.Rev = held.Rev + 1

			if err := next.Check(); err != nil {
				return err
			}

			if next.Sig, err = me.OwnerSign(next.Message()); err != nil {
				return err
			}

			if _, err := store.Put(next, me.Owner); err != nil {
				return err
			}

			fmt.Fprintln(a.out, next.Describe())

			if !fresh {
				fmt.Fprintf(a.out, "replaces rev %d on this node; every node of its crews takes it once it is sent there\n", held.Rev)
			}

			a.warnOrgNodes(me, next)
			a.sayOrgHere(me, next)

			return nil
		},
	}

	c.Flags().StringVar(&home, "home", "", "the organization's home node, one of its crews' nodes")
	c.Flags().StringArrayVar(&crews, "member", nil, "a member crew and the nodes it runs on, <crew>=<node>[,<node>...]: added, or its nodes replaced; repeat for more")
	c.Flags().StringArrayVar(&drops, "drop", nil, "take a crew out of the organization (revokes it from the next rev); repeat for more")
	c.Flags().StringVar(&spaceMax, "space-max", "", "the shared space's budget (5G, 500M; default 2G): live files, history and journals; 'default' takes it back to the default")

	return c
}

// parseSpaceMax reads --space-max: a size, or default (0, the declaration sets none).
func parseSpaceMax(s string) (int64, error) {
	if s == "default" {
		return 0, nil
	}

	n, err := space.ParseSize(s)
	if err != nil {
		return 0, fmt.Errorf("--space-max: %w", err)
	}

	if n < org.MinSpace {
		return 0, fmt.Errorf("--space-max %s: a shared space has at least %s", s, space.FormatSize(org.MinSpace))
	}

	return n, nil
}

// applyOrgFlags puts what org set was told on d: crews added or given new nodes, crews dropped, a new home.
func applyOrgFlags(d *org.Declaration, home string, crews, drops []string) error {
	named := map[string]bool{}

	for _, spec := range crews {
		name, list, ok := strings.Cut(spec, "=")
		if !ok || name == "" || list == "" {
			return fmt.Errorf("--member %q: <crew>=<node>[,<node>...]", spec)
		}

		if named[name] {
			return fmt.Errorf("--member %s is given twice", name)
		}

		named[name] = true

		nodes := strings.Split(list, ",")
		for i := range nodes {
			nodes[i] = strings.TrimSpace(nodes[i])
		}

		d.Crews[name] = org.Crew{Nodes: nodes}
	}

	for _, name := range drops {
		if named[name] {
			return fmt.Errorf("crew %s is both given (--member) and dropped (--drop)", name)
		}

		if _, ok := d.Crews[name]; !ok {
			return fmt.Errorf("--drop %s: organization %s does not list it (crews: %s)", name, d.Name, strings.Join(d.CrewNames(), ", "))
		}

		named[name] = true

		delete(d.Crews, name)
	}

	if home != "" {
		d.Home = home
	}

	return nil
}

// sameDeclaration reports whether next declares what held does, its rev and signature aside.
func sameDeclaration(held, next org.Declaration) bool {
	next.Rev, next.Sig = held.Rev, held.Sig

	return slices.Equal(held.Message(), next.Message())
}

// warnOrgNodes says which nodes of the declaration this node has never met: a name mistyped binds a crew to no machine.
func (a *app) warnOrgNodes(me *mesh.Node, d org.Declaration) {
	book, err := me.Peers()
	if err != nil {
		return
	}

	for _, n := range d.Nodes() {
		if n != me.Name && !slices.ContainsFunc(book, func(p mesh.Peer) bool { return p.Name == n }) {
			fmt.Fprintf(a.err, "zmina: warning: %s is not a node this one has met: is the name right?\n", n)
		}
	}
}

// sayOrgHere tells how each crew of this node stands in d after it was set: the ones it lists whose file does not say org: yet, and
// the ones that say it but are no longer listed.
func (a *app) sayOrgHere(me *mesh.Node, d org.Declaration) {
	for _, h := range orgHere(me, d.Name) {
		if !h.listed && h.says != d.Name {
			continue
		}

		switch {
		case h.err == nil:
			fmt.Fprintf(a.out, "%s here: open\n", h.crew)
		case h.listed && h.says == "" && !h.broken:
			fmt.Fprintf(a.out, "%s here: nothing opens until its crew file says org: %s\n", h.crew, d.Name)
		default:
			fmt.Fprintf(a.out, "%s here: %v\n", h.crew, h.err)
		}
	}
}

// orgCrewHere is one crew of this node as an organization sees it: what its file says, whether the declaration lists it, and
// whether it stands in it here (err nil).
type orgCrewHere struct {
	crew, says string
	broken     bool // its crew file does not load
	listed     bool
	err        error
}

// orgHere is every crew of this node, as the organization name sees it.
func orgHere(me *mesh.Node, name string) []orgCrewHere {
	store := orgStore()
	d, loadErr := store.Load(name, me.Owner)

	var out []orgCrewHere

	for _, c := range uiCrews("") {
		// Whether the declaration lists the crew and what its file says are known before the file loads: a crew whose file is broken
		// stays in the view, with why (its org: read alone when the rest does not load).
		h := orgCrewHere{crew: c.Key, says: crewFileOrg(c.Path), listed: loadErr == nil && slices.Contains(d.CrewNames(), c.Key)}

		cr, err := crew.Load(c.Path)
		if err != nil {
			if h.listed || h.says == name {
				h.err, h.broken = fmt.Errorf("its crew file does not load, so nothing opens for it: %w", err), true
				out = append(out, h)
			}

			continue
		}

		h.says = cr.Org

		switch {
		case loadErr == nil:
			h.err = org.Member(d, org.Side{Crew: c.Key, Node: me.Name, Says: cr.Org, Read: true})
		case cr.Org == name:
			_, h.err = store.Standing(me.Owner, c.Key, me.Name, cr.Org)
		default:
			continue
		}

		out = append(out, h)
	}

	return out
}

// orgShown is one organization as zmina org show --json gives it.
type orgShown struct {
	Name  string              `json:"name"`
	Rev   int64               `json:"rev,omitempty"`
	Home  string              `json:"home,omitempty"`
	Crews map[string]org.Crew `json:"crews,omitempty"`
	// SpaceMax is the shared space's budget the declaration sets, 0 for the default.
	SpaceMax int64 `json:"space_max,omitempty"`
	// Error is why the declaration held does not count: it does not read, is not the owner's, or is not held at all.
	Error string `json:"error,omitempty"`
	// Here is each crew of this node that the declaration lists or whose file names the organization.
	Here []orgShownCrew `json:"here,omitempty"`
}

type orgShownCrew struct {
	Crew string `json:"crew"`
	Says string `json:"says,omitempty"`
	Open bool   `json:"open"`
	Why  string `json:"why,omitempty"`
}

func (a *app) orgShowCommand() *cobra.Command {
	var asJSON bool

	c := &cobra.Command{
		Use:   "show [<org>]",
		Short: "The organizations this node holds a declaration of (rev, home, crews and their nodes), and how each crew of this node stands in them",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			me, err := openNode()
			if err != nil {
				return err
			}

			names, err := orgStore().Names()
			if err != nil {
				return err
			}

			// An organization a crew file here names counts too: its missing declaration is why nothing opens for that crew.
			for _, c := range uiCrews("") {
				if says := crewFileOrg(c.Path); says != "" && org.ValidName(says) && !slices.Contains(names, says) {
					names = append(names, says)
				}
			}

			slices.Sort(names)

			if len(args) == 1 {
				if !slices.Contains(names, args[0]) {
					return fmt.Errorf("this node holds no declaration of organization %s, and no crew here names it", args[0])
				}

				names = []string{args[0]}
			}

			shown := make([]orgShown, 0, len(names))
			for _, n := range names {
				shown = append(shown, orgShow(me, n))
			}

			if asJSON {
				return a.printJSON(shown)
			}

			if len(shown) == 0 {
				fmt.Fprintln(a.out, "no organization here: zmina org set on the owner's node declares one")

				return nil
			}

			for _, s := range shown {
				a.printOrg(s)
			}

			return nil
		},
	}

	c.Flags().BoolVar(&asJSON, "json", false, "print as JSON")

	return c
}

func orgShow(me *mesh.Node, name string) orgShown {
	s := orgShown{Name: name}

	d, err := orgStore().Load(name, me.Owner)
	if err != nil {
		s.Error = err.Error()
		if errors.Is(err, os.ErrNotExist) {
			s.Error = "this node holds no declaration of it: nothing opens"
		}
	} else {
		s.Rev, s.Home, s.Crews, s.SpaceMax = d.Rev, d.Home, d.Crews, d.SpaceMax
	}

	for _, h := range orgHere(me, name) {
		if !h.listed && h.says != name {
			continue
		}

		row := orgShownCrew{Crew: h.crew, Says: h.says, Open: h.err == nil}
		if h.err != nil {
			row.Why = h.err.Error()
		}

		s.Here = append(s.Here, row)
	}

	return s
}

func (a *app) printOrg(s orgShown) {
	if s.Error != "" {
		fmt.Fprintf(a.out, "organization %s: %s\n", s.Name, s.Error)
	} else {
		fmt.Fprintln(a.out, org.Declaration{Name: s.Name, Rev: s.Rev, Home: s.Home, Crews: s.Crews, SpaceMax: s.SpaceMax}.Describe())
	}

	for _, h := range s.Here {
		if h.Open {
			fmt.Fprintf(a.out, "  %s here: open\n", h.Crew)
		} else {
			fmt.Fprintf(a.out, "  %s here: %s\n", h.Crew, h.Why)
		}
	}
}

// crewFileOrg is the org: the crew file at path says, read alone so a file that does not load still tells it; empty for none or a
// file that does not read.
func crewFileOrg(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}

	says, _ := crew.OrgOf(raw)

	return says
}
