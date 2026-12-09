// How the width is shared under the header: the board (its open columns at most COL_MAX each, a folded one a STRIP),
// and the session at the right edge, which takes the room the board does not need up to SEAT_MAX; a screen wider than
// both leaves the rest empty between them. On the todo and the day's map the session keeps its usual width. A narrow screen shows one thing at a
// time: the session covers the board when it is open.

export const COL_MAX = 520;
export const STRIP = 44;
export const SEAT_MAX = 960;
export const NARROW = 900;

export interface Split {
  narrow: boolean;
  left: number; // the board's (or the map's) width
  seat: number; // the session's width, 0 when it is closed
}

export function split(width: number, view: "board" | "todo" | "today", seatOpen: boolean, open: number, folded: number): Split {
  if (width <= NARROW) return { narrow: true, left: width, seat: seatOpen ? width : 0 };
  const base = Math.min(720, width * 0.44);
  if (view !== "board") {
    const seat = seatOpen ? base : 0;
    return { narrow: false, left: width - seat, seat };
  }
  const need = open * COL_MAX + folded * STRIP;
  const seat = seatOpen ? Math.min(SEAT_MAX, Math.max(base, width - need)) : 0;
  return { narrow: false, left: Math.min(need, width - seat), seat };
}
