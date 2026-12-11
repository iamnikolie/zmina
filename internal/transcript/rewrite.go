package transcript

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
)

// Prefix is one rewrite of a path: a path that is From or under it is moved to To.
type Prefix struct{ From, To string }

// rewriter moves the working directory each line of a jsonl records ("cwd", at the top of the line) by the longest of its
// prefixes that holds. Nothing else of a line changes, byte for byte: a model's text, tool calls and their results, and the
// signatures over its thinking, are what they were.
type rewriter []Prefix

func newRewriter(ps ...Prefix) rewriter {
	var out rewriter

	for _, p := range ps {
		p.From, p.To = filepath.Clean(p.From), filepath.Clean(p.To)
		if p.From != p.To && p.From != "/" && p.From != "." {
			out = append(out, p)
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return len(out[i].From) > len(out[j].From) })

	return out
}

// path is p moved by the first prefix that holds, and whether one did.
func (r rewriter) path(p string) (string, bool) {
	for _, x := range r {
		if p == x.From {
			return x.To, true
		}

		if strings.HasPrefix(p, x.From+"/") {
			return x.To + p[len(x.From):], true
		}
	}

	return p, false
}

// jsonl rewrites every line of data; a line that is not a JSON object, or has no cwd to move, stays as it is.
func (r rewriter) jsonl(data []byte) []byte {
	if len(r) == 0 {
		return data
	}

	var out bytes.Buffer

	out.Grow(len(data))

	for len(data) > 0 {
		line := data
		rest := []byte(nil)

		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, rest = data[:i+1], data[i+1:]
		}

		out.Write(r.line(line))
		data = rest
	}

	return out.Bytes()
}

// line is one line with its top-level cwd moved.
func (r rewriter) line(line []byte) []byte {
	start, end, cwd, ok := topString(line, "cwd")
	if !ok {
		return line
	}

	moved, ok := r.path(cwd)
	if !ok {
		return line
	}

	var enc bytes.Buffer

	e := json.NewEncoder(&enc)
	e.SetEscapeHTML(false)

	if err := e.Encode(moved); err != nil {
		return line
	}

	val := bytes.TrimSuffix(enc.Bytes(), []byte("\n"))

	out := make([]byte, 0, len(line)+len(val)-(end-start))
	out = append(out, line[:start]...)
	out = append(out, val...)

	return append(out, line[end:]...)
}

// topString finds the string value of key at the top level of the JSON object in line: where its quoted value starts and
// ends in line, and the value. A line that is no object, or whose key is missing or not a string, says no.
func topString(line []byte, key string) (start, end int, value string, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(line))

	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return 0, 0, "", false
	}

	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return 0, 0, "", false
		}

		k, _ := t.(string)
		if k != key {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil {
				return 0, 0, "", false
			}

			continue
		}

		after := int(dec.InputOffset())

		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return 0, 0, "", false
		}

		end = int(dec.InputOffset())

		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return 0, 0, "", false
		}

		start = after + bytes.IndexByte(line[after:end], '"')
		if start < after || !bytes.Equal(bytes.TrimSpace(line[start:end]), bytes.TrimSpace(raw)) {
			return 0, 0, "", false
		}

		return start, end, s, true
	}

	return 0, 0, "", false
}
