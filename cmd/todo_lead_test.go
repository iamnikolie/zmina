package cmd

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/todolist"
)

const leadSeats = "  dev:\n  research-lead:\n  researcher:\n    lead: research-lead\n"

// leadAsk reads an ask of the crew in file.
func leadAsk(t *testing.T, file, id string) asks.Ask {
	t.Helper()

	c, err := crew.Load(file)
	require.NoError(t, err)

	a, err := cli.AskStore(c).Get(id)
	require.NoError(t, err)

	return a
}

// leadUp runs a command with the worker and its lead up and busy, on their own channels: a line queued for either stays queued.
func leadUp(t *testing.T, file string, args ...string) (string, error) {
	t.Helper()

	for _, r := range []string{"research-lead", "researcher"} {
		withRole(t, file, r, func(rs *shift.RoleState) { rs.Up, rs.Inbound = true, true })
	}

	return (&nowRoles{Status: "busy"}).Zm(t, file, args...)
}

// ownerList is the ids on the owner's todo, as todo ls --json gives them.
func ownerList(t *testing.T, file string, args ...string) []string {
	t.Helper()

	out, _, err := zm(t, file, append([]string{"todo", "ls", "--json"}, args...)...)
	require.NoError(t, err)

	var list struct {
		Items []todolist.Item `json:"items"`
	}

	require.NoError(t, json.Unmarshal([]byte(out), &list))

	ids := []string{}
	for _, it := range list.Items {
		ids = append(ids, it.ID)
	}

	return ids
}

// A worker's question goes on its lead's list, not the owner's: addressed to the lead, out of todo ls, in todo ls --to <lead>. A
// lead that is not up is named to the dispatcher; the lead reading the owner's list is told its own wait apart.
func TestWorkersQuestionWaitsOnItsLead(t *testing.T) {
	file := testCrew(t, leadSeats)

	t.Setenv("ZMINA_ROLE", "researcher")

	out, errOut, err := zm(t, file, "todo", "add", "--rec", "the archive", "Which source?")
	require.NoError(t, err)

	id := strings.TrimSpace(out)
	assert.Equal(t, "A-1", id, "stdout is the id alone, as before")
	assert.Contains(t, errOut, "A-1 is on the list of your lead research-lead, who is not up: the dispatcher is told")
	assert.Equal(t, "research-lead", leadAsk(t, file, id).To)

	t.Setenv("ZMINA_ROLE", "")

	assert.Empty(t, ownerList(t, file), "not on the owner's list")
	assert.Equal(t, []string{id}, ownerList(t, file, "--to", "research-lead"))
	assert.Contains(t, askerSignals(t, file), "researcher's question A-1 waits on its lead research-lead, which is not up")

	out, _, err = zm(t, file, "todo")
	require.NoError(t, err)
	assert.Equal(t, "nothing waits on you\n", out)

	t.Setenv("ZMINA_ROLE", "research-lead")

	out, _, err = zm(t, file, "todo", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "research-lead: 1 of your workers' questions wait on you: zmina todo ls --to research-lead\n")

	out, _, err = zm(t, file, "todo", "ls", "--to", "research-lead")
	require.NoError(t, err)
	assert.Contains(t, out, "A-1")
	assert.Contains(t, out, "recommended: the archive")
}

// The lead answers its worker's question: the worker is told it was its lead, the dispatcher hears nothing, and nobody but the lead
// or the owner answers it.
func TestLeadAnswersItsWorkersQuestion(t *testing.T) {
	file := testCrew(t, leadSeats)

	t.Setenv("ZMINA_ROLE", "researcher")

	out, err := leadUp(t, file, "todo", "add", "--rec", "the archive", "Which source?")
	require.NoError(t, err)

	id := strings.TrimSpace(out)

	line, _ := askerLine(t, file, "research-lead", "Which source?")
	assert.True(t, strings.HasPrefix(line, "[zmina] researcher asks you A-1 «Which source?» · recommended: «the archive»: "+
		"answer it with zmina todo yes|done|answer A-1, or lift it to the owner with zmina todo lift A-1"), line)

	t.Setenv("ZMINA_ROLE", "dev")

	_, err = leadUp(t, file, "todo", "yes", id)
	require.ErrorContains(t, err, "A-1 is addressed to research-lead: research-lead answers it or lifts it to the owner")

	t.Setenv("ZMINA_ROLE", "research-lead")

	_, err = leadUp(t, file, "todo", "park", id)
	require.ErrorContains(t, err, "A-1 waits on you, not on the owner")

	out, err = leadUp(t, file, "todo", "yes", id)
	require.NoError(t, err)
	assert.Equal(t, "A-1 · yes · told researcher\n", out)

	line, _ = askerLine(t, file, "researcher", "Which source?")
	assert.True(t, strings.HasPrefix(line, "[zmina] Your lead research-lead answered your A-1 («Which source?»): "+
		"yes, your recommendation «the archive»."), line)

	a := leadAsk(t, file, id)
	assert.Equal(t, asks.Yes, a.State)
	assert.Equal(t, "role research-lead", a.ClosedBy)
	assert.NotContains(t, askerSignals(t, file), "A-1 · yes", "the dispatcher is not told")
}

// The lead lifts what it cannot settle: the question is the owner's then, and he answers it as any; only the lead or the owner
// lifts it.
func TestLeadLiftsAQuestionToTheOwner(t *testing.T) {
	file := testCrew(t, leadSeats)

	t.Setenv("ZMINA_ROLE", "researcher")

	out, err := leadUp(t, file, "todo", "add", "--decide", "--option", "pay", "--option", "skip", "Buy the dataset?")
	require.NoError(t, err)

	id := strings.TrimSpace(out)

	t.Setenv("ZMINA_ROLE", "dev")

	_, err = leadUp(t, file, "todo", "lift", id)
	require.ErrorContains(t, err, "A-1 is addressed to research-lead: research-lead lifts it, or the owner")

	t.Setenv("ZMINA_ROLE", "research-lead")

	out, err = leadUp(t, file, "todo", "lift", id)
	require.NoError(t, err)
	assert.Equal(t, "A-1 · lifted to the owner · told researcher\n", out)

	line, _ := askerLine(t, file, "researcher", "lifted your A-1")
	assert.Contains(t, line, "[zmina] Your lead research-lead lifted your A-1 («Buy the dataset?») to the owner")

	_, err = leadUp(t, file, "todo", "lift", id)
	require.ErrorContains(t, err, "A-1 is on the owner's list already")

	assert.Empty(t, leadAsk(t, file, id).To)

	t.Setenv("ZMINA_ROLE", "")

	assert.Equal(t, []string{id}, ownerList(t, file))
	assert.Empty(t, ownerList(t, file, "--to", "research-lead"))

	out, err = leadUp(t, file, "todo", "answer", id, "skip")
	require.NoError(t, err)
	assert.Equal(t, "A-1 · answer · queued for the dispatcher; told researcher\n", out)
}

// A worker's question about security goes to the owner at once, as a decide; its lead is told, and has nothing to answer.
func TestWorkersSecurityQuestionGoesStraightToTheOwner(t *testing.T) {
	file := testCrew(t, leadSeats)

	t.Setenv("ZMINA_ROLE", "researcher")

	out, err := leadUp(t, file, "todo", "add", "--security", "--option", "yes", "--option", "no", "A key in the log?")
	require.NoError(t, err)

	id := strings.TrimSpace(out)
	assert.Empty(t, leadAsk(t, file, id).To)

	line, _ := askerLine(t, file, "research-lead", "A key in the log?")
	assert.Contains(t, line, "researcher, who works under you, asked the owner A-1 «A key in the log?»: a question about security goes to him at once")

	t.Setenv("ZMINA_ROLE", "")

	assert.Equal(t, []string{id}, ownerList(t, file))
	assert.Empty(t, ownerList(t, file, "--to", "research-lead"))
}

// A role without a lead asks the owner as before: no addressee, on his list, nothing on stderr.
func TestAskWithoutALeadIsTheOwners(t *testing.T) {
	file := testCrew(t, leadSeats)

	t.Setenv("ZMINA_ROLE", "dev")

	out, errOut, err := zm(t, file, "todo", "add", "--option", "eu", "--option", "us", "Which region?")
	require.NoError(t, err)
	assert.Empty(t, errOut)

	id := strings.TrimSpace(out)
	assert.Empty(t, leadAsk(t, file, id).To)

	t.Setenv("ZMINA_ROLE", "")

	assert.Equal(t, []string{id}, ownerList(t, file))
}

// Questions kept under old names (was:) are the renamed roles': one addressed to a lead's old name is on the lead's list, by
// either name, not on the owner's; the lead answers it or lifts it, and the asker known by an old name is told by its role.
func TestQuestionsUnderOldNamesReachTheRenamedLead(t *testing.T) {
	file := testCrew(t, "  dev:\n  research-lead:\n    was: [lead-old]\n  researcher:\n    lead: research-lead\n    was: [researcher-old]\n")

	c, err := crew.Load(file)
	require.NoError(t, err)

	raw := &asks.Store{Dir: c.Layout().Asks()}
	for _, text := range []string{"Which source?", "Buy the dataset?"} {
		_, err := raw.Add(asks.Ask{Kind: asks.Decision, Text: text, Rec: "the archive", Role: "researcher-old", To: "lead-old",
			By: "researcher-old"}, time.Now())
		require.NoError(t, err)
	}

	t.Setenv("ZMINA_ROLE", "")

	assert.Empty(t, ownerList(t, file), "not on the owner's list")
	assert.Equal(t, []string{"A-1", "A-2"}, ownerList(t, file, "--to", "research-lead"))
	assert.Equal(t, []string{"A-1", "A-2"}, ownerList(t, file, "--to", "lead-old"))

	t.Setenv("ZMINA_ROLE", "research-lead")

	out, err := leadUp(t, file, "todo", "yes", "A-1")
	require.NoError(t, err)
	assert.Equal(t, "A-1 · yes · told researcher\n", out)

	line, _ := askerLine(t, file, "researcher", "Which source?")
	assert.True(t, strings.HasPrefix(line, "[zmina] Your lead research-lead answered your A-1 («Which source?»)"), line)

	out, err = leadUp(t, file, "todo", "lift", "A-2")
	require.NoError(t, err)
	assert.Equal(t, "A-2 · lifted to the owner · told researcher\n", out)

	t.Setenv("ZMINA_ROLE", "")

	assert.Equal(t, []string{"A-2"}, ownerList(t, file))

	a, err := raw.Get("A-2")
	require.NoError(t, err)
	assert.Equal(t, "researcher", a.Role, "written again, it is saved under the role")
	assert.Equal(t, "researcher-old", a.By, "who asked is kept as it was")
}
