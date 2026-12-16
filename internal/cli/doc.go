// Package cli owns the state of a command invocation and the registry used to
// compose a fresh command tree. Command behavior belongs to its area. Shared
// operations live under internal/cli/ops and depend on the run in one direction.
// See docs/cli-layers.md for the import rules and their tests.
package cli
