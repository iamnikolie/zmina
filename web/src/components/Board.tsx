// The three columns: at work, queued, done today. What waits on the owner is on the Todo view, not here. A folded
// column is a narrow strip with its name and count; today's done list shows its newest and folds the rest.
import { useState, type DragEvent } from "react";
import { ago, clock, headline, STALE, who } from "../format";
import { STRIP } from "../layout";
import { cardRef } from "./Seat";
import type { Card, ColumnKey } from "../types";
import { Face, useSeat } from "./Face";
import { Mark } from "./Mark";
import css from "./Board.module.css";

// colOf is the column the board shows a card in: one on the owner's list whose role stands at a question on its screen
// shows at work, marked, as well as on Todo.
export const colOf = (c: Card): ColumnKey => (c.asks && c.column === "you" ? "work" : c.column);

export const COLUMNS: { key: ColumnKey; name: string; empty: string }[] = [
  { key: "work", name: "At work", empty: "No role is at work." },
  { key: "queue", name: "Queued", empty: "Nothing waits its turn." },
  { key: "done", name: "Done today", empty: "Nothing done yet today." },
];

// DONE_SHOWN is how many of today's finished pieces show before the rest fold.
const DONE_SHOWN = 12;

interface Props {
  cards: Card[];
  queuedTotal: number;
  ready: boolean;
  now: number;
  allOrgs: boolean;
  col: number; // how wide an open column may be (layout.ts)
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
      style={{ gridTemplateColumns: COLUMNS.map((c) => (p.folded.has(c.key) ? STRIP + "px" : `minmax(0, ${p.col}px)`)).join(" ") }}
    >
      {COLUMNS.map((col) => {
        // A card whose role stands at a question on its screen leads its column.
        const mine = p.cards.filter((c) => colOf(c) === col.key).sort((a, b) => Number(!!b.asks) - Number(!!a.asks));
        const count = col.key === "queue" && mine.length < p.queuedTotal
          ? mine.length + " of " + p.queuedTotal : mine.length;
        if (p.folded.has(col.key)) {
          return (
            <button key={col.key} type="button" className={`${css.strip} ${css[col.key] || ""}`} aria-expanded="false" title={"Open " + col.name} onClick={() => p.toggleFold(col.key)}>
              <span>{col.name}</span>
              <b className={mine.length ? "" : css.zero}>{count}</b>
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
        return (
          <section key={col.key} className={`${css.col} ${css[col.key] || ""}`} aria-label={col.name} data-col={col.key}>
            <header className={css.colH}>
              <h2>{col.name}</h2>
              <b className={mine.length ? "" : css.zero}>{count}</b>
              <button type="button" className={css.colFold} aria-label={"Fold " + col.name} title="Fold into a strip" onClick={() => p.toggleFold(col.key)}>
                ‹›
              </button>
            </header>
            <div className={css.cards}>{mine.length ? body : p.ready ? <p className={css.empty}>{col.empty}</p> : <Ghosts n={col.key === "done" ? 6 : 3} />}</div>
          </section>
        );
      })}
    </main>
  );
}

interface ItemProps extends Pick<Props, "now" | "allOrgs" | "openKey" | "onOpen"> {
  c: Card;
  onDragStart: (e: DragEvent) => void;
}

// CardItem is one piece of work, said as a tracker says it: a status mark and the title, then one quiet line of who
// holds it (and its organization while all are shown), whom it waits on, and its age only once an ask has waited too
// long. The id, crew and place are in the panel.
function CardItem({ c, now, allOrgs, openKey, onOpen, onDragStart }: ItemProps) {
  const sel = c.key === openKey ? css.sel : "";
  const common = { role: "button", tabIndex: 0, onKeyDown: (e: React.KeyboardEvent) => {
    if (e.target === e.currentTarget && (e.key === "Enter" || e.key === " ")) { e.preventDefault(); onOpen(c); }
  }, draggable: true, onDragStart, onClick: () => onOpen(c), "data-card": c.key };
  if (c.column === "done" || c.column === "result") {
    return (
      <div className={`${css.line} ${sel}`} title={(c.id ? c.id + " · " : "") + c.title} {...common}>
        <span className={css.age}>{c.since ? clock(c.since) : ""}</span>
        <span className={css.lt}>{headline(c.title)}</span>
        {c.kind === "work" ? (
          <span className={`${css.role} ${css.mono}`}>{c.of ? (c.done || 0) + "/" + c.of : "work"}</span>
        ) : (
          c.role && <Who at={c.at} role={c.role} size={16} />
        )}
      </div>
    );
  }
  const old = c.since && c.column === "you" && now - new Date(c.since).getTime() > STALE;
  const meta = (
    <div className={css.meta}>
      {c.kind === "work" && <Roles at={c.at} roles={c.roles || []} />}
      {c.kind === "work" && <Progress c={c} />}
      {c.kind !== "work" && c.role && <Who at={c.at} role={c.role} size={20} />}
      {c.kind === "talk" && c.from && !c.asks && <span>talking with {who(c.from)}</span>}
      {allOrgs && c.org && <span>{c.org}</span>}
      {c.on && <span className={css.on} title={"waits on " + c.on}>→ {words(c)}</span>}
      {c.since && (old || colOf(c) === "work") &&
        <span className={`${css.age} ${old ? css.old : ""}`}>{ago(c.since, now)}</span>}
    </div>
  );
  return (
    <article className={`${css.card} ${sel} ${c.asks ? css.asks : ""}`} title={c.title} {...common}>
      <div className={css.cTop}>
        <Mark kind={c.asks ? "you" : c.kind === "talk" ? "talk" : c.column} />
        <p className={css.title}>{headline(c.title)}</p>
      </div>
      {c.asks ? <Asks c={c} /> : c.kind === "work" && <WorkNow c={c} />}
      {meta}
    </article>
  );
}

// Asks is the question a card's role stands at on its screen, on the card itself: who asks and the question's words.
function Asks({ c }: { c: Card }) {
  const q = c.asks!;
  const who = q.role === c.role ? "" : q.role + " · ";
  return (
    <p className={css.qLine}>
      <b>{who}{q.kind === "permission" ? "Permission" : "Question"}</b>
      {c.kind !== "talk" && q.question && q.question !== c.title ? " · " + q.question : ""}
    </p>
  );
}

// words is what a card waits on as the filter says it: pace reads plan limits.
const words = (c: Card) => (c.waits === "pace" ? c.on!.replace(/^pace\b/, "plan limits") : c.on);

// Who is a role as a person: its face, with the ring while it is at work now, and its name; bare, the face alone.
function Who({ at, role, size, bare }: { at: string; role: string; size: number; bare?: boolean }) {
  const seat = useSeat(at, role);
  return (
    <span className={css.who} title={bare ? role : undefined}>
      {seat && <Face seat={seat} size={size} state={seat.state} />}
      {!bare && <span className={css.role}>{role}</span>}
    </span>
  );
}

// Roles are the roles at work on a work: up to two as persons, three or more as a pile of faces, their names in its title.
function Roles({ at, roles }: { at: string; roles: string[] }) {
  if (roles.length < 3) return roles.map((r) => <Who key={r} at={at} role={r} size={20} />);
  return (
    <span className={css.pile} title={roles.join(", ")}>
      {roles.map((r) => (
        <span key={r} className={css.pileItem}>
          <Who at={at} role={r} size={20} bare />
        </span>
      ))}
    </span>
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

// Ghosts are a column's cards before the first board: their shapes, a light passing over them.
function Ghosts({ n }: { n: number }) {
  return (
    <div role="status" aria-label="Reading the crews" className={css.ghosts}>
      {Array.from({ length: n }, (_, i) => (
        <div key={i} className={css.ghost} style={{ animationDelay: i * 90 + "ms" }}>
          <i style={{ width: 70 - (i % 3) * 12 + "%" }} />
          <i style={{ width: 45 + (i % 2) * 20 + "%" }} />
          <i />
        </div>
      ))}
    </div>
  );
}

// CardView is one board card outside the board (People's Now): the same card, opening its panel on the board.
export function CardView({ c, now, onOpen }: { c: Card; now: number; onOpen: (c: Card) => void }) {
  const none = () => {};
  return (
    <CardItem c={c} now={now} allOrgs={false} openKey="" onOpen={onOpen} onDragStart={none} />
  );
}
