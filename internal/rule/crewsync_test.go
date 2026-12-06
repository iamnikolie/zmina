package rule

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// side is a crew as node1 reads it: alex and the dispatcher run there, sam on node2.
func side() *CrewSide {
	return &CrewSide{
		Roles: map[string]SideRole{
			"dispatcher": {On: true, Instances: 1},
			"alex":       {On: true, Places: "node1", Instances: 2},
			"sam":        {Places: "node2", Instances: 1},
		},
		Keys:  map[string]string{"nodes": `{"node1":{},"node2":{}}`, "home": `"node1"`, "owner": `["acme"]`},
		Other: map[string]string{"roles.alex.sandbox": `"workspace-write"`, "plugins.pager.actions": `["crew-push"]`},
	}
}

func syncFacts() CrewSyncFacts {
	return CrewSyncFacts{Node: "node1", Sent: side(), There: side(), Source: "aaa", SourceNow: "aaa", Target: "bbb", TargetNow: "bbb"}
}

func failedNames(v Verdict) []string {
	var out []string
	for _, f := range v.Failed() {
		out = append(out, f.Name)
	}

	return out
}

func factNamed(t *testing.T, v Verdict, name string) Fact {
	t.Helper()

	for _, f := range v.Facts {
		if f.Name == name {
			return f
		}
	}

	t.Fatalf("no fact %s", name)

	return Fact{}
}

func TestCrewSyncYesWhenEveryFactHolds(t *testing.T) {
	f := syncFacts()
	// A role added, one placed elsewhere changed, a copy more: none of it takes anything from node1 or gives access.
	f.Sent.Roles["kim"] = SideRole{Places: "node2", Instances: 1}
	f.Sent.Roles["sam"] = SideRole{Places: "node2", Instances: 3}
	f.Sent.Roles["alex"] = SideRole{On: true, Places: "node1", Instances: 3}

	v := CrewSync(f)
	assert.Equal(t, Yes, v.Answer, "%v", v.Failed())
	assert.Equal(t, "rule crew-sync v1", v.By())
	assert.Len(t, v.Facts, 14)
}

// Done when 4: a diff that drops a role, moves one, or changes sandbox gives owner, naming that fact.
func TestCrewSyncOwnerNamesTheFactThatFailed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*CrewSyncFacts)
		fact   string
		got    string
	}{
		{"a role dropped", func(f *CrewSyncFacts) { delete(f.Sent.Roles, "alex") }, "roles kept", "dropped: alex"},
		{"a role moved", func(f *CrewSyncFacts) { f.Sent.Roles["alex"] = SideRole{Places: "node2", Instances: 2} }, "roles placed",
			"moved: alex to node2"},
		{"the dispatcher no longer runs there", func(f *CrewSyncFacts) { f.Sent.Roles["dispatcher"] = SideRole{Instances: 1} },
			"roles placed", "moved: dispatcher to none"},
		{"fewer copies", func(f *CrewSyncFacts) { f.Sent.Roles["alex"] = SideRole{On: true, Places: "node1", Instances: 1} },
			"instances", "fewer: alex 2 to 1"},
		{"sandbox changed", func(f *CrewSyncFacts) { f.Sent.Other["roles.alex.sandbox"] = `"danger-full-access"` }, "other keys",
			"changed: roles.alex.sandbox"},
		{"sandbox set", func(f *CrewSyncFacts) { f.Sent.Other["roles.sam.sandbox"] = `"danger-full-access"` }, "other keys",
			"changed: roles.sam.sandbox set"},
		{"a plugin's actions taken away", func(f *CrewSyncFacts) { delete(f.Sent.Other, "plugins.pager.actions") }, "other keys",
			"changed: plugins.pager.actions taken away"},
		{"nodes changed", func(f *CrewSyncFacts) { f.Sent.Keys["nodes"] = `{"node1":{}}` }, "nodes", "changed"},
		{"home changed", func(f *CrewSyncFacts) { f.Sent.Keys["home"] = `"node2"` }, "home", "changed"},
		{"org set", func(f *CrewSyncFacts) { f.Sent.Keys["org"] = `"acme"` }, "org", "changed"},
		{"owner taken away", func(f *CrewSyncFacts) { delete(f.Sent.Keys, "owner") }, "owner", "changed"},
		{"rules set", func(f *CrewSyncFacts) { f.Sent.Keys["rules"] = `{"accept":"on"}` }, "rules", "changed"},
		{"the file sent does not load", func(f *CrewSyncFacts) { f.Sent, f.SentWhy = nil, "line 3: bad" }, "file sent loads",
			"does not load: line 3: bad"},
		{"this node's file drifted", func(f *CrewSyncFacts) { f.SourceNow = "ccc" }, "this node's file", "drift: ccc"},
		{"the file there drifted", func(f *CrewSyncFacts) { f.TargetNow = "ccc" }, "file there", "drift: ccc"},
		{"the file there not read", func(f *CrewSyncFacts) { f.TargetNow = "" }, "file there", "not read"},
		{"marked --security", func(f *CrewSyncFacts) { f.Security = true }, "ask marks", "--security"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := syncFacts()
			tc.change(&f)

			v := CrewSync(f)
			require.Equal(t, Owner, v.Answer)

			got := factNamed(t, v, tc.fact)
			assert.False(t, got.Held)
			assert.Equal(t, tc.got, got.Got)
			assert.Contains(t, failedNames(v), tc.fact)
		})
	}
}

// A file there that does not load leaves what the node runs unknown: every fact that compares the two fails, and the rule says
// owner; it never says no.
func TestCrewSyncUnknownIsNeverYes(t *testing.T) {
	f := syncFacts()
	f.There, f.ThereWhy = nil, "unknown key"

	v := CrewSync(f)
	assert.Equal(t, Owner, v.Answer)
	assert.Equal(t, []string{"file there loads", "roles kept", "roles placed", "instances", "nodes", "home", "org", "owner",
		"rules", "other keys"}, failedNames(v))

	assert.Equal(t, Owner, CrewSync(CrewSyncFacts{}).Answer)
}

// Each list is a copy of its own: what a caller does to one never reaches the rule or the next call.
func TestCrewSyncListsAreCopies(t *testing.T) {
	for name, list := range map[string]func() []string{"keys": CrewSyncKeys, "harmless": CrewSyncHarmless,
		"harmless role": CrewSyncHarmlessRole} {
		t.Run(name, func(t *testing.T) {
			first := list()
			want := append([]string(nil), first...)

			first[0] = "sandbox"
			_ = append(first[:1], "model")

			assert.Equal(t, want, list())
		})
	}
}
