package antigravity

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// KitConfig is what zmina built from a role's kit for its bridge (the kit dir's antigravity-config.json): the rules
// text the bridge appends to the session's system prompt, and the MCP servers it opens the session with, each an ACP
// McpServer entry passed to session/new and session/resume as it stands.
//
//	{"rules": "…", "mcpServers": [{"name": "docs", "command": "docs-mcp", "args": [], "env": []},
//	                              {"type": "http", "name": "search", "url": "https://…", "headers": []}]}
type KitConfig struct {
	Rules      string            `json:"rules,omitempty"`
	MCPServers []json.RawMessage `json:"mcpServers,omitempty"`
}

// LoadKitConfig reads a role's kit config. A file that is not there, does not read, holds a key the bridge does not
// know or an MCP server it cannot pass on stops the bridge: a role never starts on part of its kit. Empty path is no
// kit (nil).
func LoadKitConfig(path string) (*KitConfig, error) {
	if path == "" {
		return nil, nil
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("antigravity kit config: %w", err)
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()

	var k KitConfig
	if err := dec.Decode(&k); err != nil {
		return nil, fmt.Errorf("antigravity kit config %s: %w", path, err)
	}

	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("antigravity kit config %s: more than one JSON object", path)
	}

	for i, s := range k.MCPServers {
		if err := checkMCPServer(s); err != nil {
			return nil, fmt.Errorf("antigravity kit config %s: mcpServers[%d]: %w", path, i, err)
		}
	}

	return &k, nil
}

// checkMCPServer holds one entry to what agy acp takes: a named stdio server (command) or a named http one (url).
func checkMCPServer(raw json.RawMessage) error {
	var s struct {
		Type    string `json:"type"`
		Name    string `json:"name"`
		Command string `json:"command"`
		URL     string `json:"url"`
	}

	if err := json.Unmarshal(raw, &s); err != nil {
		return fmt.Errorf("not a JSON object: %w", err)
	}

	switch {
	case s.Name == "":
		return errors.New("no name")
	case s.Type == "" || s.Type == "stdio":
		if s.Command == "" {
			return fmt.Errorf("%s: a stdio server with no command", s.Name)
		}
	case s.Type == "http":
		if s.URL == "" {
			return fmt.Errorf("%s: an http server with no url", s.Name)
		}
	default:
		return fmt.Errorf("%s: type %q; agy acp takes stdio and http servers", s.Name, s.Type)
	}

	return nil
}

// servers is the mcpServers list a session opens with: never null, which ACP refuses.
func (k *KitConfig) servers() []json.RawMessage {
	if k == nil || k.MCPServers == nil {
		return []json.RawMessage{}
	}

	return k.MCPServers
}

func (k *KitConfig) rules() string {
	if k == nil {
		return ""
	}

	return k.Rules
}
