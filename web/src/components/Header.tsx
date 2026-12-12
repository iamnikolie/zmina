// The header line, across the whole page: the mark, Board | Todo | People | Docs | Workspace, the organizations, whether the page is
// live, the other pages.
import { useEffect, useRef, useState, type ReactNode } from "react";
import { WAITS, type Filter } from "./Bar";
import { get } from "../api";
import type { Place } from "../hooks/useHashState";
import type { BoardState } from "../types";
import css from "./Header.module.css";

interface Props {
  // waiting is how many cards wait on the owner, shown on the Todo tab; unread how many documents he has not read.
  onAsk: () => void;
  waiting: number;
  checks: number;
  session: boolean;
  toggleSession: () => void;
  filter: Filter;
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

export function Header({ onAsk, place, go, board, waiting, checks, session, toggleSession, filter, unread, lost, newer, children }: Props) {
  // The Settings link says the language work is explained in, so the choice is in sight.
  const [lang, setLang] = useState("");
  useEffect(() => {
    get<{ lang?: string }>("api/settings").then((s) => setLang((s.lang || "auto").toUpperCase()), () => {});
  }, []);

  const panel = useRef<HTMLDialogElement>(null);
  const scope = [filter.project, WAITS.find(w => w.key === filter.waits)?.name].filter(Boolean).join(" · ");
  const orgs = [...new Set([...(board?.orgs || []), ...(board?.cards || []).map(c => c.org), ...(board?.seats || []).map(s => s.org), place.org])].filter(Boolean);
  const names = Object.keys(NAMES) as (keyof typeof NAMES)[];
  const navigate = (view: Place["view"]) => {
    if (view === place.view) return;
    const firstCheck = view === "todo" && place.list === "requests" && !waiting && checks > 0;
    go({ view, card: "", crew: "", seat: "", doc: "", ...(firstCheck ? { list: "checks", item: "" } : {}) });
  };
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
      <div className={css.views} role="tablist" aria-label="View" onKeyDown={e => {
        if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) return;
        e.preventDefault();
        const i = names.indexOf(place.view);
        const j = e.key === "Home" ? 0 : e.key === "End" ? names.length - 1 :
          (i + (e.key === "ArrowRight" ? 1 : -1) + names.length) % names.length;
        navigate(names[j]);
        e.currentTarget.querySelectorAll("button")[j].focus();
      }}>
        {names.map(v => (
          <button key={v} type="button" role="tab" tabIndex={place.view === v ? 0 : -1} aria-selected={place.view === v}
            onClick={() => navigate(v)} title={v === "todo" ? waiting + " requests · " + checks + " checks" : NAMES[v]}>
            {NAMES[v]}
            {v === "todo" && waiting > 0 && <b className={css.waiting}>{waiting}</b>}
            {v === "todo" && !waiting && checks > 0 && <b>{checks}</b>}
            {v === "docs" && unread > 0 && <b>{unread}</b>}
          </button>
        ))}
      </div>
      <div className={css.tools}>
        <button type="button" className={css.ask} aria-haspopup="dialog" aria-label="Ask Zmina" title="Ask Zmina" onClick={onAsk}>
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
            <path d="M5 4h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2h-9l-6 4v-4a2 2 0 0 1-1-2V6a2 2 0 0 1 2-2Z M8 9h8 M8 13h5" />
          </svg>
          <span>Ask Zmina</span>
        </button>
        {board && <select aria-label="Organization" value={place.org}
          onChange={e => go({ org: e.target.value, card: "", seat: "", crew: "", doc: "" })}>
          {["", ...orgs].map(o => (
            <option key={o} value={o}>{o || "All teams"}</option>
          ))}
        </select>}
        <button type="button" className={children && scope ? css.filtered : ""} aria-haspopup="dialog"
          title={children && scope ? scope : undefined} onClick={() => panel.current?.showModal()}>
          {children ? scope || "Filters" : "Menu"}
        </button>
        {place.view !== "workspace" && <button type="button" aria-pressed={session} onClick={toggleSession}>Session</button>}
      </div>
      <dialog ref={panel} className={css.panel} aria-label="View settings">
        <div className={css.panelHead}>
          <strong>{children ? "Board filters" : "Settings"}</strong>
          <button type="button" onClick={() => panel.current?.close()}>Close</button>
        </div>
        {children}
        <a href="settings.html">Settings · {lang}</a>
        {newer && <button type="button" onClick={() => location.reload()}>Reload new version</button>}
      </dialog>
      <div className={`${css.live} ${lost ? css.lost : board ? css.on : ""}`} role="status" title={liveWord} aria-label={liveWord}>
        <span className={css.dot} />
        <span>{liveWord}</span>
      </div>
      {newer && <button type="button" className={css.reload} onClick={() => location.reload()}>Reload</button>}
    </header>
  );
}
