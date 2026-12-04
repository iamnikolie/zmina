package shift

import (
	"slices"
	"testing"
)

func TestFoldUnderLeads(t *testing.T) {
	roles := func(vs []View) []string {
		out := make([]string, 0, len(vs))
		for _, v := range vs {
			out = append(out, v.Role)
		}

		return out
	}

	views := []View{{Role: "dispatcher"}, {Role: "alex", Lead: "lead"}, {Role: "dev"}, {Role: "lead"}, {Role: "lead#2"},
		{Role: "orphan", Lead: "gone"}, {Role: "researcher", Lead: "lead"}, {Role: "researcher#2", Lead: "lead"}}

	got := roles(FoldUnderLeads(views))
	want := []string{"dispatcher", "dev", "lead", "lead#2", "alex", "researcher", "researcher#2", "orphan"}

	if !slices.Equal(got, want) {
		t.Fatalf("folded %v, want %v", got, want)
	}

	plain := []View{{Role: "dispatcher"}, {Role: "dev"}}
	if got := roles(FoldUnderLeads(plain)); !slices.Equal(got, []string{"dispatcher", "dev"}) {
		t.Fatalf("no leads: %v", got)
	}
}
