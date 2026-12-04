package ledger

import (
	"os"
	"testing"

	"github.com/iamnikolie/zmina/internal/fsx"
)

// TestMain syncs nothing to the disk, as cmd's tests do: their files are thrown away and no test loses power, and a
// sync is the most of a write. A file still takes its name whole and fsx.BeforeCommit still stops a write before it
// does, so a test of a write cut short tests what it did; what a sync makes durable is tested in internal/fsx.
func TestMain(m *testing.M) {
	fsx.NoSync = true

	os.Exit(m.Run())
}
