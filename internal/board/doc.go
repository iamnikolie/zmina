// Package board is what the cockpit page (zmina ui) shows, as plain values with the JSON tags the page reads, and the pure
// readings that make them: the snapshot (a crew's header and roles, the lists across crews: parked items, tasks, alarms,
// the feed's events, and what one crew adds to them), the hub that makes it once for every stream open, the peers' cache
// and its merge, the board's cards and layout with the seats and busy roles with the faces given to them, a work's items,
// steps, page and totals, the map's crews and roles, the People view's seats, the cost figures, the item cards (the index
// of a crew's ledger, their asks and decisions), and what is said to the model and to the owner's seat (the talker's and
// the context's prompts, the seat's brief and what its page shows). The HTTP routes, the sign-in and the sessions stay in
// cmd: it reads the crews, the node and the clock, and serves what is built here.
package board
