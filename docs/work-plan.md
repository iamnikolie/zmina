# Work model: plan

Everything lands on one branch and ships together at the end. Nothing is released before step 31.

A *work* is what the owner asked for. It is a growing chain of *steps*. A step is one task held by one role
(make, review, land, answer, owner, record, talk). One work can pass through several roles and crews.

## A. Foundation

1. Write the scheme down: work, step, step kinds, states, the owner layer and the role layer. The rules are in
   work-rules.md: a work is an outcome the owner receives; works nest.
2. Add the work record. Its owner layer holds: what, why and who asked, what the owner gets ("internal" is a valid
   answer), what is needed from the owner ("nothing" is a valid answer), and size and risk. It also holds a state
   and timestamps.
3. Keep one copy of each work, readable from every crew and node. A review may run in another crew, so a work
   cannot live inside one crew's state.
4. Add links between works: part of (a work may have two parents), depends on, preempts, conflicts with.
5. Give every step an explicit work id. A step may serve several works. Links stop being inferred from id
   mentions in text.
6. Close the set of step kinds: make, review, land, answer, owner, record, talk. A kind is not a role.
7. Let a step's result be a plan: the next steps, their order ("after"), a cap on how many run at once, and
   revisions of the plan.
8. Let code run the lifecycle: new → triaged → active → parked / blocked / waiting on owner / waiting outside →
   done / dropped / superseded. The model only judges content. Waiting outside (a client, a bank, a contractor) has
   a follow-up date; after two follow-ups with no answer the work goes to the owner.
9. Let a role confirm a step when it receives it: take, too big, not mine, not ready (missing X), already done.
10. Put limits in code: review rounds, parallel steps, spend per work. When a work hits a limit it goes to the
    owner instead of looping.
11. Use one review verdict vocabulary, and link each review to its work and step by field.
12. Check a work when it is filed. Reject it without a why, without what the owner gets, or with a jargon title.

## B. Filing work

13. Add CLI commands to file a work and add steps, in the right shape from the start.
14. Build dispatch into zmina: one piece of code for every crew, with rules each crew can configure.
15. Remove duplicate dispatcher seats.
16. Keep the old task filing working during the move. An old task is wrapped into a work automatically.
17. Backfill: group existing tasks into works. Show the owner the cases the grouping is unsure about.
18. Update role instructions and skills so roles file work in the new shape.

## C. The owner in the loop

19. Add a "needs you" list on the board. The owner answers there, and the answer goes back to the waiting step.
20. Make outward actions (send, publish, pay) an owner step that needs an explicit yes.
21. Run a daily sweep that puts stuck works on the board.
21a. File works from outside and from a schedule: an incoming message or a calendar date (a monthly invoice, a
     weekly report) starts a work, not only the owner or a role.
21b. For office work the owner is the reviewer: a draft waits for the owner's yes, and what went out is recorded
     (what, to whom, when).

## D. Board

22. Show works on the board, not single steps.
23. Add a work page: what was asked, then every step in order with its time, duration, cost and the handoff written
    when it closed; the child works with their state, time and cost; totals for the whole tree.
24. Build the plain-language explanation from the work record.
25. Read works from every node, not only the local crews.

## E. Talking with the owner

26. Add an owner-facing talker role in zmina, outside any crew. Decide what it may do (proposal: explain and file
    works; anything else goes through a work).
27. Keep its memory out of its context: it reads the work ledger and is recycled.
28. Add a docked window on the board for asking about a card or anything else.

## F. Check and ship

29. Write tests for each piece, and keep the public-repo check green.
30. Run it end to end on a trial crew with three kinds of work: code, design and a document.
31. Release when the owner says so: verify gate, main, install, servers.
32. Move live crews one at a time, with a way back.
33. Check a week later: how many works were filed correctly, and where explanations are still unclear.
