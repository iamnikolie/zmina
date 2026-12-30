package ledger

import (
	"fmt"

	"github.com/iamnikolie/zmina/internal/task"
)

// SourceAdd puts what a source said later of a task's item, an edit or a message, behind the task's text, in one write with src,
// which keeps that it was taken: the same one is never added twice. title replaces the task's when it is not empty.
func (l *Ledger) SourceAdd(id string, src task.Source, title, text string) (task.Task, error) {
	t, err := l.Store.Get(id)
	if err != nil {
		return t, err
	}

	if !t.State.Active() {
		return t, fmt.Errorf("%s is %s", id, t.State)
	}

	src.Unsaid = true
	t.Source = &src
	t.Asked += "\n\n" + text
	t.Updated = l.Now()

	if title != "" {
		t.Title = title
	}

	return t, l.Store.Put(t)
}

// SourceSaid records that the seat of a task was told of what its source added.
func (l *Ledger) SourceSaid(id string) error {
	t, err := l.Store.Get(id)
	if err != nil || t.Source == nil || !t.Source.Unsaid {
		return err
	}

	t.Source.Unsaid = false

	return l.Store.Put(t)
}

// RepoThere reports whether a repo a source names, by its directory under the crew's dir or by a path, is one here.
func (l *Ledger) RepoThere(repo string) bool {
	_, err := l.repo(repo)

	return err == nil
}
