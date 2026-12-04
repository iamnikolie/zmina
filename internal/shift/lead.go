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
