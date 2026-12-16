package meshing_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamnikolie/zmina/internal/cli"
	"github.com/iamnikolie/zmina/internal/cli/meshing"
	"github.com/iamnikolie/zmina/internal/pass"
	"github.com/iamnikolie/zmina/internal/word"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The dispatcher pass tells a refused repeat by todo add's exit code, through what runs it (passRun, passError), however
// long the refusal: a long question and answer in Cyrillic push the words "not asked" out of the error it keeps, and the
// batch is still acked, the refusal a step refused.
func TestPassTakesARefusedRepeatWhateverItsLength(t *testing.T) {
	file := testCrew(t, "")

	long := strings.Repeat("Окно деплоя для клиента откладывается до понедельника, ", 12)

	_, _, err := zm(t, file, "said", long, "--about", "окно деплоя")
	require.NoError(t, err)

	_, _, err = zm(t, file, "todo", "add", "Когда можно выкатывать? "+long, "--about", "Окно деплоя", "--option", "сейчас", "--option", "потом")

	var ee *cli.ExitError
	require.ErrorAs(t, err, &ee)
	require.Equal(t, word.RefusedExit, ee.Code)

	// todo add as a process: what it printed, and its exit code.
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "said"), []byte("Error: "+ee.Msg+"\n"), 0o600))
	script := filepath.Join(dir, "zmina")
	require.NoError(t, os.WriteFile(script, []byte(fmt.Sprintf("#!/bin/sh\ncat %q\nexit %d\n", filepath.Join(dir, "said"), ee.Code)), 0o700))

	var kept string

	o := pass.Options{Role: "dispatcher", Dir: t.TempDir(), Budget: 5,
		Zmina: func(ctx context.Context, args ...string) (string, error) {
			switch args[0] {
			case "todo":
				out, err := meshing.PassRun(ctx, script, args...)
				if err != nil {
					kept = err.Error()
				}

				return out, err
			case "ls":
				return `[{"role":"dispatcher","state":"up"},{"role":"alex","state":"up"}]`, nil
			}

			return "", nil
		},
		Seat: func(_ context.Context, _, _ string, _ float64, out any) (float64, error) {
			*(out.(*pass.Answer)) = pass.Answer{Actions: []pass.Action{{Op: pass.OpOwner, Title: "Окно", Text: "Когда можно выкатывать? " + long,
				Options: []string{"сейчас", "потом"}, Why: "клиент ждёт"}}}

			return 0.01, nil
		},
	}

	res := pass.Handle(context.Background(), o, "[zmina] S-4 alex: when to deploy (zmina S-4)")

	require.NotEmpty(t, kept, "todo add ran and failed")
	assert.NotContains(t, kept, "not asked", "the refusal's first words are cut from the error")
	assert.Equal(t, []string{"S-4"}, res.Acked, "refused: %v", res.Refused)
}
