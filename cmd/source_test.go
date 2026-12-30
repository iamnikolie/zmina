package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/plugin"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/testgit"
)

// sourceCrew is a crew with the source tracker, whose pull prints what reply.json beside the crew file holds.
func sourceCrew(t *testing.T) (file, log string) {
	t.Helper()

	file = pluginCrew(t, "  dev: {}\n  sales: {}\n", "  - {name: tracker, on: [], source: {max_open: 2}}\n")
	bypass(t, file, "on")

	log = recorder(t, file, "tracker", "[ \"$ZMINA_PLUGIN_EVENT\" = pull ] || exit 0\ncat '"+filepath.Join(filepath.Dir(file), "reply.json")+"' 2>/dev/null || true")

	return file, log
}

// bypass sets the machine's choice, with no role up to start again.
func bypass(t *testing.T, file, to string) {
	t.Helper()

	_, _, err := zm(t, file, "bypass", to)
	require.NoError(t, err)
}

// pulls is the pulls the source was asked.
func pulls(t *testing.T, log string) []got {
	t.Helper()

	var out []got

	for _, g := range told(t, log) {
		if g.Event == "pull" {
			out = append(out, g)
		}
	}

	return out
}

func offer(t *testing.T, file, reply string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(file), "reply.json"), []byte(reply), 0o600))
}

func sourceTasks(t *testing.T, file string) []task.Task {
	t.Helper()

	all, bad, err := (&task.Store{Dir: mustCrew(t, file).Layout().Tasks()}).ScanFiles()
	require.NoError(t, err)
	require.Empty(t, bad)

	return all
}

func sourceState(t *testing.T, file string) *plugin.SourceState {
	t.Helper()

	st, err := plugin.LoadSource(mustCrew(t, file).Layout().PluginSource("tracker"))
	require.NoError(t, err)

	return st
}

// gitRepo makes the repo api under the crew's dir.
func gitRepo(t *testing.T, file string) {
	t.Helper()

	repo := filepath.Join(filepath.Dir(file), "api")
	git := testgit.For(t)

	require.NoError(t, os.MkdirAll(repo, 0o700))
	git(repo, "init", "-q", "-b", "main")
	git(repo, "commit", "-q", "--allow-empty", "-m", "a")
}

// An item becomes one task that runs as the item says: its role, repo, check and the rest are used, and its words are what is asked.
func TestSourceItemIsATask(t *testing.T) {
	file, log := sourceCrew(t)
	gitRepo(t, file)
	offer(t, file, `{"items":[{"id":"REC-1","rev":"4","kind":"code","title":"Fix the form","by":"alex","url":"https://t.example/1",
		"text":"It breaks.\n\nOn save.","criteria":["no error"],"due":"2027-01-10",
		"role":"dev","repo":"api","worktree":true,"check":"true","budget":5,"class":"urgent","seat":"x"}]}`)

	now := time.Now()
	deliver(t, file, now)

	all := sourceTasks(t, file)
	require.Len(t, all, 1)

	tk := all[0]
	assert.Equal(t, "dev", tk.Role)
	assert.Equal(t, "source tracker", tk.By)
	assert.Equal(t, &task.Source{Plugin: "tracker", ID: "REC-1", Rev: "4"}, tk.Source)
	assert.Equal(t, "Fix the form", tk.Title)
	assert.Equal(t, "https://t.example/1", tk.URL)
	assert.Equal(t, task.Urgent, tk.Class)
	assert.Equal(t, []string{"no error"}, tk.Criteria)
	assert.Equal(t, "api", filepath.Base(tk.Repo))
	assert.DirExists(t, tk.Worktree)
	require.NotNil(t, tk.Check)
	assert.Equal(t, "true", tk.Check.Run)
	assert.InDelta(t, 5.0, tk.Budget, 1e-9)
	assert.Equal(t, "It breaks.\n\nOn save.\n\nDue: 2027-01-10", tk.Asked, "the item's words, with no frame around them")

	out, _, err := zm(t, file, "task", "show", "T-1")
	require.NoError(t, err)
	assert.Contains(t, out, "the source tracker")
	assert.Contains(t, out, "ordered by")
	assert.Contains(t, out, "alex")

	events, err := os.ReadFile(mustCrew(t, file).Layout().Events())
	require.NoError(t, err)
	assert.Contains(t, string(events), "ignored: seat")

	// The same item again, and again after its task is closed, makes no second task; the pull says what is held.
	deliver(t, file, now.Add(time.Minute))
	_, _, err = zm(t, file, "task", "drop", "T-1")
	require.NoError(t, err)
	deliver(t, file, now.Add(2*time.Minute))
	assert.Len(t, sourceTasks(t, file), 1)

	got := pulls(t, log)
	require.Len(t, got, 3)
	assert.Equal(t, float64(2), got[0].Line["free"])
	assert.Equal(t, float64(1), got[1].Line["free"])
	assert.Equal(t, []any{map[string]any{"id": "REC-1", "rev": "4", "task": "T-1"}}, got[1].Line["held"])
	assert.Equal(t, []any{"dispatcher", "dev", "sales"}, got[1].Line["roles"])
	assert.Equal(t, []any{}, got[2].Line["held"])
}

// What is not there on this crew, does not fit or is over max_open is refused with a word of zmina's, and may be taken when offered later.
func TestSourceRefuses(t *testing.T) {
	file, _ := sourceCrew(t)
	offer(t, file, `{"items":[{"id":"A","title":"x","role":"nobody"},{"id":"R","title":"x","repo":"nowhere"},{"id":"B"},{"id":"C","title":"1"},
		{"id":"D","title":"2"},{"id":"E","title":"3"}]}`)

	now := time.Now()
	deliver(t, file, now)
	require.Len(t, sourceTasks(t, file), 2)

	st := sourceState(t, file)
	assert.Equal(t, "role", st.Items["A"].Refused)
	assert.Equal(t, "repo", st.Items["R"].Refused)
	assert.Equal(t, "invalid", st.Items["B"].Refused)
	assert.Equal(t, "full", st.Items["E"].Refused)

	_, _, err := zm(t, file, "task", "drop", st.Items["C"].Task)
	require.NoError(t, err)
	deliver(t, file, now.Add(time.Minute))
	require.Len(t, sourceTasks(t, file), 3)
	assert.Equal(t, "T-3", sourceState(t, file).Items["E"].Task)

	raw, err := os.ReadFile(mustCrew(t, file).Layout().Events())
	require.NoError(t, err)
	assert.Equal(t, 4, strings.Count(string(raw), `"event":"source-refused"`), "a refusal is said once")
}

// asked is the open questions about the source's items.
func asked(t *testing.T, file string) []asks.Ask {
	t.Helper()

	return (&asks.Store{Dir: mustCrew(t, file).Layout().Asks()}).Pending()
}

// With bypass off an item waits for the owner: he sees the check, a yes files it as shown, a no is told and holds.
func TestSourceWaitsForTheOwner(t *testing.T) {
	file, log := sourceCrew(t)
	gitRepo(t, file)
	bypass(t, file, "off")
	offer(t, file, `{"items":[{"id":"A","rev":"1","title":"1","text":"do it","role":"dev","repo":"api","worktree":true,"check":"make test"},
		{"id":"B","rev":"1","title":"2"},{"id":"C","title":"3"}]}`)

	now := time.Now()
	beat := func() {
		now = now.Add(time.Minute)
		deliver(t, file, now)
	}

	beat()
	beat()
	assert.Empty(t, sourceTasks(t, file))

	open := asked(t, file)
	require.Len(t, open, 2, "one question an item, and no more than max_open")
	assert.Contains(t, open[0].Text, "Check, run on this machine: make test")
	assert.Contains(t, open[0].Text, "do it")
	assert.Equal(t, asks.Decide, open[0].Class)
	assert.Equal(t, "full", sourceState(t, file).Items["C"].Refused)
	assert.Equal(t, map[string]any{"id": "A", "rev": "1"}, held(t, log, "A"), "held with no task, so that its claim lives")
	assert.Equal(t, []string{"asked 1"}, reports(t, log, "A")[:1])

	offer(t, file, `{"items":[{"id":"B","rev":"1","title":"2"}]}`)

	_, _, err := zm(t, file, "todo", "yes", open[0].ID)
	require.NoError(t, err)
	_, _, err = zm(t, file, "todo", "answer", open[1].ID, "no")
	require.NoError(t, err)
	beat()
	beat()

	all := sourceTasks(t, file)
	require.Len(t, all, 1)
	assert.Equal(t, "make test", all[0].Check.Run)
	assert.Empty(t, asked(t, file), "a no is not asked again")

	got := reports(t, log, "A")
	assert.True(t, strings.HasPrefix(got[len(got)-1], "taken "), got)

	got = reports(t, log, "B")
	assert.True(t, strings.HasPrefix(got[len(got)-1], "refused "), got)
	assert.Equal(t, "owner", sourceState(t, file).Items["B"].Refused)

	// Another revision is another question.
	offer(t, file, `{"items":[{"id":"B","rev":"2","title":"2b"}]}`)
	beat()
	require.Len(t, asked(t, file), 1)

	// Switched on, what waits is taken and its question goes; switched off, the open tasks stay.
	bypass(t, file, "on")
	beat()
	assert.Len(t, sourceTasks(t, file), 2)
	assert.Empty(t, asked(t, file))
	bypass(t, file, "off")
	beat()

	for _, tk := range sourceTasks(t, file) {
		assert.True(t, tk.State.Active())
	}
}

// What a role says for the owner starts nothing, and neither does a yes to a text that changed since.
func TestSourceYesIsTheOwnersToWhatHeSaw(t *testing.T) {
	file, log := sourceCrew(t)
	bypass(t, file, "off")
	offer(t, file, `{"items":[{"id":"A","rev":"1","title":"1","text":"old"}]}`)

	now := time.Now()
	beat := func() {
		now = now.Add(time.Minute)
		deliver(t, file, now)
	}

	beat()

	store := &asks.Store{Dir: mustCrew(t, file).Layout().Asks()}
	_, err := store.CloseBy(asked(t, file)[0].ID, asks.Yes, "", "role dispatcher", now)
	require.NoError(t, err)
	beat()
	assert.Empty(t, sourceTasks(t, file))

	first := asked(t, file)
	require.Len(t, first, 1, "asked again")

	offer(t, file, `{"changes":[{"id":"A","change":"edited","rev":"2","title":"1b","text":"new"},{"id":"A","change":"message","message_id":"m1","by":"alex","text":"and this"}]}`)
	beat()

	open := asked(t, file)
	require.Len(t, open, 1)
	assert.NotEqual(t, first[0].ID, open[0].ID)
	assert.Contains(t, open[0].Text, "new")
	assert.Contains(t, open[0].Text, "and this")

	_, _, err = zm(t, file, "todo", "yes", open[0].ID)
	require.NoError(t, err)
	beat()

	all := sourceTasks(t, file)
	require.Len(t, all, 1)
	assert.Equal(t, "1b", all[0].Title)
	assert.Equal(t, 1, strings.Count(all[0].Asked, "and this"))
	assert.Equal(t, []string{"m1"}, all[0].Source.Messages)

	// One the source takes back is off the owner's list, and told as dropped.
	offer(t, file, `{"items":[{"id":"Z","rev":"1","title":"z"}]}`)
	beat()
	require.Len(t, asked(t, file), 1)
	offer(t, file, `{"changes":[{"id":"Z","change":"cancelled"}]}`)
	beat()
	beat()
	assert.Empty(t, asked(t, file))

	got := reports(t, log, "Z")
	assert.True(t, strings.HasPrefix(got[len(got)-1], "dropped "), got)
}

// A run that died between the question and the file that keeps it asks nothing twice; one that died after the task, files nothing twice.
func TestSourceAskSurvivesACrash(t *testing.T) {
	file, _ := sourceCrew(t)
	bypass(t, file, "off")
	offer(t, file, `{"items":[{"id":"A","rev":"1","title":"1"}]}`)

	now := time.Now()
	deliver(t, file, now)

	index := mustCrew(t, file).Layout().PluginSource("tracker")
	waiting, err := os.ReadFile(index)
	require.NoError(t, err)

	require.NoError(t, os.Remove(index))
	deliver(t, file, now.Add(time.Minute))
	require.Len(t, asked(t, file), 1)

	_, _, err = zm(t, file, "todo", "yes", asked(t, file)[0].ID)
	require.NoError(t, err)
	deliver(t, file, now.Add(2*time.Minute))
	require.Len(t, sourceTasks(t, file), 1)

	require.NoError(t, os.WriteFile(index, waiting, 0o600))
	deliver(t, file, now.Add(3*time.Minute))
	assert.Len(t, sourceTasks(t, file), 1)
	assert.Empty(t, asked(t, file))
}

// Whichever of the two places that keep an item's key is lost, the item is not filed again; both unreadable stop the pull.
func TestSourceKeySurvives(t *testing.T) {
	file, log := sourceCrew(t)
	offer(t, file, `{"items":[{"id":"REC-1","role":"dev","title":"x"}]}`)

	now := time.Now()
	deliver(t, file, now)
	require.Len(t, sourceTasks(t, file), 1)

	index := mustCrew(t, file).Layout().PluginSource("tracker")

	// Died after the task was written and before the source's file was.
	require.NoError(t, os.Remove(index))
	deliver(t, file, now.Add(time.Minute))
	require.Len(t, sourceTasks(t, file), 1)
	assert.Equal(t, "T-1", sourceState(t, file).Items["REC-1"].Task)

	// An older zmina rewrote the task without the field.
	path := filepath.Join(mustCrew(t, file).Layout().Tasks(), "T-1.json")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)

	var rec map[string]any
	require.NoError(t, json.Unmarshal(raw, &rec))
	delete(rec, "source")
	raw, err = json.Marshal(rec)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, raw, 0o600))

	deliver(t, file, now.Add(2*time.Minute))
	require.Len(t, sourceTasks(t, file), 1)

	got := pulls(t, log)
	require.Len(t, got, 3)
	assert.Len(t, got[2].Line["held"], 1, "still held")

	// A file that does not read is not an empty one.
	require.NoError(t, os.WriteFile(index, []byte("{"), 0o600))
	deliver(t, file, now.Add(3*time.Minute))
	assert.Len(t, pulls(t, log), 3, "nothing is asked")

	out, _, _ := zm(t, file, "doctor")
	assert.Contains(t, out, "tracker: no work is asked for")
}

// A reply that failed or does not read is taken not at all.
func TestSourceBadReplies(t *testing.T) {
	item := `{"id":"REC-1","role":"dev","title":"x"}`

	for name, after := range map[string]string{
		"failing exit": "echo '{\"items\":[" + item + "]}'; exit 3",
		"broken":       "echo '{\"items\":[" + item + "'",
		"too long":     "echo '{\"items\":[" + item + "]}'; head -c 1100000 /dev/zero | tr '\\0' ' '",
	} {
		t.Run(name, func(t *testing.T) {
			file, _ := sourceCrew(t)
			recorder(t, file, "tracker", after)
			deliver(t, file, time.Now())
			assert.Empty(t, sourceTasks(t, file))

			st := sourceState(t, file)
			require.NotNil(t, st.Last)
			assert.False(t, st.Last.OK)

			out, _, _ := zm(t, file, "doctor")
			assert.Contains(t, out, "tracker: last pull failed")
		})
	}
}

// It is asked once every:, and not at all while the shift is stopped.
func TestSourceEveryAndStop(t *testing.T) {
	file, log := sourceCrew(t)
	now := time.Now()

	deliver(t, file, now)
	deliver(t, file, now.Add(20*time.Second))
	assert.Len(t, told(t, log), 1)

	_, _, err := zm(t, file, "down", "--shift")
	require.NoError(t, err)
	offer(t, file, `{"items":[{"id":"REC-1","role":"dev","title":"x"}]}`)
	deliver(t, file, now.Add(2*time.Minute))
	assert.Len(t, told(t, log), 1)
	assert.Empty(t, sourceTasks(t, file))
}

// With no role the routes pick the seat.
func TestSourceByRoutes(t *testing.T) {
	file := routeCrew(t, "plugins:\n  - {name: tracker, on: [], source: {every: 1m}}\n")
	bypass(t, file, "on")
	routeLimits(t, file, 41, 50)
	recorder(t, file, "tracker", `echo '{"items":[{"id":"REC-1","kind":"code","title":"x"}]}'`)
	deliver(t, file, time.Now())

	all := sourceTasks(t, file)
	require.Len(t, all, 1)
	assert.Equal(t, "dev", all[0].Role)
	require.NotNil(t, all[0].Route)
	assert.Equal(t, "source tracker", all[0].By)
}

// With no routes, or none that fits, an item that names no role is the dispatcher's to place.
func TestSourceWithNoRoleOrRoute(t *testing.T) {
	file, _ := sourceCrew(t)
	offer(t, file, `{"items":[{"id":"REC-1","title":"Look at the form","text":"It is slow."}]}`)
	deliver(t, file, time.Now())

	all := sourceTasks(t, file)
	require.Len(t, all, 1)
	assert.Equal(t, "dispatcher", all[0].Role)
	assert.Equal(t, "It is slow.", all[0].Asked)
}

func reports(t *testing.T, log, item string) []string {
	t.Helper()

	var out []string

	for _, g := range told(t, log) {
		if g.Event == "pull" || g.Line["id"] != item {
			continue
		}

		word := g.Line["state"]
		if g.Event == "result" {
			word = "result"
		}

		if on, ok := g.Line["on"]; ok {
			word = fmt.Sprint(word, " on ", on)
		}

		out = append(out, fmt.Sprintf("%v %v", word, g.Line["seq"]))
	}

	return out
}

// setTask changes a task's file as the ledger would, for a state a test does not go through a seat to reach.
func setTask(t *testing.T, file, id string, fn func(tk *task.Task)) {
	t.Helper()

	store := &task.Store{Dir: mustCrew(t, file).Layout().Tasks()}
	tk, err := store.Get(id)
	require.NoError(t, err)
	fn(&tk)
	require.NoError(t, store.Put(tk))
}

const resultJSON = `{"summary":"Fixed.\nTwice.","done":"the form","remaining":"none","open_questions":"none","artifacts":"none","next_step":"none"}`

// The source hears each state once, the result before the done, and again what changed after a reopen.
func TestSourceIsToldWhatBecameOfIt(t *testing.T) {
	file, log := sourceCrew(t)
	offer(t, file, `{"items":[{"id":"REC-1","role":"dev","title":"x","url":"https://t.example/1"}]}`)

	now := time.Now()
	beat := func() {
		now = now.Add(time.Minute)
		deliver(t, file, now)
	}

	beat()
	offer(t, file, "")
	beat()
	assert.Equal(t, []string{"taken 1"}, reports(t, log, "REC-1"))

	setTask(t, file, "T-1", func(tk *task.Task) { tk.Delivery = &task.Delivery{Role: "dev", AcceptedAt: now} })
	beat()

	_, _, err := zm(t, file, "task", "set", "T-1", "waiting")
	require.NoError(t, err)
	beat()
	beat()
	assert.Equal(t, []string{"taken 1", "started 2", "waiting on owner 3"}, reports(t, log, "REC-1"))

	path := filepath.Join(t.TempDir(), "r.json")
	require.NoError(t, os.WriteFile(path, []byte(resultJSON), 0o600))
	_, _, err = zm(t, file, "task", "done", "T-1", "--result", path, "--note", "all good")
	require.NoError(t, err)
	beat()
	beat()
	assert.Equal(t, []string{"result 4", "done 5"}, reports(t, log, "REC-1")[3:])

	for _, g := range told(t, log) {
		if g.Event == "result" {
			assert.Equal(t, "Fixed.\nTwice.", g.Line["sections"].(map[string]any)["summary"])
			assert.Equal(t, "all good", g.Line["note"])
			assert.Equal(t, "https://t.example/1", g.Line["url"])
			assert.Equal(t, "T-1", g.Line["task"])
			assert.Len(t, g.Line["revision"], 64)
		}
	}

	_, _, err = zm(t, file, "task", "set", "T-1", "open")
	require.NoError(t, err)
	beat()
	_, _, err = zm(t, file, "task", "drop", "T-1", "--note", "not needed")
	require.NoError(t, err)
	beat()
	assert.Equal(t, []string{"started 6", "dropped 7"}, reports(t, log, "REC-1")[5:])

	// Offered again as if it were new, it is told how it stands.
	offer(t, file, `{"items":[{"id":"REC-1","role":"dev","title":"x"}]}`)
	beat()
	offer(t, file, "")
	beat()
	beat()
	assert.Equal(t, []string{"dropped 8"}, reports(t, log, "REC-1")[7:])
	assert.Len(t, sourceTasks(t, file), 1)
}

// A refusal is told, once more when the item is offered again, and the numbers go on when it is taken after all.
func TestSourceIsToldARefusal(t *testing.T) {
	file, log := sourceCrew(t)
	offer(t, file, `{"items":[{"id":"A","role":"dev","title":"1"},{"id":"B","role":"dev","title":"2"},{"id":"C","role":"dev","title":"3"}]}`)

	now := time.Now()
	deliver(t, file, now)
	deliver(t, file, now.Add(time.Minute))
	deliver(t, file, now.Add(2*time.Minute))
	assert.Equal(t, []string{"refused 1", "refused 2"}, reports(t, log, "C"))

	for _, g := range told(t, log) {
		if g.Event == "work" && g.Line["id"] == "C" {
			assert.Equal(t, "full", g.Line["reason"])
		}
	}

	_, _, err := zm(t, file, "task", "drop", "T-1")
	require.NoError(t, err)
	deliver(t, file, now.Add(3*time.Minute))
	offer(t, file, "")
	deliver(t, file, now.Add(4*time.Minute))
	assert.Equal(t, []string{"refused 1", "refused 2", "refused 3", "taken 4"}, reports(t, log, "C"))
}

// A plugin that is down for an hour loses nothing: the result waits, the same report keeps its number, and a report that is never
// taken is dropped by the owner alone.
func TestSourceReportsWaitForThePlugin(t *testing.T) {
	file, log := sourceCrew(t)
	offer(t, file, `{"items":[{"id":"REC-1","role":"dev","title":"x"}]}`)

	now := time.Now()
	deliver(t, file, now)
	deliver(t, file, now.Add(time.Minute))
	require.Equal(t, []string{"taken 1"}, reports(t, log, "REC-1"))

	path := filepath.Join(t.TempDir(), "r.json")
	require.NoError(t, os.WriteFile(path, []byte(resultJSON), 0o600))
	_, _, err := zm(t, file, "task", "done", "T-1", "--result", path)
	require.NoError(t, err)

	recorder(t, file, "tracker", "echo down >&2; exit 1")

	for m := 2; m <= 62; m++ {
		deliver(t, file, now.Add(time.Duration(m)*time.Minute))
	}

	tried := reports(t, log, "REC-1")[1:]
	assert.Greater(t, len(tried), plugin.MaxTries, "never given up")
	assert.Less(t, len(tried), 10, "and not every beat")

	for _, r := range tried {
		assert.Equal(t, "result 2", r)
	}

	out, _, _ := zm(t, file, "doctor")
	assert.Contains(t, out, "tracker: the source does not take the report of REC-1")
	out, _, err = zm(t, file, "plugin", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "0 open, 1 reports waiting")

	recorder(t, file, "tracker", "")
	deliver(t, file, now.Add(80*time.Minute))
	got := reports(t, log, "REC-1")
	assert.Equal(t, []string{"result 2", "done 3"}, got[len(got)-2:])

	_, _, err = zm(t, file, "plugin", "give-up", "tracker", "REC-1")
	require.ErrorContains(t, err, "no report of REC-1 waits")
}

func TestSourceGiveUp(t *testing.T) {
	file, _ := sourceCrew(t)
	offer(t, file, `{"items":[{"id":"REC-1","role":"dev","title":"x"}]}`)

	now := time.Now()
	deliver(t, file, now)
	recorder(t, file, "tracker", "exit 1")
	deliver(t, file, now.Add(time.Minute))

	t.Setenv("ZMINA_ROLE", "dev")
	_, _, err := zm(t, file, "plugin", "give-up", "tracker", "REC-1")
	require.Error(t, err, "the owner's alone")
	t.Setenv("ZMINA_ROLE", "")

	_, _, err = zm(t, file, "plugin", "give-up", "tracker", "REC-1")
	require.NoError(t, err)

	log := recorder(t, file, "tracker", "")
	deliver(t, file, now.Add(2*time.Minute))

	for _, r := range reports(t, log, "REC-1") {
		assert.Equal(t, "taken 1", r, "given up, and nothing new to tell")
	}
}

// Nothing of the crew's own work is in what a source is sent.
func TestSourceIsSentNothingPrivate(t *testing.T) {
	file, log := sourceCrew(t)
	offer(t, file, `{"items":[{"id":"REC-1","role":"dev","title":"x"}]}`)

	_, _, err := zm(t, file, "task", "new", "sales", "--title", "SECRET deal", "SECRET words")
	require.NoError(t, err)
	_, _, err = zm(t, file, "todo", "add", "SECRET question?", "--from", "sales", "--blocks", "sales")
	require.NoError(t, err)

	now := time.Now()
	deliver(t, file, now)
	_, _, err = zm(t, file, "task", "done", "T-1", "--note", "SECRET end")
	require.NoError(t, err)
	_, _, err = zm(t, file, "task", "done", "T-2", "--note", "public end")
	require.NoError(t, err)

	for m := 1; m < 5; m++ {
		deliver(t, file, now.Add(time.Duration(m)*time.Minute))
	}

	raw, err := os.ReadFile(log)
	require.NoError(t, err)
	assert.Contains(t, string(raw), "public end")
	assert.NotContains(t, string(raw), "SECRET")
	assert.NotContains(t, string(raw), "T-1\"")
}

// held is what the last pull said the crew has of the item, nil when it is not held.
func held(t *testing.T, log, item string) map[string]any {
	t.Helper()

	all := pulls(t, log)
	require.NotEmpty(t, all)

	for _, h := range all[len(all)-1].Line["held"].([]any) {
		if m := h.(map[string]any); m["id"] == item {
			return m
		}
	}

	return nil
}

// An edit and a message are each taken once into the task's text, quoted, and the seat that has the task is told once.
func TestSourceEditAndMessage(t *testing.T) {
	file, log := sourceCrew(t)
	offer(t, file, `{"items":[{"id":"REC-1","rev":"1","role":"dev","title":"x"}]}`)

	now := time.Now()
	beat := func() {
		now = now.Add(time.Minute)
		deliver(t, file, now)
	}

	beat()
	setTask(t, file, "T-1", func(tk *task.Task) { tk.Delivery = &task.Delivery{Role: "dev", AcceptedAt: now} })
	offer(t, file, `{"changes":[{"id":"REC-1","change":"edited","rev":"2","title":"y","text":"Now do\nthis."},
		{"id":"REC-1","change":"message","message_id":"c-1","by":"alex","text":"and that"},
		{"id":"REC-1","change":"message","message_id":"c-2"},{"id":"NONE","change":"cancelled"}]}`)

	for range 4 {
		beat()
	}

	tk := sourceTasks(t, file)[0]
	assert.Equal(t, "y", tk.Title)
	assert.Equal(t, "2", tk.Source.Rev)
	assert.Equal(t, 1, strings.Count(tk.Asked, "It says now:\n\nNow do\nthis."))
	assert.Equal(t, 1, strings.Count(tk.Asked, "A message from alex through the source tracker:\n\nand that")+strings.Count(tk.Asked, "A message from \"alex\" through the source tracker:\n\nand that"))
	assert.False(t, tk.Source.Unsaid)

	h := held(t, log, "REC-1")
	assert.Equal(t, "2", h["rev"])
	assert.Equal(t, []any{"c-1"}, h["messages"])

	said := 0

	for _, line := range stateOf(t, file).Role("dev").Inbox {
		if strings.Contains(line, "T-1 has more from its source") {
			said++
		}
	}

	assert.Equal(t, 1, said, "one line for both")

	raw, err := os.ReadFile(mustCrew(t, file).Layout().Events())
	require.NoError(t, err)
	assert.Equal(t, 1, strings.Count(string(raw), "message needs message_id and text"), "a refused change is said once")

	// An addition whose telling was cut short is told by the next beat.
	setTask(t, file, "T-1", func(tk *task.Task) { tk.Source.Unsaid = true })
	beat()
	assert.False(t, sourceTasks(t, file)[0].Source.Unsaid)
}

// A cancelled item drops its task with uncommitted work in the worktree, which stays; the room it leaves is used at once.
func TestSourceCancelled(t *testing.T) {
	file, log := sourceCrew(t)
	gitRepo(t, file)
	offer(t, file, `{"items":[{"id":"A","role":"dev","repo":"api","worktree":true,"title":"1"},{"id":"B","role":"dev","title":"2"}]}`)

	now := time.Now()
	deliver(t, file, now)

	wt := sourceTasks(t, file)[0].Worktree
	work := filepath.Join(wt, "work")
	require.NoError(t, os.WriteFile(work, []byte("x"), 0o600))

	offer(t, file, `{"changes":[{"id":"A","change":"cancelled","by":"alex","text":"not\nneeded"}],"items":[{"id":"C","role":"dev","title":"3"}]}`)
	deliver(t, file, now.Add(time.Minute))

	all := sourceTasks(t, file)
	require.Len(t, all, 3)
	assert.Equal(t, task.Dropped, all[0].State)
	assert.Equal(t, "source tracker", all[0].Closed.By)
	assert.Contains(t, all[0].Closed.Note, "cancelled at the source tracker by ")
	assert.NotContains(t, all[0].Closed.Note, "\n")
	assert.FileExists(t, work)

	offer(t, file, "")
	deliver(t, file, now.Add(2*time.Minute))
	assert.Nil(t, held(t, log, "A"))

	got := reports(t, log, "A")
	assert.Equal(t, "dropped 2", got[len(got)-1])
}

// A lost claim drops the task, and the source hears no more of an item that is another crew's.
func TestSourceLost(t *testing.T) {
	file, log := sourceCrew(t)
	offer(t, file, `{"items":[{"id":"REC-1","role":"dev","title":"x"}]}`)

	now := time.Now()
	deliver(t, file, now)
	offer(t, file, `{"changes":[{"id":"REC-1","change":"lost"}]}`)

	for m := 1; m < 4; m++ {
		deliver(t, file, now.Add(time.Duration(m)*time.Minute))
	}

	assert.Equal(t, task.Dropped, sourceTasks(t, file)[0].State)
	assert.Equal(t, []string{"taken 1"}, reports(t, log, "REC-1"))
}

// source.on gives the source the questions about its own tasks and no other; the crew's own plugin gets them all, with the item.
func TestSourceQuestions(t *testing.T) {
	file := pluginCrew(t, "  dev: {}\n  sales: {}\n", `  - {name: tracker, on: [], source: {on: [ask, blocking, answered]}}
  - {name: phone, on: [ask, blocking, answered]}
`)
	log := recorder(t, file, "tracker", `[ "$ZMINA_PLUGIN_EVENT" = pull ] && echo '{"items":[{"id":"REC-1","role":"dev","title":"x"}]}'; exit 0`)
	phone := recorder(t, file, "phone", "")
	bypass(t, file, "on")

	now := time.Now()
	deliver(t, file, now)
	require.Len(t, sourceTasks(t, file), 1)

	_, _, err := zm(t, file, "todo", "add", "Which colour?", "--from", "dev", "--task", "T-1")
	require.NoError(t, err)
	_, _, err = zm(t, file, "todo", "add", "PRIVATE question?", "--from", "sales")
	require.NoError(t, err)

	deliver(t, file, now.Add(time.Minute))
	_, _, err = zm(t, file, "todo", "answer", "A-1", "blue")
	require.NoError(t, err)
	_, _, err = zm(t, file, "todo", "answer", "A-2", "PRIVATE answer")
	require.NoError(t, err)
	deliver(t, file, now.Add(2*time.Minute))

	questions := func(log string) (out []string) {
		for _, g := range told(t, log) {
			if g.Event == "ask" || g.Event == "blocking" || g.Event == "answered" {
				out = append(out, fmt.Sprint(g.Event, " ", g.Line["id"], " ", g.Line["source"]))
			}
		}

		return out
	}

	ref := "map[id:REC-1 plugin:tracker]"
	assert.Equal(t, []string{"ask A-1 " + ref, "answered A-1 " + ref}, questions(log))
	assert.ElementsMatch(t, []string{"ask A-1 " + ref, "ask A-2 <nil>", "answered A-1 " + ref, "answered A-2 <nil>"}, questions(phone))

	raw, err := os.ReadFile(log)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "PRIVATE")

	out, _, err := zm(t, file, "plugin", "ls")
	require.NoError(t, err)
	assert.Contains(t, out, "told of its own tasks' ask blocking answered")
}
