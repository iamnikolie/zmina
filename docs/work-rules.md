# Work: the rules

A *work* is an outcome the owner receives: a released version, a sent letter, a finished document. It is not an
activity ("security review") and not a wish ("my tools are safe") unless it has an end that can be checked.

1. The title says what changes for the owner, not what is being done.
   Bad: "tool: security review". Good: "An agent in your browser sees only the site you handed it".
2. Every work has a done check anyone can run: "a handed-over tab cannot open another site".
3. A work holds steps (one role each) and other works. A parent is done when all its parts and its own steps are
   done; it closes on a step of its own, the one that hands the result to the owner (release, install, send). One work may sit under two parents (a shared library fix needed by two releases); it is shown under both,
   never copied. Depth is not capped; the board shows one level at a time.
4. A step ends with a result, and the result may add steps or works: this is how a plan, a review and a fix appear.
5. Whoever made a step does not check it.
6. Nothing goes outside (send, publish, pay) without the owner's yes.
7. A work is not done until the owner has the result: released, installed or sent. A branch with fixes is not a
   result.
8. When a work stands still it always says what it waits for: the owner, an answer from outside, another work, or a
   date. Everything that waits for the owner is in one list on the board.
9. A loop (review rounds) or spend past its limit goes to the owner at once.
10. The "now" line says what is happening and what comes next, not "in progress".
11. Small items of one product are one work ("16 small holes"), not sixteen.

A broad request ("check the security of everything") starts with a step that finds what is wrong; its result is the
list of works, which the owner can trim.

## The work page

Everything that happened, in order:

- each step: when it started and ended, who held it, how long it took, what it cost;
- the handoff written when the step closed: what was done, what was checked, what is left, where the result is;
- the parts (child works) with their state, time and cost;
- totals: time from start to now, cost of all steps and parts.

## What the owner reads

Every record has two layers. The roles' text is for the roles: precise, with ids, paths, commits, the full handoff. The
owner's is a few short lines in his language with none of that, made by zmina (a small model, once for each version of a
record) so that no role fills in anything more:

| Record | The owner reads |
|---|---|
| a work | what he gets, one sentence; the done check as a list, ticked as steps meet it |
| a step going | what is being done, one sentence |
| a step closed | what was done, one sentence; these make the work's history |
| an ask | the question, its options, the recommendation |
| a result | the links handed over, taken from the handoffs as they are |

The same pass splits the done check into EARS lines for the roles ("When …, … shall …"), each with how it is checked; the
steps and their reviews are held to them. A done check that does not say how to tell the work is done is marked unclear
on the work page.

The board shows the owner's layer and folds the roles' text under it. A line that names an id, a hash, a path or a command
is refused and made again; one that still fails leaves the roles' text in its place.

## Example

```
Security of my tools                       why: the owner asked to check the security of his tools
├─ New oko release                         why: above
│   ├─ An agent sees only the handed site     in progress, third round of fixes
│   ├─ A page cannot inject commands           done
│   ├─ Keys on disk do not leave for a site    done
│   ├─ 16 small holes                          done
│   └─ step: release                           after all parts above
├─ New kreida release                      ...
└─ ... eight more tools
```
