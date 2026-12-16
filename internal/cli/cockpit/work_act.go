package cockpit

import (
	"fmt"
	"strings"

	"github.com/iamnikolie/zmina/internal/localnode"
	"github.com/iamnikolie/zmina/internal/mesh"
	"github.com/iamnikolie/zmina/internal/shift"
	"github.com/iamnikolie/zmina/internal/workops"
)

// localWorkAct is this node's side of the owner's write to a work of one of its crews from another node (work/act): done, drop
// or reopen, as the local verbs do, with who asked and from where kept in the work's closure and in its event. The mesh has checked
// that the owner signed the request for this node, that the node it names sent it, and its fields. Every check here comes before
// the one write, so a refusal leaves the crew as it was; the same verb on a work already in that state is a no-op, so a retry is safe.
func (a *area) localWorkAct(call mesh.WorkCall) (mesh.WorkActResult, error) {
	if err := mesh.CheckWorkCall(call); err != nil {
		return mesh.WorkActResult{}, err
	}

	path, keys := "", []string{}

	// By exact key among this node's own crews, as a push finds them: "" is no crew, and no name names the default by leaving it out.
	for _, c := range localnode.LocalCrews("") {
		keys = append(keys, c.Key)

		if c.Key == call.Crew {
			path = c.Path
		}
	}

	if path == "" {
		return mesh.WorkActResult{}, fmt.Errorf("no crew %q on this node (crews: %s)", call.Crew, strings.Join(keys, ", "))
	}

	c := a.Aimed(path)

	var res mesh.WorkActResult

	err := c.WithState(func(s *shift.Shift) error {
		s.By = "owner via " + call.From

		var err error

		res, err = workops.FarWorkAct(s, call)

		return err
	})

	return res, err
}
