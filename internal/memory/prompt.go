package memory

import (
	"fmt"
	"strings"
	"time"
)

// InlineMax is how many characters of memory files the auto mode puts in the first request (about 250k tokens): past
// it the model reads them with its tools.
const InlineMax = 650_000

// Inline says whether a run in mode (auto, inline or read) puts the files in its first request.
func Inline(mode string, s Snapshot) bool {
	switch mode {
	case "inline":
		return true
	case "read":
		return false
	}

	return s.Chars() <= InlineMax
}

// ModeName names a run's mode for its record: inline or read.
func ModeName(inline bool) string {
	if inline {
		return "inline"
	}

	return "read"
}

// Chars is how many characters the index and the memory files hold.
func (s Snapshot) Chars() int {
	n := len([]rune(s.Index))
	for _, f := range s.Files {
		n += len([]rune(f.Text))
	}

	return n
}

// Schema is the plan's JSON schema, as the seat's answer is held to it.
const Schema = `{"type":"object","additionalProperties":false,"required":["index","write","drop","summary"],"properties":{` +
	`"index":{"type":"string"},` +
	`"write":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["file","text"],` +
	`"properties":{"file":{"type":"string"},"text":{"type":"string"}}}},` +
	`"drop":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["file","why"],` +
	`"properties":{"file":{"type":"string"},"why":{"type":"string"}}}},` +
	`"summary":{"type":"string"}}}`

// Prompt is the seat's brief for one memory directory, which is its working directory.
func Prompt(s Snapshot, maxTokens int, today time.Time, inline bool) string {
	how := "Read %[1]s and every memory file (Read, Glob, Grep; you cannot write: zmina applies your plan)."
	if inline {
		how = "%[1]s and every memory file are below, whole: work from them, do not read them again (you cannot " +
			"write: zmina applies your plan)."
	}

	brief := fmt.Sprintf(`You tidy a Claude Code auto memory directory: your working directory. %[1]s is its index; every
session of every role that works here loads it whole into every request, so its size is paid on every turn. The
memory files it links are read only when a session needs one. Today is %[2]s.

Now: the index is about %[3]d tokens and links %[4]d memory files. Bring the index under %[5]d tokens, and leave fewer,
better memory files. zmina measures by characters: under %[5]d tokens is under %[6]d characters of the new index.

%[7]s For each memory file decide one of:
- keep it as it is (say nothing of it);
- rewrite it shorter and still true (write it whole);
- merge files that say the same or belong together into one file (write the merged file whole, drop the others);
- drop it, with why: stale (a state that changed, a status or a date that is past), superseded by another memory, a
  duplicate, empty, or not a memory at all (a log of one task, a copy of a document that lives elsewhere).

Rules:
- Never drop the owner's correction or preference, a rule someone gave, or a pitfall that is still true. Unsure: keep.
- A volatile fact (a status, a version, a branch, a deploy, "is it merged") is kept only as a pointer to where to check
  it, never as the value.
- Do not invent anything: a rewritten or merged file says only what its sources said.
- Keep each file's front matter (the block between --- lines: name, description, type) when it has one; a merged file
  gets one in the same shape.
- The index holds no content: one line a memory file, "- [Title](file.md) — hook", the hook a few words under 100
  characters, under the headings the index has if it groups them. Keep any instruction text at the top of the index.
- Every memory file that stays (kept, rewritten or merged) is linked from the index exactly once; a file the index does
  not link must be dropped.
- File names are plain names in this directory ending in .md; a merged file may take one of its sources' names.

Answer with the plan: index (the whole new %[1]s), write (the files you write whole), drop (the files taken out,
each with why), summary (three to five plain lines: what you merged, what you dropped and why, what is left).`,
		Index, today.Format("2006-01-02"), Tokens(s.Index), len(s.Files), maxTokens,
		int(float64(maxTokens)*charsPerToken), fmt.Sprintf(how, Index))

	if !inline {
		return brief
	}

	var b strings.Builder

	b.WriteString(brief)
	fmt.Fprintf(&b, "\n\n<file name=%q>\n%s\n</file>\n", Index, s.Index)

	for _, n := range s.Names() {
		fmt.Fprintf(&b, "\n<file name=%q>\n%s\n</file>\n", n, s.Files[n].Text)
	}

	return b.String()
}
