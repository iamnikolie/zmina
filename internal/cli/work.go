package cli

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/execution"
	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/work"
	"github.com/iamnikolie/zmina/internal/workops"
)

// WorkBook is the crew's works with its tasks, ready to say what each work is.
func (a *App) WorkBook(s *shift.Shift) (*work.Book, error) {
	works, problems, err := WorkStore(s.Crew).Scan()
	if err != nil {
		return nil, err
	}

	for _, p := range problems {
		fmt.Fprintln(a.Err, "zmina: warning:", p)
	}

	tasks, taskProblems, err := TaskStore(s.Crew).Scan()
	if err != nil {
		return nil, err
	}

	b := workops.Book(s.Crew, localnode.NodeHere(), a.CrewKey(), works, tasks)
	b.Incomplete = b.Incomplete || len(problems) > 0 || len(taskProblems) > 0
	return b, nil
}

func ExecInputs(s *shift.Shift) execution.Inputs {
	return execution.Inputs{Crew: s.Crew, Task: s.Tasks.Get}
}
