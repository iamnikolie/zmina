//go:build !linux && !darwin

package host

import "time"

func low() string { return "" }

func woke() time.Time { return time.Time{} }
