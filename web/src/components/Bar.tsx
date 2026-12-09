// The bar over the board: who is at work now, each a tile with the role's face that opens the card it is on; under them
// the roles that are idle or down; and the quick filters, by project and, for what is queued, by what it waits on. The
// filters are kept between visits.
import { useState } from "react";
import { ago, subject } from "../format";
import type { Busy, Card, Seat } from "../types";
import css from "./Bar.module.css";
import { Face } from "./Face";

// WAITS are the reasons a queued card waits, in the order the bar says them.
export const WAITS: { key: string; name: string }[] = [
  { key: "turn", name: "Its turn" },
  { key: "role", name: "A role" },
  { key: "pace", name: "Plan limits" },
  { key: "work", name: "Another work" },
  { key: "owner", name: "You" },
  { key: "outside", name: "Outside" },
  { key: "date", name: "A date" },
  { key: "later", name: "Parked" },
];

export interface Filter {
  project: string;
  waits: string;
}

// pass reports whether a card stays on the board under the filter: the project holds for every column, the wait only
// for what is queued.
export function pass(c: Card, f: Filter): boolean {
  if (f.project && (c.project || "") !== f.project) return false;
  if (f.waits && c.column === "queue" && (c.waits || "turn") !== f.waits) return false;
  return true;
}

// OFF_FACES is how many of the roles that are down show their faces; the rest are in the count.
const OFF_FACES = 6;

// what is the line a tile says a role is on: the card's project prefix ("zmina: ") and a leading signal id ("S-3013 ")
// are the card's own and drop out.
function what(title: string, project?: string): string {
  let t = subject(title);
  for (let i = 0; i < 3; i++) {
    const was = t;
    if (project && t.toLowerCase().startsWith(project.toLowerCase() + ": ")) t = t.slice(project.length + 2).trimStart();
    t = t.replace(/^[A-Z]{1,2}-\d+:?\s+/, "");
    if (t === was) break;
  }
  return t;
}

// cardOf is the card a seat opens: one of its crew's that names the role, the one at work first, then the queued, then
// the done, the newest of each.
function cardOf(cards: Card[], s: Seat): Card | undefined {
  const order = ["work", "you", "queue", "done"];
  const mine = cards.filter((c) => c.at === s.at && (c.role === s.role || c.roles?.includes(s.role)));
  mine.sort((a, b) => order.indexOf(a.column) - order.indexOf(b.column) || (b.since || "").localeCompare(a.since || ""));
  return mine[0];
}

interface Props {
  busy: Busy[];
  seats: Seat[]; // every role of the organization, idle and off among them
  cards: Card[]; // the organization's cards before the filter, which the counts are of
  now: number;
  allOrgs: boolean;
  filter: Filter;
  setFilter: (f: Partial<Filter>) => void;
  openKey: string;
  onOpen: (key: string) => void;
}

export function Bar({ busy, seats, cards, now, allOrgs, filter, setFilter, openKey, onOpen }: Props) {
  const [offOpen, setOffOpen] = useState(false);
  const projects = new Map<string, number>();
  for (const c of cards) if (c.project && c.column !== "done") projects.set(c.project, (projects.get(c.project) || 0) + 1);
  const names = [...projects.keys()].sort();
  if (filter.project && !projects.has(filter.project)) names.unshift(filter.project);

  const queued = cards.filter((c) => c.column === "queue" && (!filter.project || c.project === filter.project));
  const waits = WAITS.map((w) => ({ ...w, n: queued.filter((c) => (c.waits || "turn") === w.key).length })).filter((w) => w.n || w.key === filter.waits);

  const idle = seats.filter((x) => x.state === "idle");
  const off = seats.filter((x) => x.state === "off");
  const idleNames = [...new Set(idle.map((x) => x.role))].sort();
  // A face of a role that is not at work opens the card it has, if any; with none it only names the role.
  const face = (x: Seat, size: number) => {
    const c = cardOf(cards, x);
    const name = x.role + (allOrgs && x.org ? " · " + x.org : "");
    return (
      <button
        key={x.at + "/" + x.role}
        type="button"
        className={`${css.seat} ${c && c.key === openKey ? css.sel : ""}`}
        title={c ? `${name}: ${subject(c.title)}` : name}
        aria-label={name}
        aria-disabled={!c}
        onClick={() => c && onOpen(c.key)}
      >
        <Face seat={x} size={size} state={x.state} />
      </button>
    );
  };

  return (
    <div className={css.bar}>
      <section className={css.busy} aria-label="Busy now">
        <h2>
          Busy now <b className={busy.length ? "" : css.zero}>{busy.length}</b>
        </h2>
        {busy.length === 0 && <span className={css.none}>No role is at work.</span>}
        <div className={css.tiles}>
          {busy.map((r) => {
            const key = r.card || "";
            const project = cards.find((c) => c.key === key)?.project;
            return (
              <button
                key={r.at + "/" + r.role}
                type="button"
                className={`${css.tile} ${key && key === openKey ? css.sel : ""}`}
                title={`${r.role}${allOrgs && r.org ? " · " + r.org : ""}${r.id ? " · " + r.id : ""}: ${r.title}`}
                onClick={() => key && onOpen(key)}
              >
                <Face seat={r} size={44} state="work" breath />
                <span className={css.role}>{r.role}</span>
                {r.since && <span className={css.age}>{ago(r.since, now)}</span>}
                <span className={css.what}>{what(r.title, project)}</span>
              </button>
            );
          })}
        </div>
      </section>
      {(idle.length > 0 || off.length > 0) && (
        <div className={css.rest}>
          {idle.length > 0 && (
            <div className={css.group}>
              <span className={`${css.pile} ${css.idlePile}`}>{idle.map((x) => face(x, 26))}</span>
              <span className={css.names} title={idleNames.join(", ")}>
                Idle: {idleNames.join(", ")}
              </span>
            </div>
          )}
          {off.length > 0 && (
            <div className={css.group}>
              <span className={`${css.pile} ${css.offPile}`}>{off.slice(0, OFF_FACES).map((x) => face(x, 22))}</span>
              <button type="button" className={css.offN} aria-expanded={offOpen} title="Show who is down" onClick={() => setOffOpen(!offOpen)}>
                Off <b>{off.length}</b>
              </button>
            </div>
          )}
          {offOpen && off.length > 0 && (
            <p className={css.offList}>
              {off.map((x) => x.role + (allOrgs && x.org ? " · " + x.org : "")).join(", ")}
            </p>
          )}
        </div>
      )}
      <div className={css.filters} role="toolbar" aria-label="Filters">
        <label className={css.project}>
          <span>Project</span>
          <select value={filter.project} onChange={(e) => setFilter({ project: e.target.value })}>
            <option value="">All</option>
            {names.map((n) => (
              <option key={n} value={n}>
                {n} {projects.get(n) || 0}
              </option>
            ))}
          </select>
        </label>
        <div className={css.waits} role="group" aria-label="Queued, by what it waits on">
          <span className={css.k}>Queued waits on</span>
          {[{ key: "", name: "Anything", n: queued.length }, ...waits].map((w) => (
            <button key={w.key || "all"} type="button" aria-pressed={filter.waits === w.key} onClick={() => setFilter({ waits: w.key })}>
              {w.name} <b>{w.n}</b>
            </button>
          ))}
        </div>
      </div>
    </div>
  );
}
