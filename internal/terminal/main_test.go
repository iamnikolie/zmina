package terminal

import (
	"os"
	"testing"

	"github.com/iamnikolie/zmina/internal/testtmux"
)

// TestMain keeps the tests' tmux sockets in testtmux's sandbox, which no server of the run outlives.
func TestMain(m *testing.M) {
	os.Exit(testtmux.Main(m))
}
