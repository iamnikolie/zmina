package antigravity

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParseError(t *testing.T) {
	for _, c := range []struct {
		raw  string
		kind Kind
		id   string
		hint string
	}{
		{`{"code":-32002,"message":"Session not found: 00000000-0000-4000-8000-000000000000"}`, KindNoSession, "", "start the role fresh"},
		{`{"code":-32000,"message":"Authentication required"}`, KindAuth, "", "log in"},
		{`{"code":-32603,"message":"Internal error","data":"user is not logged in"}`, KindAuth, "", "log in"},
		{`{"code":-32603,"message":"NOT_FOUND (code 404): Requested entity was not found. Error ID: 5f2e9c1a"}`, KindTransient, "5f2e9c1a", "the next line tries again"},
		{`{"code":429,"message":"Too Many Requests"}`, KindQuota, "", "agy usage"},
		{`{"code":-32603,"message":"RESOURCE_EXHAUSTED: weekly quota used"}`, KindQuota, "", "agy usage"},
		{`{"code":-32602,"message":"Invalid params"}`, KindOther, "", ""},
		{`"plain text"`, KindOther, "", ""},
	} {
		e := ParseError("session/prompt", json.RawMessage(c.raw))
		assert.Equal(t, c.kind, e.Kind, c.raw)
		assert.Equal(t, c.id, e.ID, c.raw)
		assert.Contains(t, e.Error(), "agy session/prompt: ", c.raw)

		if c.hint == "" {
			assert.Empty(t, e.Hint(), c.raw)
		} else {
			assert.Contains(t, e.Error(), c.hint, c.raw)
		}
	}
}
