
### Coordination

Use `zmina coord` to check a handoff, find a circular wait, preview a stop or compare parallel branches. A report
reads the current crew. The owner can add a local crew with `--include ops`, an addressed peer with `--include box/ops`
(repeat either flag), or the places of `--org acme`. Every report takes `--json`. A peer gets a read request over the
configured owner command. A ledger reference alone never selects a peer to query.

| Command | What it shows |
|---|---|
| `zmina coord waits [--include box/ops]` | Task and work waits, steps and parts. The left side needs the right side. `done`, `dropped`, `parked` and `review pending` are distinct. A missing, old, partial or out-of-scope ledger leaves an unknown edge. |
| `zmina coord impact --role dev [--include ops]` | One seat of this crew, its queue, in-flight, unacknowledged and failed counts, held tasks, downstream dependencies and duties losing coverage. Name a copy exactly, e.g. `dev#2`. Counts can overlap. |
| `zmina coord impact --node box --org acme` | Same preview for the selected places on that node, including open works and dependents elsewhere. The report never stops a role or node. |
| `zmina coord coverage [--org acme]` | Dispatcher, project and kind owners, other-crew handoffs, review seats, pools, leads, scheduled roles, explicit watch roles and current task holders. A group is covered if a candidate seat was up. |
| `zmina coord conflicts [--include ops] [--limit 120]` | Local crews only. Compare pairs of committed worktree branch tips still outside their bases in each shared repository. Show both IDs, roles, hashes and conflicting paths. A missing worktree, changed branch, unsupported Git, local custom merge driver or truncated scan is reported. |

Use `zmina task set T-2 waiting --on ops/T-1` or `--on box/ops/T-1` to track a task in another crew.
Use `zmina work wait W-2 work --what box/ops/W-1` for works. Local task IDs use uppercase `T-1`. A local self-wait
or wait chain back to the same task is refused. Local tasks still reopen on local closure. A remote wait stays explicit
until cleared with `task set T-2 open` or `work wait W-2 -`. Inspect the result before clearing a wait.

Each read checks the requested place, a fresh request ID and a sample age of at most two minutes with up to 30 seconds
of clock lead. Cross-crew cycles need the same edges and revisions in two successive reads. Results cover the listed
places only. A missing or older-than-five-minute ticker reading leaves seat availability unknown. An unavailable seat can
still be startable. Coverage reports current reachability, without predicting a routing decision for a future request.

Branch comparisons use Git merge-tree in a temporary bare repository referencing the local object store. The check
leaves branches, checkouts, index and source objects alone. It uses standard merge settings. Uncommitted edits, custom
attributes and semantic conflicts need separate review. The limit caps pairs across repositories, with a one-minute
scan budget.

#### Delivery agreements

The owner runs each command at the named end. For example, the app crew waits on an ops task on the same node.

1. In app, `zmina task set T-2 waiting --on ops/T-1`, then
   `zmina coord offer build T-2 --with ops --deliver "Release package" --criterion "Checksum matches" --by 2030-01-15T17:00:00Z`.
2. In ops, inspect `zmina coord agreements --include app`. Confirm the scope, acceptance check and deadline with
   `zmina coord sign build --with app --terms <digest>`. This records the provider's assent locally.
3. After ops finishes T-1, in app read `zmina coord agreements --include ops`. When ready, verify the deliverable and run
   `zmina coord accept build --with ops --terms <digest> --revision <revision> --proof "Compared both checksums"`.
4. Read the receipt from either end with both places included. Clear the wait separately. A reopened delivery leaves
   the previous receipt in history and makes the old acceptance inapplicable.

A waiting work and a provider work use the same commands with a W-ID. Use `--with node/crew` across nodes.
An author task with a review due needs the linked review to pass for that exact author, round and head.
An active reviewer or unresolved verification leaves the delivery at `review pending`. A rejection blocks it
unless verification clears the findings. A missing, mismatched or inconclusive review is `review unavailable`.
The receipt binds the review evidence too. Upgrade both ends before using coordination across nodes.
Use a new key for changed terms or a new handoff. A repeated identical command returns its saved entry. Offer, signature
and receipt each write one immutable record under `agreements/` at the invoking end. They never write the peer ledger,
send a message, run a criterion, or close either item. A signature is the owner's explicit agreement at the provider.
The deadline is an RFC3339 instant. The report flags outstanding overdue items and receipts recorded after the deadline.
An unreadable or excluded counterpart leaves the current agreement status unknown.

When both the branch and its checkout have gone, a closed task without a landing receipt is counted separately under `retired_without_receipt`. This is no proof of a merge. Missing branches on active work still require review.
