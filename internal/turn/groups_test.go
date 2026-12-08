package turn

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// leader starts a sleep leading a process group of its own, killed at the end of the test.
func leader(t *testing.T) *exec.Cmd {
	t.Helper()

	c := exec.Command("sleep", "60")
	c.SysProcAttr = &unix.SysProcAttr{Setpgid: true}

	if err := c.Start(); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })

	return c
}

// The groups file names the groups started and not ended; without one, noting is nothing.
func TestTheGroupsFileLeavesTheGroupsNotEnded(t *testing.T) {
	t.Setenv(EnvGroups, "")

	if err := Started(os.Getpid()); err != nil {
		t.Fatalf("without a groups file: %v", err)
	}

	path := filepath.Join(t.TempDir(), "groups")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv(EnvGroups, path)

	a, b := leader(t), leader(t)

	for _, c := range []*exec.Cmd{a, b} {
		if err := Started(c.Process.Pid); err != nil {
			t.Fatal(err)
		}
	}

	if err := Ended(a.Process.Pid); err != nil {
		t.Fatal(err)
	}

	left, err := Left(path)
	if err != nil {
		t.Fatal(err)
	}

	want, _ := GroupOf(b.Process.Pid)
	if len(left) != 1 || left[0] != want {
		t.Fatalf("left %+v, want only %+v", left, want)
	}
}

// A group is the same while its leader runs with the start time noted; another start time under its number is a later
// process, and a number no process has names no other group.
func TestSameTellsAGroupFromALaterOneUnderItsNumber(t *testing.T) {
	c := leader(t)

	g, err := GroupOf(c.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}

	if !g.Same() {
		t.Fatalf("%+v: its own leader is not the same", g)
	}

	if later := (Group{ID: g.ID, Start: g.Start + 1}); later.Same() {
		t.Fatalf("%+v: a process of another start time under the number is taken for the group", later)
	}

	_ = c.Process.Kill()
	_ = c.Wait()

	if !g.Same() {
		t.Fatalf("%+v: with no process under its number, a group by it is not taken for this one's rest", g)
	}
}

func TestLeftRefusesALineThatIsNoGroup(t *testing.T) {
	for _, body := range []string{"+12\n", "+x 1\n", "-y\n", "12 1\n", "+1 5\n"} {
		path := filepath.Join(t.TempDir(), "groups")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}

		if _, err := Left(path); err == nil {
			t.Errorf("%q read as a group", body)
		}
	}
}
