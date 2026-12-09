// The bar over the board: who is at work now, each a chip that opens the card it is on, and the quick filters, by
// project and, for what is queued, by what it waits on. The filters are kept between visits.
import { ago, subject } from "../format";
import type { Busy, Card } from "../types";
import css from "./Bar.module.css";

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

interface Props {
  busy: Busy[];
  cards: Card[]; // the organization's cards before the filter, which the counts are of
  now: number;
  allOrgs: boolean;
  filter: Filter;
  setFilter: (f: Partial<Filter>) => void;
  openKey: string;
  onOpen: (key: string) => void;
}

export function Bar({ busy, cards, now, allOrgs, filter, setFilter, openKey, onOpen }: Props) {
  const projects = new Map<string, number>();
  for (const c of cards) if (c.project && c.column !== "done") projects.set(c.project, (projects.get(c.project) || 0) + 1);
  const names = [...projects.keys()].sort();
  if (filter.project && !projects.has(filter.project)) names.unshift(filter.project);

  const queued = cards.filter((c) => c.column === "queue" && (!filter.project || c.project === filter.project));
  const waits = WAITS.map((w) => ({ ...w, n: queued.filter((c) => (c.waits || "turn") === w.key).length })).filter((w) => w.n || w.key === filter.waits);

  return (
    <div className={css.bar}>
      <section className={css.busy} aria-label="Busy now">
        <h2>
          Busy now <b className={busy.length ? "" : css.zero}>{busy.length}</b>
        </h2>
        {busy.length === 0 && <span className={css.none}>No role is at work.</span>}
        <div className={css.chips}>
          {busy.map((r) => {
            const key = r.card || "";
            return (
              <button
                key={(r.node || "") + "/" + r.crew + "/" + r.role}
                type="button"
                className={`${css.chip} ${key && key === openKey ? css.sel : ""}`}
                title={`${r.role}${allOrgs && r.org ? " · " + r.org : ""}${r.id ? " · " + r.id : ""}: ${r.title}`}
                onClick={() => key && onOpen(key)}
              >
                <i className={css.dot} />
                <span className={css.role}>{r.role}</span>
                <span className={css.what}>{subject(r.title)}</span>
                {r.since && <span className={css.age}>{ago(r.since, now)}</span>}
              </button>
            );
          })}
        </div>
      </section>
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
        <div className={css.waits} aria-label="Queued, by what it waits on">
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
