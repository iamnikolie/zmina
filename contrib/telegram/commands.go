package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

// The owner's commands, in his private chat only (update checks who): /status, /todo, /d, /help. Each is claimed in the
// journal before it runs, as a press is, so a /d is given once. A crew is named by its label or a part of it; what the
// owner wrote is never a word of a command line: a /d's text is one argument after "--", built by the hub.

const helpText = `Команды (только тебе, только в личке):
/status [crew] — кто из ролей поднят
/todo [crew] — что ждёт тебя, и что решено без тебя
/d <crew> <текст> — строка диспетчеру этой crew, от тебя
/help — это сообщение

crew — ярлык (box/site) или его последняя часть (site); для /status и /todo хватит однозначного начала. Без crew — все.
Ответить на вопрос — кнопкой на его карточке или ответом (reply) на неё.`

// command runs one command and returns the messages it answers with (HTML).
func (s *state) command(ctx context.Context, t string) []string {
	word, rest := firstWord(t)
	word, _, _ = strings.Cut(strings.ToLower(word), "@")
	arg, _ := firstWord(rest)

	switch word {
	case "/start", "/help":
		return []string{escape(helpText)}
	case "/todo":
		labels, err := s.pick(arg, true)
		if err != "" {
			return []string{escape(err)}
		}

		return s.todoList(ctx, labels)
	case "/status":
		labels, err := s.pick(arg, true)
		if err != "" {
			return []string{escape(err)}
		}

		return s.statusList(ctx, labels)
	case "/d":
		return []string{escape(s.d(ctx, rest))}
	default:
		return []string{escape("Не знаю такой команды: " + cutRunes(word, 30) + ". /help — что я умею.")}
	}
}

// firstWord splits t at its first run of white space of any kind (a space, a tab, a line break, a no-break space): the
// word before it, and the rest as it was written after it, its inner line breaks kept. White space before the word is
// passed over.
func firstWord(t string) (string, string) {
	t = strings.TrimLeftFunc(t, unicode.IsSpace)

	i := strings.IndexFunc(t, unicode.IsSpace)
	if i < 0 {
		return t, ""
	}

	return t[:i], strings.TrimLeftFunc(t[i:], unicode.IsSpace)
}

// pick is the crews an argument names, in the config's order: none, every crew; else the label itself, else the last part
// of a label, the first that names any (case aside); and only for a read (prefix), else the start of a label or of its last
// part. Two or more found by the same rule are no answer: the owner names it whole.
func (s *state) pick(arg string, prefix bool) ([]string, string) {
	if arg == "" {
		return slices.Clone(s.hub.order), ""
	}

	a := strings.ToLower(arg)
	rules := []func(l string) bool{
		func(l string) bool { return l == a },
		func(l string) bool { return shortLabel(l) == a },
	}

	if prefix {
		rules = append(rules,
			func(l string) bool { return strings.HasPrefix(l, a) },
			func(l string) bool { return strings.HasPrefix(shortLabel(l), a) })
	}

	for _, rule := range rules {
		var found []string

		for _, l := range s.hub.order {
			if rule(strings.ToLower(l)) {
				found = append(found, l)
			}
		}

		switch {
		case len(found) == 1:
			return found, ""
		case len(found) > 1:
			return nil, fmt.Sprintf("«%s» подходит к нескольким: %s. Назови полностью.", cutRunes(arg, 40), strings.Join(found, ", "))
		}
	}

	return nil, fmt.Sprintf("Нет такой crew: «%s». Есть: %s.", cutRunes(arg, 40), strings.Join(s.hub.order, ", "))
}

// d is /d <crew> <text>: the owner's line to that crew's dispatcher. The crew must be named exactly (a write is never
// guessed from a prefix).
func (s *state) d(ctx context.Context, rest string) string {
	arg, text := firstWord(rest)
	if arg == "" || oneLine(text) == "" {
		return "Формат: /d <crew> <текст>"
	}

	labels, why := s.pick(arg, false)
	if why != "" {
		return why
	}

	text, err := checkDispatch(text)
	if err != nil {
		return "Не передано: " + err.Error() + "."
	}

	label := labels[0]

	o, said := s.dispatch(ctx, s.crews[label], text)
	s.logf("%s: /d, %d chars: %s: %s", label, len([]rune(text)), o, said)

	switch o {
	case done:
		return shortLabel(label) + ": передано диспетчеру · " + cmp.Or(said, "?")
	case unknown:
		return shortLabel(label) + ": не знаю, дошло ли (" + cmp.Or(said, "?") + "). Строка могла дойти: прежде чем слать её снова, " +
			"посмотри у диспетчера или в /status."
	}

	return shortLabel(label) + ": не передано: " + cmp.Or(said, "?")
}

// rolesShown is how many up roles of a crew /status lists.
const rolesShown = 12

// statusList is /status: each crew of labels, the ticker's line and its roles that are up, one line each.
func (s *state) statusList(ctx context.Context, labels []string) []string {
	now := s.now()

	all := make([]Status, len(labels))
	errs := make([]error, len(labels))

	each(labels, func(i int, l string) { all[i], errs[i] = s.status(ctx, s.crews[l]) })

	var p pager

	for i, l := range labels {
		if i > 0 {
			p.line(func(t *text) {})
		}

		if errs[i] != nil {
			s.logf("%s: status: %v", l, errs[i])
			p.line(func(t *text) {
				t.bold(shortLabel(l))
				t.add(" · нет ответа: " + cutRunes(errs[i].Error(), 200))
			})

			continue
		}

		var up []RoleStatus

		for _, r := range all[i].Roles {
			if r.State == "up" {
				up = append(up, r)
			}
		}

		p.line(func(t *text) {
			t.bold(shortLabel(l))
			t.add(fmt.Sprintf(" · поднято %d из %d", len(up), len(all[i].Roles)))
		})

		if all[i].Ticker != "" {
			p.line(func(t *text) { t.ital(all[i].Ticker) })
		}

		for j, r := range up {
			if j == rolesShown {
				p.line(func(t *text) { t.ital(fmt.Sprintf("… ещё %d", len(up)-rolesShown)) })

				break
			}

			p.line(func(t *text) { t.code(roleRow(r, now)) })
		}
	}

	return p.done()
}

// roleRow is a role's line in /status: name, status, for how long, how full its context is, its tasks.
func roleRow(r RoleStatus, now time.Time) string {
	row := cutRunes(r.Role, 24) + "  " + cmp.Or(r.Status, "?")

	if !r.Since.IsZero() {
		row += "  " + since(now.Sub(r.Since))
	}

	if r.ContextMax > 0 {
		row += fmt.Sprintf("  %d%%", min(100, max(0, r.Context*100/r.ContextMax)))
	}

	if len(r.Tasks) > 0 {
		row += "  " + cutRunes(strings.Join(r.Tasks, ","), 40)
	}

	return row
}

// since is a span in /status's words.
func since(d time.Duration) string {
	switch {
	case d < 0:
		return "0м"
	case d < 90*time.Second:
		return fmt.Sprintf("%dс", int(d.Seconds()))
	case d < 90*time.Minute:
		return fmt.Sprintf("%dм", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dч", int(d.Hours()))
	default:
		return fmt.Sprintf("%dд", int(d.Hours()/24))
	}
}

// pager lays lines into as many messages as they take: a line never split, a message never over what Telegram takes.
type pager struct {
	parts []string
	t     text
}

// line adds one line, drawn by draw.
func (p *pager) line(draw func(t *text)) {
	var l text

	draw(&l)

	if l.shown+1 > p.t.left() {
		p.flush()
	}

	if p.t.b.Len() > 0 {
		p.t.nl()
	}

	p.t.raw(l.html(), "")
	p.t.shown += l.shown
}

func (p *pager) flush() {
	if p.t.html() != "" {
		p.parts = append(p.parts, p.t.html())
	}

	p.t = text{}
}

// done is the messages.
func (p *pager) done() []string {
	p.flush()

	return p.parts
}
