package shift

// FoldUnderLeads puts each worker's view (one with a Lead) right after its lead's views (the lead and its copies), workers
// of one lead in the order given; everything else keeps its order. A worker whose lead is not among the views stays where
// it was. The views the owner reads show the workers under their lead this way.
func FoldUnderLeads(views []View) []View {
	present := map[string]bool{}
	for _, v := range views {
		base, _, _ := SplitInstance(v.Role)
		present[base] = true
	}

	under := map[string][]View{}

	var top []View

	for _, v := range views {
		if v.Lead != "" && present[v.Lead] {
			under[v.Lead] = append(under[v.Lead], v)
		} else {
			top = append(top, v)
		}
	}

	if len(under) == 0 {
		return views
	}

	out := make([]View, 0, len(views))

	for i, v := range top {
		out = append(out, v)

		base, _, _ := SplitInstance(v.Role)
		if i+1 < len(top) {
			if next, _, _ := SplitInstance(top[i+1].Role); next == base {
				continue
			}
		}

		out = append(out, under[base]...)
		delete(under, base)
	}

	return out
}

// LeadOf is the lead a worker's notices go to: the crew file's lead: of the role (a copy's is its role's), when that lead
// runs on this node. Empty for an ordinary role, and for a worker whose lead runs on another node: its notices go to the
// dispatcher, as before.
func (s *Shift) LeadOf(role string) string {
	lead := s.Crew.LeadOf(role)
	if lead == "" {
		return ""
	}

	if r, err := s.Crew.Role(lead); err != nil || !s.Crew.PlacedHere(r) {
		return ""
	}

	return lead
}

// tellLead queues a notice for a lead instead of the dispatcher, as "[zmina] <from>: <text>": a line the lead acks when id
// names the task it is about, a plain one otherwise.
func (s *Shift) tellLead(lead, from, id, text string) error {
	line := "[zmina] " + from + ": " + text
	if id == "" {
		return s.QueueFrom(lead, line, Facts{From: "zmina"})
	}

	_, err := s.QueueTrackedFrom(lead, line, Facts{From: "zmina", Task: id})

	return err
}

// notesToLead takes a worker's health notes of this beat, notes[from:], to its lead (LeadOf): kept is what still goes to the
// dispatcher, moved what went to the lead. An ordinary role's notes, and a note the lead's queue refuses, stay the
// dispatcher's.
func (s *Shift) notesToLead(name string, notes []string, from int) (kept, moved []string) {
	lead := ""
	if name != "" && from < len(notes) {
		lead = s.LeadOf(name)
	}

	if lead == "" {
		return notes, nil
	}

	kept = notes[:from:from]

	for _, n := range notes[from:] {
		if err := s.QueueFrom(lead, "[zmina] "+n, Facts{From: "zmina"}); err != nil {
			kept = append(kept, n)

			continue
		}

		moved = append(moved, n)
	}

	return kept, moved
}
