// A work's page, in the owner's plain text (zmina plain) where it is made: what he gets, what is going on now, what it
// asks of him (answered here), the done check as a list ticked as steps meet it, the works it is made of (a part opens in
// place under its row, a branch of a tree), what was done, the links handed over. The roles' own text, every step with its
// handoff, is folded under "For the roles". The totals stand in the head.
import { lang, tr } from "../i18n";
import { useCallback, useEffect, useRef, useState } from "react";
import { errText, get, post } from "../api";
import { clock, crewLine, money, took, when } from "../format";
import type { Card, Need, Part, Step, WorkPage } from "../types";
import { away, Head, Person, roleOf } from "./Drawer";
import css from "./Drawer.module.css";
import { Question } from "./Question";
import { Loading } from "./Loading";
import { MoreContext } from "./MoreContext";
import { partCard, tellPart } from "../screen";
import { Mark, type MarkKind } from "./Mark";
import { Face, useSeat } from "./Face";
import w from "./WorkPanel.module.css";

const STATE_WORDS: Record<string, string> = { going: "going", waiting: "waiting", done: "done", dropped: "dropped" };
const HANDOFF_WORDS: Record<string, string> = {
  summary: "Summary",
  done: "Done",
  remaining: "Left",
  open_questions: "Open questions",
  artifacts: "Result is in",
  next_step: "Next",
};

export function WorkPanel({ card: c, self, onClose, onAsk }: { onAsk: () => void; card: Card; self: string; onClose: () => void }) {
  const [round, setRound] = useState(0);
  const { page, failed } = useWork(c.at, c.id || "", round, JSON.stringify([c.column, c.now, c.need_id, c.impact?.revision]));
  const reload = useCallback(() => setRound((r) => r + 1), []);
  const st = page?.status;
  const role = roleOf(c);
  return (
    <>
      <Head
        small={c.id || tr("work")}
        title={page?.plain?.gets || page?.work.title || c.title}
        person={role && <Person card={c} role={role} self={self} />}
        meta={
          <>
            {st && <span className={`${w.state} ${w[st.state] || ""}`}>{tr(STATE_WORDS[st.state] || st.state)}</span>}
            {!role && <span>{crewLine(c.org, c.crew)}</span>}
            {!role && away(c, self) && <span>{away(c, self)}</span>}
            {page && <span className={w.headTot}>{total(page)}</span>}
          </>
        }
        onAsk={onAsk}
        onClose={onClose}
      />
      <div className={css.body}>
        {c.asks && <Question asks={c.asks} />}
        {failed ? (
          <p className={css.wait}>{tr("Could not read it")} · {failed}</p>
        ) : !page ? (
          <Loading />
        ) : (
          <WorkBody page={page} reload={reload} />
        )}
      </div>
    </>
  );
}

// useWork reads a work's page; round asks again.
function useWork(at: string, id: string, round = 0, progress = "") {
  const [page, setPage] = useState<WorkPage | null>(null);
  const [failed, setFailed] = useState("");
  useEffect(() => {
    let gone = false;
    setFailed("");
    get<WorkPage>("api/work", { crew: at, id }).then(
      (p) => !gone && setPage(p),
      (e) => !gone && setFailed(errText(e)),
    );
    return () => {
      gone = true;
    };
  }, [at, id, round, progress]);
  return { page, failed };
}

function stepCount(count: number) {
  if (lang === "ru") {
    const forms = new Intl.PluralRules("ru").select(count);
    return count + " " + (forms === "one" ? "шаг" : forms === "few" ? "шага" : "шагов");
  }
  return count + (count === 1 ? " step" : " steps");
}

// total is a work's totals with its parts: 9 steps · 34m · $21.75.
function total(p: WorkPage) {
  const elapsed = p.work.created && p.work.closed ? (Date.parse(p.work.closed.at) - Date.parse(p.work.created)) / 1000 : NaN;
  const time = elapsed >= 0 ? took(Math.round(elapsed)) + " " + tr("elapsed") : took(p.totals.took);
  return [stepCount(p.totals.steps), time, p.totals.cost ? money(p.totals.cost) : tr("cost not known")].join(" · ");
}

// WorkBody is a work's page under its head.
function WorkBody({ page, reload, part }: { page: WorkPage; reload: () => void; part?: boolean }) {
  const [receipt, setReceipt] = useState("");
  const st = page.status;
  const pl = page.plain;
  const met = new Set(page.met || []);
  // Every step that has ended is said, its own plain line where it has one, else what kind of step it was and its title.
  const legs = legsOf(page.steps);
  const closed = page.work.closed;
  const current = page.steps.findLast(isOpen);
  const title = pl?.gets || page.work.title;
  const waits = st.waits_on && !(st.waits_on === "owner" && page.needs.length);
  const now = current?.plain?.now || (!st.waits_on && st.now) || current?.title;
  const dependency = st.waits_on === "delivery" ? st.waits_what || st.now : st.now || st.waits_on;
  const next = (current || page.steps.at(-1))?.handoff?.next_step;
  const answered = (message: string) => {
    setReceipt(message);
    reload();
  };
  return (
    <>
      {receipt && <p className={w.receipt} role="status">{receipt}</p>}
      {!closed && now !== title && (!waits || now !== dependency) && <Said name={tr("Now")} text={now} />}
      {!closed && waits && <Said name={tr(st.waits_on === "delivery" ? "Delivery" : "Waiting on")} text={dependency} />}
      {!closed && !st.waits_on && next !== now && next !== title && <Said name={tr("Next step")} text={next} />}
      {closed && (
        <Said name={tr("Closed")} text={tr(closed.state === "done" ? "Done" : "Dropped") + " " + when(closed.at) + (closed.note ? " — " + closed.note : "")} />
      )}
      {!!closed?.proof?.length && (
        <Said name={tr("Delivery evidence")} text={closed.proof.map((row) => {
          const result = row.revision ? tr("result") + " " + row.revision.slice(0, 12) : "";
          const merge = row.commit ? [row.into, row.commit.slice(0, 12)].filter(Boolean).join(" ") : "";
          const review = row.review_of ? [row.verdict, tr("review of"), row.review_of].filter(Boolean).join(" ") : "";
          return [row.task, review, result, merge].filter(Boolean).join(" · ");
        }).join("\n")} />
      )}
      {page.needs.length > 0 && (
        <section className={`${css.sec} ${css.need}`}>
          <h3>{tr("From you")}</h3>
          {page.needs.map((n) => (
            <NeedBox key={JSON.stringify([n.id, n.text, n.rec, n.options])} n={n} crew={page.crew} reload={answered} />
          ))}
        </section>
      )}
      {!!pl?.checks?.length && (
        <section className={css.sec}>
          <h3>
            {tr("Done when")} ({met.size}/{pl.checks.length})
          </h3>
          <ul className={w.checks}>
            {pl.checks.map((c, i) => (
              <li key={i} className={met.has(i) ? w.met : ""}>
                <span className={w.tick} aria-label={tr(met.has(i) ? "met" : "not yet")}>
                  {met.has(i) ? "✓" : ""}
                </span>
                {c.plain}
              </li>
            ))}
          </ul>
          {pl.unclear && <p className={w.unclear}>{pl.unclear}</p>}
        </section>
      )}
      {page.parts.length > 0 && (
        <section className={css.sec}>
          <h3>
            {tr("Made of")} ({st.parts_done}/{st.parts} {tr("done")})
          </h3>
          <div className={w.parts}>
            {page.parts.map((q) => (
              <PartRow key={q.id} p={q} crew={page.crew} />
            ))}
          </div>
        </section>
      )}
      {(page.links?.length > 0 || !!page.work.out?.length) && (
        <section className={css.sec}>
          <h3>{tr("Result")}</h3>
          {page.links?.length > 0 && (
            <ul className={w.links}>
              {page.links.map((l) => (
                <li key={l}>
                  <a href={l} target="_blank" rel="noopener">
                    {shortLink(l)}
                  </a>
                </li>
              ))}
            </ul>
          )}
          {!!page.work.out?.length && (
            <ul className={w.out}>
              {page.work.out.map((o, i) => (
                <li key={i}>
                  <span className={w.when}>{when(o.at)}</span>
                  <span>
                    {o.what} → {o.to}
                  </span>
                  <span className={w.yesBy}>{tr("your yes")}{o.answer ? ": " + o.answer : ""}</span>
                </li>
              ))}
            </ul>
          )}
        </section>
      )}
      {page.steps.length > 0 && (
        <details className={w.more}>
          <summary>{tr("Work history")} <span>{stepCount(page.steps.length)}</span></summary>
          <Cast steps={page.steps} at={page.crew} />
          {legs.length > 0 && (
            <section className={css.sec}>
              <h3>{tr("Done so far")}</h3>
              <div className={w.legs}>
                {legs.map((l) => <Leg key={l.id} leg={l} at={page.crew} />)}
              </div>
            </section>
          )}
        </details>
      )}
      <details className={w.more}>
        <summary>
          {tr("For the roles")}
          {part && <span className={w.moreTot}>{total(page)}</span>}
        </summary>
        <dl className={w.roles}>
          {(
            [
              ["Title", title !== page.work.title ? page.work.title : ""],
              ["Why", page.work.why],
              ["Done when", page.work.done_when],
              ["Now line", page.status.now],
            ] as [string, string | undefined][]
          )
            .filter(([, v]) => v)
            .map(([k, v]) => (
              <div key={k} className={w.handRow}>
                <dt>{tr(k)}</dt>
                <dd>{v}</dd>
              </div>
            ))}
          {!!pl?.checks?.length && (
            <div className={w.handRow}>
              <dt>{tr("Line by line")}</dt>
              <dd>
                <ol className={w.ears}>
                  {pl.checks.map((c, i) => (
                    <li key={i}>
                      {c.ears}
                      {c.how && <span className={w.how}> — {c.how}</span>}
                    </li>
                  ))}
                </ol>
              </dd>
            </div>
          )}
        </dl>
        {!!page.work.trees?.length && (
          <section className={css.sec}>
            <h3>{tr("Branches")}</h3>
            <ul className={w.out}>
              {page.work.trees.map((t) => (
                <li key={t.task + " " + t.branch}>
                  <span className={w.when}>{t.task}</span>
                  <span>
                    {t.branch} {t.state}
                  </span>
                  <span className={w.yesBy}>{t.why}</span>
                </li>
              ))}
            </ul>
          </section>
        )}
        {page.steps.length ? (
          <ol className={w.steps}>
            {page.steps.map((x, i) => (
              <StepRow key={i} st={x} />
            ))}
          </ol>
        ) : (
          <p className={css.wait}>{tr("No step yet.")}</p>
        )}
      </details>
    </>
  );
}

// shortLink is an address without its scheme, cut to its first 70 characters.
function shortLink(l: string): string {
  const s = l.replace(/^https?:\/\//, "");
  return s.length > 70 ? s.slice(0, 69) + "…" : s;
}

// An actionable check is completed. A quiet result is only acknowledged.
export function NeedBox({ n, crew, reload, bare }: { n: Need; crew: string; reload: (receipt: string) => void; bare?: boolean }) {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState("");
  const [reply, setReply] = useState(false);
  const pending = useRef(false);
  const check = n.kind === "check";
  const recommended = n.plain?.rec || n.rec;
  const options = n.options || [];
  const labels = n.plain?.options?.length === options.length ? n.plain.options : options;
  // Labels can be rewritten or repeated. Bind the recommendation to its original option only.
  const matching = options.findIndex(o => o === n.rec);
  const choices = options.map((value, i) => ({ value, label: labels[i] || value, i }))
    .sort((a, b) => Number(b.i === matching) - Number(a.i === matching));
  const send = async (action: "yes" | "answer" | "done", answer = "", label = answer) => {
    if (pending.current) return;
    pending.current = true;
    setBusy(true);
    setSaid(tr("sending…"));
    try {
      await post("api/todo", { crew, id: n.id, action, text: action === "yes" ? n.rec : answer });
    } catch (e) {
      setSaid(tr("not sent") + " · " + errText(e));
      pending.current = false;
      setBusy(false);
      return;
    }
    const verb = action === "done" ? (n.quiet ? "Marked as seen" : "Marked done") : "Answered";
    const receipt = [tr(verb), n.id, label].filter(Boolean).join(" · ");
    setSaid(receipt);
    reload(receipt);
  };
  const answer = () => text.trim() && send("answer", text.trim());
  if (n.quiet && check) return (
    <div className={bare ? w.inlineNeed : w.need}>
      <p className={w.needX}>{n.text}</p>
      <div className={w.needA}>
        <button type="button" disabled={busy} onClick={() => send("done")}>{tr("Mark as seen")}</button>
        <span className={w.needS} role="status">{said}</span>
      </div>
    </div>
  );
  return (
    <div className={bare ? w.inlineNeed : w.need}>
      {!bare && <p className={w.needT}>{n.plain?.question || n.title || n.text}</p>}
      {recommended && matching < 0 && <p className={w.needR}>{tr("Recommended")} · {recommended}</p>}
      {n.reason && n.reason !== recommended && <p className={w.needX}>{n.reason}</p>}
      <div className={w.needA}>
        {check && (
          <button type="button" className={w.primary} disabled={busy} onClick={() => send("done")}>{tr("Mark done")}</button>
        )}
        {n.rec && matching < 0 && (
          <button type="button" className={w.yes} disabled={busy} onClick={() => send("yes", "", recommended)}>
            {tr("Accept recommendation")}
          </button>
        )}
        {!check && !n.rec && !options.length && n.kind === "decision" && (
          <>
            <button type="button" className={w.yes} disabled={busy} onClick={() => send("answer", "yes", tr("yes"))}>{tr("Answer yes")}</button>
            <button type="button" disabled={busy} onClick={() => send("answer", "no", tr("no"))}>{tr("Answer no")}</button>
          </>
        )}
        {choices.map(({ value, label, i }) => (
          <button key={i} type="button" className={i === matching ? w.yes : ""} disabled={busy} title={value}
            onClick={() => i === matching ? send("yes", "", label) : send("answer", value, label)}>
            {label}{i === matching ? " · " + tr("recommended") : ""}
          </button>
        ))}
        {(check || n.rec || options.length > 0) && !reply ? (
          <button type="button" disabled={busy} onClick={() => setReply(true)}>{tr(check ? "Reply" : "Other answer")}</button>
        ) : <>
        <input
          className={w.ans}
          type="text"
          autoFocus={reply}
          placeholder={tr("Your answer")}
          aria-label={tr("Your answer")}
          value={text}
          disabled={busy}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && !e.nativeEvent.isComposing && answer()}
        />
        <button type="button" disabled={busy || !text.trim()} onClick={answer}>
          {tr("Answer")}
        </button>
        </>}
        <span className={w.needS} role="status">{said}</span>
      </div>
      {(n.plain?.question || (!bare && n.title && n.text && n.text !== n.title)) && (
        <details className={w.needMore}>
          <summary>{tr("as the role wrote it")}</summary>
          <p className={w.needX}>{[n.title, n.note || n.text].filter(Boolean).join("\n\n")}</p>
        </details>
      )}
      <MoreContext key={n.id} at={crew} id={n.id} />
    </div>
  );
}

// Said is a short section of the page: its name as a heading, then the text, like every other section.
function Said({ name, text }: { name: string; text?: string }) {
  if (!text) return null;
  return (
    <section className={css.sec}>
      <h3>{name}</h3>
      <p className={w.said}>{text}</p>
    </section>
  );
}

// A leg is one piece of the work and its route between roles: the step that made it, then every step that looked at it
// (a review, a send-back, the round after a fix), in the order they began. The work's own step, the one its owner holds
// open for the whole work, is no leg: it is in who worked on it.
interface Leg {
  id: string;
  steps: Step[];
  did: string;
  from: string;
  to?: string;
  cost: number;
}

const idOf = (x: Step) => (x.plain as { id?: string } | undefined)?.id || "";
const isOpen = (x: Step) => x.state === "open" || x.state === "waiting";
// verdictOf is what a step that looked at a piece said of it; a step that made something says nothing.
const verdictOf = (x: Step) => x.verdict || x.handoff?.verdict || "";

function legsOf(steps: Step[]): Leg[] {
  const sorted = [...steps].sort((a, b) => a.start.localeCompare(b.start));
  const ids = new Set(sorted.map(idOf).filter(Boolean));
  const legs = new Map<string, Leg>();
  for (const x of sorted) {
    const own = idOf(x);
    const of = (x.title.match(/T-\d+/g) || []).find((t) => t !== own && ids.has(t) && legs.has(t));
    const leg = of ? legs.get(of)! : undefined;
    if (leg) {
      leg.steps.push(x);
    } else {
      if (isOpen(x) && sorted.indexOf(x) === 0 && sorted.length > 1) continue;
      legs.set(own || x.start + x.role, { id: own || x.start + x.role, steps: [x], did: "", from: x.start, cost: 0 });
    }
  }
  const out = [...legs.values()];
  for (const l of out) {
    const made = l.steps[0];
    l.did = made.plain?.did || (isOpen(made) ? made.plain?.now : "") || made.handoff?.summary || made.title;
    l.cost = l.steps.reduce((n, x) => n + (x.cost || 0), 0);
    l.to = l.steps.some(isOpen) ? undefined : l.steps.map((x) => x.end || x.start).sort().pop();
  }
  return out;
}

// Leg is a card: the route's faces with what each look said, when it ran and what it cost, then what was made.
function Leg({ leg, at }: { leg: Leg; at: string }) {
  const [open, setOpen] = useState(false);
  const going = !leg.to;
  return (
    <div className={`${w.leg} ${going ? w.legGoing : ""}`}>
      <div className={w.legTop}>
        <span className={w.route}>
          {leg.steps.map((x, i) => {
            const v = verdictOf(x);
            return (
              <span key={i} className={w.hop}>
                {i > 0 && <span className={w.arrow}>→</span>}
                <span className={w.hopWho} title={x.role + (v ? " · " + v : "") + (x.plain?.did ? " — " + x.plain.did : "")}>
                  <StepFace at={at} role={x.role} now={isOpen(x)} />
                  {v === "accept" && <span className={w.ok} aria-label={tr("accepted")}>✓</span>}
                  {v === "reject" && <span className={w.back} aria-label={tr("sent back")}>↩</span>}
                </span>
              </span>
            );
          })}
        </span>
        <span className={w.legWhen}>
          {going ? tr("now") : clock(leg.to!)}
          {leg.cost > 0 && " · " + money(leg.cost)}
        </span>
      </div>
      <button type="button" className={`${w.legDid} ${open ? w.legAll : ""}`} aria-expanded={open} onClick={() => setOpen(!open)}>
        {leg.did}
      </button>
    </div>
  );
}

// usePastSeat is a role as history shows it: the board's seat when it is there, else its role's face, the copy number read
// from dev#2 or dev2 alike. History has no live state; live is the seat's state now, for a step that is going now.
function usePastSeat(at: string, role: string) {
  const copy = /^(.*?)#?(\d+)$/.exec(role);
  const named = copy ? copy[1] + "#" + copy[2] : role;
  const own = useSeat(at, role);
  const same = useSeat(at, named);
  const base = useSeat(at, copy ? copy[1] : role);
  const seat = own || same;
  return { at, role: seat || base ? named : role, face: seat?.face || base?.face, live: seat?.state };
}

// StepFace is the face of the role that did a step. Only a step going now shows its seat's live ring.
function StepFace({ at, role, now }: { at: string; role: string; now: boolean }) {
  const seat = usePastSeat(at, role);
  return <Face seat={seat} size={24} state={now ? seat.live : undefined} />;
}

// StepWho is the role that did a step, as a person: its face and name.
function StepWho({ at, role }: { at: string; role: string }) {
  const seat = usePastSeat(at, role);
  return (
    <span className={w.who}>
      <Face seat={seat} size={20} />
      <span className={w.whoName}>{role}</span>
    </span>
  );
}

// Cast is who worked on the work, as a timeline: each role once, in the order it first stepped in, its steps drawn on
// one clock from the work's first step to now (or its last end), then its steps, time and cost.
function Cast({ steps, at }: { steps: Step[]; at: string }) {
  const now = new Date().toISOString();
  const by = new Map<string, { n: number; took: number; cost: number; first: string; spans: { from: string; to: string; open: boolean }[] }>();
  for (const x of steps) {
    const r = by.get(x.role) || { n: 0, took: 0, cost: 0, first: x.start, spans: [] };
    r.n++;
    r.took += x.took || 0;
    r.cost += x.cost || 0;
    if (x.start < r.first) r.first = x.start;
    r.spans.push({ from: x.start, to: x.end || now, open: isOpen(x) });
    by.set(x.role, r);
  }
  const rows = [...by].sort((a, b) => a[1].first.localeCompare(b[1].first));
  // The clock is read as numbers: the steps' times and now are not written alike, so their strings do not compare.
  const t0 = Math.min(...steps.map((x) => Date.parse(x.start)));
  const t1 = Math.max(t0 + 60e3, ...steps.map((x) => Date.parse(x.end || now)));
  const pos = (t: string) => Math.min(100, Math.max(0, ((Date.parse(t) - t0) / (t1 - t0)) * 100));
  // Ticks fall on round clock times: the first of 15m, 30m, 1h, 2h that gives six or fewer over the span.
  const every = [15, 30, 60, 120].map((m) => m * 60e3).find((d) => Math.floor(t1 / d) - Math.ceil(t0 / d) + 1 <= 6) || 240 * 60e3;
  const ticks: { f: number; at: string }[] = [];
  for (let t = Math.ceil(t0 / every) * every; t <= t1; t += every) ticks.push({ f: (t - t0) / (t1 - t0), at: new Date(t).toISOString() });
  return (
    <section className={css.sec}>
      <h3>{tr("Who worked on it")}</h3>
      <div className={w.cast}>
        {rows.map(([role, r]) => (
          <div key={role} className={w.castOne}>
            <StepWho at={at} role={role} />
            <span className={w.track}>
              {r.spans.map((x, i) => (
                <i
                  key={i}
                  className={x.open ? w.spanOpen : w.span}
                  style={{ left: pos(x.from) + "%", width: Math.min(Math.max(pos(x.to) - pos(x.from), 0.6), 100 - pos(x.from)) + "%" }}
                  title={clock(x.from) + "–" + (x.open ? tr("now") : clock(x.to))}
                />
              ))}
            </span>
            <span className={w.castNum}>{stepCount(r.n)}</span>
            <span className={w.castNum}>{r.took > 0 ? took(r.took) : ""}</span>
            <span className={w.castNum}>{r.cost > 0 ? money(r.cost) : ""}</span>
            <span className={w.castLine}>
              {stepCount(r.n)}
              {r.took > 0 && " · " + took(r.took)}
              {r.cost > 0 && " · " + money(r.cost)}
            </span>
          </div>
        ))}
        <span className={w.axisGap} />
        <span className={w.axis}>
          {ticks.map((k) => (
            <b key={k.f} style={{ left: k.f * 100 + "%" }}>
              {clock(k.at)}
            </b>
          ))}
        </span>
      </div>
    </section>
  );
}

const partMark = (p: Part): MarkKind =>
  p.status.state === "done" ? "done" : p.status.state === "waiting" ? (p.status.waits_on === "owner" ? "you" : "queue") : "work";

function PartRow({ p, crew }: { p: Part; crew: string }) {
  const [open, setOpen] = useState(false);
  // An open part is told to the session with the open work.
  const said = open ? JSON.stringify(partCard(p, crew)) : "";
  useEffect(() => {
    if (!said) return;
    tellPart(p.id, JSON.parse(said));
    return () => tellPart(p.id);
  }, [p.id, said]);
  const n = p.status.steps + p.status.parts;
  return (
    <div className={open ? w.branch : ""}>
      <button type="button" className={`${w.part} ${open ? w.partOpen : ""}`} aria-expanded={open} onClick={() => setOpen(!open)}>
        <span className={w.caret} aria-hidden="true">
          {open ? "▾" : "▸"}
        </span>
        <Mark kind={partMark(p)} className={w.partMark} />
        <span className={w.partT}>{p.gets || p.title}</span>
        <span className={w.partN}>{p.status.state === "done" ? tr("done") : p.now_plain || p.status.now || ""}</span>
        <span className={w.partM}>
          {n ? p.status.steps_done + p.status.parts_done + "/" + n : ""}
          {p.totals?.cost ? " · " + money(p.totals.cost) : ""}
        </span>
      </button>
      {open && <PartPage at={p.crew || crew} id={p.id} />}
      {!open && !!p.parts?.length && (
        <div className={w.kids}>
          {p.parts.map((k) => (
            <PartRow key={k.id} p={k} crew={p.crew || crew} />
          ))}
        </div>
      )}
    </div>
  );
}

// PartPage is a part's own page, open under its row.
function PartPage({ at, id }: { at: string; id: string }) {
  const [round, setRound] = useState(0);
  const { page, failed } = useWork(at, id, round);
  return (
    <div className={w.kidPage}>
      {failed ? (
        <p className={css.wait}>{tr("Could not read it")} · {failed}</p>
      ) : !page ? (
        <Loading />
      ) : (
        <WorkBody page={page} reload={() => setRound((r) => r + 1)} part />
      )}
    </div>
  );
}

// StepRow is one step on one line (when, who, what, how long, what it cost); it opens to what it handed over.
function StepRow({ st }: { st: Step }) {
  const kind =
    st.kind === "review" ? tr("review") + (st.verdict ? " · " + tr(st.verdict === "accept" ? "ok" : "back") : "") : st.kind === "verify" ? tr("check of a review") : "";
  const end = st.end ? " – " + (new Date(st.end).toDateString() === new Date(st.start).toDateString() ? clock(st.end) : when(st.end)) : " – " + tr("now");
  const h = st.handoff;
  const keys = h ? (st.keys?.length ? st.keys : Object.keys(h)).filter((k) => (h[k] || "").trim()) : [];
  const note = (st.state === "open" || st.state === "waiting") && st.note ? st.note : "";
  const line = (
    <div className={w.stepH}>
      <span className={w.when}>{when(st.start) + end}</span>
      <span className={w.role}>{st.role}</span>
      <span className={w.stepT}>{(kind ? kind + " · " : "") + (st.plain?.did || st.plain?.now || st.title)}</span>
      <span className={w.when}>{took(st.took)}</span>
      <span className={w.cost}>{st.cost ? money(st.cost) : ""}</span>
    </div>
  );
  const cls = `${w.step} ${st.kind === "review" ? w.review : ""} ${w["s-" + st.state] || ""}`;
  if (!keys.length && !note && !st.plain) return <li className={cls}>{line}</li>;
  return (
    <li className={cls}>
      <details>
        <summary>{line}</summary>
        {(st.plain?.did || st.plain?.now) && <p className={w.stepN}>{st.title}</p>}
        {keys.length > 0 ? (
          <dl className={w.hand}>
            {keys.map((k) => (
              <div key={k} className={w.handRow}>
                <dt>{HANDOFF_WORDS[k] ? tr(HANDOFF_WORDS[k]) : k.replace(/_/g, " ")}</dt>
                <dd>{h![k]}</dd>
              </div>
            ))}
          </dl>
        ) : (
          <p className={w.stepN}>{note}</p>
        )}
      </details>
    </li>
  );
}
