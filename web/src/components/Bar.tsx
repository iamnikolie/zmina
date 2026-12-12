// Waiting seats first, followed by active families and a folded roster.
import { useContext, useState } from "react";
import { lang, tr } from "../i18n";
import { useStoredSet } from "../hooks/useStoredSet";
import { ago, headline } from "../format";
import type { Asking, Busy, Card, ColumnKey, Seat } from "../types";
import css from "./Bar.module.css";
import { Face, PersonContext } from "./Face";
import { listOf } from "./Todo";

// WAITS are the reasons a queued card waits, in the order the bar says them.
export const WAITS: { key: string; name: string }[] = [
  { key: "turn", name: "Its turn" },
  { key: "role", name: "Team member" },
  { key: "pace", name: "Plan limits" },
  { key: "work", name: "Dependency" },
  { key: "delivery", name: "Delivery" },
  { key: "owner", name: "You" },
  { key: "outside", name: "External reply" },
  { key: "date", name: "Scheduled date" },
  { key: "later", name: "Parked" },
];

// A live screen question can also be attached to a request on Todo.
export const colOf = (c: Card): ColumnKey => (c.asks && c.column === "you" ? "work" : c.column);

// A work can contain a role from a different crew. Match its screen, not the work's crew.
export const questionCrew = (q: Asking) => q.node ? q.node + "/" + q.crew : q.crew;

export function waitingCard(cards: Card[], seat: Seat) {
  return seat.state === "you" ? cards.find(({ asks: q }) => q?.role === seat.role && questionCrew(q) === seat.at) : undefined;
}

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
  visible: Card[];
  requests: number;
  onRequests: () => void;
  onRequest: (c: Card) => void;
  folded: Set<string>;
  toggleFold: (key: string) => void;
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
    <div className={css.tiles} aria-label={tr("Reading the crews")} role="status">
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

const plurals = new Intl.PluralRules(lang);
function agents(count: number) {
  switch (plurals.select(count)) {
    case "one": return tr("agent");
    case "few": return tr("agents (few)");
    default: return tr("agents");
  }
}

// family is a role without its copy number: dev#3 is of dev's family.
const family = (role: string) => role.replace(/#\d+$/, "");

export function Bar({ busy, cards, work, seats, now, allOrgs, openKey, onOpen, ready,
  visible, folded, toggleFold, requests, onRequests, onRequest }: Props) {
  const [expanded, setExpanded] = useState<"idle" | "off" | null>(null);
  const person = useContext(PersonContext);
  // The families opened out of their deck (`${at}/${role}`), kept between visits like the column folds.
  const [spread, flip] = useStoredSet("zmina-spread", []);
  const idle = seats.filter((x) => x.state === "idle");
  const off = seats.filter((x) => x.state === "off");
  const waiting = seats.filter(x => x.state === "you");
  // A live screen takes precedence. Otherwise lead with the same impact/age
  // ordering as Todo, using the current snapshot until the owner opens it.
  const request = !requests || waiting.some(x => waitingCard(cards, x)) ? undefined : cards
    .filter(c => c.column === "you" && listOf(c) === "requests" && !c.asks)
    .sort((a, b) => (b.impact?.score || 0) - (a.impact?.score || 0) || (a.since || "").localeCompare(b.since || ""))[0];
  const requester = request && seats.find(s => s.at === request.at && s.role === request.role);
  const blocked = request?.impact?.reasons.find(reason => /^blocks /i.test(reason))?.slice(7);
  const queued = visible.filter(c => c.column === "queue").length;
  const total = cards.filter(c => c.column === "queue").length;
  // Keep the family controls and roles whose cards are out of view.
  const groups = families(busy).filter(([r, copy]) => copy || !work.some(c =>
    c.key === r.card && c.at === r.at && (c.role === r.role || c.roles?.includes(r.role))));
  const groupTitle = !ready ? tr("Active agents") : groups.every(g => g.length > 1)
    ? tr("Active groups") : tr("More at work");
  const jump = (key: "work" | "queue") => {
    if (folded.has(key)) toggleFold(key);
    requestAnimationFrame(() => {
      const col = document.querySelector<HTMLElement>(`[data-col="${key}"]`);
      col?.focus({ preventScroll: true });
      col?.querySelector("[data-cards]")?.scrollTo(0, 0);
      col?.scrollIntoView({ block: "start" });
    });
  };

  const member = (x: Seat) => {
    const card = waitingCard(cards, x);
    const isWaiting = x.state === "you";
    const since = card?.asks?.since || x.since;
    return (
      <button key={x.at + "/" + x.role} type="button" className={css.member}
        data-ask-card={card?.key} title={x.at + " · " + x.role}
        onClick={() => card ? onOpen(card.key) : person?.(x.at, x.role)}>
        <Face seat={x} size={isWaiting ? 36 : 24} state={x.state} still />
        <span className={css.identity}>
          <span>{x.role} <small>{x.at}{since && isWaiting ? " · " + ago(since, now) : ""}</small></span>
          {card && <span className={css.question}>{card.asks?.question || tr("Open question")}</span>}
        </span>
        {isWaiting && <span className={card ? css.answer : css.profile}>{card ? tr("Answer") : tr("View profile")}</span>}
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
      {ready && (
        <nav className={css.summary} aria-label={tr("Board summary")}>
          <button type="button" onClick={onRequests} title={tr("Open Todo requests")}>
            {tr("Requests")} <b className={requests ? css.attention : ""}>{requests}</b>
          </button>
          <button type="button" onClick={() => jump("work")}>
            {tr("At work")} <b className={css.active}>{visible.filter(c => colOf(c) === "work").length}</b>
          </button>
          <button type="button" onClick={() => jump("queue")}>
            {tr("Queued")} <b>{queued}{queued < total && "/" + total}</b>
          </button>
          {(["idle", "off"] as const).map(state => {
            const members = state === "idle" ? idle : off;
            return members.length > 0 && (
              <button key={state} type="button" className={css.rest} aria-expanded={expanded === state}
                onClick={() => setExpanded(expanded === state ? null : state)}>
                {state === "idle" ? tr("Idle") : tr("Off")} <b>{members.length}</b>
              </button>
            );
          })}
        </nav>
      )}
      {request && (
        <section className={css.waiting} aria-label={tr("Waiting for you")}>
          <div className={css.requestHead}>
            <h2>{tr("Waiting for you")}</h2>
            {requests > 1 && <button type="button" onClick={onRequests}>{tr("All requests")} {requests} ›</button>}
          </div>
          <button type="button" className={`${css.member} ${css.request} ${requester ? "" : css.noFace}`} data-ask-card={request.key} onClick={() => onRequest(request)}>
            {requester && <Face seat={requester} size={36} still />}
            <span className={css.identity}>
              <span>
                {request.role || tr("Request")} <small>{[request.at,
                  blocked ? tr("blocks") + " " + blocked : request.since && ago(request.since, now)].filter(Boolean).join(" · ")}</small>
              </span>
              <span className={css.question}>{headline(request.asked || request.title)}</span>
            </span>
            <span className={css.answer}>{tr("Answer")}</span>
          </button>
        </section>
      )}
      {waiting.length > 0 && (
        <section className={css.waiting} aria-label={tr(request ? "Waiting agents" : "Waiting for you")}>
          <h2>{tr(request ? "Waiting agents" : "Waiting for you")} <b>{waiting.length} {agents(waiting.length)}</b></h2>
          <div className={css.members}>{waiting.map(member)}</div>
        </section>
      )}
      {expanded && <div className={css.members}>{(expanded === "idle" ? idle : off).map(member)}</div>}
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
                  <button key={k + "/fold"} type="button" className={css.fold} title={tr("Fold") + " " + family(f[0].role)} onClick={() => flip(k)}>
                    {tr("Fold")} {family(f[0].role)} <b>×{f.length}</b>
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
    <div className={css.filters} role="group" aria-label={tr("Filters")}>
      <label className={css.project} title={tr("Project")}>
        <select aria-label={tr("Project")} value={filter.project} onChange={(e) => setFilter({ project: e.target.value })}>
          <option value="">{tr("All projects")}</option>
          {names.map((n) => (
            <option key={n} value={n}>
              {n} {projects.get(n) || 0}
            </option>
          ))}
        </select>
      </label>
      <span className={css.filterLabel}>{tr("Queued items waiting for")}</span>
      <div className={css.waits} role="group" aria-label={tr("Queued waits on")} title={tr("Queued waits on")}>
        {[{ key: "", name: "All queued", n: queued.length }, ...waits].map((w) => (
          <button key={w.key || "all"} type="button" aria-pressed={filter.waits === w.key} onClick={() => setFilter({ waits: w.key })}>
            {tr(w.name)} <b>{w.n}</b>
          </button>
        ))}
      </div>
      <button type="button" onClick={() => setFilter({ project: "", waits: "" })}>{tr("Reset filters")}</button>
    </div>
  );
}
