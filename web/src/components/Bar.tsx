// The bar over the board: who is at work now, each a tile with the role's face that opens the card it is on; under them
// the roles that are idle or down; and the quick filters, by project and, for what is queued, by what it waits on. The
// filters are kept between visits.
import { useContext, useState, type ReactNode } from "react";
import { useStoredSet } from "../hooks/useStoredSet";
import { ago, subject } from "../format";
import type { Busy, Card, Seat } from "../types";
import css from "./Bar.module.css";
import { Face, PersonContext } from "./Face";

// WAITS are the reasons a queued card waits, in the order the bar says them.
export const WAITS: { key: string; name: string }[] = [
  { key: "turn", name: "Its turn" },
  { key: "role", name: "A role" },
  { key: "pace", name: "Plan limits" },
  { key: "work", name: "Another work" },
  { key: "delivery", name: "Delivery" },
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

// families groups what is busy by crew and role family, in the order each family first comes: a role and its copies
// (dev, dev#3, dev#4) are one family, shown as one deck until it is opened.
function families(busy: Busy[]): Busy[][] {
  const by = new Map<string, Busy[]>();
  for (const r of busy) {
    const k = r.at + "/" + family(r.role);
    by.set(k, [...(by.get(k) || []), r]);
  }
  return [...by.values()];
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
  openKey: string;
  onOpen: (key: string) => void;
  ready: boolean; // the first board has come; until then the bar shows where its people will be
  // narrow is what a narrow screen moves out of the header into one line at the top of the bar: organizations, filters.
  narrow?: ReactNode;
}

// Loading is the bar before the first board: four tiles drawn in outline, shimmering.
export function Loading() {
  return (
    <div className={css.tiles} aria-label="Reading the crews" role="status">
      {[0, 1, 2, 3].map((i) => (
        <span key={i} className={`${css.tile} ${css.ghost}`} style={{ animationDelay: i * 120 + "ms" }}>
          <i className={css.gFace} />
          <i className={css.gLine} />
          <i className={css.gLine2} />
        </span>
      ))}
    </div>
  );
}

// family is a role without its copy number: dev#3 is of dev's family.
const family = (role: string) => role.replace(/#\d+$/, "");

export function Bar({ busy, seats, cards, now, allOrgs, openKey, onOpen, ready, narrow }: Props) {
  const [offOpen, setOffOpen] = useState(false);
  const person = useContext(PersonContext);
  // The families opened out of their deck (`${at}/${role}`), kept between visits like the column folds.
  const [spread, flip] = useStoredSet("zmina-spread", []);
  const idle = seats.filter((x) => x.state === "idle");
  const off = seats.filter((x) => x.state === "off");
  const idleNames = [...new Set(idle.map((x) => x.role))].sort();
  // A face of a role that is not at work opens that person on People.
  const face = (x: Seat, size: number) => {
    const c = cardOf(cards, x);
    const name = x.role + (allOrgs && x.org ? " · " + x.org : "");
    return (
      <button
        key={x.at + "/" + x.role}
        type="button"
        className={`${css.seat} ${c && c.key === openKey ? css.sel : ""}`}
        title={c ? `${name}: ${subject(c.title)}` : name}
        aria-label={"Open " + name}
        onClick={() => person?.(x.at, x.role)}
      >
        <Face seat={x} size={size} state={x.state} still />
      </button>
    );
  };

  const tile = (r: Busy, delay = 0) => {
    const key = r.card || "";
    const project = cards.find((c) => c.key === key)?.project;
    return (
      <button
        key={r.at + "/" + r.role}
        type="button"
        className={`${css.tile} ${delay ? css.arrive : ""} ${key && key === openKey ? css.sel : ""}`}
        style={delay ? { animationDelay: delay + "ms" } : undefined}
        title={`${r.role}${allOrgs && r.org ? " · " + r.org : ""}${r.id ? " · " + r.id : ""}: ${r.title}`}
        onClick={() => key && onOpen(key)}
      >
        <Face seat={r} size={44} state="work" breath />
        <span className={css.role}>{r.role}</span>
        {r.since && <span className={css.age}>{ago(r.since, now)}</span>}
        <span className={css.what}>{what(r.title, project)}</span>
      </button>
    );
  };

  return (
    <div className={css.bar}>
      {narrow && <div className={css.narrowTop}>{narrow}</div>}
      <section className={css.busy} aria-label="Busy now">
        <h2>
          Busy now {ready && <b className={busy.length ? "" : css.zero}>{busy.length}</b>}
        </h2>
        {!ready && <Loading />}
        {ready && busy.length === 0 && <span className={css.none}>No role is at work.</span>}
        <div className={css.tiles}>
          {families(busy).map((f) => {
            const k = f[0].at + "/" + family(f[0].role);
            if (f.length === 1 || spread.has(k)) {
              // A spread family's tiles arrive one after another, 40ms apart.
              const items = f.map((r, i) => tile(r, f.length > 1 ? i * 40 : 0));
              if (f.length > 1)
                items.push(
                  <button key={k + "/fold"} type="button" className={css.fold} title={"Fold " + family(f[0].role) + "'s copies into one deck"} onClick={() => flip(k)}>
                    Fold {family(f[0].role)} <b>×{f.length}</b>
                  </button>,
                );
              return items;
            }
            return (
              <button
                key={k}
                type="button"
                className={`${css.tile} ${css.deck}`}
                title={f.map((r) => `${r.role}: ${r.title}`).join("\n")}
                aria-expanded="false"
                onClick={() => flip(k)}
              >
                <Face seat={{ at: f[0].at, role: family(f[0].role), face: f[0].face }} family size={44} state="work" breath />
                <span className={css.role}>
                  {family(f[0].role)} <b className={css.count}>×{f.length}</b>
                </span>
                <span className={css.age}>{f.length} at work</span>
                <span className={css.what}>{f.map((r) => what(r.title, cards.find((c) => c.key === r.card)?.project)).join(" · ")}</span>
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
    </div>
  );
}

interface FilterProps {
  cards: Card[]; // the organization's cards before the filter, which the counts are of
  filter: Filter;
  setFilter: (f: Partial<Filter>) => void;
}

// Filters are the board's quick filters, in the header: the project, and for what is queued, what it waits on.
export function Filters({ cards, filter, setFilter }: FilterProps) {
  const projects = new Map<string, number>();
  for (const c of cards) if (c.project && c.column !== "done" && c.column !== "result") projects.set(c.project, (projects.get(c.project) || 0) + 1);
  const names = [...projects.keys()].sort();
  if (filter.project && !projects.has(filter.project)) names.unshift(filter.project);

  const queued = cards.filter((c) => c.column === "queue" && (!filter.project || c.project === filter.project));
  const waits = WAITS.map((w) => ({ ...w, n: queued.filter((c) => (c.waits || "turn") === w.key).length })).filter((w) => w.n || w.key === filter.waits);

  return (
    <div className={css.filters} role="toolbar" aria-label="Filters">
      <label className={css.project} title="Project">
        <select aria-label="Project" value={filter.project} onChange={(e) => setFilter({ project: e.target.value })}>
          <option value="">All projects</option>
          {names.map((n) => (
            <option key={n} value={n}>
              {n} {projects.get(n) || 0}
            </option>
          ))}
        </select>
      </label>
      <div className={css.waits} role="group" aria-label="Queued waits on" title="Queued waits on">
        {[{ key: "", name: "All queued", n: queued.length }, ...waits].map((w) => (
          <button key={w.key || "all"} type="button" aria-pressed={filter.waits === w.key} onClick={() => setFilter({ waits: w.key })}>
            {w.name} <b>{w.n}</b>
          </button>
        ))}
      </div>
    </div>
  );
}
