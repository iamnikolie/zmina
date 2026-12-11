package twin

import (
	"os"
	"testing"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// TestMain writes without syncing: a test's files die with it anyway.
func TestMain(m *testing.M) {
	fsx.NoSync = true

	os.Exit(m.Run())
}
