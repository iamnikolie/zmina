// zmina ui — the board. Every piece of work is a card in one of three columns: what a role is at now, what is handed
// and waits, what was done today; what waits on the owner is the Todo view, one card at a time; or the day's map. The owner's own session is the column at
// the right. The organization shown, the view and the open card stay in the address.
import { useCallback, useEffect, useRef, useState } from "react";
import css from "./App.module.css";
import { Board, COLUMNS } from "./components/Board";
import { Drawer } from "./components/Drawer";
import { Header } from "./components/Header";
import { Seat, type SeatHandle } from "./components/Seat";
import { Todo } from "./components/Todo";
import { TodayMap } from "./components/TodayMap";
import { cardRef } from "./components/Seat";
import { useBoard } from "./hooks/useBoard";
import { useHashState } from "./hooks/useHashState";
import { useStoredSet } from "./hooks/useStoredSet";
import { useWidth } from "./hooks/useWidth";
import { NARROW, split } from "./layout";
import type { Card } from "./types";

export function App() {
  const live = useBoard();
  const [place, go] = useHashState();
  // The columns shown as a narrow strip until the owner opens them: Done today at first; the choice is kept.
  const [folded, toggleFold] = useStoredSet("zmina-folded", ["done"]);
  const width = useWidth();
  const narrow = width <= NARROW;
  // The session is open from the start; only a narrow screen folds it behind its button.
  const [seatOpen, setSeatOpen] = useState(!narrow);
  useEffect(() => setSeatOpen(!narrow), [narrow]);
  const seat = useRef<SeatHandle>(null);

  // The open card, as the board last had it: a card that leaves the board keeps its panel until it is closed.
  const last = useRef<Card | undefined>(undefined);
  const found = place.card ? live.board?.cards.find((c) => c.key === place.card) : undefined;
  if (found) last.current = found;
  const open = place.card && place.view === "board" ? found || (last.current?.key === place.card ? last.current : undefined) : undefined;

  const close = useCallback(() => go({ card: "" }), [go]);
  useEffect(() => {
    const key = (e: KeyboardEvent) => e.key === "Escape" && close();
    // The talk inside a panel asks to close it.
    const msg = (e: MessageEvent) => e.origin === location.origin && e.data === "zmina:close" && close();
    addEventListener("keydown", key);
    addEventListener("message", msg);
    return () => {
      removeEventListener("keydown", key);
      removeEventListener("message", msg);
    };
  }, [close]);

  const shown = (live.board?.cards || []).filter((c) => !place.org || c.org === place.org);
  const openCols = COLUMNS.filter((c) => !folded.has(c.key)).length;
  const s = split(width, place.view, seatOpen, openCols, COLUMNS.length - openCols);

  return (
    <div className={css.app}>
      <Header
        place={place}
        go={go}
        board={live.board}
        waiting={shown.filter((c) => c.column === "you").length}
        lost={live.lost}
        newer={live.newer}
      />
      <div className={css.stage} style={s.narrow ? undefined : { gridTemplateColumns: `${s.left}px minmax(0, 1fr) ${s.seat}px` }}>
        <div className={css.left}>
          {place.view === "board" ? (
            <Board
              cards={shown}
              ready={!!live.board}
              now={live.board ? new Date(live.board.now).getTime() : Date.now()}
              allOrgs={!place.org}
              folded={folded}
              toggleFold={toggleFold}
              openKey={open?.key || ""}
              onOpen={(c) => go({ card: c.key === place.card ? "" : c.key })}
              onDrag={() => setSeatOpen(true)}
            />
          ) : place.view === "todo" ? (
            <Todo
              cards={shown}
              ready={!!live.board}
              onAsk={(c) => {
                setSeatOpen(true);
                seat.current?.type(cardRef(c));
              }}
              onOpen={(c) => go({ view: "board", card: c.key })}
              onDrag={() => setSeatOpen(true)}
            />
          ) : (
            <TodayMap org={place.org} />
          )}
        </div>
        {open && <Drawer key={open.key} card={open} self={live.board?.self || ""} onClose={close} />}
        {!s.narrow && <div className={css.gap} />}
        <Seat ref={seat} open={seatOpen} narrow={s.narrow} onOpen={setSeatOpen} named={open} />
      </div>
      {s.narrow && !seatOpen && (
        <button type="button" className={css.seatOpen} onClick={() => setSeatOpen(true)}>
          Session
        </button>
      )}
    </div>
  );
}
