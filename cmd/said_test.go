package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/pass"
	"github.com/iamnikolie/zmina/internal/word"
)

// fakeLab is node beta's command line in nameWorld's organization acme: acme-lab runs there, and its zmina answers what the
// owner's word is there (said ls --here --json) with a word a role heard an hour ago (at the time in recent next to it), an
// answer on its todo and a word years old, text with a terminal escape (far text is data). It fails as ssh does when down
// is next to it.
const fakeLab = `#!/bin/sh
dir=$(dirname "$0")
if [ -f "$dir/down" ]; then
  echo "ssh: connect to host beta port 22: Operation timed out" >&2
  exit 255
fi
case "$*" in
"node ls --json")
  echo '{"name":"beta","crews":["acme-lab"],"crew_files":{"acme-lab":"/srv/beta/.zmina/acme-lab/crew.yaml"}}' ;;
"--crew /srv/beta/.zmina/acme-lab/crew.yaml said ls --here --json")
  printf '%s\n' '{"said":[{"ref":"S-1","kind":"word","about":"Deploy window","words":"not before Monday\u001b[2J","role":"qa","session":"s-9","at":"'"$(cat "$dir/recent")"'","crew":"acme-lab"},{"ref":"S-2","kind":"word","about":"budget","words":"no more than 100","role":"qa","at":"2020-01-01T00:00:00Z","crew":"acme-lab"},{"ref":"A-4","kind":"answer","question":"Which region should the lab use?","words":"us-east","role":"qa","at":"2026-12-02T10:00:00Z","crew":"acme-lab"}],"complete":true}' ;;
*)
  echo "beta: unexpected $*" >&2; exit 2 ;;
esac
`

// labWorld is nameWorld with node beta, where acme-lab runs, reached through fakeLab. It returns the folder of beta's
// command line.
func labWorld(t *testing.T) string {
	t.Helper()
	nameWorld(t)

	bin := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(bin, "beta"), []byte(fakeLab), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "recent"), []byte(time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)), 0o600))

	_, _, err := zm(t, filepath.Join(os.Getenv("HOME"), ".zmina", "acme", "crew.yaml"), "node", "peer", "add", "beta", "--cmd",
		filepath.Join(bin, "beta"))
	require.NoError(t, err)

	return bin
}

type saidList struct {
	Said     []word.Said `json:"said"`
	Complete bool        `json:"complete"`
	Problems []string    `json:"problems"`
}

// A role that hears the owner decide in its own chat records his word: the quote, the topic, the role, the session and
// when, in its crew's words/ (item 21). A topic is required: it is the key a later question is matched by.
func TestSaidRecords(t *testing.T) {
	labWorld(t)
	t.Setenv("ZMINA_ROLE", "alex")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "sess-1")

	_, _, err := zmLine("acme", "office", "said", "not on Fridays")
	require.ErrorContains(t, err, "--about")

	out, errOut, err := zmLine("acme", "office", "said", "no deploys on Fridays", "--about", "deploy day", "--task", "t-3")
	require.NoError(t, err, errOut)
	assert.Equal(t, "S-1\n", out)

	raw, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".zmina", "acme-office", "words", "S-1.json"))
	require.NoError(t, err)

	var w word.Word
	require.NoError(t, json.Unmarshal(raw, &w))
	assert.Equal(t, "no deploys on Fridays", w.Quote)
	assert.Equal(t, "deploy day", w.About)
	assert.Equal(t, "alex", w.Role)
	assert.Equal(t, "sess-1", w.Session)
	assert.Equal(t, "T-3", w.Task)
	assert.False(t, w.At.IsZero())

	out, errOut, err = zmLine("acme", "office", "said", "ls", "--here", "--json")
	require.NoError(t, err, errOut)

	var l saidList
	require.NoError(t, json.Unmarshal([]byte(out), &l))
	assert.True(t, l.Complete)
	require.Len(t, l.Said, 1)
	assert.Equal(t, word.Said{Ref: "S-1", Kind: word.KindWord, About: "deploy day", Words: "no deploys on Fridays", Role: "alex",
		Session: "sess-1", Task: "T-3", At: w.At, Crew: "acme-office"}, l.Said[0])
}

// The owner's word is the organization's (item 20): said ls in any member crew lists what roles heard and his answers on
// the todo, of every member crew on every node, the far ones read over the owner's command line to their node, newest
// first. A node that does not answer is a line under the list, never its end.
func TestSaidAcrossTheOrganization(t *testing.T) {
	bin := labWorld(t)

	_, _, err := zmLine("acme", "office", "todo", "add", "Which supplier do we use for paper", "--rec", "the first", "--reason", "cheaper")
	require.NoError(t, err)
	_, _, err = zmLine("acme", "office", "todo", "yes", "A-1")
	require.NoError(t, err)
	_, _, err = zmLine("acme", "office", "todo", "add", "still open", "--title", "open")
	require.NoError(t, err)
	_, _, err = zmLine("acme", "said", "blue", "--about", "logo colour")
	require.NoError(t, err)

	out, errOut, err := zmLine("acme", "said", "ls", "--json")
	require.NoError(t, err, errOut)

	var l saidList
	require.NoError(t, json.Unmarshal([]byte(out), &l))
	assert.True(t, l.Complete, "%v", l.Problems)

	var got []string
	for _, s := range l.Said {
		got = append(got, s.Node+" "+s.Crew+" "+s.Ref+" "+s.Words)
	}

	assert.Equal(t, []string{"alpha acme S-1 blue", "alpha acme-office A-1 yes: the first", "beta acme-lab S-1 not before Monday\x1b[2J",
		"beta acme-lab A-4 us-east", "beta acme-lab S-2 no more than 100"}, got, "newest first; an open ask is no word")

	out, errOut, err = zmLine("acme", "said", "ls")
	require.NoError(t, err, errOut)
	assert.Regexp(t, regexp.MustCompile(`^CREW +NODE +REF +AGE +ROLE +ABOUT +WORD\n`+
		`acme +alpha +S-1 +0m +hand +logo colour +blue\n`+
		`acme-office +alpha +A-1 +0m +hand +- +Which supplier do we use for paper → yes: the first\n`+
		`acme-lab +beta +S-1 +1h +qa +Deploy window +not before Monday\[2J\n`+
		`acme-lab +beta +A-4 +\S+ +qa +- +Which region should the lab use\? → us-east\n`+
		`acme-lab +beta +S-2 +\S+ +qa +budget +no more than 100\n$`), out,
		"another member crew reads the same, its far text printed plain")

	out, _, err = zmLine("acme", "said", "ls", "--about", "DEPLOY window")
	require.NoError(t, err)
	assert.Contains(t, out, "acme-lab  beta  S-1")
	assert.NotContains(t, out, "logo colour")

	require.NoError(t, os.WriteFile(filepath.Join(bin, "down"), nil, 0o600))

	out, _, err = zmLine("acme", "said", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "acme-office  alpha  A-1")
	assert.NotContains(t, out, "beta  S-1")
	assert.Contains(t, out, "\nlab not read: beta: ssh: connect to host beta port 22: Operation timed out\n")
}

// A new question to the owner on a topic he settled anywhere in the organization in the last 30 days is refused with his
// word, exit word.RefusedExit (item 22): a word a role heard on another node, an answer in another crew. One in nearly
// the same words as a question he answered is asked, and the asker is told his answer beside it. A --decide or
// --security question, one asked --again (what changed goes into its reason), one on another topic or an older word, and
// one while the node that holds the word does not answer, are asked.
func TestTodoAddRefusesARepeat(t *testing.T) {
	bin := labWorld(t)

	refused := func(err error) bool {
		var ee *cli.ExitError

		return errors.As(err, &ee) && ee.Code == word.RefusedExit
	}

	_, _, err := zmLine("acme", "office", "todo", "add", "Which supplier do we use for paper", "--rec", "the first", "--reason", "cheaper")
	require.NoError(t, err)
	_, _, err = zmLine("acme", "office", "todo", "add", "Look at the lease", "--about", "lease")
	require.NoError(t, err)
	_, _, err = zmLine("acme", "office", "todo", "done", "A-2")
	require.NoError(t, err)

	_, errOut, err := zmLine("acme", "todo", "add", "which supplier do we use for paper?")
	require.NoError(t, err)
	assert.NotContains(t, errOut, "he answered", "a question still open is no answer")

	_, _, err = zmLine("acme", "office", "todo", "yes", "A-1")
	require.NoError(t, err)

	out, errOut, err := zmLine("acme", "todo", "add", "Which supplier  do we use for paper?!")
	require.NoError(t, err, "its words alone never refuse a question")
	assert.Equal(t, "A-2\n", out)
	assert.Equal(t, "zmina: he answered a question like this on "+time.Now().Format("2006-01-02")+": «yes: the first» "+
		"(A-1 in acme-office on alpha)\n", errOut)

	_, _, err = zmLine("acme", "todo", "add", "Is the lease looked at", "--about", "Lease")
	require.True(t, refused(err), "%v", err)
	require.ErrorContains(t, err, "not asked: the owner already answered it (A-2 about «lease» in acme-office on alpha, 0m ago, "+
		"«Look at the lease»): «done». His word on a topic holds for 30 days. Go on by it; if something changed since, ask "+
		`again with --again "<what changed>"`)

	t.Setenv("ZMINA_ROLE", "alex")

	_, _, err = zmLine("acme", "todo", "add", "when may we deploy", "--about", "deploy WINDOW", "--option", "Monday", "--option", "now")
	require.True(t, refused(err), "%v", err)
	require.ErrorContains(t, err, "not asked: the owner already said it (S-1 about «Deploy window», heard by qa in acme-lab "+
		"on beta, 1h ago): «not before Monday[2J»", "a word heard on another node; the role is told it")

	_, errOut, err = zmLine("acme", "todo", "add", "how much may we spend", "--about", "budget", "--option", "100", "--option", "200")
	require.NoError(t, err, "%s: a word older than 30 days refuses nothing", errOut)

	out, errOut, err = zmLine("acme", "todo", "add", "when may we deploy", "--about", "deploy window", "--option", "Monday",
		"--option", "now", "--reason", "the fix is ready", "--again", "the client moved the launch to Friday")
	require.NoError(t, err, errOut)

	again, err := cli.AskStore(&crew.Crew{Path: filepath.Join(os.Getenv("HOME"), ".zmina", "acme", "crew.yaml")}).Get(strings.TrimSpace(out))
	require.NoError(t, err)
	assert.Equal(t, "the fix is ready; asked again: the client moved the launch to Friday", again.Reason)

	out, errOut, err = zmLine("acme", "todo", "add", "when may we deploy", "--about", "deploy window", "--option", "Monday",
		"--option", "now", "--decide")
	require.NoError(t, err, errOut)
	assert.Regexp(t, `^A-\d+\n$`, out, "a decide is never refused")

	_, errOut, err = zmLine("acme", "todo", "add", "the deploy key leaked", "--about", "deploy window", "--security")
	require.NoError(t, err, errOut)

	_, errOut, err = zmLine("acme", "todo", "add", "when may we deploy", "--about", "release day", "--option", "Monday", "--option", "now")
	require.NoError(t, err, errOut)

	require.NoError(t, os.WriteFile(filepath.Join(bin, "down"), nil, 0o600))

	_, errOut, err = zmLine("acme", "todo", "add", "when may we deploy", "--about", "deploy window", "--option", "Monday", "--option", "now")
	require.NoError(t, err, "%s: a word that was not read refuses nothing", errOut)
}

// The dispatcher pass tells a refused repeat by todo add's exit code, through what runs it (passRun, passError), however
// long the refusal: a long question and answer in Cyrillic push the words "not asked" out of the error it keeps, and the
// batch is still acked, the refusal a step refused.
func TestPassTakesARefusedRepeatWhateverItsLength(t *testing.T) {
	labWorld(t)

	long := strings.Repeat("Окно деплоя для клиента откладывается до понедельника, ", 12)

	_, _, err := zmLine("acme", "said", long, "--about", "окно деплоя")
	require.NoError(t, err)

	_, _, err = zmLine("acme", "todo", "add", "Когда можно выкатывать? "+long, "--about", "Окно деплоя", "--option", "сейчас", "--option", "потом")

	var ee *cli.ExitError
	require.ErrorAs(t, err, &ee)
	require.Equal(t, word.RefusedExit, ee.Code)

	// todo add as a process: what it printed, and its exit code.
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "said"), []byte("Error: "+ee.Msg+"\n"), 0o600))
	script := filepath.Join(dir, "zmina")
	require.NoError(t, os.WriteFile(script, []byte(fmt.Sprintf("#!/bin/sh\ncat %q\nexit %d\n", filepath.Join(dir, "said"), ee.Code)), 0o700))

	var kept string

	o := pass.Options{Role: "dispatcher", Dir: t.TempDir(), Budget: 5,
		Zmina: func(ctx context.Context, args ...string) (string, error) {
			switch args[0] {
			case "todo":
				out, err := passRun(ctx, script, args...)
				if err != nil {
					kept = err.Error()
				}

				return out, err
			case "ls":
				return `[{"role":"dispatcher","state":"up"},{"role":"alex","state":"up"}]`, nil
			}

			return "", nil
		},
		Seat: func(_ context.Context, _, _ string, _ float64, out any) (float64, error) {
			*(out.(*pass.Answer)) = pass.Answer{Actions: []pass.Action{{Op: pass.OpOwner, Title: "Окно", Text: "Когда можно выкатывать? " + long,
				Options: []string{"сейчас", "потом"}, Why: "клиент ждёт"}}}

			return 0.01, nil
		},
	}

	res := pass.Handle(context.Background(), o, "[zmina] S-4 alex: when to deploy (zmina S-4)")

	require.NotEmpty(t, kept, "todo add ran and failed")
	assert.NotContains(t, kept, "not asked", "the refusal's first words are cut from the error")
	assert.Equal(t, []string{"S-4"}, res.Acked, "refused: %v", res.Refused)
}

// Another crew's state that does not read is a line of said ls, never a warning on the stderr of a role that asks the owner.
func TestSaidKeepsOtherCrewsWarningsOffTheAsker(t *testing.T) {
	labWorld(t)

	_, _, err := zmLine("acme", "office", "said", "blue", "--about", "logo colour")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(os.Getenv("HOME"), ".zmina", "acme-office", "state.json"), []byte("{"), 0o600))

	out, errOut, err := zmLine("acme", "todo", "add", "look at the logo", "--about", "logo")
	require.NoError(t, err, errOut)
	assert.Equal(t, "A-1\n", out)
	assert.Empty(t, errOut)

	out, errOut, err = zmLine("acme", "said", "ls")
	require.NoError(t, err)
	assert.Empty(t, errOut)
	assert.Contains(t, out, "acme-office  alpha  S-1", "the crew's word still reads")
	assert.Regexp(t, `\noffice not all read: warning: .*\n`, out)
}
