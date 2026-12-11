// Waiting seats first, followed by active families and a folded roster.
import { useContext, useState } from "react";
import { useStoredSet } from "../hooks/useStoredSet";
import { ago } from "../format";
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

interface Props {
  busy: Busy[];
  cards: Card[];
  work: Card[];
  seats: Seat[]; // every role of the organization, idle and off among them
  now: number;
  allOrgs: boolean;
  openKey: string;
  onOpen: (key: string) => void;
  ready: boolean; // the first board has come; until then the bar shows where its people will be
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

export function Bar({ busy, cards, work, seats, now, allOrgs, openKey, onOpen, ready }: Props) {
  const [expanded, setExpanded] = useState<"idle" | "off" | null>(null);
  const person = useContext(PersonContext);
  // The families opened out of their deck (`${at}/${role}`), kept between visits like the column folds.
  const [spread, flip] = useStoredSet("zmina-spread", []);
  const idle = seats.filter((x) => x.state === "idle");
  const off = seats.filter((x) => x.state === "off");
  const waiting = seats.filter(x => x.state === "you");
  // Keep the family controls and roles whose cards are out of view.
  const groups = families(busy).filter(([r, copy]) => copy || !work.some(c =>
    c.key === r.card && c.at === r.at && (c.role === r.role || c.roles?.includes(r.role))));
  const groupTitle = !ready ? "Active agents" : groups.every(g => g.length > 1)
    ? "Active groups" : "More at work";
  const member = (x: Seat) => {
    const card = x.state === "you" && cards.find(({ asks: q }) =>
      q?.role === x.role && (q.node ? q.node + "/" + q.crew : q.crew) === x.at);
    return (
      <button key={x.at + "/" + x.role} type="button" className={css.member}
        title={(card && card.asks?.question) || x.at + " · " + x.role}
        onClick={() => card ? onOpen(card.key) : person?.(x.at, x.role)}>
        <Face seat={x} size={x.state === "you" ? 36 : 24} state={x.state} still />
        <span>{x.role}<small>{x.at}{x.since && x.state === "you" ? " · " + ago(x.since, now) : ""}</small>
          {x.state === "you" && <span className={css.question}>
            {card ? card.asks?.question || "Open question" : "View profile"}
          </span>}
        </span>
      </button>
    );
  };

  const tile = (r: Busy, delay = 0) => {
    const key = r.card || "";
    return (
      <button
        key={r.at + "/" + r.role}
        type="button"
        className={`${css.tile} ${delay ? css.arrive : ""} ${key && key === openKey ? css.sel : ""}`}
        style={delay ? { animationDelay: delay + "ms" } : undefined}
        title={`${r.role}${allOrgs && r.org ? " · " + r.org : ""}${r.id ? " · " + r.id : ""}: ${r.title}`}
        onClick={() => key ? onOpen(key) : person?.(r.at, r.role)}
      >
        <Face seat={r} size={44} state="work" breath />
        <span className={css.role}>{r.role}</span>
        {r.since && <span className={css.age}>{ago(r.since, now)}</span>}
        <span className={css.what}>{r.at}</span>
      </button>
    );
  };

  return (
    <div className={css.bar}>
      {waiting.length > 0 && (
        <section className={css.waiting} aria-label="Waiting for you">
          <h2>Waiting for you <b>{waiting.length}</b></h2>
          <div className={css.members}>{waiting.map(member)}</div>
        </section>
      )}
      {(!ready || groups.length > 0) && <section className={css.busy} aria-label={groupTitle}>
        <h2>{groupTitle}</h2>
        {!ready && <Loading />}
        <div className={css.tiles}>
          {groups.map((f) => {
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
                <span className={css.what}>{f[0].at}</span>
              </button>
            );
          })}
        </div>
      </section>}
      <div className={css.rest}>
        {(["idle", "off"] as const).map(state => {
          const members = state === "idle" ? idle : off;
          return members.length > 0 && (
            <button key={state} type="button" aria-expanded={expanded === state}
              onClick={() => setExpanded(expanded === state ? null : state)}>
              {state === "idle" ? "Idle" : "Off"} <b>{members.length}</b>
            </button>
          );
        })}
      </div>
      {expanded && <div className={css.members}>{(expanded === "idle" ? idle : off).map(member)}</div>}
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
    <div className={css.filters} role="group" aria-label="Filters">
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
      <button type="button" onClick={() => setFilter({ project: "", waits: "" })}>Reset filters</button>
    </div>
  );
}
