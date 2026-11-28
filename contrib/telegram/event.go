package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/plugin"
)

// What zmina tells the hub is plugin.Event, the contract on main: one line, fields added without moving "v", unknown ones
// ignored. zmina writes no null (an empty field is left out), each key once and as its field is named, so a line with a
// null in a field the hub knows, a key twice or a known key in another case is not zmina's and is refused whole: the
// decoder would read it as something else than it says (a null class as none, the last of two classes, "Class" as class).
// A line is decoded into that type (a
// field of the wrong type is an error of the decoder), checked (every time it carries one that reads), and its
// answers bound: an argv is kept only when it is exactly the argv the hub itself builds from what the event shows, so a
// button never runs what the card does not show (a yes without the sum of the shown recommendation, an option whose
// words are not the option's). The card keeps the event as bound; reading a card binds it again and refuses one that
// changes.

var (
	itemIDRe   = regexp.MustCompile(`^[ATL]-[0-9]{1,9}$`)
	dialogIDRe = regexp.MustCompile(`^([a-z][a-z0-9-]{0,30}(?:#[0-9]{1,6})?):[0-9a-zA-Z_-]{1,64}(?::[0-9a-zA-Z_-]{1,64})?$`)
	roleRe     = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}(#[0-9]{1,6})?$`)
	actionRe   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// textHolder is the word of a text answer's argv the owner's words replace.
const textHolder = "<text>"

// decodeEvent reads one line zmina told the plugin.
func decodeEvent(line []byte) (plugin.Event, error) {
	var ev plugin.Event

	if err := shapeOf(line, reflect.TypeFor[plugin.Event]()); err != nil {
		return ev, err
	}

	dec := json.NewDecoder(bytes.NewReader(line))
	if err := dec.Decode(&ev); err != nil {
		return ev, err
	}

	if dec.More() {
		return ev, errors.New("more than one value")
	}

	if err := checkEvent(ev); err != nil {
		return ev, err
	}

	return ev, nil
}

// shapeOf reads line token by token against t, the type it is decoded into, and refuses what the decoder would read
// otherwise than zmina wrote it. encoding/json takes a key that equals a field's name in any case as that field, and the
// last of a key given twice, so a line can say a thing to a check that reads its keys as written and another to the
// decoder. Refused, at any depth: a null in a field t has (Go would read it as the field's zero value: a look as no
// class, options as none), a key that is a field's name in another case, and a key given twice in one object (as written
// or in another case). A key t does not have in any case is left alone, null or not: the plugin contract adds fields
// without moving v, and a plugin ignores what it does not know.
func shapeOf(line []byte, t reflect.Type) error {
	if !utf8.Valid(line) {
		return errors.New("not UTF-8 (the decoder would change it)")
	}

	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()

	return shapeValue(dec, t, "event")
}

// shapeValue reads one value of type t (nil: a value the hub does not know, read past) at path at.
func shapeValue(dec *json.Decoder, t reflect.Type, at string) error {
	if t == nil {
		return skipValue(dec)
	}

	tok, err := dec.Token()
	if err != nil {
		return err
	}

	t = known(t)

	switch tok {
	case nil:
		if t != nil {
			return fmt.Errorf("%s: null", at)
		}

		return nil
	case json.Delim('{'):
		return shapeObject(dec, t, at)
	case json.Delim('['):
		var elem reflect.Type
		if t != nil && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
			elem = t.Elem()
		}

		for i := 0; dec.More(); i++ {
			if err := shapeValue(dec, elem, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}

		_, err := dec.Token()

		return err
	}

	return nil
}

// skipValue reads past one value the hub does not know, however deep, in one loop: nothing in it is the hub's to check,
// so it builds no path and keeps nothing.
func skipValue(dec *json.Decoder) error {
	depth := 0

	for {
		tok, err := dec.Token()
		if err != nil {
			return err
		}

		switch tok {
		case json.Delim('{'), json.Delim('['):
			depth++
		case json.Delim('}'), json.Delim(']'):
			depth--
		}

		if depth == 0 {
			return nil
		}
	}
}

// shapeObject reads the keys and values of an object of type t, its opening brace read.
func shapeObject(dec *json.Decoder, t reflect.Type, at string) error {
	fields := jsonFields(t)
	seen := map[string]bool{}

	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}

		k, _ := tok.(string)

		var elem reflect.Type

		switch {
		case t != nil && t.Kind() == reflect.Map:
			if seen[k] {
				return fmt.Errorf("%s.%s: given twice", at, k)
			}

			seen[k], elem = true, t.Elem()
		case fields != nil:
			name, ft, ok := fields.match(k)
			if !ok {
				break
			}

			if name != k {
				return fmt.Errorf("%s.%s: the key is %q (the decoder would take it as that field)", at, k, name)
			}

			if seen[name] {
				return fmt.Errorf("%s.%s: given twice", at, k)
			}

			seen[name], elem = true, ft
		}

		if err := shapeValue(dec, elem, at+"."+k); err != nil {
			return err
		}
	}

	_, err := dec.Token()

	return err
}

// known is t as shapeValue walks it: pointers taken off, and nil for a value whose JSON is its own (a type that reads
// itself, an interface), whose insides are not fields of t.
func known(t reflect.Type) reflect.Type {
	if t == nil {
		return nil
	}

	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	if t.Kind() == reflect.Interface || reflect.PointerTo(t).Implements(reflect.TypeFor[json.Unmarshaler]()) {
		// The value itself is still a field of t: only a null of it is refused, by the caller's check above.
		return opaque
	}

	return t
}

// opaque stands for a known value whose insides the walk does not look into.
var opaque = reflect.TypeFor[struct{}]()

// fieldSet is the JSON names of a struct's fields and their types.
type fieldSet map[string]reflect.Type

// jsonFields is the fields encoding/json reads into t, by their JSON names (an embedded struct's fields as its own); nil
// when t is not a struct.
func jsonFields(t reflect.Type) fieldSet {
	if t == nil || t.Kind() != reflect.Struct {
		return nil
	}

	out := fieldSet{}

	for i := range t.NumField() {
		f := t.Field(i)
		tag := f.Tag.Get("json")

		if tag == "-" {
			continue
		}

		name, _, _ := strings.Cut(tag, ",")

		if f.Anonymous && name == "" {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}

			if ft.Kind() == reflect.Struct {
				for n, typ := range jsonFields(ft) {
					if _, ok := out[n]; !ok {
						out[n] = typ
					}
				}

				continue
			}
		}

		if !f.IsExported() {
			continue
		}

		if name == "" {
			name = f.Name
		}

		out[name] = f.Type
	}

	return out
}

// match is the field the decoder takes key k as: the one of that name, else one whose name equals it in another case
// (encoding/json folds case as strings.EqualFold does).
func (fs fieldSet) match(k string) (string, reflect.Type, bool) {
	if t, ok := fs[k]; ok {
		return k, t, true
	}

	for name, t := range fs {
		if strings.EqualFold(name, k) {
			return name, t, true
		}
	}

	return "", nil, false
}

// checkEvent is what every event must be, whatever its kind.
func checkEvent(ev plugin.Event) error {
	if ev.V != plugin.Version {
		return fmt.Errorf("v %d: this hub reads %d", ev.V, plugin.Version)
	}

	switch ev.Event {
	case plugin.Ask, plugin.Blocking, plugin.Reminder:
		if !itemIDRe.MatchString(ev.ID) {
			return fmt.Errorf("id %q: not an item's", ev.ID)
		}
	case plugin.Dialog:
		if !dialogIDRe.MatchString(ev.ID) {
			return fmt.Errorf("id %q: not a dialog's", ev.ID)
		}

		if !roleRe.MatchString(ev.Role) {
			return fmt.Errorf("role %q: not a role's name", ev.Role)
		}
	case plugin.Answered:
		if !itemIDRe.MatchString(ev.ID) && !dialogIDRe.MatchString(ev.ID) {
			return fmt.Errorf("id %q", ev.ID)
		}

		switch ev.How {
		case plugin.HowAnswered, plugin.HowDone, plugin.HowDropped, plugin.HowChosen, plugin.HowGone:
		default:
			return fmt.Errorf("how %q", ev.How)
		}

		// A close says when: it is what tells a close of this wait from a close of an earlier one of the same id.
		if ev.Closed == "" {
			return errors.New("closed: no time")
		}

		return checkTimes(ev)
	default:
		return fmt.Errorf("event %q: not one this hub knows", ev.Event)
	}

	switch ev.Class {
	case "", "decide", "look":
	default:
		return fmt.Errorf("class %q", ev.Class)
	}

	if ev.Repeat < 0 || ev.Repeat > 100 {
		return fmt.Errorf("repeat %d", ev.Repeat)
	}

	if err := checkTimes(ev); err != nil {
		return err
	}

	if ev.Action != "" && ev.Action != asks.ActionCrewPush {
		return fmt.Errorf("action %q: not one this hub knows", ev.Action)
	}

	for i, o := range ev.Options {
		if o.N < 1 || (ev.Event != plugin.Dialog && o.N != i+1) {
			return fmt.Errorf("option %d: n %d", i, o.N)
		}
	}

	return nil
}

// checkTimes refuses an event with a time that does not read: every time an event carries is RFC 3339 or absent, and one
// that is a word is never taken for now.
func checkTimes(ev plugin.Event) error {
	for _, f := range []struct{ name, v string }{{"opened", ev.Opened}, {"lapses", ev.Lapses}, {"closed", ev.Closed}} {
		if f.v == "" {
			continue
		}

		if _, err := time.Parse(time.RFC3339, f.v); err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
	}

	return nil
}

// opened is when the item was opened, zero when the event does not say.
func opened(ev plugin.Event) time.Time {
	t, _ := time.Parse(time.RFC3339, ev.Opened)

	return t
}

// argvs builds the answers of an event for crew file crew and plugin name: what each button and a reply in words run.
type argvs struct{ crew, name string }

func (a argvs) todo(verb, id string, rest ...string) []string {
	return append([]string{"zmina", "--crew", a.crew, "todo", verb, "--by", a.name, "--", id}, rest...)
}

func (a argvs) yesRec(id, rec string) []string {
	return []string{"zmina", "--crew", a.crew, "todo", "yes", "--by", a.name, "--rec-sum", asks.RecSum(rec), "--", id}
}

func (a argvs) yesAction(id, sum string) []string {
	return []string{"zmina", "--crew", a.crew, "todo", "yes", "--by", a.name, "--action-sum", sum, "--", id}
}

func (a argvs) choose(role string, n int, id string) []string {
	return []string{"zmina", "--crew", a.crew, "choose", role, strconv.Itoa(n), "--dialog", id, "--by", a.name}
}

func (a argvs) send(id, role string) []string {
	return []string{"zmina", "--crew", a.crew, "send", "--by", a.name, "--dialog", id, "--", role, textHolder}
}

// bind returns ev with only the answers the hub would build itself for it, and the names of the ones it took out.
func (a argvs) bind(ev plugin.Event) (plugin.Event, []string) {
	if ev.Answer == nil {
		return ev, nil
	}

	in := *ev.Answer
	out := plugin.Answer{}

	var dropped []string

	keep := func(what string, got, want []string) []string {
		if got == nil {
			return nil
		}

		if want != nil && slices.Equal(got, want) {
			return got
		}

		dropped = append(dropped, what)

		return nil
	}

	switch ev.Event {
	case plugin.Dialog:
		if ev.Prompt == "turn" && roleRe.MatchString(ev.Role) {
			out.Text = keep("text", in.Text, a.send(ev.ID, ev.Role))
		} else {
			out.Text = keep("text", in.Text, nil)
		}

		for _, o := range in.Options {
			var want []string
			if !ev.NeedsTerminal && o.N >= 1 && o.N <= 9 && hasOption(ev, o.N) {
				want = a.choose(ev.Role, o.N, ev.ID)
			}

			if argv := keep("option "+strconv.Itoa(o.N), o.Argv, want); argv != nil {
				out.Options = append(out.Options, plugin.OptionAnswer{N: o.N, Argv: argv})
			}
		}

		out.Yes = keep("yes", in.Yes, nil)
		out.Done = keep("done", in.Done, nil)
	default:
		out.Text = keep("text", in.Text, a.todo("answer", ev.ID, textHolder))
		out.Done = keep("done", in.Done, a.todo("done", ev.ID))

		for _, o := range in.Options {
			var want []string
			if o.N >= 1 && o.N <= len(ev.Options) && ev.Options[o.N-1].N == o.N {
				want = a.todo("answer", ev.ID, ev.Options[o.N-1].Text)
			}

			if argv := keep("option "+strconv.Itoa(o.N), o.Argv, want); argv != nil {
				out.Options = append(out.Options, plugin.OptionAnswer{N: o.N, Argv: argv})
			}
		}

		var yes []string

		switch {
		case ev.Action != "":
			// A crew push's yes names the sum of the diff the card shows, and is there only with that diff, whole.
			if ev.Diff != "" && !ev.NeedsTerminal && actionRe.MatchString(ev.ActionSum) {
				yes = a.yesAction(ev.ID, ev.ActionSum)
			}
		case ev.Recommendation != "":
			// A yes takes the recommendation shown, and only it: the argv must name its sum. One without a sum (the form
			// of an older zmina) or with another is never offered, so it never runs.
			yes = a.yesRec(ev.ID, ev.Recommendation)
		}

		out.Yes = keep("yes", in.Yes, yes)
	}

	if out.Text == nil && out.Yes == nil && out.Done == nil && out.Options == nil {
		ev.Answer = nil
	} else {
		ev.Answer = &out
	}

	return ev, dropped
}

func hasOption(ev plugin.Event, n int) bool {
	for _, o := range ev.Options {
		if o.N == n {
			return true
		}
	}

	return false
}

// key is a card's file name: the crew's label and the item's id, hashed.
func key(label, id string) string {
	h := sha256.Sum256([]byte(label + "\x00" + id))

	return hex.EncodeToString(h[:8])
}

// rev is the content of an event its buttons are bound to: what the card shows and what its answers run, not how or
// how often it was told. A press names the rev it was shown with; a card whose content changed since refuses it.
func rev(ev plugin.Event) string {
	ev.Event, ev.Repeat, ev.Blocking, ev.Class, ev.Lapses, ev.Test = "", 0, nil, "", "", false

	data, _ := encode(ev)
	h := sha256.Sum256(data)

	return hex.EncodeToString(h[:4])
}
