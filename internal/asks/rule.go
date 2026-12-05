package asks

// The modes a typed ask's rule runs in, as the crew file's rules: names them. Shadow: the ask goes to whoever decides today and the
// verdict is kept from him until he answered. On: a yes of the rule closes the ask and zmina takes what was asked; an owner verdict
// leaves it to him, shown. A kind is on only when the owner's hand set it so (see the crew history) and no redo of his demoted it.
const (
	RuleShadow = "shadow"
	RuleOn     = "on"
)

// Gathered reports whether the rule ran: zmina gathered the facts and kept the verdict. A typed ask whose facts are still being
// gathered (the ticker does it, the merge and make verify take minutes) has none yet.
func (r *Rule) Gathered() bool { return r != nil && r.Answer != "" }

// Sampled reports whether the ask is a sample zmina put to the owner of a draft a rule accepted (criteria:<kind>, on): his answer in
// words says the rule's yes was wrong.
func (r *Rule) Sampled() bool { return r != nil && r.Sample }

// RuleHidden reports whether the rule's verdict on the ask is kept from whoever answers it: in shadow, until the ask is answered (no
// anchoring). Every view of an ask for the owner or a lead (todo, its JSON, a plugin, the page, zmina show, the log) leaves
// the verdict out while it is.
func (a Ask) RuleHidden() bool {
	return a.Rule != nil && a.Rule.Mode == RuleShadow && a.Open()
}

// Took reports whether an answer that closed an ask as st took what was asked: only a yes (the recommendation taken) does. An
// answer in words, a done, a park or an ignore is the decider otherwise, whatever the words say.
func Took(st State) bool { return st == Yes }

// Agreement is how the answer of whoever decides compares with the rule's: agree when both took it or both did not, false-yes when
// the rule said yes and the answer otherwise, missed when the rule said owner and the answer took it.
func Agreement(ruleAnswer string, took bool) string {
	switch {
	case ruleAnswer == AnswerYes && !took:
		return RuleFalseYes
	case ruleAnswer != AnswerYes && took:
		return RuleMissed
	}

	return RuleAgree
}

// Answered reports whether the ask was closed by someone's answer (the owner's, a lead's, through a plugin or the page): not
// open, and not closed by zmina itself (a lapse, an until that passed, a twin closed), which answers nothing.
func (a Ask) Answered() bool {
	return !a.Open() && a.ClosedBy != "" && a.Passed.IsZero()
}

// Baseline is the answer a shadow rule is compared with, once there is one: the answer of whoever decides the item today. A
// decided item is its role's answer, taken (yes), until the owner redoes it (answered): his redo replaces it. Any other ask is
// the answer that closed it, the owner's or its lead's; an ask zmina closed itself has none.
func (a Ask) Baseline() (took, ok bool) {
	if a.Kind == Decided {
		return a.State != Answered, true
	}

	if a.Answered() {
		return Took(a.State), true
	}

	return false, false
}

// Settle keeps on a shadow rule that ran how the item's baseline compares with its verdict (Agreed). The first comparison stays,
// but for the owner's redo of a decided item, which replaces the role's answer; a look's answer replaces it from outside.
func (a *Ask) Settle() {
	r := a.Rule
	if r == nil || r.Mode != RuleShadow || !r.Gathered() {
		return
	}

	took, ok := a.Baseline()
	if !ok || (r.Agreed != "" && (a.Kind != Decided || a.State != Answered)) {
		return
	}

	r.Agreed = Agreement(r.Answer, took)
}
