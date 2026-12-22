//go:build slow

package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/iamnikolie/zmina/internal/asks"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/onboarding"
	"github.com/iamnikolie/zmina/internal/record"
	"github.com/iamnikolie/zmina/internal/testgit"
	"github.com/iamnikolie/zmina/internal/work"
)

func TestOfflineDemoVerifiesTwoParentMergeAndQuietReceipt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", t.TempDir())
	missing := filepath.Join(home, "never-read.yaml")
	var delivery onboarding.Delivery
	t.Run("ignores ambient Git settings", func(t *testing.T) {
		t.Setenv("GIT_CONFIG_COUNT", "invalid")
		t.Setenv("GIT_DIR", filepath.Join(home, "never-git"))
		t.Setenv("GIT_WORK_TREE", home)
		t.Setenv("GIT_INDEX_FILE", filepath.Join(home, "never-index"))
		t.Setenv("PATH", home)
		out, _, err := zm(t, missing, "demo", "--json", "--keep")
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal([]byte(out), &delivery))
	})
	require.NotEmpty(t, delivery.Directory)
	entries, err := os.ReadDir(home)
	require.NoError(t, err)
	require.Empty(t, entries)
	c, err := crew.LoadFileStrict(filepath.Join(delivery.Directory, "crew", "crew.yaml"))
	require.NoError(t, err)
	git := testgit.In(t, c.Dir)
	require.Empty(t, git("remote"))
	require.Empty(t, git("status", "--porcelain"))
	require.Equal(t, delivery.Base, git("rev-parse", "main^1"))
	require.Equal(t, delivery.Head, git("rev-parse", "main^2"))
	require.Equal(t, delivery.Merge, git("rev-parse", "main"))
	require.NotContains(t, git("show", "main^1:index.html"), "January")
	page := git("show", "main:index.html")
	require.Contains(t, page, "12 January 2031")
	require.Equal(t, delivery.SHA256, fmt.Sprintf("%x", sha256.Sum256([]byte(page+"\n"))))
	require.Contains(t, delivery.Waiting, "waiting for delivery")
	w, err := (&work.Store{Dir: c.Layout().Works()}).Get(delivery.Work)
	require.NoError(t, err)
	require.Equal(t, work.Done, w.State)
	require.Len(t, w.Closed.Proof, 2)
	require.Equal(t, delivery.Merge, w.Closed.Proof[0].Commit)
	require.Equal(t, delivery.Head, w.Closed.Proof[1].Head)
	doc, err := record.Load(c.StateDir(), "result", delivery.Author, delivery.Revision)
	require.NoError(t, err)
	require.Contains(t, doc.Values["done"], delivery.Head)
	item, err := (&asks.Store{Dir: c.Layout().Asks()}).Get(delivery.Receipt)
	require.NoError(t, err)
	require.True(t, item.Quiet)
	require.Equal(t, w.Closed.Receipt, item.Receipt)
	out, _, err := zm(t, c.Path, "work", "show", delivery.Work)
	require.NoError(t, err)
	require.Contains(t, out, delivery.Work)
}

// The hint is pasted from wherever the reader stands, so its cd has to reach the crew by itself.
func TestOfflineDemoKeptHintRunsFromAnywhere(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	tmp := filepath.Join(t.TempDir(), "it's a temp")
	require.NoError(t, os.Mkdir(tmp, 0o755))
	t.Setenv("TMPDIR", tmp)
	out, _, err := zm(t, filepath.Join(tmp, "never-read.yaml"), "demo", "--keep")
	require.NoError(t, err)
	_, hint, ok := strings.Cut(out, "To look inside run\n")
	require.True(t, ok, out)
	require.Contains(t, hint, "zmina --crew ./crew.yaml work show W-1")
	script := strings.Replace(hint, "zmina --crew", "test -f ./crew.yaml; : --crew", 1)
	sh := exec.Command("/bin/sh", "-ec", script)
	sh.Dir = t.TempDir()
	page, err := sh.CombinedOutput()
	require.NoError(t, err, string(page))
	require.Contains(t, string(page), "12 January 2031")
}

func TestOfflineDemoCleansDefaultAndFailedRuns(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("HOME", t.TempDir())
	out, _, err := zm(t, "missing", "demo")
	require.NoError(t, err)
	require.Contains(t, out, "Temporary crew removed")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = onboarding.Demo(ctx, true)
	require.Error(t, err)
	matches, err := filepath.Glob(filepath.Join(dir, "zmina-demo-*"))
	require.NoError(t, err)
	require.Empty(t, matches)
}
