package meshing_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// atRoles places analyst on both nodes, each running its own copy, and dev on alpha only.
const atRoles = "  dev: {place: alpha}\n  analyst: {place: [alpha, beta]}\n"

// TestRoleAtNodeSendsAndAsksThatNodesCopy: as dev on alpha, analyst@beta is beta's copy: a line and a task go there as
// to a role placed on beta; bare analyst, and analyst@alpha, are this node's copy, as a role placed here always was.
func TestRoleAtNodeSendsAndAsksThatNodesCopy(t *testing.T) {
	body := linesCrew("%s", linesNodes, atRoles)
	w := newLinesWorld(t, body, body)

	out, err := w.on("alpha", "dev", "send", "analyst@beta", "q")
	require.NoError(t, err)

	id := requestOf(t, out)
	assert.Contains(t, out, "queued "+id+": a line for analyst on beta\nhanded over to beta: queued for its role ", out)

	in := w.inbox("beta", "analyst")
	require.Len(t, in, 1)
	assert.True(t, strings.HasPrefix(in[0], "from dev@alpha: q"), in[0])
	assert.Empty(t, w.inbox("alpha", "analyst"), "alpha's copy is not written to")

	// The bare name, and the name at this node, are alpha's own copy: a local queued line, nothing across.
	_, err = w.on("alpha", "dev", "send", "analyst", "--when-idle", "b")
	require.NoError(t, err)
	_, err = w.on("alpha", "dev", "send", "analyst@alpha", "--when-idle", "c")
	require.NoError(t, err)

	in = w.inbox("alpha", "analyst")
	require.Len(t, in, 2)
	assert.Contains(t, in[0], "b")
	assert.Contains(t, in[1], "c")
	assert.Len(t, w.inbox("beta", "analyst"), 1, "nothing more went to beta")

	// A task for analyst@beta is asked of beta's ledger; beta's beat makes it there.
	out, err = w.on("alpha", "dev", "task", "new", "analyst@beta", "pull", "the", "numbers")
	require.NoError(t, err)

	tid := taskRequestOf(t, out)
	assert.Contains(t, out, "queued "+tid+": a task for analyst on beta\n")
	assert.Empty(t, w.tasks("alpha"), "nothing is made on alpha's own ledger")

	w.beat("beta")

	got := w.tasks("beta")
	require.Len(t, got, 1)
	assert.Equal(t, "analyst", got[0].Role)
	assert.Equal(t, "pull the numbers", got[0].Asked)
	assert.Equal(t, "dev@alpha", got[0].By)

	// The bare name makes it on alpha's ledger, for alpha's copy.
	_, err = w.on("alpha", "dev", "task", "new", "analyst", "check", "them")
	require.NoError(t, err)

	got = w.tasks("alpha")
	require.Len(t, got, 1)
	assert.Equal(t, "analyst", got[0].Role)
	assert.Len(t, w.tasks("beta"), 1)
}

// TestRoleAtNodeRefusals: a node the file does not list, a node the role's place does not list, the dispatcher, and
// the owner's hand are refused here, and nothing is queued.
func TestRoleAtNodeRefusals(t *testing.T) {
	body := linesCrew("%s", linesNodes, atRoles)
	w := newLinesWorld(t, body, body)

	for _, c := range []struct {
		role string
		args []string
		want string
	}{
		{"dev", []string{"send", "analyst@gamma", "q"}, "analyst@gamma: gamma is not one of nodes: (alpha, beta)"},
		{"dev", []string{"send", "dev@beta", "q"}, "dev@beta: dev is placed on alpha, not on beta"},
		{"dev", []string{"task", "new", "dev@beta", "q"}, "dev@beta: dev is placed on alpha, not on beta"},
		{"dev", []string{"send", "dispatcher@beta", "q"}, "the dispatcher has no role@node address"},
		{"dev", []string{"send", "@beta", "q"}, "a role's copy on a node is <role>@<node>"},
		{"dev", []string{"send", "scout@beta", "q"}, `no role "scout"`},
		{"", []string{"send", "analyst@beta", "q"}, "a line to it goes from a role of this crew placed here"},
		{"", []string{"task", "new", "analyst@beta", "q"}, "analyst@beta is the copy of analyst on beta, not on this node (alpha)"},
	} {
		_, err := w.on("alpha", c.role, c.args...)
		require.ErrorContains(t, err, c.want, c.args)
	}

	assert.Empty(t, w.inbox("beta", "analyst"))
	assert.Empty(t, w.tasks("alpha"))
	assert.Empty(t, w.records("beta"))
}

// TestRoleAtNodeAttaches: another node's copy is attached over that node's address, as attach <node>/<crew> <role>; this
// node's copy here.
func TestRoleAtNodeAttaches(t *testing.T) {
	body := linesCrew("%s", linesNodes, atRoles)
	w := newLinesWorld(t, body, body)

	_, err := w.on("alpha", "", "attach", "analyst@beta")
	require.ErrorContains(t, err, "no terminal here; run it in one: zmina attach beta/acme analyst")

	_, err = w.on("alpha", "", "attach", "analyst@alpha")
	require.ErrorContains(t, err, "no terminal here; run it in one: 'zmina' '--crew' ")
	assert.Contains(t, err.Error(), "'attach' 'analyst'")
	assert.NotContains(t, err.Error(), "beta/")

	_, err = w.on("alpha", "", "attach", "dev@beta")
	require.ErrorContains(t, err, "dev@beta: dev is placed on alpha, not on beta")

	_, err = w.on("alpha", "", "attach", "analyst@beta", "--node", "beta")
	require.ErrorContains(t, err, "analyst@beta names its node")
}

// A crew file that declares no nodes: has no role@node.
func TestRoleAtNodeNeedsNodes(t *testing.T) {
	file := testCrew(t, "  dev: {}\n")

	_, _, err := zm(t, file, "send", "dev@alpha", "--when-idle", "q")
	require.ErrorContains(t, err, "dev@alpha: this crew file declares no nodes:, so a role has no copy on a node; say dev")
}
