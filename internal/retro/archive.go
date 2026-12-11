package retro

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/iamnikolie/zmina/internal/fsx"
	"github.com/iamnikolie/zmina/internal/org"
)

// ArchivePath uses one slot per local carrier, organization and completed
// week. A retry can recover the same report even after a state save fails.
func ArchivePath(dir, name string, w Window) (string, error) {
	if !org.ValidName(name) {
		return "", errors.New("invalid retrospective organization")
	}
	for _, p := range []string{dir, filepath.Join(dir, "retro"), filepath.Join(dir, "retro", name)} {
		st, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !st.IsDir() {
			return "", fmt.Errorf("unsafe retrospective directory %s", p)
		}
	}
	return filepath.Join(dir, "retro", name, w.End.AddDate(0, 0, -7).UTC().Format(time.DateOnly)+".json"), nil
}

// Existing rejects damaged files. Never silently replace an earlier view.
func Existing(dir, name string, w Window) (bool, error) {
	path, err := ArchivePath(dir, name, w)
	if err != nil {
		return false, err
	}
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !st.Mode().IsRegular() {
		return false, errors.New("unsafe retrospective file")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	var old Report
	if json.Unmarshal(raw, &old) != nil || old.Org != name || old.Window != w || len(old.Crews) == 0 || len(old.Totals) != len(weeks(w)) {
		return false, errors.New("damaged or mismatched retrospective")
	}
	return true, nil
}

// Archive is called under the carrier's learn lock. Publish in one
// create-only step, including any gaps in retained events or remote coverage.
func Archive(dir string, r Report) error {
	if len(r.Crews) == 0 {
		return errors.New("no local crew available")
	}
	path, err := ArchivePath(dir, r.Org, r.Window)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := fsx.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return fsx.CreateFile(path, append(raw, '\n'), 0o600)
}
