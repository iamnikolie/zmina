package work

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// TitleMax is how long a work's title may be, in characters.
const TitleMax = 120

// activityRe is a title that names what is being done rather than what changes: a review, an audit, a look into something.
// A work is an outcome; the doing is its steps.
var activityRe = regexp.MustCompile(`(?i)^\s*(review|re-review|audit|investigate|look into|research|check|analy[sz]e|` +
	`ревью|аудит|проверка|проверить|разобраться|исследовать|ресерч|изучить|огляд|перевірка|перевірити)\b`)

// idTitleRe is a title that starts with an id, a branch or a path: words of the ledger, not the owner's.
var idTitleRe = regexp.MustCompile(`^\s*([A-Z]{1,5}-\d+\b|[!#]\d+\b|\S*/\S*\b|zmina/t-\d+)`)

// Check says what is wrong with a work as it is filed: no title, no why, no done check, more than one line, a title
// too long, or a title that names the doing or an id rather than what changes for the owner. asIs lets a title the
// owner wrote stand, whatever it names.
func Check(w Work, asIs bool) error {
	var errs []error

	for _, f := range []struct{ name, value, hint string }{
		{"title", w.Title, "what changes for the owner, in a short plain sentence"},
		{"why", w.Why, "why it is wanted, and who asked"},
		{"done-when", w.DoneWhen, "a check anyone can run that says it is done"},
	} {
		v := strings.TrimSpace(f.value)

		switch {
		case v == "":
			errs = append(errs, fmt.Errorf("no --%s: %s", f.name, f.hint))
		case strings.ContainsAny(v, "\r\n"):
			errs = append(errs, fmt.Errorf("--%s: one line", f.name))
		}
	}

	if t := strings.TrimSpace(w.Title); t != "" && !asIs {
		switch {
		case len([]rune(t)) > TitleMax:
			errs = append(errs, fmt.Errorf("--title: at most %d characters, a short plain sentence", TitleMax))
		case activityRe.MatchString(t):
			errs = append(errs, fmt.Errorf("--title %q names the doing; say what changes for the owner (not \"audit the "+
				"login\" but \"nobody signs in with a stolen link\"); the doing is the work's steps; --as-is keeps it", t))
		case idTitleRe.MatchString(t):
			errs = append(errs, fmt.Errorf("--title %q starts with an id, a branch or a path; say what changes for the owner "+
				"in his words; --as-is keeps it", t))
		}
	}

	switch w.Delivery {
	case "", Auto, Artifact, Merge, Out:
	default:
		errs = append(errs, errors.New("--delivery: auto, artifact, merge or out"))
	}

	for _, p := range w.Parents {
		if _, err := ParseRef(p); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}
