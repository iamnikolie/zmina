package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// A crew on another machine: the hub reaches it with the config's ssh argv and runs this same program there as
// `zmina-telegram remote --crew <file> --name <plugin> <op>`. Ops: fetch prints what the crew's spool holds, ack removes
// the files the hub has kept, answer runs one answer's argv (checked again there), todo prints zmina todo ls --json.

// remoteArgv is the argv that runs op for cc on its machine.
func (h *hub) remoteArgv(cc CrewConf, op string, args ...string) []string {
	bin := cc.Bin
	if bin == "" {
		bin = "zmina-telegram"
	}

	argv := slices.Clone(cc.SSH)
	argv = append(argv, bin, "remote", "--crew", cc.Crew, "--name", h.Name, op)

	return append(argv, args...)
}

// Fetched is what fetch prints: the spool's files, oldest first, at most about 1 MiB of them.
type Fetched struct {
	Files []FetchedFile `json:"files"`
}

// FetchedFile is one spool file: its name and its bytes.
type FetchedFile struct {
	Name string `json:"name"`
	Data string `json:"data"` // base64
}

// remoteReply is what answer prints.
type remoteReply struct {
	OK   bool   `json:"ok"`
	Said string `json:"said"`
}

// fetch takes what waits in a remote crew's spool into the hub's in/ for it, then has it removed there. A file is
// removed there only once it is kept here.
func (s *state) fetch(ctx context.Context, cc CrewConf) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	out, code, err := s.run(ctx, s.remoteArgv(cc, "fetch"), nil, nil)
	if err != nil {
		return err
	}

	if code != 0 {
		return fmt.Errorf("fetch: exit %d: %s", code, firstLine(out))
	}

	var f Fetched
	if err := json.Unmarshal(out, &f); err != nil {
		return fmt.Errorf("fetch: %w", err)
	}

	dir := s.inDir(cc.Label)

	var kept []string

	for _, file := range f.Files {
		if !spoolNameRe.MatchString(file.Name) {
			return fmt.Errorf("fetch: a file named %q", file.Name)
		}

		data, err := base64.StdEncoding.DecodeString(file.Data)
		if err != nil {
			return fmt.Errorf("fetch %s: %w", file.Name, err)
		}

		// Kept as it came, whatever it holds: a line that does not read is quarantined here, where the owner is told.
		if err := writeFile(filepath.Join(dir, file.Name), data); err != nil {
			return err
		}

		kept = append(kept, file.Name)
	}

	if len(kept) == 0 {
		return nil
	}

	out, code, err = s.run(ctx, s.remoteArgv(cc, "ack", kept...), nil, nil)
	if err != nil {
		return err
	}

	if code != 0 {
		return fmt.Errorf("ack: exit %d: %s", code, firstLine(out))
	}

	return nil
}

// remoteAnswer runs an answer on the crew's machine.
func (s *state) remoteAnswer(ctx context.Context, cc CrewConf, argv []string) (bool, string) {
	in, _ := json.Marshal(map[string][]string{"argv": argv})

	out, code, err := s.run(ctx, s.remoteArgv(cc, "answer"), in, nil)
	if err != nil {
		return false, err.Error()
	}

	var r remoteReply
	if jerr := json.Unmarshal(out, &r); jerr != nil {
		return false, fmt.Sprintf("с той машины пришло не то (exit %d): %s", code, firstLine(out))
	}

	return r.OK, r.Said
}

// remoteMain is the remote side: one op for one crew, on its machine.
func remoteMain(ctx context.Context, crew, name, op string, args []string, stdin io.Reader, stdout io.Writer, run runner) error {
	if !filepath.IsAbs(crew) || filepath.Clean(crew) != crew {
		return errors.New("--crew: a clean absolute path")
	}

	if !nameRe.MatchString(name) {
		return errors.New("--name: a plugin's name")
	}

	if _, err := os.Stat(crew); err != nil {
		return err
	}

	dir := spoolDir(crew, name)

	switch op {
	case "fetch":
		names, err := spoolList(dir)
		if err != nil {
			return err
		}

		f := Fetched{Files: []FetchedFile{}}
		size := 0

		for _, n := range names {
			data, err := os.ReadFile(filepath.Join(dir, n))
			if err != nil {
				return err
			}

			if size > 0 && size+len(data) > spoolLineMax {
				break
			}

			size += len(data)
			f.Files = append(f.Files, FetchedFile{Name: n, Data: base64.StdEncoding.EncodeToString(data)})
		}

		return json.NewEncoder(stdout).Encode(f)
	case "ack":
		for _, n := range args {
			if !spoolNameRe.MatchString(n) {
				return fmt.Errorf("ack: %q is no spool file", n)
			}

			if err := os.Remove(filepath.Join(dir, n)); err != nil && !missing(err) {
				return err
			}
		}

		return nil
	case "answer":
		var req struct {
			Argv []string `json:"argv"`
		}

		data, err := io.ReadAll(io.LimitReader(stdin, 64<<10))
		if err != nil {
			return err
		}

		reply := func(ok bool, said string) error {
			return json.NewEncoder(stdout).Encode(remoteReply{OK: ok, Said: said})
		}

		if err := json.Unmarshal(data, &req); err != nil {
			return reply(false, "запрос не читается")
		}

		if err := checkArgv(req.Argv, crew, name); err != nil {
			return reply(false, err.Error())
		}

		out, code, err := run(ctx, req.Argv, nil, []string{"ZMINA_PLUGIN=" + name})
		if err != nil {
			return reply(false, err.Error())
		}

		return reply(code == 0, firstLine(out))
	case "todo":
		out, code, err := run(ctx, []string{"zmina", "--crew", crew, "todo", "ls", "--json"}, nil, nil)
		if err != nil {
			return err
		}

		if _, err := stdout.Write(out); err != nil {
			return err
		}

		if code != 0 {
			return fmt.Errorf("todo ls: exit %d", code)
		}

		return nil
	default:
		return fmt.Errorf("remote: no op %q (fetch, ack, answer, todo)", op)
	}
}
