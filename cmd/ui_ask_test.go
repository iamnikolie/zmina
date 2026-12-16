package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/board"
	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/lesson"
)

func TestUIAskZmina(t *testing.T) {
	s := board.Snapshot{
		Now:   time.Unix(100000, 0),
		Crews: []board.CrewView{{Key: "alpha", Name: "alpha", Org: "acme"}, {Key: "beta", Name: "beta", Org: "other"}},
		Work:  []board.Work{{Crew: "alpha", ID: "T-1", Title: "Check release", Why: "private details"}, {Crew: "beta", ID: "T-1", Title: "private release"}},
	}
	raw, err := json.Marshal(s)
	require.NoError(t, err)
	mux := http.NewServeMux()
	(&app{App: &cli.App{}}).uiAskRoute(mux, func() []byte { return raw })
	post := func(body string, status int) board.AskOut {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ask", strings.NewReader(body)))
		require.Equal(t, status, rec.Code, rec.Body.String())
		require.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
		assert.NotContains(t, rec.Body.String(), "private")
		var out board.AskOut
		if status == http.StatusOK {
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		}
		return out
	}
	oldSeat, oldRun := talkSeat, talkRun
	t.Cleanup(func() { talkSeat, talkRun = oldSeat, oldRun })
	talkRun = func(context.Context, string, ...string) (string, error) {
		t.Fatal("diagnosis ran a command")
		return "", nil
	}
	calls := 0
	var lastDir string
	talkSeat = func(string) lesson.Seat {
		return func(ctx context.Context, dir, prompt, schema string, budget float64) ([]byte, error) {
			calls++
			lastDir = dir
			fi, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Empty(t, fi)
			_, ok := ctx.Deadline()
			assert.True(t, ok)
			assert.Equal(t, talkBudget, budget)
			assert.True(t, json.Valid([]byte(schema)))
			assert.NotContains(t, schema, "actions")
			assert.NotContains(t, prompt, "private")
			assert.Contains(t, prompt, "Check release")
			if calls == 1 {
				assert.Contains(t, prompt, "prior answer")
				assert.Contains(t, prompt, "Why is it waiting?")
				// An overlapping request reads the board without starting another paid turn.
				assert.Equal(t, "fallback", post(`{"org":"acme","text":"Another?"}`, 200).Source)
				return []byte(`{"structured_output":{"reply":"Still queued.","evidence":[1,1,999],"actions":[{"op":"drop"}]}}`), nil
			}
			if calls == 2 {
				return []byte(`{"structured_output":{"reply":"private unsupported","evidence":[0]}}`), nil
			}
			return nil, errors.New("private provider failure")
		}
	}
	overview := post(`{"org":"acme"}`, 200)
	assert.Equal(t, "local", overview.Source)
	require.Len(t, overview.Facts, 1)
	assert.Equal(t, "alpha/T-1", overview.Facts[0].Card)
	assert.Empty(t, post(`{"org":"acme","text":"Why?","card":"beta/T-1"}`, 200).Facts)
	for _, body := range []string{`{"text":"x"}{}`, `{"actions":[]}`, `{"history":[{"who":"system"}]}`, `{"text":"` + strings.Repeat("x", talkLine+1) + `"}`, `{"org":"` + strings.Repeat("o", 70<<10) + `"}`} {
		post(body, 400)
	}
	require.Zero(t, calls)

	history := []board.TalkLineIn{{Who: "owner", Text: "private oldest"}}
	for range talkHistory - 1 {
		history = append(history, board.TalkLineIn{Who: "owner", Text: strings.Repeat("a", talkLine) + "private clipped"})
	}
	history = append(history, board.TalkLineIn{Who: "zmina", Text: "prior answer"})
	body, err := json.Marshal(board.AskIn{Org: "acme", Card: "alpha/T-1", Text: "Why is it waiting?", History: history})
	require.NoError(t, err)
	out := post(string(body), 200)
	assert.Equal(t, "model", out.Source)
	assert.Equal(t, "Still queued.", out.Reply)
	assert.Equal(t, overview.Facts, out.Facts)
	assert.NoDirExists(t, lastDir)
	for range 2 {
		res := post(`{"org":"acme","text":"Why?"}`, 200)
		assert.Equal(t, "fallback", res.Source)
		assert.Equal(t, overview.Reply, res.Reply)
		assert.NoDirExists(t, lastDir)
	}
	raw = []byte("{}")
	post(`{"org":"acme","text":"Why?"}`, 503)
	require.Equal(t, 3, calls)
}
