package board

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestASeatFileKeepsASafeName(t *testing.T) {
	at := time.Date(2026, 12, 9, 9, 5, 0, 0, time.UTC)

	assert.Equal(t, "20261209-090500-invoice_march.pdf", SeatFileName("../../invoice march.pdf", at))
	assert.Equal(t, "20261209-090500-a_b_c_.txt", SeatFileName("a;b$(c).txt", at))
	assert.Equal(t, "20261209-090500-file", SeatFileName("..", at))
	assert.Equal(t, "20261209-090500-file", SeatFileName("", at))
	assert.Equal(t, "20261209-090500-отчёт.md", SeatFileName("отчёт.md", at))
}

func TestTheSeatContinuesOnlyAConversationItHas(t *testing.T) {
	ns := t.TempDir()
	dir := "/srv/box/.zmina/ui-seat"

	assert.False(t, SeatHasConversation(ns, dir))

	folder := filepath.Join(ns, "projects", "-srv-box--zmina-ui-seat")
	assert.NoError(t, os.MkdirAll(folder, 0o700))
	assert.NoError(t, os.WriteFile(filepath.Join(folder, "a.jsonl"), []byte("{}"), 0o600))
	assert.True(t, SeatHasConversation(ns, dir))
}

// The owner's seat always takes remote control: it shows in his phone's session list.
func TestSeatArgvTakesRemoteControl(t *testing.T) {
	assert.Equal(t, []string{"claude", "--settings", "/s.json", "--name", "zmina-ui", "--remote-control", "zmina-ui"},
		SeatArgv("/s.json", false, 1))
	assert.Equal(t, []string{"claude", "--settings", "/s.json", "--continue", "--name", "zmina-ui", "--remote-control", "zmina-ui"},
		SeatArgv("/s.json", true, 1))
	assert.Equal(t, []string{"claude", "--settings", "/s.json", "--name", "zmina-ui-3", "--remote-control", "zmina-ui-3"},
		SeatArgv("/s.json", false, 3), "each session of the cockpit has a name of its own on the phone")
}
