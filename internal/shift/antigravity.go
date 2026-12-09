package shift

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/iamnikolie/zmina/internal/antigravity"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/kit"
)

func (s *Shift) isAntigravity(name string) bool {
	r, err := s.Role(name)
	return err == nil && r.IsAntigravity()
}

// isBridge says whether the role runs behind one of zmina's bridges (Codex, Antigravity): its status is the bridge's
// registry record, never its screen's input line.
func (s *Shift) isBridge(name string) bool { r, err := s.Role(name); return err == nil && r.IsBridge() }

// antigravityDir is where the crew's Antigravity bridges keep their registry, inboxes and boots.
func (s *Shift) antigravityDir() string { return filepath.Join(s.Crew.StateDir(), "antigravity") }

// antigravityCommand is an Antigravity role's command line: zmina's bridge (zmina _agy) over agy acp, in the role's pane.
func (s *Shift) antigravityCommand(r *crew.Role, resume string) []string {
	bin, err := os.Executable()
	if err != nil {
		bin = "zmina"
	}
	argv := []string{bin, "_agy", "--bin", s.Crew.Antigravity, "--session", r.Session, "--role", r.Name, "--state-dir", s.antigravityDir()}
	// The boot names the start's tag: it goes in a file (antigravityBoot), never in the command line, which ps shows to
	// any local user for the bridge's whole life.
	boot := ""
	if s.BootText(r) != "" {
		boot = antigravity.BootFile(s.antigravityDir(), r.Session)
	}
	// A role with a kit starts on it: its bridge reads the rules and MCP servers buildKit wrote at this start.
	kitConfig := ""
	if s.Crew.KitHere(r) {
		kitConfig = filepath.Join(s.Crew.Layout().Kit(r.Name), kit.AntigravityFile)
	}
	for _, p := range [][2]string{{"--kit-config", kitConfig}, {"--resume", resume}, {"--boot-file", boot}, {"--model", r.Model}, {"--mode", r.Mode}, {"--sandbox", r.Sandbox}, {"--approval", r.ApprovalPolicy}} {
		if p[1] != "" {
			argv = append(argv, p[0], p[1])
		}
	}
	return append(append(argv, "--"), r.Args...)
}

// antigravityBoot writes the boot of an Antigravity role's start where its bridge's command line points it
// (--boot-file): 0600 in the crew's state dir, read and removed by the bridge as it starts. It returns the file's path,
// empty for another runtime or an Antigravity role with no boot.
func (s *Shift) antigravityBoot(r *crew.Role) (string, error) {
	if !r.IsAntigravity() {
		return "", nil
	}

	boot := s.BootText(r)
	if boot == "" {
		return "", nil
	}

	path := antigravity.BootFile(s.antigravityDir(), r.Session)
	if err := antigravity.WriteBoot(path, boot); err != nil {
		return "", fmt.Errorf("its boot not written for its bridge: %w", err)
	}

	return path, nil
}

// bridgeBoot is the boot file of a bridge role's start, by its runtime: codexBoot or antigravityBoot.
func (s *Shift) bridgeBoot(r *crew.Role) (string, error) {
	if r.IsAntigravity() {
		return s.antigravityBoot(r)
	}

	return s.codexBoot(r)
}
