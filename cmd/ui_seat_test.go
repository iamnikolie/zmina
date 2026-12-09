package cmd

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestASeatFileKeepsASafeName(t *testing.T) {
	at := time.Date(2026, 12, 9, 9, 5, 0, 0, time.UTC)

	assert.Equal(t, "20261209-090500-invoice_march.pdf", seatFileName("../../invoice march.pdf", at))
	assert.Equal(t, "20261209-090500-a_b_c_.txt", seatFileName("a;b$(c).txt", at))
	assert.Equal(t, "20261209-090500-file", seatFileName("..", at))
	assert.Equal(t, "20261209-090500-file", seatFileName("", at))
	assert.Equal(t, "20261209-090500-отчёт.md", seatFileName("отчёт.md", at))
}

func TestTheSeatContinuesOnlyAConversationItHas(t *testing.T) {
	ns := t.TempDir()
	dir := "/srv/box/.zmina/ui-seat"

	assert.False(t, seatHasConversation(ns, dir))

	folder := filepath.Join(ns, "projects", "-srv-box--zmina-ui-seat")
	assert.NoError(t, os.MkdirAll(folder, 0o700))
	assert.NoError(t, os.WriteFile(filepath.Join(folder, "a.jsonl"), []byte("{}"), 0o600))
	assert.True(t, seatHasConversation(ns, dir))
}
