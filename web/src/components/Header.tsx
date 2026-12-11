// The header line, across the whole page: the mark, Board | Todo | People | Docs | Workspace, the organizations, whether the page is
// live, the other pages.
import { useEffect, useRef, useState, type ReactNode } from "react";
import { get } from "../api";
import type { Place } from "../hooks/useHashState";
import type { BoardState } from "../types";
import css from "./Header.module.css";

interface Props {
  // waiting is how many cards wait on the owner, shown on the Todo tab; unread how many documents he has not read.
  waiting: number;
  unread: number;
  place: Place;
  go: (c: Partial<Place>) => void;
  board: BoardState | null;
  lost: boolean;
  newer: boolean;
  // children are the view's own controls, after Board | Todo: the board's filters.
  children?: ReactNode;
}

const NAMES = { board: "Board", todo: "Todo", people: "People", docs: "Docs", workspace: "Workspace" } as const;

export function Header({ place, go, board, waiting, unread, lost, newer, children }: Props) {
  // The Settings link says the language work is explained in, so the choice is in sight.
  const [lang, setLang] = useState("");
  useEffect(() => {
    get<{ lang?: string }>("api/settings").then((s) => setLang((s.lang || "auto").toUpperCase()), () => {});
  }, []);

  // The views scroll sideways on a phone: the one in front stays in sight.
  const views = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const box = views.current;
    const el = box?.querySelector<HTMLElement>('[aria-selected="true"]');
    if (!box || !el) return;
    if (el.offsetLeft < box.scrollLeft) box.scrollLeft = el.offsetLeft;
    else if (el.offsetLeft + el.offsetWidth > box.scrollLeft + box.clientWidth) box.scrollLeft = el.offsetLeft + el.offsetWidth - box.clientWidth;
  }, [place.view, waiting, unread]);
  const liveWord = lost ? "connection lost" : board ? "live" : "reading crews";

  return (
    <header className={css.top}>
      <a className={css.brand} href="./" aria-label="zmina">
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
          <path d="M5.6 7.6C5.4 3.9 18.6 3.7 18.1 7.4L6.2 16.8C5.4 20.4 18.6 20.2 18.4 16.4" />
          <circle cx="5.6" cy="7.6" r="1.6" fill="currentColor" stroke="none" />
          <circle cx="18.4" cy="16.4" r="1.6" fill="currentColor" stroke="none" />
        </svg>
        <span>zmina</span>
      </a>
      <h1>{NAMES[place.view]}</h1>
      <div className={`${css.seg} ${css.views}`} role="tablist" aria-label="View" ref={views}>
        {(["board", "todo", "people", "docs", "workspace"] as const).map((v) => (
          <button
            key={v}
            type="button"
            role="tab"
            aria-selected={place.view === v}
            onClick={() =>
              go(v === "board" ? { view: v } : v === "people" ? { view: v, card: "", crew: "", seat: "" } : v === "docs" ? { view: v, doc: place.view === "docs" ? "" : place.doc } : { view: v, card: "" })
            }
          >
            {NAMES[v]}
            {v === "todo" && waiting > 0 && <b className={css.waiting}>{waiting}</b>}
            {v === "docs" && unread > 0 && <b className={css.waiting}>{unread}</b>}
          </button>
        ))}
      </div>
      {/* A narrow screen keeps the mark, the views and the live dot here; the bar takes the filters and the organizations. */}
      <div className={css.wide}>{children}</div>
      {board && (
        <div className={css.wide}>
          <Orgs board={board} place={place} go={go} className={css.filter} />
        </div>
      )}
      <div className={`${css.live} ${lost ? css.lost : board ? css.on : ""}`} role="status" title={liveWord} aria-label={liveWord}>
        <span className={css.dot} />
        <span>{liveWord}</span>
      </div>
      <nav className={css.links}>
        <a href="settings.html" title="Settings">
          Settings <b>{lang}</b>
        </a>
        {newer && (
          <button type="button" className={css.reload} onClick={() => location.reload()}>
            New version: reload
          </button>
        )}
      </nav>
    </header>
  );
}

// Orgs is the organization switch: All and each organization with how many of its cards are not done.
export function Orgs({ board, place, go, className }: { board: BoardState; place: Place; go: (c: Partial<Place>) => void; className?: string }) {
  const all = board.cards;
  const orgs = [...board.orgs];
  for (const c of all) if (c.org && !orgs.includes(c.org)) orgs.push(c.org);
  const count = (org: string) => all.filter((c) => (!org || c.org === org) && c.column !== "done" && c.column !== "result").length;
  return (
    <div className={`${css.seg} ${className || ""}`} role="toolbar" aria-label="Organization">
      {["", ...orgs].map((o) => (
        <button key={o || "all"} type="button" aria-pressed={place.org === o} onClick={() => go({ org: o })}>
          {o || "All"} <b>{count(o)}</b>
        </button>
      ))}
    </div>
  );
}
