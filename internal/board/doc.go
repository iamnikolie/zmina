// Package board is what the cockpit page (zmina ui) shows, as plain values with the JSON tags the page reads, and the pure
// readings that make them: a crew's header and roles, the lists across crews (parked items, tasks, alarms, the feed's
// events), the board's cards, seats and busy roles with the faces given to them, a work's items, steps and totals, the
// map's crews and roles, the People view's seats, the cost figures, and the item cards' asks and decisions. Nothing here
// serves HTTP or reads the whole shift: cmd builds the snapshot from the crews and serves it.
package board
