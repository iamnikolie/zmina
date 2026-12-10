package workops

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/work"
)

// WrapWork files the work of its own a task of no work is: its title is the task's (as the filer wrote it), why who asked
// and what, done when its criteria hold or it is done and handed over.
func WrapWork(s *shift.Shift, n task.Task) (*work.Work, error) {
	title := strings.TrimSpace(n.Headline())
	if title == "" {
		title = n.ID
	}

	by := s.By
	if by == "" || by == crew.ByHand {
		by = "the owner"
	}

	w := work.Work{Title: txt.ClipRunes(title, work.TitleMax), Why: txt.ClipRunes("asked by "+by+": "+firstLineOf(n.Asked), 300),
		DoneWhen: "the task is done and handed over", Project: n.Project, By: s.By, Lang: s.Crew.OwnerLang}
	if len(n.Criteria) > 0 {
		w.DoneWhen = txt.ClipRunes(strings.Join(n.Criteria, "; "), 300)
	}

	if err := work.Check(w, true); err != nil {
		return nil, fmt.Errorf("the task's own work: %w", err)
	}

	made, err := (&work.Store{Dir: s.Crew.Layout().Works()}).Add(w, s.Now())
	if err != nil {
		return nil, err
	}

	s.Log("", "work", made.ID, "new, of its own task: "+made.Title)

	return &made, nil
}

// firstLineOf is the first line of text with words, trimmed.
func firstLineOf(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}

	return ""
}

// OutwardYes checks that ask is the owner's yes for work w to go outside: a decision about it (the work, or one of its
// steps), closed by the owner himself (his hand, the cockpit, a plugin in his voice) with yes or his words, and not
// spent on something that went out already.
func OutwardYes(w work.Work, ask asks.Ask, tasks *task.Store) error {
	about := ask.Work == w.ID
	if !about && ask.Task != "" {
		if t, err := tasks.Get(ask.Task); err == nil {
			for _, r := range t.Works {
				about = about || work.SameRef(r, w.ID)
			}
		}
	}

	switch {
	case !about:
		return fmt.Errorf("%s is not about %s: ask the owner about this work (zmina todo add --decide --work %s …)", ask.ID, w.ID, w.ID)
	case ask.Open():
		return fmt.Errorf("%s is not answered yet: nothing goes out before the owner says yes", ask.ID)
	case ask.State != asks.Yes && ask.State != asks.Answered:
		return fmt.Errorf("%s was closed as %s, not a yes: nothing goes out", ask.ID, ask.State)
	case !strings.HasPrefix(ask.ClosedBy, "owner") && !strings.HasPrefix(ask.ClosedBy, "plugin "):
		return fmt.Errorf("%s was answered by %s, not by the owner: a yes to go outside is his own", ask.ID, txt.Or(ask.ClosedBy, "zmina"))
	}

	for _, o := range w.Out {
		if o.Yes == ask.ID {
			return fmt.Errorf("%s was the yes for %q already: one yes, one thing out; ask again", ask.ID, o.What)
		}
	}

	return nil
}

// Rounds is the review rounds task t gets out of the crew file's: the fewest its works here allow.
func Rounds(c *crew.Crew, t task.Task, rounds int) int {
	if len(t.Works) == 0 {
		return rounds
	}

	var ws []work.Work

	for _, ref := range t.Works {
		if w, err := (&work.Store{Dir: c.Layout().Works()}).Get(ref); err == nil {
			ws = append(ws, w)
		}
	}

	return work.ReviewRounds(ws, rounds)
}
