//go:build !linux && !darwin

package turn

import "errors"

// startTime is not read here: Group.Same never holds, so testturn kills no group it was left.
func startTime(int) (int64, error) { return 0, errors.ErrUnsupported }
