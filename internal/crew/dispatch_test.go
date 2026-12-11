package crew

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const dispatchRoles = "namespace: /ns\nroles:\n  dispatcher:\n  dev:\n  sales-lead:\n" +
	"watch:\n  calls:\n    kind: exec\n    every: 10m\n    run: [true]\n"

// The dispatch block is read as written: orders, notes and limits, the limits' defaults when it names none.
func TestDispatchBlock(t *testing.T) {
	c, err := Load(write(t, dispatchRoles))
	require.NoError(t, err)
	assert.Nil(t, c.Dispatch)
	assert.Equal(t, 2, c.Dispatch.NudgesMax(), "no block: the defaults")
	assert.Equal(t, 4, c.Dispatch.OwnerMax())
	assert.Equal(t, 4*time.Hour, c.Dispatch.WindowSpan())

	c, err = Load(write(t, dispatchRoles+`dispatch:
  orders:
    - id: call-summaries
      when: {watch: calls}
      do: {task: sales-lead, title: "Summary of {subject}", once_per: url}
      why: the owner, 30 Nov
    - id: nudge-idle
      when: {notice: idle-holding, role: dev*}
      do: {tell: "{role}, you hold {task} and are idle: go on, or say what you wait for"}
    - id: housekeeping
      when: {from: zmina, has: not pushed}
      do: {none: true}
  notes:
    - Work that fits no seat goes to the owner's list.
  limits: {nudges: 3, owner_questions: 6, window: 6h}
`))
	require.NoError(t, err)
	require.Len(t, c.Dispatch.Orders, 3)
	assert.Equal(t, "sales-lead", c.Dispatch.Orders[0].Do.Task)
	assert.Equal(t, "dev*", c.Dispatch.Orders[1].When.Role)
	assert.Equal(t, 3, c.Dispatch.NudgesMax())
	assert.Equal(t, 6, c.Dispatch.OwnerMax())
	assert.Equal(t, 6*time.Hour, c.Dispatch.WindowSpan())
}

// A bad order is refused with the line that says why.
func TestDispatchOrdersAreChecked(t *testing.T) {
	for _, tc := range []struct{ block, err string }{
		{"orders: [{when: {watch: calls}, do: {none: true}}]", "id is a short name"},
		{"orders: [{id: a, when: {watch: calls}, do: {none: true}}, {id: a, when: {from: zmina}, do: {none: true}}]", "another order has this id"},
		{"orders: [{id: a, when: {watch: nope}, do: {none: true}}]", `watch "nope" is not one of the crew's watches (calls)`},
		{"orders: [{id: a, when: {notice: sleepy}, do: {none: true}}]", `notice "sleepy" is none of`},
		{"orders: [{id: a, when: {watch: calls, from: zmina}, do: {none: true}}]", "one of watch"},
		{"orders: [{id: a, when: {}, do: {none: true}}]", "one of watch"},
		{"orders: [{id: a, when: {notice: idle, role: ghost}, do: {none: true}}]", `role "ghost" is not one of the roles`},
		{"orders: [{id: a, when: {from: dev, role: dev}, do: {none: true}}]", "role narrows a notice"},
		{"orders: [{id: a, when: {watch: calls}, do: {}}]", "one step of"},
		{"orders: [{id: a, when: {watch: calls}, do: {none: true, restart: true}}]", "one step of"},
		{"orders: [{id: a, when: {watch: calls}, do: {task: ghost, title: x}}]", `task "ghost": a role of this crew, or route`},
		{"orders: [{id: a, when: {watch: calls}, do: {task: route}}]", "task needs a title"},
		{"orders: [{id: a, when: {watch: calls}, do: {tell: hi}}]", "this line is about none: say to"},
		{"orders: [{id: a, when: {from: zmina}, do: {restart: true}}]", "restart restarts the role the line is about"},
		{"orders: [{id: a, when: {notice: idle}, do: {none: true, once_per: week}}]", `once_per "week" is none of`},
		{"orders: [{id: a, when: {notice: idle}, do: {none: true, once_per: url}}]", "once_per: url is for a watch's note"},
		{"orders: [{id: a, when: {watch: calls}, do: {task: dev, title: \"{role}\"}}]", "{role}: these lines have none"},
		{"orders: [{id: a, when: {watch: calls}, do: {task: dev, title: \"{who}\"}}]", "{who} is no field"},
		{"orders: [{id: a, when: {watch: calls}, do: {none: true}}, {id: b, when: {watch: calls}, do: {none: true}}]", "the same as order a's"},
		{"notes: [\"  \"]", "note 1 is empty"},
		{"limits: {nudges: 9}", "nudges is from 1 to 5"},
		{"limits: {window: 5m}", "window \"5m\" is a span from 30m to 48h"},
	} {
		_, err := Load(write(t, dispatchRoles+"dispatch: {"+tc.block+"}\n"))
		require.Error(t, err, tc.block)
		assert.Contains(t, err.Error(), tc.err, tc.block)
	}
}

// A tell to a role the line is about is fine on a signal from a role, as on a notice; {url} on a watch's note.
func TestDispatchFieldsFollowTheLine(t *testing.T) {
	_, err := Load(write(t, dispatchRoles+`dispatch:
  orders:
    - id: ask-back
      when: {from: dev*}
      do: {tell: "{role}: say it in one line"}
    - id: calls
      when: {watch: calls}
      do: {task: route, title: "Summary of {subject}", text: "{text} {url}"}
`))
	require.NoError(t, err)
}

// A dispatch block under a Claude dispatcher is read, and warned of: only the pass applies it.
func TestDispatchWarnsUnderAClaudeDispatcher(t *testing.T) {
	c, err := Load(write(t, dispatchRoles+"dispatch: {notes: [be brief]}\n"))
	require.NoError(t, err)
	assert.Contains(t, strings.Join(c.Warnings, "\n"), "only the built-in dispatcher (runtime: pass) applies it")

	c, err = Load(write(t, strings.Replace(dispatchRoles, "  dispatcher:\n", "  dispatcher: {runtime: pass}\n", 1)+
		"dispatch: {notes: [be brief]}\n"))
	require.NoError(t, err)
	assert.NotContains(t, strings.Join(c.Warnings, "\n"), "dispatch:")
}
