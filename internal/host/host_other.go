//go:build !linux && !darwin

package host

import "time"

func low() string { return "" }

func figures() Memory { return Memory{} }

func rss(int) (int64, bool) { return 0, false }

func woke() time.Time { return time.Time{} }
