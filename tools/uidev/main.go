// Command uidev runs zmina ui for work on the page: the page's files are read from internal/ui/static as they are
// (an open page reloads itself when one changes, a style sheet is swapped in place), and a change to a Go file rebuilds
// zmina and restarts the server, after which the page reloads once it is back. Run it from the repository: make ui-dev.
// Arguments go to zmina ui (--addr, --no-open).
package main

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "uidev:", err)
		os.Exit(1)
	}
}

// goStamp is the newest change time of the Go files the binary is built from, and how many there are (a file that
// is removed changes the count).
func goStamp(root string) (time.Time, int) {
	var (
		newest time.Time
		count  int
	)

	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // a file that went away mid-walk is simply not there
		}

		name := d.Name()
		if d.IsDir() {
			if p != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "node_modules") {
				return filepath.SkipDir
			}

			return nil
		}

		if (!strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go")) && name != "go.mod" && name != "go.sum" {
			return nil
		}

		count++

		if info, err := d.Info(); err == nil && info.ModTime().After(newest) {
			newest = info.ModTime()
		}

		return nil
	})

	return newest, count
}

func run(args []string) error {
	root, err := os.Getwd()
	if err != nil {
		return err
	}

	static := filepath.Join(root, "internal", "ui", "static")
	if _, err := os.Stat(static); err != nil {
		return fmt.Errorf("run it from the zmina repository: %w", err)
	}

	work, err := os.MkdirTemp("", "zmina-uidev-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()

	bin := filepath.Join(work, "zmina")
	build := func() bool {
		cmd := exec.Command("go", "build", "-o", bin+".new", ".")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr

		if err := cmd.Run(); err != nil {
			fmt.Fprintln(os.Stderr, "uidev: the build failed; the server that runs stays until the next change")

			return false
		}

		return os.Rename(bin+".new", bin) == nil
	}

	var server *exec.Cmd

	start := func(extra ...string) {
		server = exec.Command(bin, append(append([]string{"ui", "--dev", static}, args...), extra...)...)
		server.Stdout, server.Stderr = os.Stdout, os.Stderr

		if err := server.Start(); err != nil {
			fmt.Fprintln(os.Stderr, "uidev:", err)

			server = nil
		}
	}
	stop := func() {
		if server == nil {
			return
		}

		_ = server.Process.Signal(syscall.SIGTERM)
		_ = server.Wait()
		server = nil
	}

	stamp, count := goStamp(root)
	if !build() {
		return fmt.Errorf("zmina does not build")
	}

	start()

	defer stop()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)

	tick := time.NewTicker(time.Second)
	defer tick.Stop()

	for {
		select {
		case <-quit:
			return nil
		case <-tick.C:
			now, n := goStamp(root)
			if now.Equal(stamp) && n == count {
				continue
			}

			stamp, count = now, n

			fmt.Println("uidev: Go changed, rebuilding")

			if build() {
				stop()
				// The browser is open and signed in already; the page reloads when the server is back.
				start("--no-open")
			}
		}
	}
}
