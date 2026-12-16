// Package cli is the run layer of the command line: one run's App (its writers, which crew file, the state lock and its
// transaction, exit codes, metering) and the registry the command areas under internal/cli/<area> add their commands
// to. It imports no area and no cmd; an area imports it. docs/cli-layers.md is the plan of the layers, and
// layers_test.go checks them.
package cli
