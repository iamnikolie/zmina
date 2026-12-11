// How the width is shared under the header: the board (its open columns at most COL_MAX each, a folded one a STRIP),
// and the session at the right edge, which takes the room the board does not need up to SEAT_MAX. A screen wider than
// both has no empty gap between them: once the session has SEAT_MAX the open columns grow, up to COL_WIDE each, and the
// session takes whatever is left. On the todo the session keeps its usual width; on Docs it is narrower, the document
// the widest pane. A narrow screen shows one thing at a
// time: the session covers the board when it is open.

export const COL_MAX = 520;
export const COL_WIDE = 640;
export const STRIP = 44;
export const SEAT_MAX = 960;
export const NARROW = 900;

export interface Split {
  narrow: boolean;
  left: number; // the board's (or the map's) width
  seat: number; // the session's width, 0 when it is closed
  col: number; // how wide an open column of the board may be
}

export function split(width: number, view: "board" | "todo" | "people" | "docs", seatOpen: boolean, open: number, folded: number, preferred = 0): Split {
  if (width <= NARROW) return { narrow: true, left: width, seat: seatOpen ? width : 0, col: COL_MAX };
  if (!seatOpen) return { narrow: false, left: width, seat: 0, col: COL_WIDE };
  if (preferred > 0) {
    const seat = Math.max(340, Math.min(preferred, width - 480));
    return { narrow: false, left: width - seat, seat, col: COL_WIDE };
  }
  const base = Math.min(720, width * 0.44);
  // On Docs the document is the widest pane: the session takes clamp(420px, 32vw, 640px) (D-25).
  if (view === "docs") {
    const seat = Math.max(420, Math.min(640, width * 0.32));
    return { narrow: false, left: width - seat, seat, col: COL_MAX };
  }
  if (view !== "board") {
    const seat = base;
    return { narrow: false, left: width - seat, seat, col: COL_MAX };
  }
  const need = open * COL_MAX + folded * STRIP;
  const spare = width - need - SEAT_MAX; // what is left once the session has its most
  if (open && spare > 0) {
    const col = Math.min(COL_WIDE, COL_MAX + spare / open);
    const left = open * col + folded * STRIP;
    return { narrow: false, left, seat: width - left, col };
  }
  const seat = Math.min(SEAT_MAX, Math.max(base, width - need));
  return { narrow: false, left: Math.min(need, width - seat), seat, col: COL_MAX };
}
