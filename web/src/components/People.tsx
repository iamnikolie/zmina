// People (D-23): who works here, in three steps. The organization shows each crew's people as faces; a crew shows its
// seats as tiles with their day as lanes; one agent (or a role's family of copies) shows what it does now, its day,
// what it finished and what it cost. A breadcrumb and Esc go back up.
import { lang, tr } from "../i18n";
import { useState, type ReactNode } from "react";
import { ago, clock, money, subject } from "../format";
import { useDispatch, type DispatchInfo } from "../hooks/useDispatch";
import type { Place } from "../hooks/useHashState";
import type { BoardState, Busy, Card, CostState, Finished, PeopleState, Person, Seat, SeatState, Span } from "../types";
import { Loading, waitingCard } from "./Bar";
import bar from "./Bar.module.css";
import { CardView } from "./Board";
import { Face, useSeat } from "./Face";
import css from "./People.module.css";
import { SessionRow, useSession } from "./SessionBar";

interface Props {
  board: BoardState | null;
  people: PeopleState | null;
  cost: CostState | null;
  place: Place;
  go: (c: Partial<Place>) => void;
  now: number;
  // onCard opens a card's panel here, a finished one the board no longer shows included.
  onCard: (c: Card) => void;
  // dispatch is the local crews' dispatchers (read by People itself).
  dispatch?: DispatchInfo[];
}

// The order seats show in: waiting on the owner first, then at work, then idle; off ones fold into a count.
const RANK: Record<SeatState, number> = { you: 0, work: 1, idle: 2, off: 3 };
const family = (role: string) => role.replace(/#\d+$/, "");
const copyOf = (role: string) => Number(/#(\d+)$/.exec(role)?.[1] || 0);
const isToday = (t: string, now: number) => new Date(t).toDateString() === new Date(now).toDateString();

// A group is one face on the org level: a seat, or a role with its copies as one (the deck).
interface Group {
  role: string; // the seat, or the family's role
  seats: Seat[];
  state: SeatState;
}

function groups(seats: Seat[]): Group[] {
  const by = new Map<string, Seat[]>();
  for (const s of seats) {
    const k = family(s.role);
    by.set(k, [...(by.get(k) || []), s]);
  }
  const out: Group[] = [];
  for (const [role, ss] of by) {
    const best = ss.reduce((a, b) => (RANK[b.state] < RANK[a.state] ? b : a));
    if (ss.length > 1) out.push({ role, seats: ss, state: best.state });
    else out.push({ role: ss[0].role, seats: ss, state: ss[0].state });
  }
  return out.sort((a, b) => RANK[a.state] - RANK[b.state] || a.role.localeCompare(b.role));
}

// DONE_SHOWN is how many of today's finished tasks show before «Show all».
const DONE_SHOWN = 3;

// short says a path by its last segment: «Spec: /Users/…/antigravity-runtime-spec.md» reads «Spec: antigravity-runtime-spec.md».
export const short = (t: string) => t.replace(/(^|[\s(«"'`=:])(?:~|\/)[^\s/]*(?:\/[^\s/]+)*\/([^\s/]+)/g, "$1$2");

// hm is minutes as «6h 10m».
const hm = (min: number) => (min < 60 ? min + tr("m") : Math.floor(min / 60) + tr("h") + (min % 60 ? " " + (min % 60) + tr("m") : ""));

export function People(props: Props) {
  // The crews' dispatchers are read while a crew or a seat is open: the crew level links to its dispatcher's page.
  const dispatch = useDispatch(!!props.place.crew);
  const p = { ...props, dispatch };
  const { board, place } = p;
  // Before the first board, the shapes of its people shimmer where they will be.
  if (!board)
    return (
      <div className={css.view}>
        <div className={css.page}>
          <Loading />
          <Loading />
        </div>
      </div>
    );
  const seats = (board.seats || []).filter((s) => !place.org || s.org === place.org);
  const crewSeats = place.crew ? seats.filter((s) => s.at === place.crew) : [];
  const crewName = crewSeats[0]?.crew || place.crew;
  const orgName = place.org || tr("All");

  // The breadcrumb is the way up; where he is now is the page's own heading, not said twice.
  const crumbs: { name: string; to: Partial<Place> }[] = [];
  if (place.crew) crumbs.push({ name: orgName, to: { crew: "", seat: "" } });
  if (place.seat) crumbs.push({ name: crewName, to: { seat: "" } });
  const fam = family(place.seat);
  if (place.seat && !place.seat.endsWith("*") && crewSeats.filter((s) => family(s.role) === fam).length > 1)
    crumbs.push({ name: fam + " ×" + crewSeats.filter((s) => family(s.role) === fam).length, to: { seat: fam + "*" } });

  let body: ReactNode;
  if (!place.crew) body = <OrgLevel {...p} seats={seats} />;
  else if (!place.seat) body = <CrewLevel {...p} seats={crewSeats} />;
  else if (place.seat.endsWith("*")) body = <FamilyLevel {...p} seats={crewSeats.filter((s) => family(s.role) === place.seat.slice(0, -1))} />;
  else body = <AgentLevel {...p} seat={crewSeats.find((s) => s.role === place.seat)} />;

  return (
    <div className={css.view}>
      {crumbs.length > 0 && (
        <nav className={css.crumbs} aria-label={tr("Up")}>
          {crumbs.map((c, i) => (
            <span key={i}>
              <button type="button" onClick={() => p.go(c.to)}>
                {c.name}
              </button>
              <i aria-hidden="true">›</i>
            </span>
          ))}
        </nav>
      )}
      {body}
    </div>
  );
}

// ---- what the levels share ----

// dayIn says the server has read the day (api/people): until then a count of 0 would be a false zero, so none shows.
const dayIn = (p: Props) => !!p.people?.ready;

// person is a seat's figures; a remote crew's (a peer that sends none) has none.
const personOf = (people: PeopleState | null, at: string, role: string): Person | undefined => people?.seats?.[at + "/" + role];
const doneOf = (people: PeopleState | null, at: string, roles?: string[]) =>
  (people?.done || []).filter((d) => d.at === at && (!roles || roles.includes(d.role)));
const busyOf = (board: BoardState, at: string, role: string) => (board.busy || []).find((b) => b.at === at && b.role === role);

// node is where a crew runs, as its key or its cards say.
function nodeOf(board: BoardState, at: string): string {
  const c = board.cards.find((x) => x.at === at && x.node);
  if (c?.node) return c.node;
  return at.includes("/") ? at.split("/")[0] : tr("this machine");
}

// Readout is a figure with its label under it; a zero reads dark.
function Readout({ value, label, zero }: { value: ReactNode; label: string; zero?: boolean }) {
  return (
    <div className={`${css.readout} ${zero ? css.zero : ""}`}>
      <b>{value}</b>
      <span>{label}</span>
    </div>
  );
}

// stateLine says what a seat does now: at work on what, idle since when, off.
function stateLine(s: Seat | undefined, b: Busy | undefined, now: number): ReactNode {
  if (!s) return <span className={css.faint}>{tr("not in the crew now")}</span>;
  if (s.state === "work" || s.state === "you") {
    const head = s.state === "you" ? tr("waits on you") : tr("at work");
    return (
      <>
        <span className={s.state === "you" ? css.you : css.work}>{head}</span>
        {(b?.since || s.since) && <span className={css.faint}> · {ago((b?.since || s.since)!, now)}</span>}
        {b && <span className={css.faint}> · {tr("on")} {b.id ? b.id + " " : ""}{short(subject(b.title))}</span>}
      </>
    );
  }
  if (s.state === "idle") return <span className={css.faint}>{tr("idle")}{s.since ? " " + tr("since") + " " + clock(s.since) : ""}</span>;
  return <span className={css.faint}>{tr("off")}</span>;
}

// Paint intervals separately from their controls. On narrow screens the whole track opens
// a list, so even two sub-pixel runs are distinct, full-size targets.
function Lane({ spans, from, to, ticks, onTask, label }: { spans: Span[]; from: number; to: number; ticks?: boolean; onTask: (task: string) => void; label?: ReactNode }) {
  const [expanded, setExpanded] = useState(false);
  const width = Math.max(to - from, 60_000);
  const pos = (t: number) => Math.max(0, Math.min(100, ((t - from) / width) * 100));
  const hours: number[] = [];
  if (ticks) {
    const h = new Date(from);
    h.setMinutes(0, 0, 0);
    for (let t = h.getTime() + 3600_000; t < to; t += 3600_000) {
      if (new Date(t).getHours() % 2 === 0) hours.push(t);
    }
  }
  const runs = spans.map((s, i) => {
    const start = pos(Date.parse(s.from));
    const end = Date.parse(s.to);
    const task = s.task === "untasked" ? "" : s.task;
    const time = clock(s.from) + "–" + clock(s.to);
    const detail = [time, task || tr("No task"), tr("Turns") + " " + s.turns, money(s.cost)].join(" · ");
    return {
      key: s.from + "/" + s.task + "/" + i, task, detail,
      current: i === spans.length - 1 && to - end < 10 * 60_000,
      style: { left: start + "%", width: Math.max(0, pos(end) - start) + "%" },
    };
  });
  return (
    <div className={css.laneRow}>
      {label}
      <div className={css.laneBox}>
        <div className={css.chart}>
          <div className={css.lane}>
            {runs.map(run => (
              <span key={run.key} className={`${css.block} ${run.current ? css.current : ""}`} style={run.style} title={run.detail}>
                {run.task && <button type="button" aria-label={run.detail} onClick={() => onTask(run.task)} />}
              </span>
            ))}
          </div>
          {ticks && (
            <div className={css.ticks}>
              {hours.map(t => (
                <span key={t} style={{ left: `clamp(2.5ch, ${pos(t)}%, 100% - 2.5ch)` }}>
                  {new Date(t).getHours()}:00
                </span>
              ))}
            </div>
          )}
          <button type="button" className={css.runsToggle} aria-expanded={expanded}
            aria-label={tr(expanded ? "Hide activity runs" : "Show activity runs")} onClick={() => setExpanded(!expanded)}>
            <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true">
              <path d="m4 6 4 4 4-4" stroke="currentColor" strokeWidth="1.5" fill="none" />
            </svg>
          </button>
        </div>
        {expanded && <ul className={css.runs}>
          {runs.map(run => (
            <li key={run.key}>
              {run.task
                ? <button type="button" onClick={() => onTask(run.task)}>{run.detail}</button>
                : <span>{run.detail}</span>}
            </li>
          ))}
        </ul>}
      </div>
    </div>
  );
}

// spanOf is the day the lanes share: from the earliest reply to now, and never less than six hours, so that one short run
// is a block on a day and not the whole bar.
function spanOf(persons: (Person | undefined)[], now: number): [number, number] {
  let from = now;
  for (const p of persons) for (const s of p?.lane || []) from = Math.min(from, new Date(s.from).getTime());
  return [Math.min(from, now - 6 * 3600_000), now];
}

// openTask opens a task's panel: the board's own card, else one made from what People knows (a finished task the board no
// longer shows); the panel reads the task's story by its id.
const openTask = (p: Props, at: string, task: string) => {
  const key = at + "/" + task;
  const c = p.board?.cards.find((x) => x.key === key);
  if (c) return p.onCard(c);
  const d = p.people?.done?.find((x) => x.at === at && x.id === task);
  const seat = (p.board?.seats || []).find((x) => x.at === at);
  p.onCard({
    key,
    at,
    id: task,
    kind: task.startsWith("W-") ? "work" : "task",
    column: "done",
    title: d?.title || task,
    role: d?.role,
    since: d?.closed,
    org: seat?.org,
    crew: seat?.crew || at,
  });
};

// title is a task's name as the board or the finished list has it.
function title(board: BoardState, people: PeopleState | null, at: string, id: string): string {
  const c = board.cards.find((x) => x.key === at + "/" + id);
  if (c) return subject(c.title);
  const d = people?.done?.find((x) => x.at === at && x.id === id);
  return d ? subject(d.title) : id;
}

// DoneRows are finished tasks, today's open and the week's folded under them.
function DoneRows({ p, done, copies, faces }: { p: Props; done: Finished[]; copies?: boolean; faces?: boolean }) {
  const [all, setAll] = useState(false);
  const [week, setWeek] = useState(false);
  const today = done.filter((d) => isToday(d.closed, p.now));
  const before = done.filter((d) => !isToday(d.closed, p.now));
  const row = (d: Finished) => (
    <button key={d.at + d.id} type="button" className={css.row} onClick={() => openTask(p, d.at, d.id)} title={d.id + " · " + d.title}>
      <span className={css.mono}>{isToday(d.closed, p.now) ? clock(d.closed) : new Date(d.closed).toLocaleDateString(lang, { day: "numeric", month: "short" })}</span>
      {copies && <span className={`${css.mono} ${css.copyCol}`}>{copyOf(d.role) ? "#" + copyOf(d.role) : ""}</span>}
      {faces && <Closer at={d.at} role={d.role} />}
      <span className={css.rowTitle}>{subject(d.title)}</span>
      <span className={css.mono}>{d.cost ? money(d.cost) : ""}</span>
    </button>
  );
  const shown = all ? today : today.slice(0, DONE_SHOWN);
  if (!dayIn(p))
    return (
      <section className={css.section}>
        <h3>{tr("Done today")}</h3>
        <p className={css.empty}>{tr("Reading the day…")}</p>
      </section>
    );
  return (
    <section className={css.section}>
      <h3>
        {tr("Done today")} <b className={today.length ? "" : css.zeroN}>{today.length}</b>
      </h3>
      {today.length ? shown.map(row) : <p className={css.empty}>{tr("Nothing finished yet today.")}</p>}
      {today.length > DONE_SHOWN && (
        <button type="button" className={css.more} aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? tr("Show the newest") + " " + DONE_SHOWN : tr("Show all") + " " + today.length}
        </button>
      )}
      {before.length > 0 && (
        <>
          <button type="button" className={css.more} aria-expanded={week} onClick={() => setWeek(!week)}>
            {tr("Earlier this week")} <b>{before.length}</b>
          </button>
          {week && before.map(row)}
        </>
      )}
    </section>
  );
}

// Closer is the face of the seat that finished a task, as the crew level shows it.
function Closer({ at, role }: { at: string; role: string }) {
  const seat = useSeat(at, role);
  return (
    <span className={css.closer} title={role}>
      <Face seat={seat || { role }} size={16} state={seat?.state} still />
    </span>
  );
}

// CostRows are today's spend by task, each with a bar against the day's biggest, then the week as a sparkline.
function CostRows({ p, at, persons }: { p: Props; at: string; persons: (Person | undefined)[] }) {
  const by = new Map<string, number>();
  for (const x of persons) for (const s of x?.lane || []) by.set(s.task, (by.get(s.task) || 0) + s.cost);
  const rows = [...by].sort((a, b) => b[1] - a[1]);
  const top = rows[0]?.[1] || 1;
  const days = Array.from({ length: 7 }, (_, i) => persons.reduce((n, x) => n + (x?.days?.[i] || 0), 0));
  const max = Math.max(...days, 0.01);
  const pts = days.map((v, i) => `${(i / 6) * 116 + 2},${22 - (v / max) * 20}`);
  const week = days.reduce((a, b) => a + b, 0);
  if (!persons.some(Boolean)) return null;
  return (
    <section className={css.section}>
      <h3 title={tr("What the replies would cost at API prices")}>{tr("Cost today")}</h3>
      {rows.length === 0 && <p className={css.empty}>{tr("No replies today.")}</p>}
      {rows.map(([task, usd]) => (
        <div key={task} className={css.costRow}>
          <span className={css.rowTitle}>{task === "untasked" ? tr("No task") : title(p.board!, p.people, at, task)}</span>
          <i>
            <b style={{ width: (usd / top) * 100 + "%" }} />
          </i>
          <span className={css.mono}>{money(usd)}</span>
        </div>
      ))}
      <div className={css.week}>
        <svg width="120" height="24" viewBox="0 0 120 24" aria-hidden="true">
          <polyline points={pts.join(" ")} fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" />
          <circle cx={pts[6].split(",")[0]} cy={pts[6].split(",")[1]} r="2.5" fill="var(--work)" />
        </svg>
        <span>
          {tr("This week")} <b>{money(week)}</b>
        </span>
      </div>
    </section>
  );
}

// ---- level 1: the organization ----

function OrgLevel(p: Props & { seats: Seat[] }) {
  const board = p.board!;
  const crews = [...new Set(p.seats.map((s) => s.at))];
  const orgs = [...new Set(p.seats.map((s) => s.org || ""))];
  const crew = (at: string) => {
    const ss = p.seats.filter((s) => s.at === at);
    const shown = groups(ss.filter((s) => s.state !== "off"));
    const off = ss.filter((s) => s.state === "off");
    const work = ss.filter(s => s.state === "work").length;
    const waiting = ss.filter(s => s.state === "you").length;
    const done = doneOf(p.people, at).filter((d) => isToday(d.closed, p.now)).length;
    const usd = p.cost?.crews?.[at]?.today || 0;
    return (
      <section key={at} className={css.crew}>
        <header>
          <button type="button" className={css.crewName} onClick={() => p.go({ crew: at })}>
            {ss[0]?.crew || at}
          </button>
          <span className={css.faint}>{nodeOf(board, at)}</span>
          <span className={css.line}>
            {waiting > 0 && <span className={css.you}>{waiting} {tr("waiting")} · </span>}
            <span className={work ? "" : css.faint}>{work} {tr("at work")}</span>
            {dayIn(p) && (
              <>
                {" "}
                · <span className={done ? "" : css.faint}>{done} {tr("done today")}</span>
              </>
            )}
            {p.cost?.ready && (
              <>
                {" "}
                · <span className={usd ? "" : css.faint}>{money(usd)} {tr("today")}</span>
              </>
            )}
          </span>
        </header>
        <div className={css.faces}>
          {shown.map((g) => {
            const many = g.seats.length > 1;
            const b = busyOf(board, at, g.seats[0].role);
            const line = g.state === "work" ? (b?.since ? ago(b.since, p.now) : tr("at work"))
              : g.state === "you" ? tr("waits") : tr(g.state);
            return (
              <button key={g.role} type="button" className={css.person} onClick={() => p.go({ crew: at, seat: many ? g.role + "*" : g.role })}>
                <span className={many ? css.deckFace : ""}>
                  <Face seat={{ ...g.seats[0], role: many ? g.role : g.seats[0].role }} size={56} state={g.state} still />
                </span>
                <b>
                  {g.role}
                  {many && <em> ×{g.seats.length}</em>}
                </b>
                <span>{many ? g.state === "you" ? g.seats.filter(s => s.state === "you").length + " " + tr("waiting") : g.seats.filter(s => s.state === "work").length + " " + tr("at work") : line}</span>
              </button>
            );
          })}
          {off.length > 0 && (
            <button type="button" className={css.offChip} onClick={() => p.go({ crew: at })} title={tr("Off") + " · " + off.map((s) => s.role).join(", ")}>
              {tr("+{count} off").replace("{count}", String(off.length))}
            </button>
          )}
        </div>
      </section>
    );
  };
  if (!crews.length) return <p className={css.empty}>{tr("No crew here.")}</p>;
  if (p.place.org || orgs.length < 2) return <div className={css.crews}>{crews.map(crew)}</div>;
  return (
    <div className={css.levels}>
      {orgs.map((o) => (
        <div key={o} className={css.org}>
          <h2>{o || tr("Other")}</h2>
          <div className={css.crews}>
            {crews.filter((at) => (p.seats.find((s) => s.at === at)?.org || "") === o).map(crew)}
          </div>
        </div>
      ))}
    </div>
  );
}

// ---- level 2: a crew ----

function CrewLevel(p: Props & { seats: Seat[] }) {
  const board = p.board!;
  const at = p.place.crew;
  const [offOpen, setOffOpen] = useState(false);
  if (!p.seats.length) return <p className={css.empty}>{tr("This crew is not on the board now.")}</p>;
  const ranked = [...p.seats].sort((a, b) => RANK[a.state] - RANK[b.state] || a.role.localeCompare(b.role));
  const on = ranked.filter((s) => s.state === "work" || s.state === "you");
  const idle = ranked.filter((s) => s.state === "idle");
  const off = p.seats.filter((s) => s.state === "off");
  const work = p.seats.filter((s) => s.state === "work").length;
  const you = p.seats.filter((s) => s.state === "you").length;
  const doneToday = doneOf(p.people, at).filter((d) => isToday(d.closed, p.now));
  const usd = p.cost?.crews?.[at]?.today || 0;
  const disp = p.dispatch?.find((d) => d.crew === at);

  const tile = (s: Seat) => {
    const b = busyOf(board, at, s.role);
    const line = b ? short(subject(b.title)) : stateLine(s, b, p.now);
    return (
      <button key={s.role} type="button" className={bar.tile} onClick={() => p.go({ seat: s.role })}>
        <Face seat={s} size={44} state={s.state} breath still />
        <span className={bar.role}>{s.role}</span>
        <span className={bar.age}>{b?.since ? ago(b.since, p.now) : ""}</span>
        <span className={bar.what}>{line}</span>
      </button>
    );
  };

  return (
    <div className={`${css.page} ${css.full}`}>
      <header className={css.head}>
        <div className={css.who}>
          <h2>{p.seats[0].crew}</h2>
          <span className={css.faint}>
            {p.seats[0].org ? p.seats[0].org + " · " : ""}
            {nodeOf(board, at)}
          </span>
        </div>
        <div className={css.readouts}>
          <Readout value={work} label={tr("at work now")} zero={!work} />
          <Readout value={you} label={tr("wait on you")} zero={!you} />
          <Readout value={dayIn(p) ? doneToday.length : "–"} label={tr("done today")} zero={!doneToday.length} />
          <Readout value={p.cost?.ready ? money(usd) : "–"} label={tr("today")} zero={!usd} />
        </div>
      </header>
      {disp && (
        <button type="button" className={css.routed} onClick={() => p.go({ seat: disp.dispatcher })}>
          {tr("How work is routed")} ›
        </button>
      )}
      <div className={css.crewTiles}>
        {on.map(tile)}
        {offOpen && off.map(tile)}
      </div>
      {(idle.length > 0 || off.length > 0) && (
        <div className={css.idleRow}>
          {idle.length > 0 && <span className={css.idleWord}>{tr("idle")}</span>}
          {idle.map((s) => (
            <button key={s.role} type="button" className={css.idleSeat} onClick={() => p.go({ seat: s.role })} title={s.since ? tr("idle since") + " " + clock(s.since) : tr("idle")}>
              <Face seat={s} size={24} state="idle" still />
              {s.role}
            </button>
          ))}
          {off.length > 0 && !offOpen && (
            <button type="button" className={css.offChip} onClick={() => setOffOpen(true)} title={tr("Off") + " · " + off.map((s) => s.role).join(", ")}>
              {tr("+{count} off").replace("{count}", String(off.length))}
            </button>
          )}
        </div>
      )}
      <DoneRows p={p} done={doneOf(p.people, at)} faces />
    </div>
  );
}

// ---- level 3: one agent, or a role's family ----

function Head({ face, name, line, sub, readouts, actions }: { face: ReactNode; name: ReactNode; line: ReactNode; sub: ReactNode; readouts: ReactNode; actions?: ReactNode }) {
  return (
    <header className={css.head}>
      <div className={css.headFace}>{face}</div>
      <div className={css.who}>
        <h2>{name}</h2>
        <p className={css.state}>{line}</p>
        <p className={css.faint}>{sub}</p>
        {actions}
      </div>
      <div className={css.readouts}>{readouts}</div>
    </header>
  );
}

// remote is a seat on another node: this page cannot start or stop it yet.
const remote = (board: BoardState, at: string) => at.includes("/") && at.split("/")[0] !== board.self;

// said is a head's state line: what a session button has to say (the countdown, the answer) over the line itself.
const said = (s: { status: { text: string; tone: string } | null }, line: ReactNode): ReactNode =>
  s.status ? <span className={s.status.tone}>{s.status.text}</span> : line;

function AgentLevel(p: Props & { seat: Seat | undefined }) {
  const disp = p.dispatch?.find((d) => d.crew === p.place.crew && d.dispatcher === p.place.seat);
  return disp ? <DispatcherLevel {...p} d={disp} /> : <SeatLevel {...p} />;
}

// nowSection is what a seat does now: its card, its line, or idle since when with the last thing it finished.
function nowSection(p: Props, s: Seat | undefined, done: Finished[]) {
  const b = busyOf(p.board!, p.place.crew, p.place.seat);
  const cards = p.board!.cards;
  const card = (s && waitingCard(cards, s)) || (b?.card && cards.find(c => c.key === b.card));
  return (
    <section className={css.section}>
      <h3>{tr("Now")}</h3>
      {card ? (
        <div className={css.now}>
          <CardView c={card} now={p.now} onOpen={p.onCard} />
        </div>
      ) : b ? (
        <p className={css.nowLine}>{short(subject(b.title))}</p>
      ) : s?.state === "you" || s?.state === "work" ? (
        <p className={css.nowLine}>{stateLine(s, b, p.now)}</p>
      ) : (
        <p className={css.nowLine}>
          {s?.state === "off" ? tr("Off") : tr("Idle") + (s?.since ? " " + tr("since") + " " + clock(s.since) : "")}
          {done[0] && <span className={css.faint}> · {tr("last")} {subject(done[0].title)}</span>}
        </p>
      )}
    </section>
  );
}

// ROUTE_GROUPS are the groups the routes show under, in this order (D-26 q3).
const ROUTE_GROUPS = ["by repo", "by project", "by kind", "review", "everything else"];

// DispatcherLevel is the dispatcher's own page (D-26): its state, Now while it works, then its day and the rules it
// works by (where work goes, the standing orders, the owner's notes, the limits used of allowed), side by side on a
// wide page and stacked, the day first, on a narrow one. Read-only: a rule changes by his word to the session.
function DispatcherLevel(p: Props & { seat: Seat | undefined; d: DispatchInfo }) {
  const { d, seat: s } = p;
  const at = p.place.crew;
  const role = p.place.seat;
  const [flash, setFlash] = useState("");
  const [open, setOpen] = useState(-1);
  const [allRoutes, setAllRoutes] = useState(false);
  const seatOf = (r: string) => (p.board!.seats || []).find((x) => x.at === at && x.role === r);
  const show = (id: string) => {
    document.getElementById("order-" + id)?.scrollIntoView({ block: "center", behavior: "smooth" });
    setFlash(id);
    window.setTimeout(() => setFlash(""), 1000);
  };
  const ordered = new Set(d.orders.map((o) => o.id));
  const day = [...d.day].reverse();
  const working = s?.state === "work" || s?.state === "you";

  const today = (
    <section className={css.section}>
      <h3>
        {tr("Today")} <b className={day.length ? "" : css.zeroN}>{day.length}</b>
      </h3>
      {day.length === 0 && <p className={css.empty}>{tr("Nothing done today.")}</p>}
      {day.map((x, i) => {
        return (
          <div key={i} className={`${css.step} ${open === i ? css.stepOpen : ""}`}>
            <button type="button" className={css.expandStep} aria-label={x.text}
              onClick={() => setOpen(open === i ? -1 : i)} aria-expanded={open === i} />
            <span className={css.stepTime}>{clock(x.at)}</span>
            <span className={css.stepText}>{x.text}</span>
            <span className={css.stepWho}>
              {ordered.has(x.by) && (
                <button type="button" className={css.chip} onClick={() => show(x.by)} title={tr("Show the order")}>
                  {x.by}
                </button>
              )}
              {x.cost ? <span className={css.stepCost}>{money(x.cost)}</span> : null}
            </span>
          </div>
        );
      })}
      {d.runs > 0 && (
        <p className={css.dayCost}>
          {tr("Model runs today")} {d.runs} · {money(d.cost)}
        </p>
      )}
    </section>
  );

  // q8: the routes that sent work today come first in each group; the rest fold into one line at the end.
  const quiet = d.routes.filter((r) => !r.today).length;
  const groups = ROUTE_GROUPS.map(
    (g) =>
      [
        g,
        d.routes.filter((r) => r.group === g && (allRoutes || r.today)).sort((a, b) => (b.today || 0) - (a.today || 0)),
      ] as const,
  ).filter(([, rs]) => rs.length);

  const rules = (
    <section className={css.section}>
      <h3>{tr("Rules")}</h3>
      <p className={css.rulesHint}>{tr("Change a rule by telling your session.")}</p>
      {!d.applies && <p className={css.empty}>{d.runtime} · {tr("This session does not apply standing orders automatically.")}</p>}
      <h4 className={css.sub}>{tr("Where work goes")}</h4>
      {d.routes.length === 0 ? (
        <p className={css.empty}>{tr("No routes: the dispatcher picks the seat.")}</p>
      ) : (
        <div className={css.routes}>
          {groups.map(([g, rs]) => (
            <div key={g} className={css.routeGroup}>
              <span className={css.groupLabel}>{tr(g)}</span>
              {rs.map((r, i) => (
                <div key={i} className={css.route}>
                  <span title={r.what_said || undefined}>{r.what}</span>
                  <span className={css.routeTo}>
                    {r.roles.map((x) => (
                      <span key={x} className={css.routeRole}>
                        {seatOf(x) && <Face seat={seatOf(x)!} size={16} still />}
                        {x}
                      </span>
                    ))}
                  </span>
                  <span className={css.mono}>{r.today ? "×" + r.today + " " + tr("today") : ""}</span>
                </div>
              ))}
            </div>
          ))}
          {quiet > 0 && (
            <button type="button" className={css.moreRoutes} onClick={() => setAllRoutes(!allRoutes)} aria-expanded={allRoutes}>
              {allRoutes ? tr("Fold the routes with no hits today") : tr("Unused routes today") + " · " + quiet}
            </button>
          )}
        </div>
      )}
      <h4 className={css.sub}>{tr("Standing orders")}</h4>
      {d.orders.length === 0 ? (
        <p className={css.empty}>{tr("None yet: the model decides every line.")}</p>
      ) : (
        d.orders.map((o) => {
          const [when, ...rest] = o.says.split(" → ");
          const does = rest.join(" → ");
          return (
            <div key={o.id} id={"order-" + o.id} className={`${css.order} ${o.week ? "" : css.quiet} ${flash === o.id ? css.flash : ""}`}>
              <span className={css.chip}>{o.id}</span>
              <span className={css.orderText}>
                <span title={o.said || undefined}>
                  {when}
                  {rest.length > 0 && (
                    <>
                      {" "}
                      <i>→</i> {does}
                    </>
                  )}
                </span>
                {o.why && <small title={o.why_said || undefined}>{o.why}</small>}
              </span>
              <span className={css.mono}>×{o.week} {tr("this week")}</span>
            </div>
          );
        })
      )}
      {d.notes.length > 0 && (
        <>
          <h4 className={css.sub}>{tr("Your notes")}</h4>
          {d.notes.map((n, i) => (
            <p key={i} className={css.note} title={d.notes_said?.[i] || undefined}>
              {n}
            </p>
          ))}
        </>
      )}
      <p className={css.limits}>
        {tr("Requests today")} <b>{d.asks_today}</b> / {d.limits.owner} · {tr("Nudges")} <b>{d.nudged}</b> / {d.limits.nudges} {tr("per")} {d.limits.window}
      </p>
    </section>
  );

  return (
    <div className={`${css.page} ${css.dispPage}`}>
      <Head
        face={<Face seat={s || { role }} size={72} state={s?.state} breath still />}
        name={role}
        line={stateLine(s, busyOf(p.board!, at, role), p.now)}
        sub={[s?.crew || at, nodeOf(p.board!, at), d.runtime === "pass" ? tr("built-in dispatcher") : d.runtime, d.dispatches].filter(Boolean).join(" · ")}
        readouts={
          <>
            <Readout value={money(d.cost)} label={tr("today")} zero={!d.cost} />
            <Readout value={day.length} label={tr("steps today")} zero={!day.length} />
            <div className={css.split}>
              <i aria-hidden="true">
                <b style={{ width: (day.length ? (d.by_order / day.length) * 100 : 0) + "%" }} />
              </i>
              <span>
                {d.by_order} {tr("by order")} · {d.by_model} {tr("by model")}
              </span>
            </div>
          </>
        }
      />
      {working && nowSection(p, s, doneOf(p.people, at, [role]))}
      <div className={css.zones}>
        {today}
        {rules}
      </div>
    </div>
  );
}

function SeatLevel(p: Props & { seat: Seat | undefined }) {
  const board = p.board!;
  const session = useSession();
  const at = p.place.crew;
  const role = p.place.seat;
  const s = p.seat;
  const me = personOf(p.people, at, role);
  const b = busyOf(board, at, role);
  const done = doneOf(p.people, at, [role]);
  const doneToday = done.filter((d) => isToday(d.closed, p.now)).length;
  // A remote crew sends no per-seat figures; its role's spend today comes with the page's cost.
  const usd = me ? me.today : p.cost?.roles?.[at + "/" + role] || 0;
  const [from, to] = spanOf([me], p.now);

  return (
    <div className={css.page}>
      <Head
        face={<Face seat={s || { role }} size={72} state={s?.state} breath still />}
        name={role}
        line={said(session, stateLine(s, b, p.now))}
        sub={[s?.crew || at, nodeOf(board, at), me?.model].filter(Boolean).join(" · ")}
        actions={s && <SessionRow seat={s} session={session} remote={remote(board, s.at)} />}
        readouts={
          <>
            <Readout value={dayIn(p) || p.cost?.ready ? money(usd) : "–"} label={tr("spent today")} zero={!usd} />
            <Readout value={dayIn(p) ? doneToday : "–"} label={tr("done today")} zero={!doneToday} />
            <Readout value={me ? hm(me.active) : "–"} label={tr("at work today")} zero={!me?.active} />
          </>
        }
      />
      {nowSection(p, s, done)}
      <section className={css.section}>
        <h3>{tr("Today")}</h3>
        {me?.lane.length ? (
          <Lane spans={me.lane} from={from} to={to} ticks onTask={(t) => openTask(p, at, t)} />
        ) : (
          <p className={css.empty}>{!dayIn(p) ? tr("Reading the day…") : me ? tr("No replies today.") : tr("This crew's machine does not send its day yet.")}</p>
        )}
      </section>
      <DoneRows p={p} done={done} />
      <CostRows p={p} at={at} persons={[me]} />
    </div>
  );
}

function FamilyLevel(p: Props & { seats: Seat[] }) {
  const board = p.board!;
  const session = useSession();
  const at = p.place.crew;
  const fam = p.place.seat.slice(0, -1);
  const seats = [...p.seats].sort((a, b) => copyOf(a.role) - copyOf(b.role));
  if (!seats.length) return <p className={css.empty}>{tr("This family is not on the board now.")}</p>;
  const persons = seats.map((s) => personOf(p.people, at, s.role));
  const roles = seats.map((s) => s.role);
  const done = doneOf(p.people, at, roles);
  const doneToday = done.filter((d) => isToday(d.closed, p.now)).length;
  const usd = persons.some(Boolean) ? persons.reduce((n, x) => n + (x?.today || 0), 0) : p.cost?.roles?.[at + "/" + fam] || 0;
  const active = persons.reduce((n, x) => n + (x?.active || 0), 0);
  const work = seats.filter((s) => s.state === "work").length;
  const best = seats.reduce((a, b) => (RANK[b.state] < RANK[a.state] ? b : a));
  const [from, to] = spanOf(persons, p.now);

  return (
    <div className={css.page}>
      <Head
        face={
          <span className={css.deckFace}>
            <Face seat={{ ...seats[0], role: fam }} size={72} state={best.state} breath still />
          </span>
        }
        name={
          <>
            {fam}
            {seats.length > 1 && <em className={css.times}> ×{seats.length}</em>}
          </>
        }
        line={said(session, <span className={work ? css.work : css.faint}>{work ? work + " " + tr("at work") : tr("none at work")}</span>)}
        sub={[seats[0].crew, nodeOf(board, at)].join(" · ")}
        actions={seats[0] && copyOf(seats[0].role) === 0 && <SessionRow seat={seats[0]} session={session} family remote={remote(board, seats[0].at)} />}
        readouts={
          <>
            <Readout value={dayIn(p) || p.cost?.ready ? money(usd) : "–"} label={tr("spent today")} zero={!usd} />
            <Readout value={dayIn(p) ? doneToday : "–"} label={tr("done today")} zero={!doneToday} />
            <Readout value={dayIn(p) ? hm(active) : "–"} label={tr("at work today")} zero={!active} />
          </>
        }
      />
      <section className={css.section}>
        <h3>{tr("Now")}</h3>
        {seats.map((s) => {
          const b = busyOf(board, at, s.role);
          return (
            <button key={s.role} type="button" className={css.row} onClick={() => p.go({ seat: s.role })}>
              <Face seat={s} size={20} state={s.state} still />
              <span className={css.rowRole}>{s.role}</span>
              <span className={css.rowTitle}>{b ? short(subject(b.title)) : s.state === "you" ? tr("waits on you") : tr(s.state)}</span>
              <span className={css.mono}>{b?.since ? ago(b.since, p.now) : s.since ? ago(s.since, p.now) : ""}</span>
            </button>
          );
        })}
      </section>
      <section className={css.section}>
        <h3>{tr("Today")}</h3>
        {persons.some((x) => x?.lane.length) ? (
          seats.map((s, i) =>
            persons[i]?.lane.length ? (
              <Lane
                key={s.role}
                spans={persons[i]!.lane}
                from={from}
                to={to}
                ticks={i === seats.length - 1}
                onTask={(t) => openTask(p, at, t)}
                label={
                  <button type="button" className={css.laneLabel} onClick={() => p.go({ seat: s.role })}>
                    {copyOf(s.role) ? "#" + copyOf(s.role) : fam}
                  </button>
                }
              />
            ) : null,
          )
        ) : (
          <p className={css.empty}>{dayIn(p) ? tr("No replies today.") : tr("Reading the day…")}</p>
        )}
      </section>
      <DoneRows p={p} done={done} copies />
      <CostRows p={p} at={at} persons={persons} />
    </div>
  );
}
