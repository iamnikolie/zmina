// Package workops is what the work subsystem does with more than a work's own file: the crew's ledger of tasks and asks, its
// layout, the roles' transcripts, git and the events. internal/work stays the pure part (a work's status worked out from its
// steps and parts, no crew file, no clock); the code here is what cmd's work commands and the ticker's work beat call, moved
// out of cmd as it was.
package workops
