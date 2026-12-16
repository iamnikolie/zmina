package asking

import (
	"context"
	"fmt"
	"time"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/ops/orgview"
	"github.com/iamnikolie/zmina/internal/todoflow"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/word"
)

// repeatWait is how long todo add waits for the far nodes of the organization while it checks a question against the
// owner's word: a node that has not answered by then is not read, and the question is asked.
const repeatWait = 10 * time.Second

// repeatOf checks ask, a new question to the owner, against his word anywhere in the organization. A question on a topic
// (--about) he settled at most word.MaxAge ago is refused with his word, exit word.RefusedExit, and the asker is told it.
// One in nearly the same words as a question he answered is asked as usual: like is that answer, for a line beside it. A
// node not read in time is passed over: what was not read never refuses a question.
func (a *area) repeatOf(ctx context.Context, ask asks.Ask, now time.Time) (like *word.Said, err error) {
	ctx, cancel := context.WithTimeout(ctx, repeatWait)
	defer cancel()

	all, _ := orgview.SaidOrg(a.App, ctx)

	if l, ok := word.Like(ask.Text, all); ok {
		like = &l
	}

	s, ok := word.Repeat(ask.About, all, now)
	if !ok {
		return like, nil
	}

	where := s.Crew
	if s.Node != "" {
		where += " on " + s.Node
	}

	var what string

	if s.Kind == word.KindWord {
		what = fmt.Sprintf("not asked: the owner already said it (%s about «%s», heard by %s in %s, %s ago): «%s»", s.Ref,
			todoflow.Quoted(s.About, 120), txt.Dash(s.Role), where, txt.Age(now.Sub(s.At)), todoflow.Quoted(s.Words, 600))
	} else {
		what = fmt.Sprintf("not asked: the owner already answered it (%s about «%s» in %s, %s ago, «%s»): «%s»", s.Ref,
			todoflow.Quoted(s.About, 120), where, txt.Age(now.Sub(s.At)), todoflow.Quoted(s.Question, 200), todoflow.Quoted(s.Words, 600))
	}

	return nil, &cli.ExitError{Code: word.RefusedExit, Msg: fmt.Sprintf("%s. His word on a topic holds for %d days. Go on by it; "+
		"if something changed since, ask again with --again \"<what changed>\"", what, int(word.MaxAge.Hours()/24))}
}

// likeLine is the line the asker is told beside a question in nearly the same words as one the owner answered.
func likeLine(l word.Said, loc *time.Location) string {
	where := l.Crew
	if l.Node != "" {
		where += " on " + l.Node
	}

	return fmt.Sprintf("he answered a question like this on %s: «%s» (%s in %s)", l.At.In(loc).Format("2006-01-02"),
		todoflow.Quoted(l.Words, 600), l.Ref, where)
}
