package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/plugin"
)

// The owner's side: a press of a button, a reply in words to a card, a command. Each is one Telegram update, and an update
// is claimed before it is acted on: the offset past it is written to updates.json first (the command journal), so an
// update is acted on at most once; one whose claim cannot be written is refused, not run without it.

// Offset is updates.json: the next update the hub takes.
type Offset struct {
	Next int64 `json:"next"`
}

func checkOffset(o Offset) error {
	if o.Next < 0 {
		return errors.New("next: below 0")
	}

	return nil
}

func (h *hub) offsetPath() string { return filepath.Join(h.State, "updates.json") }

// readOffset reads updates.json (none: start at 0).
func (s *state) readOffset() (int64, error) {
	o, err := load(s.offsetPath(), checkOffset)
	if missing(err) {
		return 0, nil
	}

	return o.Next, err
}

// errClaimed is an update below the journal's offset: claimed before, so acted on (or refused) before.
var errClaimed = errors.New("claimed already")

// claim writes the offset past update u before it is acted on, against the journal as it is at that moment (not as it was
// when the poll began): one that does not read is left as it is and nothing is claimed; an update below its offset is
// errClaimed.
func (s *state) claim(u Update) error {
	next, err := s.readOffset()
	if err != nil {
		return err
	}

	if u.ID < next {
		return errClaimed
	}

	return save(s.offsetPath(), Offset{Next: u.ID + 1}, checkOffset)
}

// updates handles a batch of updates in order, each claimed first. It returns the offset to fetch from next, and false
// when it stopped at an update whose claim could not be read or written (that one and those after are fetched again).
func (s *state) updates(ctx context.Context, ups []Update) (int64, bool) {
	var next int64

	for _, u := range ups {
		err := s.claim(u)
		if errors.Is(err, errClaimed) {
			s.logf("update %d: claimed before, passed over", u.ID)

			continue
		}

		if err != nil {
			s.refuseUnclaimed(ctx, u, err)

			return u.ID, false
		}

		next = u.ID + 1

		s.update(ctx, u)
	}

	return next, true
}

// refuseUnclaimed tells the owner his press or command was not taken: the journal did not read, or could not be written.
func (s *state) refuseUnclaimed(ctx context.Context, u Update, err error) {
	say := "Не принято: журнал команд не пишется. Ответь в терминале."

	if errors.As(err, new(*Corrupt)) {
		s.corrupt(err)

		say = "Не принято: журнал команд не читается. Ответь в терминале."
	} else {
		s.fault("claim", "журнал команд не пишется ("+err.Error()+"): нажатия и команды не выполняются, пока он не пишется.")
	}

	if s.told["claim "+strconv.FormatInt(u.ID, 10)] {
		return
	}

	s.told["claim "+strconv.FormatInt(u.ID, 10)] = true

	if p := u.Press; p != nil && s.ownerPress(p) {
		_ = s.bot.AnswerPress(ctx, p.ID, say)
	}
}

func (s *state) ownerPress(p *Press) bool {
	return p.From.ID == s.OwnerID && p.Msg != nil && p.Msg.Chat.ID == s.OwnerID && p.Msg.Chat.Type == "private"
}

func (s *state) ownerMsg(m *TgMsg) bool {
	return m.From != nil && m.From.ID == s.OwnerID && m.Chat.ID == s.OwnerID && m.Chat.Type == "private"
}

// update acts on one claimed update: only the owner's, in his private chat with the bot; anything else is passed over.
func (s *state) update(ctx context.Context, u Update) {
	switch {
	case u.Press != nil:
		if !s.ownerPress(u.Press) {
			s.logf("update %d: a press not from the owner's chat, passed over", u.ID)

			return
		}

		s.press(ctx, u.Press)
	case u.Msg != nil:
		if !s.ownerMsg(u.Msg) {
			s.logf("update %d: a message not from the owner's chat, passed over", u.ID)

			return
		}

		s.message(ctx, u.Msg)
	}
}

var pressRe = regexp.MustCompile(`^z:([0-9a-f]{16}):([0-9a-f]{8}):(y|d|[1-9][0-9]?)$`)

// press runs the answer a button stands for, when the card is still the one it was shown with. What came of it is said on
// the press; when Telegram no longer takes that (an answer on a far machine can outlast its wait), in the chat, as a reply
// to the card.
func (s *state) press(ctx context.Context, p *Press) {
	say := func(t string) {
		if err := s.bot.AnswerPress(ctx, p.ID, t); err != nil {
			s.logf("press %s: %v", p.ID, err)

			if _, err := s.bot.Send(ctx, s.OwnerID, Message{HTML: escape(t), Silent: true, ReplyTo: p.Msg.ID}); err != nil {
				s.logf("press %s: said in the chat: %v", p.ID, err)
			}
		}
	}

	m := pressRe.FindStringSubmatch(p.Data)
	if m == nil {
		if strings.HasPrefix(p.Data, "z:") {
			say("Это карточка прежнего хаба: ответь в терминале или найди вопрос в /todo.")

			return
		}

		say("Не знаю такой кнопки.")

		return
	}

	k, r, tap := m[1], m[2], m[3]

	card, have, err := s.readCard(k)
	if err != nil {
		s.corrupt(err)
		say("Карточка не читается: ответь в терминале.")

		return
	}

	switch {
	case !have:
		say("Карточка устарела.")

		return
	case card.Closed != nil:
		say("Уже закрыто.")

		return
	case !card.hasMsg(p.Msg.ID):
		say("Карточка устарела.")

		return
	case rev(card.Event) != r:
		say("Вопрос изменился с тех пор: смотри новую карточку.")

		return
	}

	argv, label, how := tapArgv(card.Event, tap)
	if argv == nil {
		say("Нет такого ответа.")

		return
	}

	o, said := s.answer(ctx, card.Crew, argv, "")

	switch o {
	case unknown:
		say(unknownAnswer(said))

		return
	case notDone:
		say("Не принято: " + said)

		return
	}

	say("Принято.")

	card.Closed = &Closed{At: s.now().UTC(), How: how, By: "owner", Text: label}
	s.close(ctx, card)
}

// tapArgv is the argv of a button of a card's event, its words, and how it closes the card.
func tapArgv(ev plugin.Event, tap string) ([]string, string, string) {
	a := ev.Answer
	if a == nil || ev.NeedsTerminal || ev.Test {
		return nil, "", ""
	}

	switch tap {
	case "y":
		if ev.Action != "" {
			return a.Yes, "да, push", plugin.HowAnswered
		}

		return a.Yes, "да: " + ev.Recommendation, plugin.HowAnswered
	case "d":
		return a.Done, "готово", plugin.HowDone
	}

	n, _ := strconv.Atoi(tap)
	for _, o := range a.Options {
		if o.N == n {
			how := plugin.HowAnswered
			if ev.Event == plugin.Dialog {
				how = plugin.HowChosen
			}

			return o.Argv, optionText(ev, n), how
		}
	}

	return nil, "", ""
}

// answer runs an answer's argv for the crew of label (the owner's words in place of textHolder, when there are), on its
// machine, and says what came of it and what it said.
func (s *state) answer(ctx context.Context, label string, argv []string, words string) (outcome, string) {
	cc, ok := s.crews[label]
	if !ok {
		return notDone, "экипажа нет в конфиге"
	}

	if words != "" {
		i := slices.Index(argv, textHolder)
		if i < 0 {
			return notDone, "у этого вопроса нет ответа словами"
		}

		argv = slices.Clone(argv)
		argv[i] = words
	}

	if err := checkArgv(argv, cc.Crew, s.Name); err != nil {
		return notDone, err.Error()
	}

	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	if cc.remote() {
		return s.remoteAnswer(ctx, cc, argv)
	}

	out, code, err := s.run(ctx, argv, nil, []string{"ZMINA_PLUGIN=" + s.Name})

	switch {
	case ctx.Err() != nil:
		return unknown, "ответ не кончился вовремя: " + cmp.Or(firstLine(out), ctx.Err().Error())
	case err != nil:
		return notDone, err.Error()
	case code != 0:
		return notDone, firstLine(out)
	}

	return done, firstLine(out)
}

// unknownAnswer is what the owner is told of an answer whose outcome is not known.
func unknownAnswer(said string) string {
	return "Не знаю, принято ли (" + cmp.Or(said, "?") + "). Ответ мог дойти: прежде чем ответить снова, посмотри /todo или в терминале."
}

// firstLine is the first line of what a program said, cut for a phone.
func firstLine(out []byte) string {
	t := strings.TrimSpace(string(out))
	if i := strings.IndexByte(t, '\n'); i >= 0 {
		t = t[:i]
	}

	return cutRunes(t, 300)
}

// checkArgv is the shape every argv the hub runs has, whoever built it: zmina on this crew file, a todo verb, choose or
// send, through this plugin, every flag before a "--" or a choose's own. The remote side checks it again.
func checkArgv(argv []string, crew, name string) error {
	bad := errors.New("not an answer the hub runs")

	if len(argv) < 7 || argv[0] != "zmina" || argv[1] != "--crew" || argv[2] != crew {
		return bad
	}

	rest := argv[3:]

	switch rest[0] {
	case "todo":
		// todo <verb> --by <name> [--rec-sum <16 hex> | --action-sum <64 hex>] -- <id> [words]
		if !slices.Contains([]string{"answer", "done", "yes"}, rest[1]) || rest[2] != "--by" || rest[3] != name {
			return bad
		}

		tail := rest[4:]

		if rest[1] == "yes" {
			switch {
			case len(tail) >= 2 && tail[0] == "--rec-sum" && regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(tail[1]):
				tail = tail[2:]
			case len(tail) >= 2 && tail[0] == "--action-sum" && actionRe.MatchString(tail[1]):
				tail = tail[2:]
			default:
				return errors.New("a yes without the sum of what was shown is not taken")
			}
		}

		if len(tail) < 2 || tail[0] != "--" || !itemIDRe.MatchString(tail[1]) {
			return bad
		}

		if rest[1] == "answer" && (len(tail) != 3 || tail[2] == "" || len([]rune(tail[2])) > 2000) {
			return bad
		}

		if rest[1] != "answer" && len(tail) != 2 {
			return bad
		}
	case "choose":
		// choose <role> <n> --dialog <id> --by <name>
		if len(rest) != 7 || !roleRe.MatchString(rest[1]) || !regexp.MustCompile(`^[1-9]$`).MatchString(rest[2]) ||
			rest[3] != "--dialog" || !dialogIDRe.MatchString(rest[4]) || rest[5] != "--by" || rest[6] != name {
			return bad
		}
	case "send":
		// send --by <name> --dialog <id> -- <role> <words>
		if len(rest) != 8 || rest[1] != "--by" || rest[2] != name || rest[3] != "--dialog" || !dialogIDRe.MatchString(rest[4]) ||
			rest[5] != "--" || !roleRe.MatchString(rest[6]) || rest[7] == "" || len([]rune(rest[7])) > 2000 {
			return bad
		}
	default:
		return bad
	}

	return nil
}

// message is a line the owner wrote: a reply to a card is his answer in words; a command is a command.
func (s *state) message(ctx context.Context, m *TgMsg) {
	t := strings.TrimSpace(m.Text)

	reply := func(html string) {
		if _, err := s.bot.Send(ctx, s.OwnerID, Message{HTML: html, Silent: true}); err != nil {
			s.logf("reply: %v", err)
		}
	}

	switch {
	case t == "":
		return
	case m.ReplyTo != nil && !strings.HasPrefix(t, "/"):
		reply(s.words(ctx, m.ReplyTo.ID, t))
	case strings.HasPrefix(t, "/"):
		for _, part := range s.command(ctx, t) {
			reply(part)
		}
	default:
		reply(escape("Это не команда. Чтобы ответить словами, ответь (reply) на карточку. /help — что я умею."))
	}
}

// words gives the owner's words to the card the message he replied to is of.
func (s *state) words(ctx context.Context, msgID int64, words string) string {
	if len([]rune(words)) > 2000 {
		return escape("Не принято: длиннее 2000 знаков.")
	}

	good, bad, err := s.cards()
	if err != nil {
		return escape("Не принято: карточки не читаются.")
	}

	for _, e := range bad {
		s.corrupt(e)
	}

	for _, c := range good {
		m, ok := c.msg(msgID)
		if !ok {
			continue
		}

		if c.Closed != nil {
			return escape("Уже закрыто.")
		}

		// Words are to the question the message showed: one asked since in other words is not that one.
		if m.Rev != rev(c.Event) {
			return escape("Не принято: вопрос изменился с тех пор, смотри новую карточку.")
		}

		if c.Event.Answer == nil || c.Event.Answer.Text == nil || c.Event.NeedsTerminal || c.Event.Test {
			return escape("На этот вопрос словами отсюда не ответить: ответь в терминале.")
		}

		o, said := s.answer(ctx, c.Crew, c.Event.Answer.Text, words)

		switch o {
		case unknown:
			return escape(unknownAnswer(said))
		case notDone:
			return escape("Не принято: " + said)
		}

		c.Closed = &Closed{At: s.now().UTC(), How: plugin.HowAnswered, By: "owner", Text: words}
		s.close(ctx, c)

		return escape(fmt.Sprintf("Принято: %s · %s.", shortLabel(c.Crew), c.Event.ID))
	}

	if len(bad) > 0 {
		return escape("Не принято: карточка не читается; ответь в терминале.")
	}

	return escape("Это не карточка вопроса: ответь (reply) на карточку.")
}

func escape(s string) string {
	var t text

	t.add(s)

	return t.html()
}
