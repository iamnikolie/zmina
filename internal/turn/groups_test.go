package turn

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// A guard holds the guards file until it closes it; WaitGuards waits for that, and once it has the file, no guard
// takes it again.
func TestWaitGuardsWaitsForEveryGuard(t *testing.T) {
	t.Setenv(EnvGroups, "")

	if f, err := Guard(); f != nil || err != nil {
		t.Fatalf("without a guards file: %v, %v", f, err)
	}

	path := filepath.Join(t.TempDir(), "guards")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv(EnvGroups, path)

	a, err := Guard()
	if err != nil {
		t.Fatal(err)
	}

	b, err := Guard()
	if err != nil {
		t.Fatal(err)
	}

	if ok, err := WaitGuards(path, 50*time.Millisecond); ok || err != nil {
		t.Fatalf("with two guards holding it: %v, %v", ok, err)
	}

	_ = a.Close()

	go func() { time.Sleep(100 * time.Millisecond); _ = b.Close() }()

	if ok, err := WaitGuards(path, 5*time.Second); !ok || err != nil {
		t.Fatalf("once the guards are gone: %v, %v", ok, err)
	}

	if f, err := Guard(); !errors.Is(err, ErrEnding) {
		t.Fatalf("a guard after WaitGuards: %v, %v", f, err)
	}
}

// A guard does not take a guards file its holder already holds alone.
func TestAGuardAfterTheHolderTookTheFileIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guards")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv(EnvGroups, path)

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}

	if g, err := Guard(); !errors.Is(err, ErrEnding) {
		t.Fatalf("got %v, %v", g, err)
	}
}
