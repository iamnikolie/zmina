package work

import (
	"time"

	"github.com/iamnikolie/zmina/internal/task"
)

// Book is the works of one crew with the tasks they can see, ready to say what each work is: its steps, its parts and its
// status. Node and Crew say where the book is, so that a reference written with them reads as local.
type Book struct {
	Node  string
	Crew  string
	Works []Work
	Tasks []task.Task
	// Far are statuses of works kept elsewhere that name a work of this book as their parent (the ui page fills them from
	// other crews); keyed by the parent's id here.
	Far map[string][]Status
	// Owner are the open questions to the owner about a work (asks that name it), keyed by its id: while one is open the
	// work waits on the owner.
	Owner map[string]string
	// Pending holds a ready work open until its promised result is evidenced.
	Pending map[string]string
	// Incomplete means the reader had to omit a task, child or owner decision.
	// A partial view cannot establish that all dependencies finished.
	Incomplete bool

	memo map[string]Status
}

// names reports whether ref names the work id of this book.
func (b *Book) names(ref, id string) bool {
	r, err := ParseRef(ref)

	return err == nil && r.ID == id && r.Local(b.Node, b.Crew)
}

// Steps are the tasks of the book that are steps of the work id, oldest first.
func (b *Book) Steps(id string) []task.Task {
	var out []task.Task

	for _, t := range b.Tasks {
		for _, ref := range t.Works {
			if b.names(ref, id) {
				out = append(out, t)

				break
			}
		}
	}

	return out
}

// Parts are the works of the book that name the work id as a parent, oldest first.
func (b *Book) Parts(id string) []Work {
	var out []Work

	for _, w := range b.Works {
		for _, ref := range w.Parents {
			if b.names(ref, id) {
				out = append(out, w)

				break
			}
		}
	}

	return out
}

// Get is the work id of the book.
func (b *Book) Get(id string) (Work, bool) {
	id = Normalize(id)
	for _, w := range b.Works {
		if w.ID == id {
			return w, true
		}
	}

	return Work{}, false
}

// Top reports whether the work has no parent in this book (it may have one elsewhere).
func (b *Book) Top(w Work) bool {
	for _, ref := range w.Parents {
		if r, err := ParseRef(ref); err == nil && r.Local(b.Node, b.Crew) {
			if _, ok := b.Get(r.ID); ok {
				return false
			}
		}
	}

	return true
}

// Status is what the work id is at now, with its parts' statuses worked out first. A loop of parents (a work its own part,
// through others) counts the work once: the inner sight of it is left out.
func (b *Book) Status(id string, now time.Time) Status {
	return b.status(Normalize(id), now, map[string]bool{})
}

func (b *Book) status(id string, now time.Time, seen map[string]bool) Status {
	if st, ok := b.memo[id]; ok {
		return st
	}

	w, ok := b.Get(id)
	if !ok {
		return Status{}
	}

	seen[id] = true

	var parts []Status

	for _, p := range b.Parts(id) {
		if seen[p.ID] {
			continue
		}

		parts = append(parts, b.status(p.ID, now, seen))
	}

	parts = append(parts, b.Far[id]...)

	delete(seen, id)

	st := Derive(w, b.Steps(id), parts, now)

	if st.Ready && b.Incomplete {
		st.State, st.Ready, st.WaitsOn, st.Now = Waiting, false, "ledger", "waiting for a complete ledger: check unreadable tasks, works and questions"
	}
	if why := b.Pending[id]; why != "" && st.Ready {
		st.State, st.Ready, st.WaitsOn, st.WaitsWhat, st.Now = Waiting, false, "delivery", why, "waiting for delivery: "+why
	}

	if q := b.Owner[id]; q != "" && st.State.Open() {
		st.State, st.WaitsOn, st.WaitsWhat, st.Asked, st.Ready, st.Idle, st.Held = Waiting, OnOwner, "", q, false, false, false
		st.ParkedOnly = false
		st.Now = "waiting on you: " + firstLine(q)
	}

	if b.memo == nil {
		b.memo = map[string]Status{}
	}

	b.memo[id] = st

	return st
}
