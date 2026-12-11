package workops

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iamnikolie/zmina/internal/acceptance"
	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/task"
	"github.com/iamnikolie/zmina/internal/txt"
	"github.com/iamnikolie/zmina/internal/work"
)

// Complete records which task revisions the work closed on. A top-level
// closure and the obligation to tell the owner are a single durable write.
func Complete(s *shift.Shift, b *work.Book, w work.Work, now time.Time) error {
	if w.Acceptance != "" {
		r, err := acceptance.Load(s.Crew.StateDir(), w.ID, w.Acceptance)
		if err != nil {
			return err
		}
		if err := r.Approved(w, b.Steps(w.ID)); err != nil {
			return err
		}
		if err := r.CheckStage(s.Crew.Dir); err != nil {
			return fmt.Errorf("final acceptance check: %w", err)
		}
	}
	w.State, w.Wait, w.Updated = work.Done, nil, now
	w.Closed = &work.Closure{By: "zmina", At: now, State: work.Done, Note: "every step and part is done",
		Proof: work.Proof(b.Steps(w.ID)), OutYes: w.OutReceipt(), Acceptance: w.Acceptance}
	if b.Top(w) {
		w.Closed.Receipt = rand.Text()
	}
	if err := (&work.Store{Dir: s.Crew.Layout().Works()}).Put(w); err != nil {
		return err
	}
	s.Log("", "work", w.ID, "done: "+w.Closed.Note)
	if !ReceiptDue(w) {
		return nil
	}
	return saveNotice(s, w)
}

// ReceiptDue includes a crash after the work was saved and before the ID
// of its notice was recorded. Older closures have no outstanding obligation.
func ReceiptDue(w work.Work) bool {
	return w.State == work.Done && w.Closed != nil && w.Closed.Receipt != "" && w.Closed.Notice == ""
}

// SendReceipt runs under the crew lock. After a crash the same receipt
// may already exist, even if the owner has since closed the notice.
func SendReceipt(s *shift.Shift, w work.Work) error {
	if !ReceiptDue(w) {
		return nil
	}
	all, err := receiptScan(s)
	if err != nil {
		return err
	}
	for _, it := range all {
		if it.Work == w.ID && it.Receipt == w.Closed.Receipt {
			w.Closed.Notice = it.ID
			break
		}
	}
	return saveNotice(s, w)
}

func receiptScan(s *shift.Shift) ([]asks.Ask, error) {
	all, bad, err := s.Asks.Scan()
	if err != nil {
		return nil, err
	}
	if len(bad) > 0 {
		return nil, fmt.Errorf("cannot identify all work receipts: %s", bad[0])
	}
	return all, nil
}

func saveNotice(s *shift.Shift, w work.Work) error {
	if w.Closed.Notice == "" {
		text := receiptText(s.Crew.StateDir(), w)
		it, err := s.Asks.Add(asks.Ask{Kind: asks.Check, Class: asks.Look, Role: "zmina", By: "zmina work", Work: w.ID, Receipt: w.Closed.Receipt,
			Project: w.Project, Title: "Done: " + w.Title, Text: text, Quiet: true}, s.Now())
		if err != nil {
			return err
		}
		w.Closed.Notice = it.ID
		s.Log("", "work", w.ID, "told the owner it is done, "+it.ID)
	}
	return (&work.Store{Dir: s.Crew.Layout().Works()}).Put(w)
}

// Keep the recurring Todo payload small even with many large handoffs.
// The full work proof records all revisions, including the ones beyond the excerpt.
const receiptLimit = 16 * 1024

func receiptText(dir string, w work.Work) string {
	var text strings.Builder
	text.WriteString("Done check: " + txt.Clip(w.DoneWhen, 1024))
	for _, p := range w.Closed.Proof {
		if text.Len() >= receiptLimit {
			break
		}
		if p.ReviewOf != "" {
			fmt.Fprintf(&text, "\nreview %s of %s: %s", p.Task, p.ReviewOf, p.Verdict)
			continue
		}
		if p.Commit != "" {
			fmt.Fprintf(&text, "\n%s reached %s at %s", p.Task, p.Into, p.Commit)
		}
		if p.Revision == "" {
			continue
		}
		fmt.Fprintf(&text, "\nzmina task result %s --revision %s --full", p.Task, p.Revision)
		d, err := record.Load(dir, "result", p.Task, p.Revision)
		if err != nil {
			text.WriteString(" (saved revision unavailable)")
			continue
		}
		for _, k := range []string{"summary", "artifacts", "remaining"} {
			if v := strings.TrimSpace(d.Values[k]); v != "" {
				fmt.Fprintf(&text, "\n%s: %s", k, txt.Clip(v, 3072))
			}
		}
	}
	for _, o := range w.Out {
		if o.Yes != "" && o.Yes == w.Closed.OutYes {
			fmt.Fprintf(&text, "\nsent: %s to %s (%s)", o.What, o.To, o.Yes)
		}
	}
	body := text.String()
	if len(body) > receiptLimit {
		body = strings.ToValidUTF8(body[:receiptLimit], "") + "…"
	}
	return body + "\n\nzmina work show " + w.ID + " --json"
}

// Reopen records the correction before changing any ask. If the second
// write fails, the work is still open and the beat retries the correction.
func Reopen(s *shift.Shift, w *work.Work, why string) error {
	if w.Closed != nil && w.Closed.By == "zmina" && w.State == work.Done {
		w.Retract = &work.Retraction{Receipt: w.Closed.Receipt, Why: why}
	}
	w.Reopen(s.Now())
	if err := (&work.Store{Dir: s.Crew.Layout().Works()}).Put(*w); err != nil {
		return err
	}
	if err := RetireReceipt(s, w); err != nil {
		s.Log("", "work-failed", w.ID, "old result still pending: "+err.Error())
	}
	return nil
}

// RetireReceipt leaves promoted decisions, human answers, receipts from
// other openings and unrelated checks alone. A retry skips an answered look.
func RetireReceipt(s *shift.Shift, w *work.Work) error {
	if w.Retract == nil {
		return nil
	}
	all, err := receiptScan(s)
	if err != nil {
		return err
	}
	store := &asks.Store{Dir: s.Crew.Layout().Asks(), Rename: s.Crew.Canonical}
	for _, it := range all {
		if it.Work == w.ID && it.By == "zmina work" && it.Open() && it.CompletionNotice() && it.Receipt == w.Retract.Receipt {
			if _, err := store.CloseBy(it.ID, asks.Ignored, w.Retract.Why, "zmina work", s.Now()); err != nil {
				return err
			}
		}
	}
	w.Retract = nil
	return (&work.Store{Dir: s.Crew.Layout().Works()}).Put(*w)
}

// GateFailed retracts automatic completions that depended on this head.
// Run in the merge loop's recorded step, before either paced or immediate
// send-back. A failed write leaves the loop journal retryable. Reopen parents
// first so a retry can always follow the still-closed child.
func GateFailed(s *shift.Shift, node, key string, t task.Task) error {
	if !failed(t.Loop) || len(t.Works) == 0 || t.State != task.Done {
		return nil
	}
	if head := work.Head(t); head != "" && head != t.Loop.Head {
		return nil
	}
	store := &work.Store{Dir: s.Crew.Layout().Works()}
	seen := map[string]bool{}
	var visit func(ref string, direct bool) error
	visit = func(ref string, direct bool) error {
		r, err := work.ParseRef(ref)
		if err != nil || !r.Local(node, key) || seen[r.ID] {
			return nil
		}
		w, err := store.Get(r.ID)
		if errors.Is(err, work.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if w.State != work.Done || w.Closed == nil || w.Closed.By != "zmina" || w.Delivery == work.Artifact || w.Delivery == work.Out {
			return nil
		}
		if direct && !supports(w, t) {
			return nil
		}
		seen[w.ID] = true
		for _, p := range w.Parents {
			if err := visit(p, false); err != nil {
				return err
			}
		}
		why := fmt.Sprintf("reopened: %s did not merge (%s, %s)", t.ID, t.Loop.Gate, txt.ShortSHA(t.Loop.Head))
		if err := Reopen(s, &w, why); err != nil {
			return err
		}
		s.Log("", "work", w.ID, why)
		return nil
	}
	for _, ref := range t.Works {
		if err := visit(ref, true); err != nil {
			return err
		}
	}
	return nil
}

func supports(w work.Work, t task.Task) bool {
	if len(w.Closed.Proof) == 0 {
		// A legacy closure has no pinned result. Only a task already closed
		// when this work finished can have supported it.
		return t.Closed != nil && !t.Closed.At.After(w.Closed.At) && !t.Loop.GateAt.Before(w.Closed.At)
	}
	for _, p := range w.Closed.Proof {
		if p.Task == t.ID && p.ReviewOf == "" && p.Commit == "" && (p.Head == "" || p.Head == t.Loop.Head) && p.Revision == work.ResultRevision(t) {
			return true
		}
	}
	return false
}
