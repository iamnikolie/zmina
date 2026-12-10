package move

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Preflight: each mismatch is a refusal that names the field; nothing is begun.
func TestMovePreflightRefusalsNameTheField(t *testing.T) {
	// The order a refusal is raised in does not matter to the owner: each, alone, names its field.
	src := Facts{Node: "alpha", Sum: strings.Repeat("a", 64), Dir: "~/work", Namespace: "~/ns", Listed: true, Spread: true, Known: true, Placed: "alpha",
		Repos: []RepoFact{{Top: "~/work/acme", Found: true, Origin: "git@example.com:acme/app.git"}}}
	dst := Facts{Node: "beta", Sum: src.Sum, Dir: "~/work", Namespace: "~/ns", Listed: true, Spread: true, Known: true, Placed: "alpha",
		Repos: []RepoFact{{Top: "~/work/acme", Found: true, Origin: "git@example.com:acme/app.git"}}}

	require.NoError(t, CompareFacts("dev", "beta", src, dst, false))

	for name, c := range map[string]struct {
		mutate func(s, d *Facts)
		force  bool
		says   string
	}{
		"the files differ":              {func(s, d *Facts) { d.Sum = strings.Repeat("b", 64) }, false, "crew file differs: alpha holds aaaaaaaaaaaa, beta holds bbbbbbbbbbbb"},
		"the crew dir differs":          {func(s, d *Facts) { d.Dir = "~/other" }, false, "crew dir differs: ~/work on alpha, ~/other on beta"},
		"the namespace differs":         {func(s, d *Facts) { d.Namespace = "~/ns2" }, false, "namespace differs: ~/ns on alpha, ~/ns2 on beta"},
		"the repo is missing there":     {func(s, d *Facts) { d.Repos[0].Found = false }, false, "repo ~/work/acme is no repository's top level on beta"},
		"the repo is not listed there":  {func(s, d *Facts) { d.Repos = nil }, false, "repo ~/work/acme is no repository's top level on beta"},
		"the origin differs":            {func(s, d *Facts) { d.Repos[0].Origin = "git@example.com:other/app.git" }, false, "repo ~/work/acme: origin differs: git@example.com:acme/app.git on alpha, git@example.com:other/app.git on beta"},
		"no origin here":                {func(s, d *Facts) { s.Repos[0].Origin = "" }, false, "repo ~/work/acme has no origin on alpha"},
		"the target is not listed":      {func(s, d *Facts) { d.Listed = false }, false, "nodes: the crew file on beta does not list beta"},
		"the target has no nodes":       {func(s, d *Facts) { d.Spread = false }, false, "declares no nodes:"},
		"the role is not placed here":   {func(s, d *Facts) { s.Placed = "beta" }, false, "placed: the file on alpha places dev on beta, not on alpha"},
		"the target places it so":       {func(s, d *Facts) { d.Placed = "beta" }, false, "placed: the file on beta places dev on beta"},
		"a move is open":                {func(s, d *Facts) { s.Moving = "mv-0123456789ab" }, false, "already has a move open on alpha (mv-0123456789ab)"},
		"a move is open there":          {func(s, d *Facts) { d.Moving = "mv-0123456789ab" }, false, "has a move open on beta"},
		"the role is not in the target": {func(s, d *Facts) { d.Known = false }, false, `no role "dev" in the crew file on beta`},
		"a queue":                       {func(s, d *Facts) { s.Queued = 2 }, false, "dev has 2 queued lines that a move does not carry"},
		"a dirty directory":             {func(s, d *Facts) { s.Dirty = []string{"~/work/acme (the role's directory)"} }, false, "holds uncommitted work that a move does not carry: ~/work/acme (the role's directory)"},
		"a worktree that cannot travel": {func(s, d *Facts) { s.Unfit = []string{"T-2: the worktree has a merge in progress"} }, false, "dev holds work a move cannot carry: T-2: the worktree has a merge in progress"},
		"the same, with --force":        {func(s, d *Facts) { s.Unfit = []string{"T-2: conflicts"} }, true, "holds work a move cannot carry: T-2: conflicts"},
		"an unfinished take there":      {func(s, d *Facts) { d.Taking = "mv-0123456789ab" }, false, "beta holds a take of dev (mv-0123456789ab) that was not finished: zmina seat move dev alpha --abort mv-0123456789ab"},
		"the push URL differs": {func(s, d *Facts) {
			s.Repos[0].Push, d.Repos[0].Push = "git@example.com:acme/app.git", "git@example.com:fork/app.git"
		}, false,
			"the URL pushes to origin go to differs (a pushurl, or a url rewrite): git@example.com:acme/app.git on alpha, git@example.com:fork/app.git on beta"},
	} {
		t.Run(name, func(t *testing.T) {
			s, d := src, dst
			s.Repos = append([]RepoFact(nil), src.Repos...)
			d.Repos = append([]RepoFact(nil), dst.Repos...)
			c.mutate(&s, &d)

			err := CompareFacts("dev", "beta", s, d, c.force)
			require.Error(t, err)
			assert.Contains(t, err.Error(), c.says)
		})
	}

	// --force lets the queue and the directory go.
	s := src
	s.Queued, s.Dirty = 2, []string{"~/work/acme (the role's directory)"}
	require.NoError(t, CompareFacts("dev", "beta", s, dst, true))
}
