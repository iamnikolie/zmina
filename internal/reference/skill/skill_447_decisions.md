### Decisions

The decision views are local to the selected crew. They print JSON. The cockpit also ranks requests
from peers that supply delay information.

- `zmina decisions queue` orders requests by delay impact. `--five` selects up to five decisions or waiting
  tasks. Each row says why. A security decision adds 1000, an answer past due 300, due within an hour 250
  or a day 100, a blocked role 220 or a waiting task 150, an explicit owner decision 60 and an overdue
  item 40. An affected open work adds 15 up to five works, including local parents and explicit dependents.
  The weights are priorities. They do not predict cost or time.
- In **Todo**, select **5 minutes** for a timed pass through up to five ranked actionable requests.
  The selection stays fixed. Edited or answered questions leave the pass. Expiry stops the pass and
  sends nothing. End focus returns to the full list. Receipt and check tabs stay separate.
- `zmina decisions changes --mark` shows changes in tasks, works and visible owner questions and saves
  a comparison point. Omit `--mark` for a read-only comparison. The first call lists current items.
  IDs and content digests in `owner-visit.json` catch edits and late records. An incomplete ledger
  leaves the cursor untouched. Todo maintains a separate browser cursor per organization. **Only updates**
  filters the current list. An item leaving the view need not have been answered.
- `zmina decisions why A-1` shows recorded rationale, alternatives, outcome and rule facts when available.
  A shadow verdict stays hidden until the question closes. `zmina decisions conflicts` flags different
  answers on the same recorded topic for inspection, including opposite answers in recorded quotes.
  A change of mind can be intentional. No answer is changed by the comparison.
- `zmina decisions interventions` counts explicit owner or plugin actions during each delivered work.
  An answer through an ask counts once. Direct task answers come from retained answer events. A completed
  group counts once while its group event is retained. Shared task answers can appear under multiple works.
  The counts exclude receipt reads, automatic closures and answers merely relayed by roles. Missing or
  rotated events limit historical coverage. Answers outside the recorded channels cannot be counted.

#### One answer to matching questions

`zmina decisions groups` lists matching ordinary looks with the same explicit topic, open local work,
project, title, raw question, recommendation, reason and ordered options. It includes the askers and IDs.
Security decisions, explicit decides, task-specific requests, approvals with actions or rules, deadlines,
blocking and role-addressed questions are excluded. Review every member before answering.

`zmina decisions answer <token> --option April` is for the owner's hand only. Use the complete token from
the preview and one exact shared option. Membership, eligibility and the complete local work revision are checked
again under the crew lock. After any work change, including a reopen, get a new preview. Unknown
ask or work states are excluded. Answers use the ordinary individual path with its notifications. A failure can leave earlier
members answered. Inspect the remaining requests individually. An old token cannot replay a closed group.

#### Promises

`zmina context followup add "publish notes" --task T-1 --due 2031-02-01T10:00:00Z --source "release review"`
records the caller and an optional RFC 3339 deadline. Use `zmina context followup resolve F-1` when kept.
`zmina decisions commitments` lists overdue, pending and resolved-late commitments. Undated follow-ups
and unreadable handoffs appear as counts on stderr. Add `--all` to see these records too.
A related task being done does not prove a promise was kept. It also checks task notes and the latest
handoff's `next_step` for explicit promises such as “I will publish notes by 2031-02-01T10:00:00Z”.
After the deadline, a phrase without a matching recorded task or follow-up appears as an untracked
candidate. This limited pattern check never scans chats, files a task or contacts an agent.
