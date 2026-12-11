package benchmark

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/iamnikolie/zmina/internal/execution"
)

// Program takes argv exclusively from the caller. Each trial starts in its
// own directory. This is workspace isolation, not a system sandbox.
func Program(argv []string) (Adapter, error) {
	exe, err := exec.LookPath(argv[0])
	if err != nil {
		return nil, err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, r Request) (Response, error) {
		dir, err := os.MkdirTemp("", "zmina-benchmark-*")
		if err != nil {
			return Response{}, err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		raw, err := json.Marshal(r)
		if err != nil {
			return Response{}, err
		}
		cmd := exec.CommandContext(ctx, exe, argv[1:]...)
		cmd.Dir = dir
		cmd.Stdin = bytes.NewReader(raw)
		out, err := execution.Capture(cmd)
		if err != nil {
			return Response{}, err
		}
		var result Response
		err = decode([]byte(out), &result)
		return result, err
	}, nil
}
