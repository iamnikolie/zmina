// People (D-23): who works here, in three steps. The organization shows each crew's people as faces; a crew shows its
// seats as tiles with their day as lanes; one agent (or a role's family of copies) shows what it does now, its day,
// what it finished and what it cost. A breadcrumb and Esc go back up.
import { useState, type ReactNode } from "react";
import { ago, clock, money, subject } from "../format";
import { useDispatch, type DispatchInfo } from "../hooks/useDispatch";
import type { Place } from "../hooks/useHashState";
import type { BoardState, Busy, Card, CostState, Finished, PeopleState, Person, Seat, SeatState, Span } from "../types";
import { Loading } from "./Bar";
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
const hm = (min: number) => (min < 60 ? min + "m" : Math.floor(min / 60) + "h" + (min % 60 ? " " + (min % 60) + "m" : ""));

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
  const crewSeats = place.crew ? (board.seats || []).filter((s) => s.at === place.crew) : [];
  const crewName = crewSeats[0]?.crew || place.crew;
  const orgName = place.org || "All";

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
        <nav className={css.crumbs} aria-label="Up">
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
  return at.includes("/") ? at.split("/")[0] : "this machine";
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
  if (!s) return <span className={css.faint}>not in the crew now</span>;
  if (s.state === "work" || s.state === "you") {
    const head = s.state === "you" ? "waits on you" : "at work";
    return (
      <>
        <span className={s.state === "you" ? css.you : css.work}>{head}</span>
        {(b?.since || s.since) && <span className={css.faint}> · {ago((b?.since || s.since)!, now)}</span>}
        {b && <span className={css.faint}> · on {b.id ? b.id + " " : ""}{short(subject(b.title))}</span>}
      </>
    );
  }
  if (s.state === "idle") return <span className={css.faint}>idle{s.since ? " since " + clock(s.since) : ""}</span>;
  return <span className={css.faint}>off</span>;
}

// Lane is a day as a strip: each run of replies a block as wide as its time, hour ticks under it.
function Lane({ spans, from, to, height, ticks, onTask, label }: { spans: Span[]; from: number; to: number; height: number; ticks?: boolean; onTask: (task: string) => void; label?: ReactNode }) {
  const width = Math.max(to - from, 60_000);
  const pos = (t: number) => ((t - from) / width) * 100;
  const hours: number[] = [];
  if (ticks) {
    const h = new Date(from);
    h.setMinutes(0, 0, 0);
    for (let t = h.getTime() + 3600_000; t < to; t += 3600_000) if (new Date(t).getHours() % 2 === 0) hours.push(t);
  }
  const last = spans.length - 1;
  return (
    <div className={css.laneRow}>
      {label}
      <div className={css.laneBox}>
        <div className={css.lane} style={{ height }}>
          {spans.map((s, i) => {
            const a = new Date(s.from).getTime();
            const b = Math.max(new Date(s.to).getTime(), a + 60_000);
            const tasked = s.task !== "untasked";
            const now = i === last && to - b < 10 * 60_000;
            return (
              <button
                key={i}
                type="button"
                className={`${css.block} ${now ? css.current : ""}`}
                style={{ left: pos(a) + "%", width: Math.max(pos(b) - pos(a), 0.4) + "%" }}
                title={`${clock(s.from)}–${clock(s.to)} · ${tasked ? s.task : "no task"} · ${s.turns} turns · ${money(s.cost)}`}
                onClick={() => tasked && onTask(s.task)}
              />
            );
          })}
        </div>
        {ticks && (
          <div className={css.ticks}>
            {hours.map((t) => (
              <span key={t} style={{ left: pos(t) + "%" }}>
                {new Date(t).getHours()}:00
              </span>
            ))}
          </div>
        )}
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
      <span className={css.mono}>{isToday(d.closed, p.now) ? clock(d.closed) : new Date(d.closed).toLocaleDateString([], { day: "numeric", month: "short" })}</span>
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
        <h3>Done today</h3>
        <p className={css.empty}>Reading the day…</p>
      </section>
    );
  return (
    <section className={css.section}>
      <h3>
        Done today <b className={today.length ? "" : css.zeroN}>{today.length}</b>
      </h3>
      {today.length ? shown.map(row) : <p className={css.empty}>Nothing finished yet today.</p>}
      {today.length > DONE_SHOWN && (
        <button type="button" className={css.more} aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? "Show the newest " + DONE_SHOWN : "Show all " + today.length}
        </button>
      )}
      {before.length > 0 && (
        <>
          <button type="button" className={css.more} aria-expanded={week} onClick={() => setWeek(!week)}>
            Earlier this week <b>{before.length}</b>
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
      <h3 title="What the replies would cost at API prices">Cost today</h3>
      {rows.length === 0 && <p className={css.empty}>No replies today.</p>}
      {rows.map(([task, usd]) => (
        <div key={task} className={css.costRow}>
          <span className={css.rowTitle}>{task === "untasked" ? "No task" : title(p.board!, p.people, at, task)}</span>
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
          This week <b>{money(week)}</b>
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
            {waiting > 0 && <span className={css.you}>{waiting} waiting · </span>}
            <span className={work ? "" : css.faint}>{work} at work</span>
            {dayIn(p) && (
              <>
                {" "}
                · <span className={done ? "" : css.faint}>{done} done today</span>
              </>
            )}
            {p.cost?.ready && (
              <>
                {" "}
                · <span className={usd ? "" : css.faint}>{money(usd)} today</span>
              </>
            )}
          </span>
        </header>
        <div className={css.faces}>
          {shown.map((g) => {
            const many = g.seats.length > 1;
            const b = busyOf(board, at, g.seats[0].role);
            const line = g.state === "work" || g.state === "you" ? (b?.since ? ago(b.since, p.now) : g.state === "you" ? "waits" : "at work") : g.state;
            return (
              <button key={g.role} type="button" className={css.person} onClick={() => p.go({ crew: at, seat: many ? g.role + "*" : g.role })}>
                <span className={many ? css.deckFace : ""}>
                  <Face seat={{ ...g.seats[0], role: many ? g.role : g.seats[0].role }} size={56} state={g.state} still />
                </span>
                <b>
                  {g.role}
                  {many && <em> ×{g.seats.length}</em>}
                </b>
                <span>{many ? g.state === "you" ? g.seats.filter(s => s.state === "you").length + " waiting" : g.seats.filter(s => s.state === "work").length + " at work" : line}</span>
              </button>
            );
          })}
          {off.length > 0 && (
            <button type="button" className={css.offChip} onClick={() => p.go({ crew: at })} title={"Off: " + off.map((s) => s.role).join(", ")}>
              +{off.length} off
            </button>
          )}
        </div>
      </section>
    );
  };
  if (!crews.length) return <p className={css.empty}>No crew here.</p>;
  if (p.place.org || orgs.length < 2) return <div className={css.levels}>{crews.map(crew)}</div>;
  return (
    <div className={css.levels}>
      {orgs.map((o) => (
        <div key={o} className={css.org}>
          <h2>{o || "Other"}</h2>
          {crews.filter((at) => (p.seats.find((s) => s.at === at)?.org || "") === o).map(crew)}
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
  if (!p.seats.length) return <p className={css.empty}>This crew is not on the board now.</p>;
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
    const line = b ? short(subject(b.title)) : s.state === "idle" ? "idle" + (s.since ? " since " + clock(s.since) : "") : "off";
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
          <Readout value={work} label="at work now" zero={!work} />
          <Readout value={you} label="wait on you" zero={!you} />
          <Readout value={dayIn(p) ? doneToday.length : "–"} label="done today" zero={!doneToday.length} />
          <Readout value={p.cost?.ready ? money(usd) : "–"} label="today" zero={!usd} />
        </div>
      </header>
      {disp && (
        <button type="button" className={css.routed} onClick={() => p.go({ seat: disp.dispatcher })}>
          How work is routed ›
        </button>
      )}
      <div className={css.crewTiles}>
        {on.map(tile)}
        {offOpen && off.map(tile)}
      </div>
      {(idle.length > 0 || off.length > 0) && (
        <div className={css.idleRow}>
          {idle.length > 0 && <span className={css.idleWord}>idle</span>}
          {idle.map((s) => (
            <button key={s.role} type="button" className={css.idleSeat} onClick={() => p.go({ seat: s.role })} title={s.since ? "idle since " + clock(s.since) : "idle"}>
              <Face seat={s} size={24} state="idle" still />
              {s.role}
            </button>
          ))}
          {off.length > 0 && !offOpen && (
            <button type="button" className={css.offChip} onClick={() => setOffOpen(true)} title={"Off: " + off.map((s) => s.role).join(", ")}>
              +{off.length} off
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
  const card: Card | undefined = b?.card ? p.board!.cards.find((c) => c.key === b.card) : undefined;
  return (
    <section className={css.section}>
      <h3>Now</h3>
      {card ? (
        <div className={css.now}>
          <CardView c={card} now={p.now} onOpen={p.onCard} />
        </div>
      ) : b ? (
        <p className={css.nowLine}>{short(subject(b.title))}</p>
      ) : (
        <p className={css.nowLine}>
          {s?.state === "off" ? "Off" : "Idle" + (s?.since ? " since " + clock(s.since) : "")}
          {done[0] && <span className={css.faint}> · last: {subject(done[0].title)}</span>}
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
        Today <b className={day.length ? "" : css.zeroN}>{day.length}</b>
      </h3>
      {day.length === 0 && <p className={css.empty}>Nothing done today.</p>}
      {day.map((x, i) => {
        const byOrder = ordered.has(x.by);
        const who = byOrder ? (
          <span
            role="link"
            tabIndex={0}
            className={css.chip}
            onClick={(e) => {
              e.stopPropagation();
              show(x.by);
            }}
            title="Show the order"
          >
            {x.by}
          </span>
        ) : null;
        return (
          <button key={i} type="button" className={`${css.step} ${open === i ? css.stepOpen : ""}`} onClick={() => setOpen(open === i ? -1 : i)} aria-expanded={open === i}>
            <span className={css.stepTime}>{clock(x.at)}</span>
            <span className={css.stepText}>{x.text}</span>
            <span className={css.stepWho}>
              {who}
              {x.cost ? <span className={css.stepCost}>{money(x.cost)}</span> : null}
            </span>
          </button>
        );
      })}
      {d.runs > 0 && (
        <p className={css.dayCost}>
          model today: {d.runs} {d.runs === 1 ? "run" : "runs"}, {money(d.cost)}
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
      <h3>Rules</h3>
      <p className={css.rulesHint}>Change a rule by telling your session.</p>
      {!d.applies && <p className={css.empty}>This dispatcher is a {d.runtime} session: it does not apply the standing orders below by itself.</p>}
      <h4 className={css.sub}>Where work goes</h4>
      {d.routes.length === 0 ? (
        <p className={css.empty}>No routes: the dispatcher picks the seat.</p>
      ) : (
        <div className={css.routes}>
          {groups.map(([g, rs]) => (
            <div key={g} className={css.routeGroup}>
              <span className={css.groupLabel}>{g}</span>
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
                  <span className={css.mono}>{r.today ? "×" + r.today + " today" : ""}</span>
                </div>
              ))}
            </div>
          ))}
          {quiet > 0 && (
            <button type="button" className={css.moreRoutes} onClick={() => setAllRoutes(!allRoutes)} aria-expanded={allRoutes}>
              {allRoutes ? "Fold the routes with no hits today" : (groups.length ? quiet + " more routes" : quiet + " routes") + ", no hits today"}
            </button>
          )}
        </div>
      )}
      <h4 className={css.sub}>Standing orders</h4>
      {d.orders.length === 0 ? (
        <p className={css.empty}>None yet: the model decides every line.</p>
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
              <span className={css.mono}>×{o.week} this week</span>
            </div>
          );
        })
      )}
      {d.notes.length > 0 && (
        <>
          <h4 className={css.sub}>Your notes</h4>
          {d.notes.map((n, i) => (
            <p key={i} className={css.note} title={d.notes_said?.[i] || undefined}>
              {n}
            </p>
          ))}
        </>
      )}
      <p className={css.limits}>
        asks to you <b>{d.asks_today}</b> of {d.limits.owner} today · nudges <b>{d.nudged}</b> of {d.limits.nudges} per {d.limits.window}
      </p>
    </section>
  );

  return (
    <div className={`${css.page} ${css.dispPage}`}>
      <Head
        face={<Face seat={s || { role }} size={72} state={s?.state} breath still />}
        name={role}
        line={stateLine(s, busyOf(p.board!, at, role), p.now)}
        sub={[s?.crew || at, nodeOf(p.board!, at), d.runtime === "pass" ? "built-in dispatcher" : d.runtime, d.dispatches].filter(Boolean).join(" · ")}
        readouts={
          <>
            <Readout value={money(d.cost)} label="today" zero={!d.cost} />
            <Readout value={day.length} label="steps today" zero={!day.length} />
            <div className={css.split}>
              <i aria-hidden="true">
                <b style={{ width: (day.length ? (d.by_order / day.length) * 100 : 0) + "%" }} />
              </i>
              <span>
                {d.by_order} by order · {d.by_model} by model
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
  const card: Card | undefined = b?.card ? board.cards.find((c) => c.key === b.card) : undefined;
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
            <Readout value={dayIn(p) || p.cost?.ready ? money(usd) : "–"} label="spent today" zero={!usd} />
            <Readout value={dayIn(p) ? doneToday : "–"} label="done today" zero={!doneToday} />
            <Readout value={me ? hm(me.active) : "–"} label="at work today" zero={!me?.active} />
          </>
        }
      />
      <section className={css.section}>
        <h3>Now</h3>
        {card ? (
          <div className={css.now}>
            <CardView c={card} now={p.now} onOpen={p.onCard} />
          </div>
        ) : b ? (
          <p className={css.nowLine}>{short(subject(b.title))}</p>
        ) : (
          <p className={css.nowLine}>
            {s?.state === "off" ? "Off" : "Idle" + (s?.since ? " since " + clock(s.since) : "")}
            {done[0] && <span className={css.faint}> · last: {subject(done[0].title)}</span>}
          </p>
        )}
      </section>
      <section className={css.section}>
        <h3>Today</h3>
        {me?.lane.length ? (
          <Lane spans={me.lane} from={from} to={to} height={10} ticks onTask={(t) => openTask(p, at, t)} />
        ) : (
          <p className={css.empty}>{!dayIn(p) ? "Reading the day…" : me ? "No replies today." : "This crew's machine does not send its day yet."}</p>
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
  if (!seats.length) return <p className={css.empty}>This family is not on the board now.</p>;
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
        line={said(session, <span className={work ? css.work : css.faint}>{work ? work + " at work" : "none at work"}</span>)}
        sub={[seats[0].crew, nodeOf(board, at)].join(" · ")}
        actions={seats[0] && copyOf(seats[0].role) === 0 && <SessionRow seat={seats[0]} session={session} family remote={remote(board, seats[0].at)} />}
        readouts={
          <>
            <Readout value={dayIn(p) || p.cost?.ready ? money(usd) : "–"} label="spent today" zero={!usd} />
            <Readout value={dayIn(p) ? doneToday : "–"} label="done today" zero={!doneToday} />
            <Readout value={dayIn(p) ? hm(active) : "–"} label="at work today" zero={!active} />
          </>
        }
      />
      <section className={css.section}>
        <h3>Now</h3>
        {seats.map((s) => {
          const b = busyOf(board, at, s.role);
          return (
            <button key={s.role} type="button" className={css.row} onClick={() => p.go({ seat: s.role })}>
              <Face seat={s} size={20} state={s.state} still />
              <span className={css.rowRole}>{s.role}</span>
              <span className={css.rowTitle}>{b ? short(subject(b.title)) : s.state === "off" ? "off" : "idle"}</span>
              <span className={css.mono}>{b?.since ? ago(b.since, p.now) : s.since ? ago(s.since, p.now) : ""}</span>
            </button>
          );
        })}
      </section>
      <section className={css.section}>
        <h3>Today</h3>
        {persons.some((x) => x?.lane.length) ? (
          seats.map((s, i) =>
            persons[i]?.lane.length ? (
              <Lane
                key={s.role}
                spans={persons[i]!.lane}
                from={from}
                to={to}
                height={10}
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
          <p className={css.empty}>{dayIn(p) ? "No replies today." : "Reading the day…"}</p>
        )}
      </section>
      <DoneRows p={p} done={done} copies />
      <CostRows p={p} at={at} persons={persons} />
    </div>
  );
}
