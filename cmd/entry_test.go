package cmd

import (
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/crewname"
	"github.com/iamnikolie/zmina/internal/org"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// entryNames is a node with organization acme (its main crew, office, lab on another node and log), organization
// beta with no main crew, a lone crew solo, a lone crew beta its organization shadows, and a lone crew peek that a
// command shadows.
func entryNames() crewname.Index {
	decl := func(name string, crews ...string) org.Declaration {
		d := org.Declaration{Name: name, Crews: map[string]org.Crew{}}
		for _, c := range crews {
			d.Crews[c] = org.Crew{Nodes: []string{"node1"}}
		}

		return d
	}

	return crewname.Index{
		Crews: []string{"acme", "acme-office", "acme-log", "beta", "beta-web", "peek", "solo"},
		Orgs:  []org.Declaration{decl("acme", "acme", "acme-office", "acme-lab", "acme-log"), decl("beta", "beta-web")},
		Roles: map[string][]string{
			"acme":        {"dispatcher", "dev", "office", "review", "files"},
			"acme-office": {"dispatcher", "alex", "ls"},
			"acme-log":    {"dispatcher"},
			"beta-web":    {"dispatcher"},
			"peek":        {"dispatcher"},
			"solo":        {"dispatcher", "dev"},
		},
		Commands: []string{"attach", "log", "ls", "peek", "review", "task", "todo"},
	}
}

func TestResolveNames(t *testing.T) {
	cases := []struct {
		line string
		want crewname.Hit
		no   bool   // not a name: the line is a command's
		err  string // a name with a word after it that is not one
	}{
		// An organization, its own words, and a flag after it.
		{line: "acme", want: crewname.Hit{Org: "acme"}},
		{line: "acme tasks", want: crewname.Hit{Org: "acme", Rest: []string{"tasks"}}},
		{line: "acme asks --json", want: crewname.Hit{Org: "acme", Rest: []string{"asks", "--json"}}},
		{line: "acme --json", want: crewname.Hit{Org: "acme", Rest: []string{"--json"}}},
		// The organization's word beats a role of the main crew of that name.
		{line: "acme files", want: crewname.Hit{Org: "acme", Rest: []string{"files"}}},

		// A crew short, its whole name, then a role, a command, or both.
		{line: "acme office", want: crewname.Hit{Org: "acme", Crew: "acme-office"}},
		{line: "acme acme-office", want: crewname.Hit{Org: "acme", Crew: "acme-office"}},
		{line: "acme office alex", want: crewname.Hit{Org: "acme", Crew: "acme-office", Role: "alex"}},
		{line: "acme office todo add x", want: crewname.Hit{Org: "acme", Crew: "acme-office", Rest: []string{"todo", "add", "x"}}},
		{line: "acme office alex peek -n 5", want: crewname.Hit{Org: "acme", Crew: "acme-office", Role: "alex", Rest: []string{"peek", "-n", "5"}}},
		{line: "acme office --json", want: crewname.Hit{Org: "acme", Crew: "acme-office", Rest: []string{"--json"}}},
		// A crew this node cannot read takes any word as a role: its own node says.
		{line: "acme lab anyone", want: crewname.Hit{Org: "acme", Crew: "acme-lab", Role: "anyone"}},

		// The main crew: a role of it, an instance of one, a command run in it.
		{line: "acme dispatcher", want: crewname.Hit{Org: "acme", Crew: "acme", Role: "dispatcher"}},
		{line: "acme dev#2 peek", want: crewname.Hit{Org: "acme", Crew: "acme", Role: "dev#2", Rest: []string{"peek"}}},
		{line: "acme todo", want: crewname.Hit{Org: "acme", Crew: "acme", Rest: []string{"todo"}}},

		// A lone crew is an organization of one, its main crew itself.
		{line: "solo", want: crewname.Hit{Org: "solo"}},
		{line: "solo ls", want: crewname.Hit{Org: "solo", Crew: "solo", Rest: []string{"ls"}}},
		{line: "solo dev", want: crewname.Hit{Org: "solo", Crew: "solo", Role: "dev"}},
		{line: "solo dev attach", want: crewname.Hit{Org: "solo", Crew: "solo", Role: "dev", Rest: []string{"attach"}}},

		// Clash: a command beats an organization or crew word, a crew short and a role.
		{line: "peek solo", no: true},
		{line: "acme log", want: crewname.Hit{Org: "acme", Crew: "acme", Rest: []string{"log"}}},
		{line: "acme review", want: crewname.Hit{Org: "acme", Crew: "acme", Rest: []string{"review"}}},
		{line: "acme office ls", want: crewname.Hit{Org: "acme", Crew: "acme-office", Rest: []string{"ls"}}},
		// Clash: a crew short beats a role of the main crew.
		{line: "acme office dispatcher", want: crewname.Hit{Org: "acme", Crew: "acme-office", Role: "dispatcher"}},
		// Clash: an organization beats a crew of its name that it does not list.
		{line: "beta", want: crewname.Hit{Org: "beta"}},
		{line: "beta web", want: crewname.Hit{Org: "beta", Crew: "beta-web"}},
		{line: "beta todo", err: "organization beta has no crew named beta to run todo in: name one, zmina beta <crew> todo (crews: web)"},
		{line: "beta dispatcher", err: `beta has no crew or role "dispatcher"`},

		// Unknown words.
		{line: "", no: true},
		{line: "--help", no: true},
		{line: "lss", no: true},
		{line: "acme-office", no: true},
		{line: "acme ofice", err: `acme has no crew or role "ofice", and zmina no command of that name (crews: lab, log, office; roles of acme: dispatcher, dev, office, review, files)`},
		{line: "acme office nobody", err: `acme-office has no role "nobody", and zmina no command of that name (roles of acme-office: dispatcher, alex, ls)`},
		{line: "solo nobody", err: `solo has no role "nobody"`},
		{line: "solo dev#x", err: `solo has no role "dev#x"`},
	}

	n := entryNames()
	for _, tc := range cases {
		t.Run(tc.line, func(t *testing.T) {
			got, ok, err := n.Resolve(strings.Fields(tc.line))
			if tc.no {
				assert.False(t, ok)
				assert.NoError(t, err)

				return
			}

			require.True(t, ok)

			if tc.err != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.err)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestNameClashes(t *testing.T) {
	assert.Equal(t, []string{
		"zmina acme log is the command log, never crew acme-log",
		"zmina acme office is crew acme-office, never role office of crew acme",
		"role review of crew acme is a command: zmina acme review runs the command",
		"zmina acme files is the organization's files, never role files of crew acme",
		"role ls of crew acme-office is a command: zmina acme office ls runs the command",
		"peek is a command: zmina peek runs it, never organization or crew peek",
		"crew beta is in no organization but has organization beta's name: zmina beta is the organization",
	}, entryNames().Clashes())
}

// An organization's own word beats a member crew's short of that word: the line is the organization's list, and the
// clash names it so, not as a command.
func TestOrgWordBeatsCrewShort(t *testing.T) {
	n := crewname.Index{
		Crews: []string{"acme", "acme-tasks"},
		Orgs: []org.Declaration{{Name: "acme", Crews: map[string]org.Crew{
			"acme": {Nodes: []string{"node1"}}, "acme-tasks": {Nodes: []string{"node1"}},
		}}},
		Roles:    map[string][]string{"acme": {"dispatcher"}, "acme-tasks": {"dispatcher"}},
		Commands: []string{"ls"},
	}

	got, ok, err := n.Resolve([]string{"acme", "tasks", "--json"})
	require.True(t, ok)
	require.NoError(t, err)
	assert.Equal(t, crewname.Hit{Org: "acme", Rest: []string{"tasks", "--json"}}, got)
	assert.Equal(t, []string{"zmina acme tasks is the organization's tasks, never crew acme-tasks"}, n.Clashes())
}
