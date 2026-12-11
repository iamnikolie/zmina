package benchmark

import (
	"context"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/cost"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/stretchr/testify/require"
)

func TestMatchedExclusions(t *testing.T) {
	start := time.Unix(1, 0)
	var tasks []task.Task
	var cells []cost.Cell
	for i, id := range []string{"T-1", "T-2", "T-3", "T-4", "T-5", "T-6"} {
		role := "dev"
		if i == 1 {
			role = "qa"
		}
		entry := task.Task{ID: id, Asked: "text", Role: role, State: task.Done, Created: start, Closed: &task.Closure{At: start.Add(time.Minute)}}
		if i == 4 {
			entry.Project = "other"
		}
		if i == 5 {
			entry.Created = start.Add(-time.Hour)
		}
		tasks = append(tasks, entry)
		if i == 2 {
			continue
		}
		c := cost.Cell{Role: role, Model: "trial", Task: id, Turns: 1, Cost: 2}
		cells = append(cells, c)
		if i == 3 {
			c.Model = "other"
			cells = append(cells, c)
		}
	}
	h := Match(tasks, cells, start)
	require.Equal(t, 5, h.Terminal)
	require.Equal(t, 1, h.Unattributed)
	require.Equal(t, 1, h.Mixed)
	require.Equal(t, 1, h.Unmatched)
	require.Equal(t, 2, h.Matched)
	require.Len(t, h.Rows, 2)
	require.Equal(t, 1.0, h.Rows[0].Minutes)
	require.Equal(t, 2.0, h.Rows[1].Cost)
}

const example = `{"variants":[{"name":"solo","role":"dev","model":"small","strategy":"one","team":["dev"]},{"name":"pair","role":"dev","model":"large","strategy":"two","team":["dev","qa"]}],"cases":[{"id":"a","workload":"copy","input":"a","expected":"a"},{"id":"b","workload":"copy","input":"b","expected":"b"},{"id":"c","workload":"check","input":"c","expected":"c"},{"id":"d","workload":"check","input":"d","expected":"d"}]}`

func TestMatchedTrials(t *testing.T) {
	suite, err := Parse([]byte(example))
	require.NoError(t, err)
	var inputs []string
	call := func(_ context.Context, r Request) (Response, error) {
		inputs = append(inputs, r.Input+r.Variant.Name)
		cost := int64(len(r.Variant.Team))
		ans := r.Input
		if r.Variant.Name == "solo" && ans == "c" {
			ans = "wrong"
		}
		return Response{Answer: &ans, Cost: &cost}, nil
	}
	r, err := Run(t.Context(), suite, 2, time.Second, call)
	require.NoError(t, err)
	require.Len(t, r.Trials, 16)
	require.Equal(t, []string{"asolo", "apair", "apair", "asolo"}, inputs[:4])
	require.Equal(t, r.Trials[0].InputHash, r.Trials[1].InputHash)
	require.Equal(t, "pair", r.Workloads[0].Preferred)
	require.Equal(t, "solo", r.Workloads[1].Preferred)
	r, err = Run(t.Context(), suite, 1, time.Second, func(_ context.Context, q Request) (Response, error) { return Response{Answer: &q.Input}, nil })
	require.NoError(t, err)
	require.Empty(t, r.Workloads[0].Preferred)
	require.Contains(t, r.Workloads[0].Reason, "pricing")
	r, err = Run(t.Context(), suite, 1, time.Second, func(context.Context, Request) (Response, error) { return Response{}, context.DeadlineExceeded })
	require.NoError(t, err)
	require.Empty(t, r.Workloads[0].Preferred)
	require.Equal(t, 2, r.Workloads[0].Scores[0].Errors)
	require.Len(t, r.Trials, 8)
	_, err = Run(t.Context(), suite, 0, time.Second, call)
	require.Error(t, err)
}
