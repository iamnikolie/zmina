package crewpush

import (
	"fmt"
	"path/filepath"

	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/txt"
)

// PushKey is the name the other node knows this crew by: its directory under ~/.zmina (default for the default crew). A crew
// file anywhere else has no name there to push to.
func PushKey(crewPath string) (string, error) {
	path := crewPath
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}

	for _, c := range localnode.LocalCrews("") {
		if c.Path == path {
			return c.Key, nil
		}
	}

	return "", fmt.Errorf("%s is not one of this node's crews (~/.zmina/crew.yaml, or ~/.zmina/<name>/crew.yaml): a push goes to the crew "+
		"of the same name on the other node", path)
}

// PushedLine says what the node did.
func PushedLine(target, key string, res mesh.CrewPutResult) string {
	switch {
	case res.Status == mesh.PutSame:
		return fmt.Sprintf("%s already holds this file (%s): nothing written", target, txt.Short12(res.Sum))
	case res.Was == "":
		return fmt.Sprintf("pushed %s to %s: crew made, file %s", key, target, txt.Short12(res.Sum))
	}

	return fmt.Sprintf("pushed %s to %s: file %s, which replaced %s (kept in its history: zmina crew history there)", key, target,
		txt.Short12(res.Sum), txt.Short12(res.Was))
}

// PullBase is the base a pull sends: the hash of no file, so the node's compare and swap never matches it and nothing is written
// there; the node answers with the file it holds (a conflict) or that it holds this node's file already.
const PullBase = "0000000000000000000000000000000000000000000000000000000000000000"
