// A work's page: what changes and why, the done check, what happens now and what it asks of the owner (answered here),
// the works it is made of, every step in order (when, who, how long, what it cost, what it handed over), totals. A part
// opens in place; the way back is the line over the title.
import { useCallback, useEffect, useState } from "react";
import { errText, get, post } from "../api";
import { clock, crewLine, money, took, when } from "../format";
import type { Card, Need, Part, Step, WorkPage } from "../types";
import { away, Head } from "./Drawer";
import css from "./Drawer.module.css";
import { Explain, Row } from "./Explain";
import { Mark, type MarkKind } from "./Mark";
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

export function WorkPanel({ card, self, onClose }: { card: Card; self: string; onClose: () => void }) {
  // trail is the works opened here before the one shown, for the way back.
  const [trail, setTrail] = useState<Card[]>([]);
  const [c, setC] = useState(card);
  const [page, setPage] = useState<WorkPage | null>(null);
  const [failed, setFailed] = useState("");
  const [round, setRound] = useState(0);
  const [plain, setPlain] = useState(false);

  useEffect(() => {
    let gone = false;
    setFailed("");
    get<WorkPage>("api/work", { crew: c.at, id: c.id || "" }).then(
      (p) => !gone && setPage(p),
      (e) => !gone && setFailed(errText(e)),
    );
    return () => {
      gone = true;
    };
  }, [c.at, c.id, round]);
  const reload = useCallback(() => setRound((r) => r + 1), []);

  const show = (next: Card, back: Card[]) => {
    setPage(null);
    setPlain(false);
    setTrail(back);
    setC(next);
  };
  const openPart = (q: Part) => {
    const at = q.crew || page!.crew;
    show({ key: at + "/" + q.id, at, id: q.id, kind: "work", column: c.column, title: q.title, org: c.org, crew: c.crew, node: c.node }, [...trail, c]);
  };
  const back = trail.length ? trail[trail.length - 1] : null;

  const st = page?.status;
  return (
    <>
      <Head
        small={
          back ? (
            <button type="button" className={w.back} onClick={() => show(back, trail.slice(0, -1))}>
              ← {back.title}
            </button>
          ) : (
            "work"
          )
        }
        title={page?.work.title || c.title}
        meta={
          <>
            {st && <span className={`${w.state} ${w[st.state] || ""}`}>{STATE_WORDS[st.state] || st.state}</span>}
            <span>{crewLine(c.org, c.crew)}</span>
            {away(c, self) && <span>{away(c, self)}</span>}
          </>
        }
        onClose={onClose}
      />
      <div className={css.body}>
        {failed ? (
          <p className={css.wait}>Could not read it: {failed}</p>
        ) : !page || !st ? (
          <p className={css.wait}>reading…</p>
        ) : (
          <>
            <div className={css.plain}>
              <Row name="Why" text={page.work.why} />
              <Row name="Done when" text={page.work.done_when} />
              <Row
                name="Now"
                text={st.now + (st.state === "waiting" && st.waits_on && st.waits_on !== "owner" ? " (waits on " + (st.waits_what || st.waits_on) + ")" : "")}
              />
              {page.work.closed && (
                <Row
                  name="Closed"
                  text={(page.work.closed.state === "done" ? "done" : "dropped") + " " + when(page.work.closed.at) + (page.work.closed.note ? " — " + page.work.closed.note : "")}
                />
              )}
            </div>
            {page.needs.length > 0 && (
              <section className={`${css.sec} ${css.need}`}>
                <h3>From you</h3>
                {page.needs.map((n) => (
                  <NeedBox key={n.id} n={n} crew={page.crew} reload={reload} />
                ))}
              </section>
            )}
            {plain ? (
              <Explain card={c} />
            ) : (
              <div className={css.foot}>
                <button type="button" className={css.again} onClick={() => setPlain(true)}>
                  Explain plainly
                </button>
              </div>
            )}
            {!!page.work.out?.length && (
              <section className={css.sec}>
                <h3>Went out</h3>
                <ul className={w.out}>
                  {page.work.out.map((o, i) => (
                    <li key={i}>
                      <span className={w.when}>{when(o.at)}</span>
                      <span>
                        {o.what} → {o.to}
                      </span>
                      <span className={w.yesBy}>your yes{o.answer ? ": " + o.answer : ""}</span>
                    </li>
                  ))}
                </ul>
              </section>
            )}
            {!!page.work.trees?.length && (
              <section className={css.sec}>
                <h3>Branches</h3>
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
            {page.parts.length > 0 && (
              <section className={css.sec}>
                <h3>
                  Made of ({st.parts_done}/{st.parts} done)
                </h3>
                <div className={w.parts}>
                  {page.parts.map((q) => (
                    <PartRow key={q.id} p={q} open={openPart} />
                  ))}
                </div>
              </section>
            )}
            <section className={css.sec}>
              <h3>
                Steps ({st.steps_done}/{st.steps} done)
              </h3>
              {page.steps.length ? (
                <ol className={w.steps}>
                  {page.steps.map((x, i) => (
                    <StepRow key={i} st={x} />
                  ))}
                </ol>
              ) : (
                <p className={css.wait}>No step yet.</p>
              )}
            </section>
            <section className={`${css.sec} ${w.tot}`}>
              <h3>Total{page.parts.length ? " with its parts" : ""}</h3>
              <p>{[page.totals.steps + " steps", took(page.totals.took), page.totals.cost ? money(page.totals.cost) : "cost not known"].join(" · ")}</p>
              {page.parts.length > 0 && page.own.steps > 0 && (
                <p className={w.own}>
                  its own steps: {[page.own.steps, took(page.own.took), page.own.cost ? money(page.own.cost) : ""].filter(Boolean).join(" · ")}
                </p>
              )}
            </section>
          </>
        )}
      </div>
    </>
  );
}

// NeedBox is one thing the work asks of the owner, with the answers it can take: the recommended one, the offered ones,
// or his own words.
function NeedBox({ n, crew, reload }: { n: Need; crew: string; reload: () => void }) {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState("");
  const send = async (action: "yes" | "answer", answer = "") => {
    setBusy(true);
    setSaid("sending…");
    try {
      await post("api/todo", { crew, id: n.id, action, text: answer });
      setSaid("sent");
      setTimeout(reload, 400);
    } catch (e) {
      setSaid("not sent: " + errText(e));
      setBusy(false);
    }
  };
  const answer = () => text.trim() && send("answer", text.trim());
  return (
    <div className={w.need}>
      <p className={w.needT}>{n.title || n.text}</p>
      {n.title && n.text && n.text !== n.title && <p className={w.needX}>{n.note || n.text}</p>}
      {n.rec && <p className={w.needR}>Recommended: {n.rec + (n.reason ? " — " + n.reason : "")}</p>}
      <div className={w.needA}>
        {n.rec && (
          <button type="button" className={w.yes} disabled={busy} title="Take the recommendation" onClick={() => send("yes")}>
            Yes
          </button>
        )}
        {(n.options || []).map((o) => (
          <button key={o} type="button" disabled={busy} onClick={() => send("answer", o)}>
            {o}
          </button>
        ))}
        <input
          className={w.ans}
          type="text"
          placeholder="Your answer"
          aria-label="Your answer"
          value={text}
          disabled={busy}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && answer()}
        />
        <button type="button" disabled={busy} onClick={answer}>
          Answer
        </button>
        <span className={w.needS}>{said}</span>
      </div>
    </div>
  );
}

const partMark = (p: Part): MarkKind =>
  p.status.state === "done" ? "done" : p.status.state === "waiting" ? (p.status.waits_on === "owner" ? "you" : "queue") : "work";

function PartRow({ p, open }: { p: Part; open: (p: Part) => void }) {
  const n = p.status.steps + p.status.parts;
  const row = (
    <button type="button" className={w.part} onClick={() => open(p)}>
      <Mark kind={partMark(p)} className={w.partMark} />
      <span className={w.partT}>{p.title}</span>
      <span className={w.partN}>{p.status.now || ""}</span>
      <span className={w.partM}>
        {n ? p.status.steps_done + p.status.parts_done + "/" + n : ""}
        {p.totals?.cost ? " · " + money(p.totals.cost) : ""}
      </span>
    </button>
  );
  if (!p.parts?.length) return row;
  return (
    <div>
      {row}
      <div className={w.kids}>
        {p.parts.map((k) => (
          <PartRow key={k.id} p={k} open={open} />
        ))}
      </div>
    </div>
  );
}

function StepRow({ st }: { st: Step }) {
  const kind =
    st.kind === "review" ? "review" + (st.verdict ? ": " + (st.verdict === "accept" ? "ok" : "back") : "") : st.kind === "verify" ? "check of a review" : "";
  const end = st.end ? " – " + (new Date(st.end).toDateString() === new Date(st.start).toDateString() ? clock(st.end) : when(st.end)) : " – now";
  const h = st.handoff;
  const keys = h ? (st.keys?.length ? st.keys : Object.keys(h)).filter((k) => (h[k] || "").trim()) : [];
  return (
    <li className={`${w.step} ${st.kind === "review" ? w.review : ""} ${w["s-" + st.state] || ""}`}>
      <div className={w.stepH}>
        <span className={w.when}>{when(st.start) + end}</span>
        <span className={w.role}>{st.role}</span>
        <span className={w.when}>{took(st.took)}</span>
        <span className={w.cost}>{st.cost ? money(st.cost) : ""}</span>
      </div>
      <p className={w.stepT}>{(kind ? kind + " · " : "") + st.title}</p>
      {keys.length > 0 ? (
        <dl className={w.hand}>
          {keys.map((k) => (
            <div key={k} className={w.handRow}>
              <dt>{HANDOFF_WORDS[k] || k.replace(/_/g, " ")}</dt>
              <dd>{h![k]}</dd>
            </div>
          ))}
        </dl>
      ) : (
        (st.state === "open" || st.state === "waiting") && st.note && <p className={w.stepN}>{st.note}</p>
      )}
    </li>
  );
}
