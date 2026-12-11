package twin

import (
	"os"
	"testing"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// TestMain writes without syncing: a test's files die with it anyway.
func TestMain(m *testing.M) {
	fsx.NoSync = true
	lockWait = 100 * time.Millisecond
	seedLockWait = 100 * time.Millisecond

	os.Exit(m.Run())
}
