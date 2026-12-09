// The four columns. A folded column is a narrow strip with its name and count; the owner's column is split into what
// holds a role, the decisions asked and the looks (folded); today's done list shows its newest and folds the rest.
import { useState, type DragEvent } from "react";
import { ago, clock, STALE, subject, who } from "../format";
import { COL_MAX, STRIP } from "../layout";
import { cardRef } from "./Seat";
import type { Card, ColumnKey } from "../types";
import { Mark } from "./Mark";
import css from "./Board.module.css";

export const COLUMNS: { key: ColumnKey; name: string; empty: string }[] = [
  { key: "you", name: "Waits on you", empty: "Nothing waits on you." },
  { key: "work", name: "At work", empty: "No role is at work." },
  { key: "queue", name: "Queued", empty: "Nothing waits its turn." },
  { key: "done", name: "Done today", empty: "Nothing done yet today." },
];

const GROUPS: { name: string; has: (c: Card) => boolean; fold?: boolean }[] = [
  { name: "Works", has: (c) => c.kind === "work" },
  { name: "Holds a role", has: (c) => c.kind === "task" },
  { name: "Decide", has: (c) => c.kind === "ask" && !!c.decide },
  { name: "Look", has: (c) => c.kind === "ask" && !c.decide, fold: true },
];

// DONE_SHOWN is how many of today's finished pieces show before the rest fold.
const DONE_SHOWN = 12;

interface Props {
  cards: Card[];
  ready: boolean;
  now: number;
  allOrgs: boolean;
  folded: Set<string>;
  toggleFold: (key: string) => void;
  openKey: string;
  onOpen: (c: Card) => void;
  onDrag: () => void;
}

export function Board(p: Props) {
  // The folded groups the owner opened.
  const [opened, setOpened] = useState<Set<string>>(new Set());
  const flip = (name: string) =>
    setOpened((s) => {
      const n = new Set(s);
      if (n.has(name)) n.delete(name);
      else n.add(name);
      return n;
    });

  // A card drags onto the session: its name and crew, typed in.
  const drag = (c: Card) => (e: DragEvent) => {
    if (!c.id || c.id.startsWith("@")) {
      e.preventDefault();
      return;
    }
    e.dataTransfer.setData("application/x-zmina-card", c.key);
    e.dataTransfer.setData("text/plain", cardRef(c));
    e.dataTransfer.effectAllowed = "copy";
    p.onDrag();
  };
  const item = (c: Card) => <CardItem key={c.key} c={c} {...p} onDragStart={drag(c)} />;

  return (
    <main
      className={css.board}
      aria-label="Board"
      style={{ gridTemplateColumns: COLUMNS.map((c) => (p.folded.has(c.key) ? STRIP + "px" : `minmax(0, ${COL_MAX}px)`)).join(" ") }}
    >
      {COLUMNS.map((col) => {
        const mine = p.cards.filter((c) => c.column === col.key);
        if (p.folded.has(col.key)) {
          return (
            <button key={col.key} type="button" className={`${css.strip} ${css[col.key] || ""}`} aria-expanded="false" title={"Open " + col.name} onClick={() => p.toggleFold(col.key)}>
              <span>{col.name}</span>
              <b className={mine.length ? "" : css.zero}>{mine.length}</b>
            </button>
          );
        }
        let body: React.ReactNode[] = mine.map(item);
        if (col.key === "done" && mine.length > DONE_SHOWN) {
          const open = opened.has("done");
          body = [
            ...(open ? body : body.slice(0, DONE_SHOWN)),
            <button key="g:done" type="button" className={css.fold} aria-expanded={open} onClick={() => flip("done")}>
              <span>{open ? "Show fewer" : "Earlier today"}</span>
              {!open && <b>{mine.length - DONE_SHOWN}</b>}
              <span className={css.foldW}>{open ? "hide" : "show"}</span>
            </button>,
          ];
        }
        if (col.key === "you" && mine.length) {
          body = GROUPS.flatMap((g) => {
            const of = mine.filter(g.has);
            if (!of.length) return [];
            if (!g.fold) {
              return [
                <h3 key={"g:" + g.name} className={css.group}>
                  {g.name} <b>{of.length}</b>
                </h3>,
                ...of.map(item),
              ];
            }
            const open = opened.has(g.name);
            const newest = of.reduce((t, c) => Math.max(t, new Date(c.since || 0).getTime()), 0);
            return [
              <button key={"g:" + g.name} type="button" className={css.fold} aria-expanded={open} onClick={() => flip(g.name)}>
                <span>{g.name}</span>
                <b>{of.length}</b>
                <span className={css.foldN}>{newest ? "newest " + ago(newest, p.now) : ""}</span>
                <span className={css.foldW}>{open ? "hide" : "show"}</span>
              </button>,
              ...(open ? of.map(item) : []),
            ];
          });
        }
        return (
          <section key={col.key} className={`${css.col} ${css[col.key] || ""}`} aria-label={col.name}>
            <header className={css.colH}>
              <h2>{col.name}</h2>
              <b className={mine.length ? "" : css.zero}>{mine.length}</b>
              <button type="button" className={css.colFold} aria-label={"Fold " + col.name} title="Fold into a strip" onClick={() => p.toggleFold(col.key)}>
                ‹›
              </button>
            </header>
            <div className={css.cards}>{mine.length ? body : <p className={css.empty}>{p.ready ? col.empty : "reading"}</p>}</div>
          </section>
        );
      })}
    </main>
  );
}

interface ItemProps extends Props {
  c: Card;
  onDragStart: (e: DragEvent) => void;
}

// CardItem is one piece of work, said as a tracker says it: a status mark and the title, then one quiet line of who
// holds it (and its organization while all are shown), whom it waits on, and its age only once an ask has waited too
// long. The id, crew and place are in the panel.
function CardItem({ c, now, allOrgs, openKey, onOpen, onDragStart }: ItemProps) {
  const sel = c.key === openKey ? css.sel : "";
  const common = { draggable: true, onDragStart, onClick: () => onOpen(c) };
  if (c.column === "done") {
    return (
      <div className={`${css.line} ${sel}`} title={(c.id ? c.id + " · " : "") + c.title} {...common}>
        <span className={css.age}>{c.since ? clock(c.since) : ""}</span>
        <span className={css.lt}>{subject(c.title)}</span>
        <span className={`${css.role} ${c.kind === "work" ? css.mono : ""}`}>{c.kind === "work" ? (c.of ? (c.done || 0) + "/" + c.of : "work") : c.role}</span>
      </div>
    );
  }
  const old = c.since && c.column === "you" && now - new Date(c.since).getTime() > STALE;
  const meta = (
    <div className={css.meta}>
      {c.kind === "work" && <Progress c={c} />}
      {c.kind !== "work" && c.role && <span className={css.role}>{c.role}</span>}
      {c.kind === "talk" && <span>talk with {who(c.from)}</span>}
      {allOrgs && c.org && <span>{c.org}</span>}
      {c.on && <span className={css.on} title={"waits on " + c.on}>→ {c.on}</span>}
      {old && <span className={`${css.age} ${css.old}`}>{ago(c.since!, now)}</span>}
    </div>
  );
  return (
    <article className={`${css.card} ${sel}`} title={c.title} {...common}>
      <div className={css.cTop}>
        <Mark kind={c.kind === "talk" ? "talk" : c.column} />
        <p className={css.title}>{c.kind === "work" ? c.title : subject(c.title)}</p>
      </div>
      {c.kind === "work" && <WorkNow c={c} />}
      {meta}
    </article>
  );
}

// WorkNow is what a work is at now, or in the owner's column what it asks of him. A now line that only says the title
// again ("parked for later: <title>") says nothing new: it reads "parked for later", or nothing.
function WorkNow({ c }: { c: Card }) {
  let line = c.column === "you" && c.asked ? c.asked : c.now || "";
  const said = line.replace(/^[^:]{1,40}:\s*/, "").trim().toLowerCase();
  if (said && c.title.toLowerCase().startsWith(said.replace(/[….]+$/, ""))) line = /^parked/i.test(line) ? "parked for later" : "";
  if (!line) return null;
  return <p className={`${css.wNow} ${c.column === "you" ? css.ask : ""}`}>{line}</p>;
}

// Progress is worth a bar once there is some, or more than one step to count; a single step not started is no news.
function Progress({ c }: { c: Card }) {
  if (!c.of || !(c.done || c.of > 1)) return null;
  const done = c.done || 0;
  return (
    <span className={`${css.prog} ${c.column === "you" ? css.progYou : ""}`} title={`${done} of ${c.of} steps and parts done`}>
      <i>
        <b style={{ width: Math.round((100 * done) / c.of) + "%" }} />
      </i>
      {done}/{c.of}
    </span>
  );
}
