package shift

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/iamnikolie/zmina/internal/antigravity"
	"github.com/iamnikolie/zmina/internal/codex"
	"github.com/iamnikolie/zmina/internal/crew"
	"github.com/iamnikolie/zmina/internal/kit"
)

func (s *Shift) isCodex(name string) bool { r, err := s.Role(name); return err == nil && r.IsCodex() }

func (s *Shift) registryFor(name string) Registry {
	if s.isCodex(name) {
		return &codex.Registry{Dir: filepath.Join(s.Crew.StateDir(), "codex")}
	}
	if s.isAntigravity(name) {
		return &antigravity.Registry{Dir: s.antigravityDir()}
	}
	return s.Reg
}

func (s *Shift) codexCommand(r *crew.Role, resume string) []string {
	bin, err := os.Executable()
	if err != nil {
		bin = "zmina"
	}
	argv := []string{bin, "_codex", "--bin", s.Crew.Codex, "--session", r.Session, "--role", r.Name, "--state-dir", filepath.Join(s.Crew.StateDir(), "codex")}
	// The boot names the start's tag: it goes in a file (codexBoot), never in the command line, which ps shows to any
	// local user for the bridge's whole life.
	boot := ""
	if s.BootText(r) != "" {
		boot = codex.BootFile(filepath.Join(s.Crew.StateDir(), "codex"), r.Session)
	}
	// A role with a kit starts on it: its bridge lays the kit's thread config (buildKit) over the profile.
	kitConfig := ""
	if s.Crew.KitHere(r) {
		kitConfig = filepath.Join(s.Crew.Layout().Kit(r.Name), kit.CodexFile)
	}
	for _, p := range [][2]string{{"--transport", r.CodexTransport}, {"--profile", r.Profile}, {"--kit-config", kitConfig}, {"--resume", resume}, {"--boot-file", boot}, {"--model", r.Model}, {"--effort", r.ReasoningEffort}, {"--service-tier", r.ServiceTier}, {"--sandbox", r.Sandbox}, {"--approval", r.ApprovalPolicy}} {
		if p[1] != "" {
			argv = append(argv, p[0], p[1])
		}
	}
	return append(append(argv, "--"), r.Args...)
}

// codexBoot writes the boot of a Codex role's start where its bridge's command line points it (--boot-file): 0600 in
// the crew's state dir, read and removed by the bridge as it starts. It returns the file's path, empty for a Claude
// role or a Codex role with no boot.
func (s *Shift) codexBoot(r *crew.Role) (string, error) {
	if !r.IsCodex() {
		return "", nil
	}

	boot := s.BootText(r)
	if boot == "" {
		return "", nil
	}

	path := codex.BootFile(filepath.Join(s.Crew.StateDir(), "codex"), r.Session)
	if err := codex.WriteBoot(path, boot); err != nil {
		return "", fmt.Errorf("its boot not written for its bridge: %w", err)
	}

	return path, nil
}
