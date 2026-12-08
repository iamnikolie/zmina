package memory

import (
	"fmt"
	"time"
)

// Schema is the plan's JSON schema, as the seat's answer is held to it.
const Schema = `{"type":"object","additionalProperties":false,"required":["index","write","drop","summary"],"properties":{` +
	`"index":{"type":"string"},` +
	`"write":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["file","text"],` +
	`"properties":{"file":{"type":"string"},"text":{"type":"string"}}}},` +
	`"drop":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["file","why"],` +
	`"properties":{"file":{"type":"string"},"why":{"type":"string"}}}},` +
	`"summary":{"type":"string"}}}`

// Prompt is the seat's brief for one memory directory, which is its working directory.
func Prompt(s Snapshot, maxTokens int, today time.Time) string {
	return fmt.Sprintf(`You tidy a Claude Code auto memory directory: your working directory. %[1]s is its index; every
session of every role that works here loads it whole into every request, so its size is paid on every turn. The
memory files it links are read only when a session needs one. Today is %[2]s.

Now: the index is about %[3]d tokens and links %[4]d memory files. Bring the index under %[5]d tokens, and leave fewer,
better memory files. zmina measures by characters: under %[5]d tokens is under %[6]d characters of the new index.

Read %[1]s and every memory file (Read, Glob, Grep; you cannot write: zmina applies your plan). For each memory file
decide one of:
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
		int(float64(maxTokens)*charsPerToken))
}
