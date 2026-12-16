package cli

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/txt"
)

// PushKey is the name the other node knows this crew by: its directory under ~/.zmina (default for the default crew). A crew
// file anywhere else has no name there to push to.
func (a *App) PushKey() (string, error) {
	path := a.CrewPath()
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}

	for _, c := range LocalCrews("") {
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

// CrewSyncRefusal is why a push to the peer is not even tried, "" when its last session said crew_sync: a zmina from before
// the push does not know the op, so the owner's node never sends it one (the same guard as a certificate with an expiry,
// checkLife).
func CrewSyncRefusal(p mesh.Peer) string {
	switch {
	case p.Cert == nil || p.OK.IsZero():
		return fmt.Sprintf("%s: no session with it yet, so it has not said crew_sync: zmina node sync first", p.Name)
	case !p.CrewSync:
		return fmt.Sprintf("%s did not say crew_sync in its last session: a zmina from before crew push, or no session since this one "+
			"was installed: update it, then zmina node sync", p.Name)
	}

	return ""
}

// PutAnswer turns what crew.Put did into what the node tells the owner: a file that is not the one the push was based on is a
// conflict that carries the file there (an answer, not an error), a file already in place is "same", anything else that went
// wrong is the error.
func PutAnswer(res crew.PutResult, err error, base string) (mesh.CrewPutResult, error) {
	var be *crew.BaseError

	switch {
	case errors.As(err, &be):
		out := mesh.CrewPutResult{Status: mesh.PutConflict, Sum: be.Have, Line: "the file here is not the one the push was based on"}
		if len(be.Current) <= mesh.CrewFileMax {
			out.Current = be.Current
		}

		return out, nil
	case errors.Is(err, crew.ErrNoCrew):
		return mesh.CrewPutResult{}, errors.New("no such crew here: zmina crew push --create makes it")
	case err != nil:
		return mesh.CrewPutResult{}, err
	case !res.Wrote:
		return mesh.CrewPutResult{Status: mesh.PutSame, Sum: res.Sum, Warnings: res.Warnings, Line: "already this file"}, nil
	}

	return mesh.CrewPutResult{Status: mesh.PutDone, Sum: res.Sum, Was: base, Warnings: res.Warnings,
		Line: "crew file replaced, its previous version kept in crew.d/history"}, nil
}
