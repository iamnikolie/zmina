//go:build !linux && !darwin

package hostmem

func low() string { return "" }
