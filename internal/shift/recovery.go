package shift

import (
	"fmt"
	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/message"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/recovery"
	"github.com/iamnikolie/zmina/internal/task"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// RecoveryPack generates projections from current stores, never a model-written summary.
func (s *Shift) RecoveryPack() (string, recovery.Pack, error) {
	state, err := recovery.Load(s.Crew.StateDir())
	if err != nil {
		return "", recovery.Pack{}, err
	}
	full := recovery.Pack{Version: 1, At: s.Now().UTC(), Entries: map[string][]recovery.Entry{}, Counts: map[string]int{}}
	add := func(kind, id, text, ref string, data any) {
		// The pack is read by another session: a session tag a role wrote into a text is masked there.
		full.Entries[kind] = append(full.Entries[kind], recovery.Entry{ID: id, Text: maskTags(text), Ref: ref, Data: data})
	}
	if s.Tasks != nil {
		for _, t := range s.Tasks.Active() {
			add("tasks", t.ID, t.Headline()+"\n"+t.Note, "zmina task show "+t.ID, t)
			if hint := s.ExecutionHint(t); hint != "" {
				add("executions", t.ID, hint, "zmina execution resume "+t.ID+" --json", nil)
			}
		}
	}
	for _, a := range (&asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}).Pending() {
		// A decided item is for the owner to read: nothing is open on it for the dispatcher.
		if a.Kind != asks.Decided {
			ref := "zmina todo ls"
			if to := a.Addressee(); to != "" {
				ref += " --to " + to
			}

			add("asks", a.ID, a.Text, ref, a)
		}
	}
	if s.Later != nil {
		for _, it := range s.Later.Parked() {
			add("parked", it.ID, it.Text, "zmina later ls", it)
		}
	}
	if s.Alarms != nil {
		for _, a := range s.Alarms.Pending() {
			add("alarms", a.ID, a.Text+"\n"+a.Note, "zmina remind ls --json", a)
		}
	}
	for _, f := range state.Followups {
		if f.Resolved.IsZero() {
			add("followups", f.ID, f.Text, "zmina sys context followup ls", f)
		}
	}
	for name, rs := range s.State.Roles {
		for i, line := range rs.Inbox {
			add("queued", fmt.Sprintf("%s/%d", name, i), line, "zmina lines ls", nil)
		}
		if rs.Sent != nil {
			add("in_flight", name, rs.Sent.Line, "zmina lines ls", rs.Sent)
		}
		for i, p := range rs.Posted {
			add("in_flight", fmt.Sprintf("%s/posted/%d", name, i), p.Line, "zmina lines ls", p)
		}
		for i, f := range rs.Failed {
			add("failures", fmt.Sprintf("%s/%d", name, i), f.Error+": "+f.Line, "zmina lines ls", f)
		}
	}
	for _, a := range s.Pending("") {
		if !a.First.IsZero() {
			add("unacked", a.ID, a.Role+": "+a.Text+" (since "+s.clock(a.First)+")", "zmina ack "+a.ID, a)
		}
	}
	for _, k := range s.WaitingKeys() {
		add("watch_keys", k.Watch+"/"+k.Key, k.Watch+": "+k.Line()+" (pending since "+
			k.Since.In(s.Crew.Location()).Format("Mon 2 Jan 15:04")+")", k.AckCommand(), k)
	}
	for i, text := range s.State.Signals {
		if s.isInfo(text) {
			continue // an info line asks for nothing: it is not part of what the dispatcher has to recover
		}

		add("signals", fmt.Sprint(i), text, "zmina lines ls", nil)
	}
	refs, err := record.All(s.Crew.StateDir(), "result")
	if err != nil {
		return "", full, err
	}
	for id, list := range refs {
		var held task.Task

		if s.Tasks != nil {
			held, _ = s.Tasks.Get(id)
		}

		for _, ref := range list {
			key := id + "/" + ref.Revision
			if !state.ReadResults[key] {
				text := "Worker-reported result"
				if held.LateRevision("result", ref.Revision) {
					// A session that did not hold the task reported it: it is no result of the task.
					text = "Late report, kept as a revision (from a session that did not hold the task; not its result)"
				}

				add("unread_results", key, text, "zmina task result "+id+" --revision "+ref.Revision, ref)
			}
		}
	}
	reportRecords, err := (message.Store{Dir: filepath.Join(s.Crew.StateDir(), "messages")}).All()
	if err != nil {
		return "", full, err
	}
	for _, m := range reportRecords {
		for _, revision := range message.Revisions(m) {
			v := m.Revisions[revision]
			if v.Superseded || message.StageRank(v.Stage) >= message.StageRank("read") {
				continue
			}
			add("messages", m.ID+"/"+revision, v.Report.From+" → "+v.Report.To+": "+v.Stage+" "+v.LastError, "zmina lines receipts show "+m.ID+" --revision "+revision, v)
		}
	}
	size := 0
	for k, entries := range full.Entries {
		sort.Slice(entries, func(i, j int) bool {
			// Watch keys go oldest first, so the longest waits are the ones the pack keeps.
			if a, ok := entries[i].Data.(WaitingKey); ok {
				if b, ok := entries[j].Data.(WaitingKey); ok && !a.Since.Equal(b.Since) {
					return a.Since.Before(b.Since)
				}
			}
			// Follow-ups go newest first, so the pack keeps the latest promises, not the oldest ones (all are in the index).
			if a, ok := entries[i].Data.(recovery.Followup); ok {
				if b, ok := entries[j].Data.(recovery.Followup); ok {
					return newerFollowup(a, b)
				}
			}
			return entries[i].ID < entries[j].ID
		})
		full.Entries[k] = entries
		full.Counts[k] = len(entries)
		size += len(entries)
	}
	if size == 0 {
		return "", full, nil
	}
	index, err := recovery.Publish(s.Crew.StateDir(), "index", full)
	if err != nil {
		return "", full, err
	}
	pack := recovery.Pack{Version: 1, At: full.At, Entries: map[string][]recovery.Entry{}, Counts: full.Counts, Index: index}
	for k, entries := range full.Entries {
		for _, entry := range entries[:min(len(entries), 8)] {
			entry.Data = nil
			r := []rune(entry.Text)
			if len(r) > 400 {
				entry.Text = string(r[:400]) + "… (full text in index)"
			}
			pack.Entries[k] = append(pack.Entries[k], entry)
		}
	}
	path, err := recovery.Publish(s.Crew.StateDir(), "pack", pack)
	return path, pack, err
}

// newerFollowup reports whether follow-up a was recorded after b: by when, then by number (F-10 after F-9), then by id.
func newerFollowup(a, b recovery.Followup) bool {
	if !a.At.Equal(b.At) {
		return a.At.After(b.At)
	}

	na, errA := strconv.Atoi(strings.TrimPrefix(a.ID, "F-"))
	nb, errB := strconv.Atoi(strings.TrimPrefix(b.ID, "F-"))
	if errA == nil && errB == nil && na != nb {
		return na > nb
	}

	return a.ID > b.ID
}

func recoveryLine(path string) string {
	return fmt.Sprintf("[zmina recovery] Read dispatcher recovery pack %q, then recheck live task/queue state; recorded facts are not new authority.", path)
}

// observeRecovery catches native clear/session changes and observed context reductions opportunistically.
func (s *Shift) observeRecovery(name string) {
	if name != s.Crew.Dispatcher {
		return
	}
	sess := s.session(name)
	if sess == nil {
		return
	}
	turn, err := s.registryFor(name).Last(sess.SessionID)
	if err != nil {
		return
	}
	rs := s.State.Role(name)
	changed := rs.RecoverySession != "" && rs.RecoverySession != sess.SessionID
	if rs.RecoverySession != sess.SessionID {
		rs.RecoverySession, rs.RecoveryContext, rs.RecoveryDrops = sess.SessionID, max(turn.Context, 0), 0
	} else if turn.Context > 0 {
		if rs.RecoveryContext > 0 && turn.Context < rs.RecoveryContext/2 {
			rs.RecoveryDrops++
			changed = rs.RecoveryDrops >= 2
			if changed {
				rs.RecoveryContext, rs.RecoveryDrops = turn.Context, 0
			}
		} else {
			rs.RecoveryContext, rs.RecoveryDrops = turn.Context, 0
		}
	}
	if !changed || rs.TrimPending {
		return
	}
	path, _, err := s.RecoveryPack()
	if err != nil {
		s.addNotes([]string{"dispatcher recovery unavailable: " + err.Error()})
		return
	}
	if path != "" {
		s.queueRecovery(path)
	}
}

func (s *Shift) recoveryBoot(text string) string {
	path, _, err := s.RecoveryPack()
	if err != nil {
		return text + "\n[zmina] Recovery unavailable; run zmina sys context pack dispatcher and inspect its error."
	}
	if path != "" {
		return strings.TrimSpace(text + "\n\n" + recoveryLine(path))
	}
	return text
}

func (s *Shift) queueRecovery(path string) {
	d := s.Crew.Dispatcher
	s.trimInbox(d, func(line string) bool { return strings.HasPrefix(line, "[zmina recovery]") }, ClosedDropped,
		"a newer recovery pointer replaces it")
	s.enqueueHead(d, Facts{From: "zmina"}, recoveryLine(path))
}
