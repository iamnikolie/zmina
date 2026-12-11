//go:build slow

package transcript

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestResumeAcrossNamespaces is the proof that a conversation placed by Place goes on under claude --resume in another namespace: a
// copy of a real conversation (ZMINA_RESUME_JSONL, its first ZMINA_RESUME_CUT bytes when set) is given a new id and a throwaway
// working directory in a namespace of its own, packed there, placed into namespace ZMINA_RESUME_NS (one claude is logged in to) for
// another throwaway directory, and resumed there with no MCP server at all, on the cheapest model, for one turn that asks
// ZMINA_RESUME_ASK; the answer must contain ZMINA_RESUME_WANT. What it placed is deleted afterwards; the source is only read.
//
//	ZMINA_RESUME_JSONL=<a jsonl> ZMINA_RESUME_NS=<namespace> ZMINA_RESUME_ASK='<question>' ZMINA_RESUME_WANT=<word> \
//	  go test -tags slow ./internal/transcript -run TestResumeAcrossNamespaces -v
func TestResumeAcrossNamespaces(t *testing.T) {
	src, target := os.Getenv("ZMINA_RESUME_JSONL"), os.Getenv("ZMINA_RESUME_NS")
	ask, want := os.Getenv("ZMINA_RESUME_ASK"), os.Getenv("ZMINA_RESUME_WANT")

	if src == "" || target == "" || ask == "" || want == "" {
		t.Skip("set ZMINA_RESUME_JSONL, ZMINA_RESUME_NS, ZMINA_RESUME_ASK and ZMINA_RESUME_WANT to run the proof")
	}

	claude, err := exec.LookPath("claude")
	require.NoError(t, err)

	raw, err := os.ReadFile(src)
	require.NoError(t, err)

	if cut := os.Getenv("ZMINA_RESUME_CUT"); cut != "" {
		n, err := strconv.Atoi(cut)
		require.NoError(t, err)
		raw = raw[:n]
	}

	oldID := strings.TrimSuffix(filepath.Base(src), ".jsonl")
	var u [16]byte
	_, _ = rand.Read(u[:])
	u[6], u[8] = u[6]&0x0f|0x40, u[8]&0x3f|0x80
	h := hex.EncodeToString(u[:])
	newID := h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
	require.True(t, PlainSession(newID))

	var oldCwd string

	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(nil, 64<<20)

	for sc.Scan() && oldCwd == "" {
		if _, _, v, ok := topString(sc.Bytes(), "cwd"); ok {
			oldCwd = v
		}
	}

	require.NotEmpty(t, oldCwd)

	// The source side: a namespace of its own with the copy under a throwaway directory.
	root := t.TempDir()
	homeA := filepath.Join(root, "alpha")
	dirA := filepath.Join(homeA, "work", "acme")
	nsA := filepath.Join(root, "ns-alpha")
	projA, err := ProjectDir(nsA, dirA)
	require.NoError(t, err)

	copyConv := func(data []byte) []byte {
		data = newRewriter(Prefix{From: oldCwd, To: dirA}).jsonl(data)

		return renameSession(data, oldID, newID)
	}

	write(t, filepath.Join(projA, newID+".jsonl"), string(copyConv(raw)))

	if os.Getenv("ZMINA_RESUME_CUT") == "" {
		folder := strings.TrimSuffix(src, ".jsonl")
		_ = filepath.WalkDir(folder, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil
			}

			rel, _ := filepath.Rel(folder, p)
			body, err := os.ReadFile(p)
			require.NoError(t, err)

			if strings.HasSuffix(p, ".jsonl") {
				body = copyConv(body)
			}

			write(t, filepath.Join(projA, newID, rel), string(body))

			return nil
		})
	}

	b, err := Pack(nsA, dirA, homeA, newID)
	require.NoError(t, err)

	// The target side: the logged-in namespace, a throwaway directory of its own.
	home, err := os.UserHomeDir()
	require.NoError(t, err)

	dirB, err := os.MkdirTemp("", "zmina-resume-")
	require.NoError(t, err)

	dirB, err = filepath.EvalSymlinks(dirB)
	require.NoError(t, err)

	projB, err := ProjectDir(target, dirB)
	require.NoError(t, err)

	t.Cleanup(func() {
		_ = os.RemoveAll(projB)
		_ = os.RemoveAll(dirB)
	})

	placed, err := Place(target, dirB, home, b.Data, b.Sum, nil)
	require.NoError(t, err)

	tools, mcp := toolUses(raw)
	t.Logf("source %d bytes of %s, bundle %d bytes, %d tool calls, MCP tools used: %s", len(raw), filepath.Base(src),
		len(b.Data), tools, strings.Join(mcp, ", "))
	t.Logf("placed %s", placed.Path)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, claude, "--resume", newID, "-p", ask, "--model", "haiku", "--strict-mcp-config",
		"--mcp-config", `{"mcpServers":{}}`)
	cmd.Dir = dirB
	cmd.Env = append(os.Environ(), "CLAUDE_CONFIG_DIR="+target)

	out, err := cmd.CombinedOutput()
	t.Logf("asked %q, answered: %s", ask, strings.TrimSpace(string(out)))
	require.NoError(t, err)
	require.Contains(t, strings.ToLower(string(out)), strings.ToLower(want))
}

// renameSession gives each line's top-level sessionId the new id; nothing else of a line changes (a thinking block is signed).
func renameSession(data []byte, oldID, newID string) []byte {
	var out bytes.Buffer

	for line := range bytes.SplitAfterSeq(data, []byte("\n")) {
		if start, end, v, ok := topString(line, "sessionId"); ok && v == oldID {
			out.Write(line[:start])
			raw, _ := json.Marshal(newID)
			out.Write(raw)
			out.Write(line[end:])

			continue
		}

		out.Write(line)
	}

	return out.Bytes()
}

// toolUses counts the tool calls of a transcript and names the MCP tools among them.
func toolUses(data []byte) (int, []string) {
	n, seen := 0, map[string]bool{}

	var mcp []string

	for line := range bytes.SplitSeq(data, []byte("\n")) {
		var l struct {
			Message struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}

		if json.Unmarshal(line, &l) != nil {
			continue
		}

		var blocks []struct{ Type, Name string }
		if json.Unmarshal(l.Message.Content, &blocks) != nil {
			continue
		}

		for _, b := range blocks {
			if b.Type != "tool_use" {
				continue
			}

			n++

			if strings.HasPrefix(b.Name, "mcp__") && !seen[b.Name] {
				seen[b.Name] = true
				mcp = append(mcp, b.Name)
			}
		}
	}

	return n, mcp
}
