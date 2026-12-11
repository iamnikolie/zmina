package pass

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/crew"
)

// The dispatcher's steps are a closed list, and none of them changes the crew: seats, keys, role files and the crew file change
// by the owner's word, through the UI seat or the crew's own consultant seat (docs/dispatch-plan.md, principle 5, item 24).
// The test pins it in three ways: the ops the model may name, each op's commands, and the pass's reach into the crew package.

// The model may name six ops and no other; the schema it answers by lists exactly them.
func TestTheDispatcherHasSixStepsAndNoStepOfTheCrew(t *testing.T) {
	var schema struct {
		Properties struct {
			Actions struct {
				Items struct {
					Properties struct {
						Op struct {
							Enum []string `json:"enum"`
						} `json:"op"`
					} `json:"properties"`
				} `json:"items"`
			} `json:"actions"`
		} `json:"properties"`
	}

	require.NoError(t, json.Unmarshal([]byte(Schema), &schema))
	assert.ElementsMatch(t, []string{OpTell, OpRestart, OpReassign, OpTask, OpOwner, OpNone},
		schema.Properties.Actions.Items.Properties.Op.Enum,
		"a new step is a decision about what the dispatcher may change: it needs this test, and plan item 24, read again")
}

// Every step, whoever names it (the model or an order), runs only zmina commands that move work or words: a line, a restart of a seat,
// a task or its role, a question to the owner's todo. None of the commands that change the crew file, the seats or the rules.
func TestEveryStepRunsOnlyCommandsThatLeaveTheCrewAlone(t *testing.T) {
	z := &fakeZmina{}
	batches := [][]Action{
		{
			{Op: OpTell, Role: "dev", Text: "go on", Why: "idle"},
			{Op: OpTask, Title: "Fix login", Text: "fix the login page", Why: "owner asked"},
			{Op: OpTask, Role: "lead", Title: "Look at it", Text: "look", Why: "owner asked"},
			{Op: OpOwner, Title: "Which?", Text: "one or two", Options: []string{"one", "two"}, Rec: "one", Why: "his call"},
			{Op: OpNone, Why: "nothing"},
		},
		{{Op: OpRestart, Role: "dev", Why: "frozen after the nudge"}},               // the ladder: a nudge, then a restart,
		{{Op: OpReassign, Task: "T-1", Subject: "dev", Role: "lead", Why: "stuck"}}, // then the task goes to another seat
	}

	o, _ := options(t, z, Answer{}, 0.02, nil)
	o.Rules = func() Rules {
		return Rules{Roles: []string{"dev", "dispatcher", "lead"}, Dispatch: &crew.Dispatch{Orders: []crew.Order{
			{ID: "o-task", When: crew.OrderWhen{From: "zmina", Has: "alpha"}, Do: crew.OrderDo{Task: "route", Title: "T"}},
			{ID: "o-tell", When: crew.OrderWhen{From: "zmina", Has: "beta"}, Do: crew.OrderDo{Tell: "hi", To: "lead"}},
			{ID: "o-owner", When: crew.OrderWhen{From: "zmina", Has: "gamma"}, Do: crew.OrderDo{Owner: "Q"}},
			{ID: "o-none", When: crew.OrderWhen{From: "zmina", Has: "delta"}, Do: crew.OrderDo{None: true}},
		}}}
	}

	for i, acts := range batches {
		o.Seat = func(_ context.Context, _, _ string, _ float64, out any) (float64, error) {
			*(out.(*Answer)) = Answer{Summary: "step", Actions: acts}

			return 0.01, nil
		}

		res := Handle(context.Background(), o, "[zmina] S-4 dev: idle 20m holding T-1 (zmina S-4)\n"+
			"[zmina] S-5 zmina: alpha · S-6 zmina: beta · S-7 zmina: gamma · S-8 zmina: delta (zmina S-5 S-6 S-7 S-8)")
		require.NoError(t, res.Err, "batch %d", i)
		require.NotEmpty(t, res.Done, "batch %d: the steps ran: %v", i, res.Refused)
	}

	// What a run may call: reads of the crew, a line, a restart, a task new or set, a todo add, the ack of what it took.
	allowed := map[string][]string{
		"ls": nil, "peek": nil, "ack": nil, "send": nil, "restart": nil,
		"task": {"ls", "new", "set"},
		"todo": {"add"},
	}

	var seen []string

	for _, c := range z.calls {
		cmd := c[0]
		if sub, ok := allowed[cmd]; ok {
			if sub != nil {
				require.Greater(t, len(c), 1, "%v", c)
				assert.Contains(t, sub, c[1], "zmina %s %s is no step of the dispatcher", cmd, c[1])
			}
		} else {
			assert.Fail(t, "the dispatcher ran a command that is no step of its own", "zmina %s", strings.Join(c, " "))
		}

		seen = append(seen, cmd)
	}

	// Each of the steps that move something was run, so the list above is not a list of nothing.
	for _, want := range []string{"send", "restart", "task", "todo"} {
		assert.Contains(t, seen, want)
	}

	for _, c := range z.calls {
		assert.NotContains(t, []string{"seat", "crew", "rules", "kit", "lesson", "learn", "org", "node", "alias", "sim"}, c[0])
	}
}

// The pass reaches into the crew package for what a crew file says of dispatch (its types and limits) and for nothing that
// writes: no loader, no seat edit, no history, no commit of the file. The package has no way to change the crew file.
func TestThePassTouchesNoCrewFunction(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)

	allowed := []string{"Crew", "Dispatch", "Order", "OrderDo", "OrderWhen",
		"DefaultDispatchNudges", "DefaultDispatchWindow", "DefaultOwnerQuestions"}

	var used []string

	fset := token.NewFileSet()

	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}

		f, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)

		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == "crew" {
					used = append(used, sel.Sel.Name)
				}
			}

			return true
		})
	}

	sort.Strings(used)
	used = slices.Compact(used)

	for _, name := range used {
		assert.Contains(t, allowed, name, "internal/pass uses crew.%s: it must not reach anything that changes the crew file", name)
	}
}
