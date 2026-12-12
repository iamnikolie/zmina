// zmina ui — the board. Every piece of work is a card in one of three columns: what a role is at now, what is handed
// and waits, what was done today; what waits on the owner is the Todo view, one card at a time. The owner's own session is the column at
// the right. The organization shown, the view and the open card stay in the address.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import css from "./App.module.css";
import { Bar, Filters, pass } from "./components/Bar";
import { Board, colOf, COLUMNS } from "./components/Board";
import { Docs } from "./components/Docs";
import { Drawer } from "./components/Drawer";
import { FaceSprite, PersonContext, seatKey, SeatsContext } from "./components/Face";
import { CommandPalette, views } from "./components/CommandPalette";
import { useBoardChanges } from "./hooks/useBoardChanges";
import { tr } from "./i18n";
import { pickedTopic } from "./contextHelp";
import { AskZmina, type AskMode } from "./components/AskZmina";
import { Header } from "./components/Header";
import { People } from "./components/People";
import { Seat, type SeatHandle } from "./components/Seat";
import { Todo, listOf, questionKey } from "./components/Todo";
import { Workspace } from "./components/Workspace";
import { cardRef } from "./components/Seat";
import { useBoard } from "./hooks/useBoard";
import { docKey, useDocs } from "./hooks/useDocs";
import { useHashState } from "./hooks/useHashState";
import { usePeople } from "./hooks/usePeople";
import { useStoredFilter } from "./hooks/useStoredFilter";
import { useStoredSet } from "./hooks/useStoredSet";
import { useSessionPane } from "./hooks/useSessionPane";
import { useWidth } from "./hooks/useWidth";
import { NARROW, split } from "./layout";
import { PHONE, open as openTab, useWorkspace, WorkspaceContext, type Kind } from "./workspace";
import { screenCard, startScreen, step, tell, type ScreenColumn } from "./screen";
import type { Card } from "./types";


export function App() {
  const live = useBoard();
  const [place, go] = useHashState();
  const changes = useBoardChanges(live.board, place.org);
  const stage = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => { stage.current?.scrollTo(0, 0); }, [place.view, place.org, place.crew, place.seat, place.doc]);
  const [palette, setPalette] = useState(false);
  const [picking, setPicking] = useState(false);
  const [ask, setAsk] = useState<{ org: string; mode: AskMode; card?: string; topic?: string }>();
  const openAsk = (mode: AskMode = "ask") => setAsk({ org: place.org, mode });
  useEffect(() => { setAsk(undefined); setPicking(false); setPalette(false); }, [place.org]);
  // The columns shown as a narrow strip until the owner opens them: Done today at first; the choice is kept.
  const [folded, toggleFold] = useStoredSet("zmina-folded", ["done"]);
  const [filter, setFilter] = useStoredFilter();
  const width = useWidth();
  const narrow = width <= NARROW;
  // The Workspace: its panes and tabs, kept in the browser. A phone has its own one pane.
  const ws = useWorkspace(width <= PHONE);
  const inWorkspace = place.view === "workspace";
  const toWorkspace = useCallback(
    (seat: string, kind: Kind) => {
      ws.update((l) => openTab(l, { seat, kind }));
      go({ view: "workspace", card: "" });
    },
    [ws.update, go],
  );
  const { open: seatOpen, setOpen: setSeatOpen, size, resize } = useSessionPane(width);
  const seat = useRef<SeatHandle>(null);

  const jump = (target: Partial<typeof place>) => {
    if (narrow && seatOpen) setSeatOpen(false);
    go(target);
  };

  // The open card, as the board last had it: a card that leaves the board keeps its panel until it is closed.
  const last = useRef<Card | undefined>(undefined);
  const found = place.card ? live.board?.cards.find((c) => c.key === place.card && (!place.org || place.org === c.org)) : undefined;
  if (found) last.current = found;
  // People opens finished tasks the board no longer shows: their card is made there and kept here while open.
  const [picked, setPicked] = useState<Card | undefined>(undefined);
  const selected =
    place.card && place.view !== "todo" && place.view !== "docs"
      ? found || (last.current?.key === place.card ? last.current : picked?.key === place.card ? picked : undefined)
      : undefined;

  const open = selected && (!place.org || selected.org === place.org) ? selected : undefined;

  // Esc closes an open card; on People it goes one step up, and from the top back to the board.
  const placeRef = useRef(place);
  placeRef.current = place;
  const close = useCallback(() => {
    const p = placeRef.current;
    if (p.view === "people" && !p.card) {
      if (p.seat) go({ seat: "" });
      else if (p.crew) go({ crew: "" });
      else go({ view: "board" });
      return;
    }
    go({ card: "" });
  }, [go]);
  const { people, cost, failed: peopleFailed } = usePeople(place.view === "people");
  const { docs, failed: docsFailed, retry: retryDocs } = useDocs(place.view === "docs");
  const openDoc = place.view === "docs" ? docs?.find((d) => docKey(d) === place.doc && (!place.org || place.org === d.org)) : undefined;
  const unread = (docs || []).filter((d) => d.unread && (!place.org || d.org === place.org)).length;
  const openPerson = useCallback((at: string, seat: string) => go({ view: "people", card: "", crew: at, seat }), [go]);
  useEffect(() => {
    const key = (e: KeyboardEvent) => e.key === "Escape" && !e.defaultPrevented && !document.querySelector("dialog[open]") && close();
    // The talk inside a panel asks to close it.
    const msg = (e: MessageEvent) => e.origin === location.origin && e.data === "zmina:close" && close();
    addEventListener("keydown", key);
    addEventListener("message", msg);
    return () => {
      removeEventListener("keydown", key);
      removeEventListener("message", msg);
    };
  }, [close]);

  // Hide only the acknowledged question until the next authoritative snapshot.
  const [sent, setSent] = useState<string[]>([]);
  useEffect(() => {
    const cards = live.board?.cards;
    if (cards) setSent(prev => {
      const remaining = prev.filter(k => cards.some(c => questionKey(c) === k));
      return remaining.length === prev.length ? prev : remaining;
    });
  }, [live.board]);
  const shown = (live.board?.cards || []).filter(c => (!place.org || c.org === place.org) && !sent.includes(questionKey(c)));
  const waiting = shown.filter(c => c.column === "you" && listOf(c) === "requests").length;
  const checks = shown.filter(c => c.column === "you" && listOf(c) === "checks").length;
  const visible = shown.filter(c => pass(c, filter));
  const busy = (live.board?.busy || []).filter((r) => !place.org || r.org === place.org);
  const seats = (live.board?.seats || []).filter((x) => !place.org || x.org === place.org);
  const allSeats = useMemo(() => new Map((live.board?.seats || []).map((x) => [seatKey(x.at, x.role), x])), [live.board?.seats]);
  const now = live.board ? new Date(live.board.now).getTime() : Date.now();

  useEffect(() => {
    const search = () => {
      if (!document.querySelector("dialog[open]")) {
        setPicking(false);
        setPalette(true);
      }
    };
    const key = (e: KeyboardEvent) => {
      if (e.key === "Escape" && picking) {
        e.preventDefault();
        setPicking(false);
      } else if ((e.metaKey || e.ctrlKey) && (e.code === "KeyK" || e.key.toLowerCase() === "k")) {
        e.preventDefault();
        search();
      }
    };
    const frame = (e: MessageEvent) => {
      if (e.origin === location.origin && e.data === "zmina:search") search();
    };
    const inspect = (e: MouseEvent) => {
      if ((!picking && !e.altKey) || !(e.target instanceof Element) || document.querySelector("dialog[open]")) return;
      if (e.target.closest("[data-cancel-pick]")) return;
      e.preventDefault();
      e.stopPropagation();
      setPicking(false);
      const node = e.target.closest<HTMLElement>("[data-card], [data-ask-card]");
      const card = node?.dataset.card || node?.dataset.askCard;
      const topic = pickedTopic(e.target, views[place.view]);
      setAsk({ org: place.org, mode: "ask", card, topic });
    };
    const suppress = (e: PointerEvent) => {
      if ((picking || e.altKey) && e.target instanceof Element && !e.target.closest("[data-cancel-pick], dialog")) e.preventDefault();
    };
    window.addEventListener("pointerdown", suppress, true);
    window.addEventListener("keydown", key, true);
    window.addEventListener("message", frame);
    window.addEventListener("click", inspect, true);
    return () => {
      window.removeEventListener("pointerdown", suppress, true);
      window.removeEventListener("keydown", key, true);
      window.removeEventListener("message", frame);
      window.removeEventListener("click", inspect, true);
    };
  }, [picking, place.org, place.view]);

  // What he looks at, told to the session (screen.ts): where he is and his steps there.
  useEffect(startScreen, []);
  const openRef = open ? screenCard(open) : undefined;
  const openSaid = JSON.stringify(openRef);
  useEffect(() => {
    tell({ view: place.view, org: place.org, narrow, open: openSaid ? JSON.parse(openSaid) : undefined });
  }, [place.view, place.org, narrow, openSaid]);
  // His steps, in the order he took them: a card closed before the view it left for.
  const openId = open ? open.id || open.key : openDoc ? "doc " + docKey(openDoc) : "";
  const was = useRef({ where: "", open: "" });
  useEffect(() => {
    const where = views[place.view] + ", " + (place.org || "all");
    if (was.current.open && was.current.open !== openId) step("closed " + was.current.open);
    if (where !== was.current.where) step(where);
    if (openId && openId !== was.current.open) step("opened " + openId);
    was.current = { where, open: openId };
  }, [place.view, place.org, openId]);

  // The cards in sight: on the board with no panel over it, each column's cards inside the column's visible box.
  const shownRef = useRef(visible);
  shownRef.current = visible;
  const boardKey = visible.map(c => c.key + colOf(c)).join(",");
  const foldKey = [...folded].join(",");
  useEffect(() => {
    if (place.view !== "board" || openId) {
      tell({ columns: undefined });
      return;
    }
    const scan = () => {
      const cards = shownRef.current;
      const columns: ScreenColumn[] = COLUMNS.map((col) => {
        const mine = cards.filter((c) => colOf(c) === col.key);
        if (folded.has(col.key)) return { name: col.name, count: mine.length, folded: true };
        const box = document.querySelector(`[data-col="${col.key}"]`)?.getBoundingClientRect();
        if (!box) return { name: col.name, count: mine.length };
        const top = Math.max(box.top, 0);
        const bottom = Math.min(box.bottom, innerHeight);
        const sight = mine.filter((c) => {
          const r = document.querySelector(`[data-card="${CSS.escape(c.key)}"]`)?.getBoundingClientRect();
          return !!r && r.height > 0 && r.bottom > top + 8 && r.top < bottom - 8;
        });
        return { name: col.name, count: mine.length, shown: sight.map(screenCard) };
      });
      tell({ columns });
    };
    let t = 0;
    const later = () => {
      clearTimeout(t);
      t = window.setTimeout(scan, 250);
    };
    later();
    addEventListener("scroll", later, true);
    addEventListener("resize", later);
    return () => {
      clearTimeout(t);
      removeEventListener("scroll", later, true);
      removeEventListener("resize", later);
    };
  }, [place.view, openId, boardKey, foldKey, folded]);
  const openCols = COLUMNS.filter((c) => !folded.has(c.key)).length;
  const s = split(width, place.view === "workspace" ? "todo" : place.view, seatOpen, openCols, COLUMNS.length - openCols, size);

  return (
    <SeatsContext value={allSeats}>
      <PersonContext value={openPerson}>
      <WorkspaceContext value={toWorkspace}>
      <div className={css.app} data-picking={picking || undefined}>
        <FaceSprite />
        {picking && <div role="status" className={css.pick}>
          {tr("Select an element to ask about it")} <button type="button" data-cancel-pick onClick={() => setPicking(false)}>{tr("Cancel")}</button>
        </div>}
        {palette && <CommandPalette cards={shown} seats={seats} docs={docs} place={place} go={jump}
          ask={openAsk} pick={() => setPicking(true)} session={() => setSeatOpen(true)} close={() => setPalette(false)} />}
        <AskZmina key={place.org} open={ask?.org === place.org} initial={ask?.mode} topic={ask?.topic}
          cardKey={ask?.card} changes={changes} lost={live.lost}
          onClose={() => setAsk(undefined)} place={place} go={jump} board={live.board} />
        <Header
          onAsk={() => openAsk()}
          place={place}
          go={go}
          board={live.board}
          onSearch={() => setPalette(true)}
          waiting={waiting}
          checks={checks}
          results={shown.filter(c => c.column === "result").length}
          session={seatOpen}
          toggleSession={() => setSeatOpen(!seatOpen)}
          filter={filter}
          unread={unread}
          lost={live.lost}
          newer={live.newer}
        >
          {place.view === "board" && live.board && <Filters cards={shown} filter={filter} setFilter={setFilter} />}
        </Header>
        {place.view === "docs" && docsFailed && <div role="alert" className={css.warning}>
          {tr("Could not update documents.")} <button type="button" onClick={retryDocs}>{tr("Retry")}</button>
        </div>}
        {place.view === "people" && peopleFailed && <div role="status" className={css.warning}>
          {tr("Activity or cost unavailable. Retrying…")}
        </div>}
        {inWorkspace && <Workspace layout={ws.layout} update={ws.update} phone={width <= PHONE} seats={allSeats} pickable={seats} ready={!!live.board} />}
        <div ref={stage} className={css.stage} style={{ ...(s.narrow ? {} : { gridTemplateColumns: `${s.left}px minmax(0, 1fr) ${s.seat}px` }), ...(inWorkspace ? { display: "none" } : {}) }}>
          {place.view === "board" && (
            <Bar
              busy={busy}
              visible={visible}
              folded={folded}
              toggleFold={toggleFold}
              requests={waiting}
              onRequest={c => go({ view: "todo", list: "requests", card: "", item: c.key })}
              onRequests={() => go({ view: "todo", list: "requests", card: "", item: "" })}
              cards={shown}
              work={folded.has("work") ? [] : visible.filter(c => colOf(c) === "work")}
              seats={seats}
              now={now}
              allOrgs={!place.org}
              openKey={open?.key || ""}
              onOpen={(key) => go({ card: key === place.card ? "" : key })}
              ready={!!live.board}
            />
          )}
          <div className={css.left}>
            {place.view === "board" ? (
              <Board
                cards={visible}
                filter={filter}
                setFilter={setFilter}
                queuedTotal={shown.filter(c => c.column === "queue").length}
                ready={!!live.board}
                now={now}
                allOrgs={!place.org}
                col={s.col}
                folded={folded}
                toggleFold={toggleFold}
                openKey={open?.key || ""}
                onOpen={(c) => go({ card: c.key === place.card ? "" : c.key })}
                onDrag={() => setSeatOpen(true)}
              />
            ) : place.view === "people" ? (
              <People
                board={live.board}
                people={people}
                cost={cost}
                place={place}
                go={go}
                now={now}
                onCard={(c) => {
                  setPicked(c);
                  go({ card: c.key });
                }}
              />
            ) : place.view === "docs" ? (
              <Docs docs={docs} place={place} go={go} narrow={s.narrow} width={s.left} onDrag={() => setSeatOpen(true)} />
            ) : (
              <Todo
                place={place}
                go={go}
                now={now}
                onAnswered={c => setSent(prev => [...prev, questionKey(c)])}
                cards={shown}
                ready={!!live.board}
                onAsk={(c) => {
                  setSeatOpen(true);
                  seat.current?.type(cardRef(c));
                }}
                onOpen={(c) => {
                  setPicked(c);
                  go({ view: "board", card: c.key });
                }}
                onDrag={() => setSeatOpen(true)}
              />
            )}
          </div>
          {open && <Drawer onAsk={() => openAsk()} key={open.key} card={open} self={live.board?.self || ""} onClose={close} />}
          {!s.narrow && seatOpen && (
            <div className={css.grip} role="separator" aria-label={tr("Resize session")} aria-orientation="vertical"
              aria-valuenow={Math.round(s.seat)} aria-valuemin={340} aria-valuemax={width - 480} tabIndex={0}
              onPointerDown={e => e.currentTarget.setPointerCapture(e.pointerId)}
              onPointerMove={e => { if (e.currentTarget.hasPointerCapture(e.pointerId)) resize(width - e.clientX, false); }}
              onPointerUp={e => { if (e.currentTarget.hasPointerCapture(e.pointerId)) resize(width - e.clientX, true); }}
              onDoubleClick={() => resize(0, true)}
              onKeyDown={e => {
                if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
                  e.preventDefault();
                  resize(s.seat + (e.key === "ArrowLeft" ? 24 : -24), true);
                } else if (e.key === "Home") resize(0, true);
              }} />
          )}
          <Seat ref={seat} open={seatOpen && !inWorkspace} narrow={s.narrow} onOpen={setSeatOpen} named={open} namedDoc={openDoc} />
        </div>
      </div>
      </WorkspaceContext>
      </PersonContext>
    </SeatsContext>
  );
}
