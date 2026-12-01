package lesson

import (
	"encoding/json"
	"strings"
)

// prunePrompt is the prune seat's whole brief: the rules lessons added, the files, the verdicts and the rules of an
// edit. The seat only reads the repository (its working directory) and answers with verdicts.
func prunePrompt(rules []Rule, allowed []string, hand bool) string {
	raw, _ := json.MarshalIndent(rules, "", "  ")
	if len(rules) == 0 {
		raw = []byte("[] (none)")
	}

	files := strings.Join(allowed, ", ")

	last := []string{
		"Give no verdict on a rule that is not in this list; with may name any rule of the files.",
	}
	if hand {
		last = []string{
			"Then read the instruction files themselves (" + files + ") and give a verdict on each other rule, one written",
			"by hand, only when it is merge, stale or contradicts: id H-<n> (any number of yours), file (its path), rule",
			"(its text copied exactly from the file: the bullet or sentence that is the rule), and the rest as above. Do",
			"not list a hand-written rule you keep. A heading, an example or a description is not a rule.",
		}
	}

	return strings.Join(append([]string{
		"You review the rules in an agent crew's instruction files and find the ones to take out. Every role reads",
		"these files on every turn: a rule that is stale, says what another says, or goes against a rule that stands",
		"costs every turn and misleads. The working directory is the crew's instruction repository at the branch the",
		"edits go to. Read what you need (Read, Grep, Glob; git history is not available, the files are). You change",
		"nothing: you answer with verdicts, and a program applies the edits after its own checks, one commit per rule,",
		"as a draft merge request the owner reviews. Nothing is removed until he merges it.",
		"",
		"Give each rule below exactly one verdict:",
		"- keep: it still holds, no other rule says it, and nothing goes against it. When unsure, keep.",
		"- merge: another rule says the same or more. with: that other rule, copied exactly from its file. The edit",
		"  removes this rule; when this one has a point the other lacks, a second edit may add that point to the other,",
		"  no more. evidence: the other rule's file and why it covers this one.",
		"- stale: it no longer holds. evidence_path: the file of the repository that shows it (a script, a config, a",
		"  doc, a skill); evidence: what in it shows it, in one sentence. A rule about one task that is over is stale",
		"  only with a file that shows it is over.",
		"- contradicts: it goes against another rule that stands. with: that rule, copied exactly; evidence: why that",
		"  one stands (it is the newer, see the rules' added dates, or it records the owner's decision). The edit removes",
		"  this rule; when it is the other that should go, give the other the verdict instead (or keep both and say so).",
		"Never judge how often a rule is needed: nothing here shows it. Rules about models, budgets, permissions, hooks,",
		"credentials or security settings: keep (they change by the owner's hand only).",
		"",
		"For merge, stale and contradicts give edits: one or two {file, old, new}. file: one of " + files + "; old:",
		"text copied exactly from the file, found in it once; new: what replaces it (empty deletes it). The smallest",
		"edit: delete the rule's bullet or sentence (with its line break), keep the file's own words, never rewrite",
		"around it. The edits together must make the files shorter, and the rule must be gone from its file. Write",
		"reason in one sentence.",
		"",
		"Rules lessons added (id: LS-n; text: its lines as the file has them now; why: the reason it was filed;",
		"added: when it was merged):",
		string(raw),
		"",
	}, last...), "\n")
}

// pruneCheckPrompt is the checker's brief: each proposed removal and what to look for. It reads the files itself.
func pruneCheckPrompt(props []RuleVerdict) string {
	raw, _ := json.MarshalIndent(props, "", "  ")

	return strings.Join([]string{
		"You check proposed removals of rules from an agent crew's instruction files before they are offered to the",
		"owner. The working directory is the instruction repository; read the files (Read, Grep, Glob); you change",
		"nothing. For each proposal answer ok true only when all hold:",
		"- the evidence is true: stale, the evidence_path shows the rule no longer holds; merge, the other rule (with)",
		"  says everything this one says, or will once the edits add the point it lacks; contradicts, the two really go",
		"  against each other and the other is the one that stands. Else problem evidence, not-covered or",
		"  not-contradictory.",
		"- the edits take out this rule and nothing an instruction still needs (else problem loses-more);",
		"- the text left reads right on its own (else problem unclear).",
		"When unsure, ok false. Give the reason in one sentence; on a problem, what the owner should know.",
		"",
		"Proposals:",
		string(raw),
	}, "\n")
}
